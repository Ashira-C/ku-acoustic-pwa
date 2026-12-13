-- +goose Up
-- One row per issued refresh token. Every login starts a new family;
-- each refresh marks the current row rotated and inserts the next one in the same family.
-- A token is active only while both rotated_at and revoked_at are NULL.
CREATE TABLE refresh_tokens (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    family_id  uuid        NOT NULL,
    token_hash bytea       NOT NULL UNIQUE,   -- SHA-256 of the raw token; the raw token is never stored
    expires_at timestamptz NOT NULL,          -- copied from the family's first token: login + refresh TTL
    rotated_at timestamptz,                   -- replaced by the next token (normal refresh)
    revoked_at timestamptz,                   -- session ended: logout, reuse detected, account disabled
    created_at timestamptz NOT NULL DEFAULT now()
);

-- "Revoke all sessions of a user" and "delete a user's expired rows".
CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens (user_id);
-- "Revoke a whole family" on logout or reuse detection.
CREATE INDEX refresh_tokens_family_id_idx ON refresh_tokens (family_id);

-- +goose Down
DROP TABLE refresh_tokens;
