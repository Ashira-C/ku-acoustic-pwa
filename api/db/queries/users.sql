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

-- name: CountLinkedUsers :one
-- The importer refuses to run once anyone has signed in (linked a Google account).
SELECT count(*) FROM users
WHERE google_sub IS NOT NULL;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id;

-- name: GetUserByGoogleSub :one
SELECT * FROM users
WHERE google_sub = @google_sub;

-- name: LinkGoogleAccount :execrows
-- Guarded: only an ACTIVE member who has not linked yet can be claimed, so a
-- second claim (or one racing with an admin change) updates 0 rows.
UPDATE users
SET google_sub = @google_sub,
    email      = @email,
    updated_at = now()
WHERE student_id = @student_id
  AND google_sub IS NULL
  AND status = 'ACTIVE';

-- name: UnlinkGoogleAccount :execrows
-- Admin action: the member signs in with Google and links again afterwards.
UPDATE users
SET google_sub = NULL,
    email      = NULL,
    updated_at = now()
WHERE id = @id;
