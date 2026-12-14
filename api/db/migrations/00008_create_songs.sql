-- +goose Up
-- Songs belong to exactly one event (Phase 0): playing the same song at
-- another event means a new row, with its own players, clips and schedule.
-- The management team builds the song list first and announces it later;
-- until songs_published_at is set, members do not see the songs.
ALTER TABLE events ADD COLUMN songs_published_at timestamptz;

CREATE TABLE songs (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id   uuid        NOT NULL REFERENCES events (id) ON DELETE RESTRICT,
    title      text        NOT NULL,
    artist     text,
    -- importance mark: the scheduler (Phase 5) gives these songs more rehearsals
    important  boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),

    -- Target of the composite FK below, so an assignment's event_id is always
    -- the event of its song.
    CONSTRAINT songs_id_event_id_key UNIQUE (id, event_id)
);

CREATE INDEX songs_event_id_idx ON songs (event_id);

-- Who plays which part in a song. One row per song × member × part, so a
-- member can sing and play guitar in the same song, and a part can have
-- several people (two guitars).
CREATE TABLE song_assignments (
    song_id  uuid NOT NULL,
    event_id uuid NOT NULL,
    user_id  uuid NOT NULL,
    part_id  uuid NOT NULL,
    PRIMARY KEY (song_id, user_id, part_id),

    -- Deleting a song removes who plays it.
    CONSTRAINT song_assignments_song_fk FOREIGN KEY (song_id, event_id)
        REFERENCES songs (id, event_id) ON DELETE CASCADE,
    -- Only people who signed up for the event, in a part they signed up for.
    -- RESTRICT: a sign-up cannot be removed (or lose that part) while the
    -- member still plays that part in a song; take them off the song first.
    CONSTRAINT song_assignments_signup_fk FOREIGN KEY (event_id, user_id, part_id)
        REFERENCES event_signups (event_id, user_id, part_id) ON DELETE RESTRICT
);

-- "Songs of a member" (availability: who must fill in; Phase 5 scheduling),
-- and the FK check when a sign-up row is deleted.
CREATE INDEX song_assignments_event_user_part_idx ON song_assignments (event_id, user_id, part_id);

-- +goose Down
DROP TABLE song_assignments;
DROP TABLE songs;
ALTER TABLE events DROP COLUMN songs_published_at;
