-- name: ListRooms :many
SELECT * FROM rooms
WHERE active OR @include_inactive::boolean
ORDER BY active DESC, name, id;

-- name: CreateRoom :one
INSERT INTO rooms (name)
VALUES (@name)
RETURNING *;

-- name: UpdateRoom :one
-- NULL leaves a column as it is (partial update in one statement).
UPDATE rooms
SET name       = coalesce(sqlc.narg(name)::text, name),
    active     = coalesce(sqlc.narg(active)::boolean, active),
    updated_at = now()
WHERE id = @id
RETURNING *;
