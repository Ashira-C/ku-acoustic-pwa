package notification

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// fakeStore answers with what the test put in and records the arguments.
type fakeStore struct {
	items  []Notification
	unread int
	err    error // from List and the writes

	gotUser   uuid.UUID
	gotBefore *uuid.UUID
	gotID     uuid.UUID
}

func (f *fakeStore) List(_ context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]Notification, error) {
	f.gotUser, f.gotBefore = userID, before
	return f.items[:min(limit, len(f.items))], f.err
}

func (f *fakeStore) CountUnread(_ context.Context, userID uuid.UUID) (int, error) {
	f.gotUser = userID
	return f.unread, nil
}

func (f *fakeStore) MarkRead(_ context.Context, userID, id uuid.UUID) error {
	f.gotUser, f.gotID = userID, id
	return f.err
}

func (f *fakeStore) MarkReadUpTo(_ context.Context, userID, upTo uuid.UUID) error {
	f.gotUser, f.gotID = userID, upTo
	return f.err
}

func inbox(n int) []Notification {
	items := make([]Notification, n)
	for i := range items {
		items[i] = Notification{ID: uuid.New(), Type: TypeEventCancelled}
	}
	return items
}

func TestListPages(t *testing.T) {
	me := auth.Principal{UserID: uuid.New(), Role: auth.RoleMember}
	tests := map[string]struct {
		stored, want int
		more         bool
	}{
		"empty":                   {0, 0, false},
		"exactly one page":        {pageSize, pageSize, false},
		"one more than a page":    {pageSize + 1, pageSize, true},
		"many more than one page": {pageSize * 3, pageSize, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &fakeStore{items: inbox(tt.stored), unread: 7}
			p, err := NewService(s).List(context.Background(), me, nil)
			require.NoError(t, err)
			assert.Len(t, p.Notifications, tt.want)
			assert.Equal(t, 7, p.UnreadCount, "counts the whole inbox, not the page")
			assert.Equal(t, me.UserID, s.gotUser)
			assert.Nil(t, s.gotBefore)
			if tt.more {
				require.NotNil(t, p.NextBefore)
				assert.Equal(t, s.items[pageSize-1].ID, *p.NextBefore, "the last one shown")
			} else {
				assert.Nil(t, p.NextBefore)
			}
		})
	}
}

func TestListPassesBefore(t *testing.T) {
	s := &fakeStore{}
	before := uuid.New()
	_, err := NewService(s).List(context.Background(), auth.Principal{UserID: uuid.New()}, &before)
	require.NoError(t, err)
	assert.Equal(t, &before, s.gotBefore)
}

func TestMarkRead(t *testing.T) {
	// An admin gets no further than their own inbox either.
	me := auth.Principal{UserID: uuid.New(), Role: auth.RoleAdmin}
	id := uuid.New()
	writes := map[string]func(*Service) (Unread, error){
		"one": func(s *Service) (Unread, error) { return s.MarkRead(context.Background(), me, id) },
		"all": func(s *Service) (Unread, error) { return s.MarkAllRead(context.Background(), me, id) },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			s := &fakeStore{unread: 2}
			u, err := write(NewService(s))
			require.NoError(t, err)
			assert.Equal(t, Unread{UnreadCount: 2}, u)
			assert.Equal(t, me.UserID, s.gotUser)
			assert.Equal(t, id, s.gotID)

			boom := errors.New("db down")
			_, err = write(NewService(&fakeStore{err: boom}))
			assert.ErrorIs(t, err, boom)
		})
	}
}

// The names the frontend reads.
func TestPageJSON(t *testing.T) {
	id, eventID := uuid.New(), uuid.New()
	week := event.NewDate(2027, time.January, 4)
	at := time.Date(2027, time.January, 4, 6, 0, 0, 0, event.Bangkok)

	b, err := json.Marshal(Page{
		Notifications: []Notification{
			{ID: id, Type: TypeScheduleUpdate, Event: &EventRef{ID: eventID, Title: "งาน"}, WeekStart: &week, CreatedAt: at},
			{ID: id, Type: TypeEventCancelled, Event: &EventRef{ID: eventID, Title: "งาน", Cancelled: true}, CreatedAt: at, ReadAt: &at},
		},
		UnreadCount: 1,
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"notifications": [
			{"id": "`+id.String()+`", "type": "SCHEDULE_UPDATE",
			 "event": {"id": "`+eventID.String()+`", "title": "งาน", "cancelled": false},
			 "week_start": "2027-01-04", "created_at": "2027-01-04T06:00:00+07:00", "read_at": null},
			{"id": "`+id.String()+`", "type": "EVENT_CANCELLED",
			 "event": {"id": "`+eventID.String()+`", "title": "งาน", "cancelled": true},
			 "week_start": null, "created_at": "2027-01-04T06:00:00+07:00", "read_at": "2027-01-04T06:00:00+07:00"}
		],
		"unread_count": 1,
		"next_before": null
	}`, string(b))
}
