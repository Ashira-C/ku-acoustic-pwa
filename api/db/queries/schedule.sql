-- name: GetScheduleSettings :one
SELECT * FROM schedule_settings
WHERE id;

-- name: SaveScheduleSettings :one
-- Insert the single row, or replace every value of the existing one.
INSERT INTO schedule_settings (
    id, weight_availability, weight_mark, weight_fairness, weight_practiced,
    threshold_normal, threshold_important, sessions_per_week, sessions_per_day
) VALUES (
    true, @weight_availability, @weight_mark, @weight_fairness, @weight_practiced,
    @threshold_normal, @threshold_important, @sessions_per_week, @sessions_per_day
)
ON CONFLICT (id) DO UPDATE
SET weight_availability = excluded.weight_availability,
    weight_mark         = excluded.weight_mark,
    weight_fairness     = excluded.weight_fairness,
    weight_practiced    = excluded.weight_practiced,
    threshold_normal    = excluded.threshold_normal,
    threshold_important = excluded.threshold_important,
    sessions_per_week   = excluded.sessions_per_week,
    sessions_per_day    = excluded.sessions_per_day,
    updated_at          = now()
RETURNING *;

-- name: DeleteScheduleSettings :exec
DELETE FROM schedule_settings;

-- name: ClaimScheduleWeek :execrows
-- 1 row: this call makes the week's schedule. 0 rows: it was made already
-- (or another call is making it; this waits until that one commits).
INSERT INTO schedule_weeks (week_start)
VALUES (@week_start)
ON CONFLICT (week_start) DO NOTHING;

-- name: GetScheduleWeekSummary :one
SELECT w.week_start, w.generated_at,
       (SELECT count(*) FROM rehearsal_sessions s WHERE s.week_start = w.week_start)::int AS sessions
FROM schedule_weeks w
WHERE w.week_start = @week_start;

-- name: ListEventsToSchedule :many
-- Active events with an announced song list whose rehearsal days (from the
-- first rehearsal to the day before the performance) touch the week.
SELECT id, rehearsal_start_date, dress_rehearsal_date, performance_date, weekend_rehearsals
FROM events
WHERE status = 'ACTIVE'
  AND songs_published_at IS NOT NULL
  AND rehearsal_start_date <= @week_end
  AND performance_date > @week_start
ORDER BY id;

-- name: ListSongsOfEvents :many
SELECT id, event_id, important
FROM songs
WHERE event_id = ANY(@event_ids::uuid[])
ORDER BY id;

-- name: ListActivePlayersOfSongs :many
-- Each active player once per song, even if they play two parts.
SELECT DISTINCT a.song_id, a.user_id
FROM song_assignments a
JOIN users u ON u.id = a.user_id
WHERE a.song_id = ANY(@song_ids::uuid[])
  AND u.status = 'ACTIVE'
ORDER BY a.song_id, a.user_id;

-- name: CountEarlierSessions :many
-- Sessions each song had in weeks before this one (fairness bonus).
SELECT song_id, count(*)::int AS sessions
FROM rehearsal_sessions
WHERE song_id = ANY(@song_ids::uuid[])
  AND week_start < @week_start
GROUP BY song_id;

-- name: AddRehearsalSession :one
INSERT INTO rehearsal_sessions (
    week_start, song_id, event_id, room_id, date, start_minute, end_minute, players, score
) VALUES (
    @week_start, @song_id, @event_id, @room_id, @date, @start_minute, @end_minute, @players, @score
)
RETURNING id;

-- name: AddSessionAttendee :exec
INSERT INTO rehearsal_session_attendees (session_id, user_id)
VALUES (@session_id, @user_id);
