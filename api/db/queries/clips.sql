-- name: ListSongClips :many
-- Newest recording first; clips of the same day by when they were added.
SELECT c.id, c.song_id, c.type, c.url, c.note, c.recorded_on, c.created_at,
       (SELECT count(*) FROM clip_comments cc WHERE cc.clip_id = c.id)::int AS comment_count,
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

-- name: ListClipComments :many
-- Oldest first, like a conversation.
SELECT c.id, c.clip_id, c.content, c.created_at, c.edited_at,
       u.id AS user_id, u.nickname, u.name, u.status AS user_status
FROM clip_comments c
JOIN users u ON u.id = c.author_id
WHERE c.clip_id = @clip_id
ORDER BY c.created_at, c.id;

-- name: GetCommentOwner :one
SELECT clip_id, author_id FROM clip_comments
WHERE id = @id;

-- name: CreateClipComment :one
INSERT INTO clip_comments (clip_id, author_id, content)
VALUES (@clip_id, @author_id, @content)
RETURNING id;

-- name: UpdateClipComment :execrows
-- Saving the same text again does not mark the comment as edited.
UPDATE clip_comments
SET content   = @content,
    edited_at = CASE WHEN content <> @content THEN now() ELSE edited_at END
WHERE id = @id;

-- name: DeleteClipComment :execrows
DELETE FROM clip_comments
WHERE id = @id;
