-- +goose Up
-- Practice clips of a song: either a link (YouTube, Google Drive, ...) or a
-- file uploaded to object storage. UPLOAD rows start with the upload feature;
-- until then the API only writes LINK rows.
CREATE TYPE practice_clip_type AS ENUM ('LINK', 'UPLOAD');

CREATE TABLE practice_clips (
    id          uuid               PRIMARY KEY DEFAULT uuidv7(),
    -- Deleting a song removes its clips, like its players and sessions.
    song_id     uuid               NOT NULL REFERENCES songs (id) ON DELETE CASCADE,
    -- RESTRICT: members are never deleted, so clips of people who left the
    -- club keep showing who added them.
    uploaded_by uuid               NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    type        practice_clip_type NOT NULL,
    url         text,
    storage_key text               UNIQUE,
    note        text,
    -- The day the clip was recorded (Bangkok), not the day it was added.
    recorded_on date               NOT NULL,
    created_at  timestamptz        NOT NULL DEFAULT now(),

    -- A link has a URL; an upload has the key of its file. Never both.
    CONSTRAINT practice_clips_source_check CHECK (
        (type = 'LINK' AND url IS NOT NULL AND storage_key IS NULL)
        OR (type = 'UPLOAD' AND url IS NULL AND storage_key IS NOT NULL)
    ),
    -- The app shows this as a clickable link, so never javascript: or http:.
    CONSTRAINT practice_clips_url_https_check CHECK (url LIKE 'https://%')
);

-- "Clips of a song, newest recording first".
CREATE INDEX practice_clips_song_recorded_idx ON practice_clips (song_id, recorded_on DESC, created_at DESC);

-- +goose Down
DROP TABLE practice_clips;
DROP TYPE practice_clip_type;
