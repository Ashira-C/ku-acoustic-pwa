package clip

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
)

// Comments of a clip.
//
// Rules (Phase 6):
//   - whoever can see a clip reads its comments and may write one
//   - only the author edits a comment; the management team may delete anyone's
//     comment but never change its words
//   - like clips, comments stay after a member leaves the club, and nothing
//     changes on a cancelled event

var ErrCommentNotFound = errors.New("clip: comment not found")

// Comment is a comment as the API shows it.
type Comment struct {
	ID        uuid.UUID `json:"id"`
	ClipID    uuid.UUID `json:"clip_id"`
	Author    Person    `json:"author"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	// EditedAt is nil until the author changes the text.
	EditedAt *time.Time `json:"edited_at"`
	// CanEdit and CanDelete are worked out for the member who asks.
	CanEdit   bool `json:"can_edit"`
	CanDelete bool `json:"can_delete"`
}

// CommentList is every comment of one clip, oldest first.
type CommentList struct {
	ClipID   uuid.UUID `json:"clip_id"`
	Comments []Comment `json:"comments"`
}

// CommentOwner is what changing a comment needs to know about it.
type CommentOwner struct {
	ClipID   uuid.UUID
	AuthorID uuid.UUID
}

const maxCommentRunes = 1000

// parseContent keeps line breaks (it is free text) but normalizes them.
func parseContent(raw string) (string, error) {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			if r == '\t' {
				return ' '
			}
			return -1 // includes \r, and NUL, which Postgres text cannot hold
		}
		return r
	}, raw)
	s = strings.TrimSpace(strings.ReplaceAll(s, "เเ", "แ"))
	if s == "" {
		return "", invalid("content", "must not be empty")
	}
	if utf8.RuneCountInString(s) > maxCommentRunes {
		return "", invalid("content", "must be at most %d characters", maxCommentRunes)
	}
	return s, nil
}

// ListComments returns every comment of a clip the caller can see.
func (s *Service) ListComments(ctx context.Context, actor auth.Principal, clipID uuid.UUID) (CommentList, error) {
	if _, _, err := s.visibleClip(ctx, actor, clipID); err != nil {
		return CommentList{}, err
	}
	return s.listComments(ctx, actor, clipID)
}

func (s *Service) listComments(ctx context.Context, actor auth.Principal, clipID uuid.UUID) (CommentList, error) {
	comments, err := s.store.Comments(ctx, clipID)
	if err != nil {
		return CommentList{}, err
	}
	for i := range comments {
		author := comments[i].Author.UserID
		comments[i].CanEdit = actor.UserID == author
		comments[i].CanDelete = canDelete(actor, author)
	}
	return CommentList{ClipID: clipID, Comments: comments}, nil
}

// AddComment writes a comment. It answers with the clip's updated comments.
func (s *Service) AddComment(ctx context.Context, actor auth.Principal, clipID uuid.UUID, raw string) (CommentList, error) {
	content, err := parseContent(raw)
	if err != nil {
		return CommentList{}, err
	}
	_, sg, err := s.visibleClip(ctx, actor, clipID)
	if err != nil {
		return CommentList{}, err
	}
	var id uuid.UUID
	err = s.inEvent(ctx, actor, sg.EventID, func(tx txStore) error {
		var err error
		id, err = tx.CreateComment(ctx, clipID, actor.UserID, content)
		return err
	})
	if err != nil {
		return CommentList{}, err
	}
	s.logComment(ctx, "clip comment added", actor, clipID, id)
	return s.listComments(ctx, actor, clipID)
}

// EditComment replaces the text of the caller's own comment.
func (s *Service) EditComment(ctx context.Context, actor auth.Principal, id uuid.UUID, raw string) (CommentList, error) {
	content, err := parseContent(raw)
	if err != nil {
		return CommentList{}, err
	}
	allowed := func(author uuid.UUID) bool { return actor.UserID == author }
	return s.changeComment(ctx, actor, id, "clip comment edited", allowed, func(tx txStore) error {
		return tx.UpdateComment(ctx, id, content)
	})
}

// DeleteComment removes the caller's own comment, or anyone's for the
// management team.
func (s *Service) DeleteComment(ctx context.Context, actor auth.Principal, id uuid.UUID) (CommentList, error) {
	allowed := func(author uuid.UUID) bool { return canDelete(actor, author) }
	return s.changeComment(ctx, actor, id, "clip comment deleted", allowed, func(tx txStore) error {
		return tx.DeleteComment(ctx, id)
	})
}

func (s *Service) changeComment(ctx context.Context, actor auth.Principal, id uuid.UUID, msg string,
	allowed func(author uuid.UUID) bool, fn func(tx txStore) error,
) (CommentList, error) {
	owner, err := s.store.CommentOwner(ctx, id)
	if err != nil {
		return CommentList{}, err
	}
	_, sg, err := s.visibleClip(ctx, actor, owner.ClipID)
	if errors.Is(err, ErrNotFound) {
		return CommentList{}, ErrCommentNotFound // the caller cannot see the clip, so nor its comments
	}
	if err != nil {
		return CommentList{}, err
	}
	if !allowed(owner.AuthorID) {
		return CommentList{}, auth.ErrForbidden
	}
	if err := s.inEvent(ctx, actor, sg.EventID, fn); err != nil {
		return CommentList{}, err
	}
	s.logComment(ctx, msg, actor, owner.ClipID, id, slog.String("author_id", owner.AuthorID.String()))
	return s.listComments(ctx, actor, owner.ClipID)
}

// logComment leaves the text out: logs are not the place for conversations.
func (s *Service) logComment(ctx context.Context, msg string, actor auth.Principal, clipID, id uuid.UUID, extra ...slog.Attr) {
	attrs := append([]slog.Attr{
		slog.String("by_user_id", actor.UserID.String()),
		slog.String("clip_id", clipID.String()),
		slog.String("comment_id", id.String()),
	}, extra...)
	s.logger.LogAttrs(ctx, slog.LevelInfo, msg, attrs...)
}
