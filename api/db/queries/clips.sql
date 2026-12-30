-- name: ListSongClips :many
-- Newest recording first; clips of the same day by when they were added.
SELECT c.id, c.song_id, c.type, c.url, c.note, c.recorded_on, c.created_at,
       u.id AS user_id, u.nickname, u.name, u.status AS user_status
FROM practice_clips c
JOIN users u ON u.id = c.uploaded_by
WHERE c.song_id = @song_id
ORDER BY c.recorded_on DESC, c.created_at DESC, c.id DESC;

-- name: GetClipOwner :one
SELECT song_id, uploaded_by FROM practice_clips
WHERE id = @id;

-- name: CreateLinkClip :one
INSERT INTO practice_clips (song_id, uploaded_by, type, url, note, recorded_on)
VALUES (@song_id, @uploaded_by, 'LINK', @url::text, @note, @recorded_on)
RETURNING id;

-- name: DeleteClip :execrows
DELETE FROM practice_clips
WHERE id = @id;
