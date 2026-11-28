-- name: CreateUser :one
INSERT INTO users (student_id, name, nickname, email, role, status)
VALUES (@student_id, @name, @nickname, @email, @role, @status)
RETURNING *;

-- name: GetUserByStudentID :one
SELECT * FROM users
WHERE student_id = @student_id;

-- name: ListParts :many
SELECT * FROM parts
ORDER BY display_order;

-- name: AddUserPart :exec
INSERT INTO user_parts (user_id, part_id)
VALUES (@user_id, @part_id)
ON CONFLICT DO NOTHING;

-- name: UpsertImportedUser :one
-- Used only by the one-time importer: re-running updates the same rows.
INSERT INTO users (student_id, name, nickname, role)
VALUES (@student_id, @name, @nickname, @role)
ON CONFLICT (student_id) DO UPDATE
SET name       = EXCLUDED.name,
    nickname   = EXCLUDED.nickname,
    role       = EXCLUDED.role,
    updated_at = now()
RETURNING id;

-- name: DeleteUserParts :exec
DELETE FROM user_parts
WHERE user_id = @user_id;

-- name: CountActivatedUsers :one
SELECT count(*) FROM users
WHERE password_hash IS NOT NULL;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id;

-- name: UpdateUserPasswordHash :exec
UPDATE users
SET password_hash = @password_hash,
    updated_at    = now()
WHERE id = @id;

-- name: EmailInUse :one
SELECT EXISTS (
    SELECT 1 FROM users WHERE lower(email) = lower(@email)
);

-- name: ActivateUser :execrows
-- Guarded: only an ACTIVE account that has no password yet can be activated,
-- so a second activation (or one racing with an admin change) updates 0 rows.
UPDATE users
SET email         = @email,
    password_hash = @password_hash,
    updated_at    = now()
WHERE id = @id
  AND password_hash IS NULL
  AND status = 'ACTIVE';
