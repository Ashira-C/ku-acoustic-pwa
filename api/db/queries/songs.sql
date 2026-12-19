-- name: LockEventForSongs :one
-- FOR SHARE: managers can edit different songs at the same time, but the
-- event cannot be cancelled halfway through a song change.
SELECT * FROM events
WHERE id = @id
FOR SHARE;

-- name: SetSongsPublished :exec
-- Publishing again keeps the first publish time.
UPDATE events
SET songs_published_at = CASE
        WHEN @published::boolean THEN coalesce(songs_published_at, now())
    END,
    updated_at = now()
WHERE id = @id;

-- name: ListEventSongs :many
-- In the order they were added (uuidv7 ids are time-ordered).
SELECT * FROM songs
WHERE event_id = @event_id
ORDER BY created_at, id;

-- name: GetSongByID :one
SELECT * FROM songs
WHERE id = @id;

-- name: LockSongByID :one
-- Two managers saving the same song's players take turns.
SELECT * FROM songs
WHERE id = @id
FOR UPDATE;

-- name: CreateSong :one
INSERT INTO songs (event_id, title, artist, important)
VALUES (@event_id, @title, @artist, @important)
RETURNING *;

-- name: UpdateSong :exec
UPDATE songs
SET title      = @title,
    artist     = @artist,
    important  = @important,
    updated_at = now()
WHERE id = @id;

-- name: DeleteSong :exec
DELETE FROM songs
WHERE id = @id;

-- name: ListSongAssignments :many
-- Players of the given songs, by nickname inside each song.
SELECT a.song_id, a.user_id, a.part_id, u.nickname, u.name, u.status AS user_status
FROM song_assignments a
JOIN users u ON u.id = a.user_id
WHERE a.song_id = ANY(@song_ids::uuid[])
ORDER BY a.song_id, u.nickname, u.name;

-- name: DeleteSongAssignments :exec
DELETE FROM song_assignments
WHERE song_id = @song_id;

-- name: AddSongAssignment :exec
INSERT INTO song_assignments (song_id, event_id, user_id, part_id)
VALUES (@song_id, @event_id, @user_id, @part_id);

-- name: LockUserStatuses :many
-- FOR SHARE: a status change waits until the song's players are saved.
SELECT id, status FROM users
WHERE id = ANY(@ids::uuid[])
FOR SHARE;
