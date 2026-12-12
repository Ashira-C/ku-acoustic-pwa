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

-- name: ListUsers :many
-- Member management list. NULL status = every member. The club has a few
-- hundred members, so the whole list is returned without paging.
SELECT * FROM users
WHERE sqlc.narg('status')::user_status IS NULL
   OR status = sqlc.narg('status')::user_status
ORDER BY student_id;

-- name: ListUserParts :many
-- Parts of the given members, in the club's display order.
SELECT up.user_id, p.id AS part_id, p.name AS part_name
FROM user_parts up
JOIN parts p ON p.id = up.part_id
WHERE up.user_id = ANY(@user_ids::uuid[])
ORDER BY up.user_id, p.display_order;

-- name: LockUserByID :one
-- Locks the row until the transaction ends, so two managers editing the
-- same member are applied one after the other.
SELECT * FROM users
WHERE id = @id
FOR UPDATE;

-- name: LockActiveAdmins :many
-- Locks every active admin row. Two admins demoting each other at the same
-- time wait for each other here, so the second one sees the first change
-- and the "never leave zero admins" check cannot be raced.
SELECT id FROM users
WHERE role = 'ADMIN'
  AND status = 'ACTIVE'
ORDER BY id
FOR UPDATE;

-- name: UpdateUserProfile :execrows
-- The student ID can change only while no Google account is linked: after
-- linking, the student ID is how the member proved who they are.
UPDATE users
SET student_id = @student_id,
    name       = @name,
    nickname   = @nickname,
    updated_at = now()
WHERE id = @id
  AND (student_id = @student_id OR google_sub IS NULL);

-- name: SetUserRole :exec
UPDATE users
SET role       = @role,
    updated_at = now()
WHERE id = @id;

-- name: SetUserStatus :exec
UPDATE users
SET status     = @status,
    updated_at = now()
WHERE id = @id;
