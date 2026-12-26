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
       (SELECT count(*) FROM rehearsal_sessions s WHERE s.week_start = w.week_start)::int AS sessions,
       (SELECT count(*) FROM schedule_issues i WHERE i.week_start = w.week_start)::int AS issues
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

-- name: AddSessionPlayer :exec
INSERT INTO rehearsal_session_players (session_id, user_id, attending)
VALUES (@session_id, @user_id, @attending);

-- name: AddScheduleIssue :exec
INSERT INTO schedule_issues (week_start, kind, song_id, event_id)
VALUES (@week_start, @kind, sqlc.narg(song_id), sqlc.narg(event_id));

-- name: ListScheduleIssues :many
-- The week-wide issue first, then by event and song title.
SELECT i.kind, i.song_id, s.title AS song_title, i.event_id, e.title AS event_title
FROM schedule_issues i
LEFT JOIN songs s ON s.id = i.song_id
LEFT JOIN events e ON e.id = i.event_id
WHERE i.week_start = @week_start
ORDER BY i.song_id IS NOT NULL, e.title, s.title, i.id;

-- name: ListEventSessions :many
SELECT s.id, s.date, s.start_minute, s.end_minute, s.players,
       r.id AS room_id, r.name AS room_name,
       so.id AS song_id, so.title AS song_title, so.important AS song_important
FROM rehearsal_sessions s
JOIN rooms r ON r.id = s.room_id
JOIN songs so ON so.id = s.song_id
WHERE s.event_id = @event_id
  AND s.week_start = @week_start
ORDER BY s.date, s.start_minute, r.name, s.id;

-- name: ListEventSessionPlayers :many
SELECT p.session_id, p.attending, u.id AS user_id, u.nickname, u.name, u.status
FROM rehearsal_session_players p
JOIN rehearsal_sessions s ON s.id = p.session_id
JOIN users u ON u.id = p.user_id
WHERE s.event_id = @event_id
  AND s.week_start = @week_start
ORDER BY u.nickname, u.name, u.id;
