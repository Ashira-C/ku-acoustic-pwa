-- name: LockEventForSignup :one
-- FOR SHARE: many members can sign up at the same time, but the event cannot
-- be edited or cancelled halfway through a sign-up.
SELECT * FROM events
WHERE id = @id
FOR SHARE;

-- name: LockUserForSignup :one
-- FOR SHARE: a status change waits until the sign-up is saved (and the other way round).
SELECT * FROM users
WHERE id = @id
FOR SHARE;

-- name: ListEventSignups :many
-- Earliest sign-up first inside each part.
SELECT s.user_id, u.nickname, u.name, u.status AS user_status, s.part_id, s.signed_up_at
FROM event_signups s
JOIN users u ON u.id = s.user_id
WHERE s.event_id = @event_id
ORDER BY s.signed_up_at, u.nickname;

-- name: ListMemberSignupParts :many
SELECT part_id FROM event_signups
WHERE event_id = @event_id
  AND user_id = @user_id;

-- name: AddEventSignup :exec
-- DO NOTHING keeps signed_up_at of a part the member had already chosen.
INSERT INTO event_signups (event_id, user_id, part_id)
VALUES (@event_id, @user_id, @part_id)
ON CONFLICT DO NOTHING;

-- name: DeleteEventSignupsExcept :exec
DELETE FROM event_signups
WHERE event_id = @event_id
  AND user_id = @user_id
  AND NOT (part_id = ANY(@keep_part_ids::uuid[]));

-- name: DeleteEventSignups :exec
DELETE FROM event_signups
WHERE event_id = @event_id
  AND user_id = @user_id;
