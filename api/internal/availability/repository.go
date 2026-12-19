package availability

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
)

// Repository is the only layer of this package that talks to sqlc.
type Repository struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewRepository(pool *pgxpool.Pool, q *db.Queries) *Repository {
	return &Repository{pool: pool, q: q}
}

func (r *Repository) RehearsalEvents(ctx context.Context, userID uuid.UUID, from event.Date) ([]EventWindow, error) {
	rows, err := r.q.ListMemberRehearsalEvents(ctx, db.ListMemberRehearsalEventsParams{
		UserID: userID, FromDate: from.Time(),
	})
	if err != nil {
		return nil, fmt.Errorf("list member rehearsal events: %w", err)
	}
	out := make([]EventWindow, 0, len(rows))
	for _, row := range rows {
		out = append(out, EventWindow{
			EventID:            row.ID,
			Title:              row.Title,
			RehearsalStartDate: event.DateFromDB(row.RehearsalStartDate),
			PerformanceDate:    event.DateFromDB(row.PerformanceDate),
			WeekendRehearsals:  row.WeekendRehearsals,
		})
	}
	return out, nil
}

func (r *Repository) Ranges(ctx context.Context, userIDs []uuid.UUID, from, to event.Date) ([]RangeRow, error) {
	rows, err := r.q.ListAvailabilityRanges(ctx, db.ListAvailabilityRangesParams{
		UserIds: userIDs, FromDate: from.Time(), ToDate: to.Time(),
	})
	if err != nil {
		return nil, fmt.Errorf("list availability ranges: %w", err)
	}
	out := make([]RangeRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, RangeRow{
			UserID: row.UserID,
			Date:   event.DateFromDB(row.Date),
			Range:  Range{Start: Clock(row.StartMinute), End: Clock(row.EndMinute)},
		})
	}
	return out, nil
}

func (r *Repository) Submissions(ctx context.Context, userIDs []uuid.UUID, weekStart event.Date) (map[uuid.UUID]time.Time, error) {
	rows, err := r.q.ListAvailabilityWeeks(ctx, db.ListAvailabilityWeeksParams{
		UserIds: userIDs, WeekStart: weekStart.Time(),
	})
	if err != nil {
		return nil, fmt.Errorf("list availability weeks: %w", err)
	}
	out := make(map[uuid.UUID]time.Time, len(rows))
	for _, row := range rows {
		out[row.UserID] = row.SubmittedAt
	}
	return out, nil
}

func (r *Repository) Song(ctx context.Context, songID uuid.UUID) (SongInfo, error) {
	row, err := r.q.GetSongForAvailability(ctx, songID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SongInfo{}, ErrSongNotFound
	}
	if err != nil {
		return SongInfo{}, fmt.Errorf("get song: %w", err)
	}
	return SongInfo{ID: row.ID, EventID: row.EventID, Title: row.Title}, nil
}

func (r *Repository) SongPlayers(ctx context.Context, songID uuid.UUID) ([]Player, error) {
	rows, err := r.q.ListSongPlayerMembers(ctx, songID)
	if err != nil {
		return nil, fmt.Errorf("list song players: %w", err)
	}
	out := make([]Player, 0, len(rows))
	for _, row := range rows {
		out = append(out, Player{UserID: row.ID, Nickname: row.Nickname, Name: row.Name, Status: string(row.Status)})
	}
	return out, nil
}

func (r *Repository) InTx(ctx context.Context, fn func(tx txStore) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	// Rollback after Commit is a no-op, so this is safe on every path.
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := fn(txRepository{q: r.q.WithTx(tx)}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// txRepository is the txStore handed to InTx callbacks.
type txRepository struct {
	q *db.Queries
}

func (t txRepository) MemberActive(ctx context.Context, userID uuid.UUID) (bool, error) {
	status, err := t.q.LockUserForAvailability(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, auth.ErrForbidden // the token outlived the account
	}
	if err != nil {
		return false, fmt.Errorf("lock user: %w", err)
	}
	return status == db.UserStatusACTIVE, nil
}

func (t txRepository) MarkSubmitted(ctx context.Context, userID uuid.UUID, weekStart event.Date) (time.Time, error) {
	at, err := t.q.MarkAvailabilityWeekSubmitted(ctx, db.MarkAvailabilityWeekSubmittedParams{
		UserID: userID, WeekStart: weekStart.Time(),
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("mark week submitted: %w", err)
	}
	return at, nil
}

func (t txRepository) ReplaceRanges(ctx context.Context, userID uuid.UUID, from, to event.Date, days map[event.Date][]Range) error {
	err := t.q.DeleteAvailabilityRanges(ctx, db.DeleteAvailabilityRangesParams{
		UserID: userID, FromDate: from.Time(), ToDate: to.Time(),
	})
	if err != nil {
		return fmt.Errorf("remove old ranges: %w", err)
	}
	for d, ranges := range days {
		for _, r := range ranges {
			err := t.q.AddAvailabilityRange(ctx, db.AddAvailabilityRangeParams{
				UserID:      userID,
				Date:        d.Time(),
				StartMinute: int16(r.Start),
				EndMinute:   int16(r.End),
			})
			if err != nil {
				return fmt.Errorf("add range: %w", err)
			}
		}
	}
	return nil
}
