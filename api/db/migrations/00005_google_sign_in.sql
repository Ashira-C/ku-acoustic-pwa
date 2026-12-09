-- +goose Up
-- Sign-in moves to Google accounts (@ku.th); the app no longer stores passwords.
ALTER TABLE users DROP COLUMN password_hash;

-- Google's permanent account ID ("sub"). NULL until the member links their
-- Google account on first sign-in. UNIQUE: one Google account per member.
ALTER TABLE users ADD COLUMN google_sub text UNIQUE;

-- Emails typed in by the old OTP activation (local dev only) are not
-- Google-verified; from now on email is copied from the Google account at linking.
UPDATE users SET email = NULL;

-- +goose Down
ALTER TABLE users DROP COLUMN google_sub;
ALTER TABLE users ADD COLUMN password_hash text;
