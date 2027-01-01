-- name: ListNotifications :many
-- Newest first. before = the last id of the previous page (NULL = first page).
SELECT n.id, n.type, n.week_start, n.created_at, n.read_at,
       n.event_id, e.title AS event_title,
       coalesce(e.status = 'CANCELLED', false)::boolean AS event_cancelled
FROM notifications n
LEFT JOIN events e ON e.id = n.event_id
WHERE n.user_id = @user_id
  AND (sqlc.narg(before)::uuid IS NULL OR n.id < sqlc.narg(before)::uuid)
ORDER BY n.id DESC
LIMIT @row_limit;

-- name: CountUnreadNotifications :one
SELECT count(*) FROM notifications
WHERE user_id = @user_id AND read_at IS NULL;

-- name: MarkNotificationRead :execrows
-- Only the member's own; reading it again keeps the first time.
UPDATE notifications
SET read_at = coalesce(read_at, now())
WHERE id = @id AND user_id = @user_id;

-- name: MarkNotificationsRead :execrows
-- Everything up to the newest one the member has seen: a message that
-- arrives while the inbox is open stays unread.
UPDATE notifications
SET read_at = now()
WHERE user_id = @user_id AND read_at IS NULL AND id <= @up_to;
