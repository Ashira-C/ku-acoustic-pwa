-- name: CreateRefreshToken :exec
INSERT INTO refresh_tokens (user_id, family_id, token_hash, expires_at)
VALUES (@user_id, @family_id, @token_hash, @expires_at);

-- name: GetRefreshTokenByHash :one
SELECT * FROM refresh_tokens
WHERE token_hash = @token_hash;

-- name: RotateActiveRefreshToken :one
-- Atomic "claim": only one concurrent request can rotate an active token,
-- so two refreshes racing with the same token cannot both succeed.
UPDATE refresh_tokens
SET rotated_at = @now
WHERE token_hash = @token_hash
  AND rotated_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > @now
RETURNING *;

-- name: RevokeRefreshTokenFamily :exec
UPDATE refresh_tokens
SET revoked_at = @now
WHERE family_id = @family_id
  AND revoked_at IS NULL;

-- name: RevokeUserRefreshTokens :exec
UPDATE refresh_tokens
SET revoked_at = @now
WHERE user_id = @user_id
  AND revoked_at IS NULL;

-- name: DeleteExpiredUserRefreshTokens :exec
DELETE FROM refresh_tokens
WHERE user_id = @user_id
  AND expires_at <= @now;
