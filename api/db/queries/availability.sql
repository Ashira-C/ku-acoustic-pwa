-- name: LockUserForAvailability :one
-- FOR SHARE: a status change waits until the week is saved.
SELECT status FROM users
WHERE id = @id
FOR SHARE;

-- name: MarkAvailabilityWeekSubmitted :one
-- Also serializes two saves of the same week (the row stays locked until
-- the transaction ends).
INSERT INTO availability_weeks (user_id, week_start)
VALUES (@user_id, @week_start)
ON CONFLICT (user_id, week_start) DO UPDATE SET submitted_at = now()
RETURNING submitted_at;

-- name: DeleteAvailabilityRanges :exec
DELETE FROM availability_ranges
WHERE user_id = @user_id
  AND date BETWEEN @from_date AND @to_date;

-- name: AddAvailabilityRange :exec
INSERT INTO availability_ranges (user_id, date, start_minute, end_minute)
VALUES (@user_id, @date, @start_minute, @end_minute);

-- name: ListAvailabilityRanges :many
SELECT user_id, date, start_minute, end_minute
FROM availability_ranges
WHERE user_id = ANY(@user_ids::uuid[])
  AND date BETWEEN @from_date AND @to_date
ORDER BY user_id, date, start_minute;

-- name: ListAvailabilityWeeks :many
SELECT user_id, submitted_at
FROM availability_weeks
WHERE user_id = ANY(@user_ids::uuid[])
  AND week_start = @week_start;

-- name: ListMemberRehearsalEvents :many
-- Events whose free time the member must fill in: active, song list
-- announced, the member plays in one of its songs, and not over yet.
SELECT e.id, e.title, e.rehearsal_start_date, e.performance_date, e.weekend_rehearsals
FROM events e
WHERE e.status = 'ACTIVE'
  AND e.songs_published_at IS NOT NULL
  AND e.performance_date >= @from_date
  AND EXISTS (
      SELECT 1 FROM song_assignments a
      WHERE a.event_id = e.id AND a.user_id = @user_id
  )
ORDER BY e.rehearsal_start_date, e.id;

-- name: GetSongForAvailability :one
SELECT s.id, s.event_id, s.title
FROM songs s
WHERE s.id = @id;

-- name: ListSongPlayerMembers :many
-- Each player once, even if they play two parts.
SELECT DISTINCT u.id, u.nickname, u.name, u.status
FROM song_assignments a
JOIN users u ON u.id = a.user_id
WHERE a.song_id = @song_id
ORDER BY u.nickname, u.name, u.id;
