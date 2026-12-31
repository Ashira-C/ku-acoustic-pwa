package clip

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// comment writes a comment as the given member and returns its ID.
func (e *env) comment(t *testing.T, actor auth.Principal, clipID uuid.UUID) uuid.UUID {
	t.Helper()
	l, err := e.svc.AddComment(ctx, actor, clipID, "ดีมาก")
	require.NoError(t, err)
	return l.Comments[len(l.Comments)-1].ID
}

func TestAddComment(t *testing.T) {
	e := newEnv()
	clip, otherClip := e.add(t, e.member), e.add(t, e.member)
	e.comment(t, e.member, otherClip)

	l, err := e.svc.AddComment(ctx, e.other, clip, "  ท่อนเเรก\r\nเร็วไป\x00\t นิด \n")
	require.NoError(t, err)
	assert.Equal(t, clip, l.ClipID)
	require.Len(t, l.Comments, 1, "only this clip's comments")
	assert.Equal(t, "ท่อนแรก\nเร็วไป  นิด", l.Comments[0].Content, "line breaks stay, control characters go")
	assert.Equal(t, e.other.UserID, l.Comments[0].Author.UserID)
}

func TestCommentContentRules(t *testing.T) {
	e := newEnv()
	clip := e.add(t, e.member)
	id := e.comment(t, e.member, clip)
	for name, text := range map[string]string{
		"empty": "", "blank": " \n ", "only control characters": "\x00\r",
		"too long": strings.Repeat("ก", maxCommentRunes+1),
	} {
		var verr *ValidationError
		_, err := e.svc.AddComment(ctx, e.member, clip, text)
		require.ErrorAs(t, err, &verr, name)
		assert.Equal(t, "content", verr.Field, name)
		_, err = e.svc.EditComment(ctx, e.member, id, text)
		assert.ErrorAs(t, err, &verr, name)
	}
	_, err := e.svc.AddComment(ctx, e.member, clip, strings.Repeat("ก", maxCommentRunes))
	assert.NoError(t, err, "letters are counted, not bytes")
}

func TestWhoMayChangeComments(t *testing.T) {
	tests := []struct {
		name          string
		actor         func(*env) auth.Principal
		edit, delete_ bool
	}{
		{"author", func(e *env) auth.Principal { return e.other }, true, true},
		{"owner of the clip", func(e *env) auth.Principal { return e.member }, false, false},
		{"management team", func(e *env) auth.Principal { return e.manager }, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv()
			clip := e.add(t, e.member)
			id := e.comment(t, e.other, clip)
			actor := tt.actor(e)

			l, err := e.svc.ListComments(ctx, actor, clip)
			require.NoError(t, err)
			assert.Equal(t, tt.edit, l.Comments[0].CanEdit)
			assert.Equal(t, tt.delete_, l.Comments[0].CanDelete)

			l, err = e.svc.EditComment(ctx, actor, id, "แก้แล้ว")
			if tt.edit {
				require.NoError(t, err)
				assert.Equal(t, "แก้แล้ว", l.Comments[0].Content)
			} else {
				assert.ErrorIs(t, err, auth.ErrForbidden)
				assert.Equal(t, "ดีมาก", e.store.comments[0].Content)
			}

			l, err = e.svc.DeleteComment(ctx, actor, id)
			if tt.delete_ {
				require.NoError(t, err)
				assert.Empty(t, l.Comments)
				assert.NotNil(t, l.Comments, "[] in JSON, not null")
			} else {
				assert.ErrorIs(t, err, auth.ErrForbidden)
				assert.Len(t, e.store.comments, 1)
			}
		})
	}
}

func TestCommentsFollowTheirClip(t *testing.T) {
	e := newEnv()
	clip := e.add(t, e.member)
	id := e.comment(t, e.member, clip)

	_, err := e.svc.ListComments(ctx, e.member, uuid.New())
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = e.svc.DeleteComment(ctx, e.member, uuid.New())
	assert.ErrorIs(t, err, ErrCommentNotFound)

	e.store.event.SongsPublishedAt = nil // the song list is hidden again
	_, err = e.svc.ListComments(ctx, e.member, clip)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = e.svc.AddComment(ctx, e.member, clip, "a")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = e.svc.EditComment(ctx, e.member, id, "a")
	assert.ErrorIs(t, err, ErrCommentNotFound)
	_, err = e.svc.ListComments(ctx, e.manager, clip)
	assert.NoError(t, err)
}

func TestCommentsOfCancelledEvent(t *testing.T) {
	e := newEnv()
	clip := e.add(t, e.member)
	id := e.comment(t, e.manager, clip)
	e.store.event.Status = event.StatusCancelled

	_, err := e.svc.AddComment(ctx, e.manager, clip, "a")
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.EditComment(ctx, e.manager, id, "a")
	assert.ErrorIs(t, err, event.ErrCancelled)
	_, err = e.svc.DeleteComment(ctx, e.manager, id)
	assert.ErrorIs(t, err, event.ErrCancelled)
	l, err := e.svc.ListComments(ctx, e.manager, clip)
	require.NoError(t, err)
	assert.Len(t, l.Comments, 1)
}

func TestClipDeletedWhileCommenting(t *testing.T) {
	e := newEnv()
	clip := e.add(t, e.member)
	e.store.beforeTx = func() { e.store.clipGone = true }
	_, err := e.svc.AddComment(ctx, e.member, clip, "a")
	assert.ErrorIs(t, err, ErrNotFound)
}
