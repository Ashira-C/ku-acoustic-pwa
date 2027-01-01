package notification

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	q *db.Queries
}

func NewRepository(q *db.Queries) *Repository { return &Repository{q: q} }

func (r *Repository) List(ctx context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]Notification, error) {
	rows, err := r.q.ListNotifications(ctx, db.ListNotificationsParams{
		UserID: userID, Before: before, RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	items := make([]Notification, 0, len(rows))
	for _, row := range rows {
		items = append(items, toNotification(row))
	}
	return items, nil
}

func toNotification(row db.ListNotificationsRow) Notification {
	n := Notification{
		ID:        row.ID,
		Type:      Type(row.Type),
		CreatedAt: row.CreatedAt,
		ReadAt:    row.ReadAt,
	}
	if row.EventID != nil && row.EventTitle != nil {
		n.Event = &EventRef{ID: *row.EventID, Title: *row.EventTitle, Cancelled: row.EventCancelled}
	}
	if row.WeekStart != nil {
		d := event.DateFromDB(*row.WeekStart)
		n.WeekStart = &d
	}
	return n
}

func (r *Repository) CountUnread(ctx context.Context, userID uuid.UUID) (int, error) {
	n, err := r.q.CountUnreadNotifications(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("count unread notifications: %w", err)
	}
	return int(n), nil
}

func (r *Repository) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	n, err := r.q.MarkNotificationRead(ctx, db.MarkNotificationReadParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("mark notification read: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) MarkReadUpTo(ctx context.Context, userID, upTo uuid.UUID) error {
	if _, err := r.q.MarkNotificationsRead(ctx, db.MarkNotificationsReadParams{UserID: userID, UpTo: upTo}); err != nil {
		return fmt.Errorf("mark notifications read: %w", err)
	}
	return nil
}
