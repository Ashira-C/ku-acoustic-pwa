-- +goose Up
-- Weeks whose rehearsal schedule has been generated (Phase 5). The row is
-- inserted first, in the same transaction as the sessions: a second call
-- for the same week (the job is retried, or runs twice) finds it and
-- changes nothing, so generating is idempotent.
CREATE TABLE schedule_weeks (
    week_start   date        PRIMARY KEY,
    generated_at timestamptz NOT NULL DEFAULT now(),

    CONSTRAINT schedule_weeks_monday CHECK (extract(isodow FROM week_start) = 1)
);

-- One booked 1.5-hour session: a song in a room at a time. Sessions of a
-- deleted song go with it (a schedule for a song nobody plays means
-- nothing); a room is never deleted, only made inactive, so RESTRICT.
CREATE TABLE rehearsal_sessions (
    id           uuid             PRIMARY KEY DEFAULT uuidv7(),
    week_start   date             NOT NULL REFERENCES schedule_weeks (week_start) ON DELETE CASCADE,
    song_id      uuid             NOT NULL,
    event_id     uuid             NOT NULL,
    room_id      uuid             NOT NULL REFERENCES rooms (id) ON DELETE RESTRICT,
    date         date             NOT NULL,
    start_minute smallint         NOT NULL,
    end_minute   smallint         NOT NULL,
    -- Active players of the song when the schedule was made (attendees
    -- are listed below), so "3 of 4 can come" stays as it was.
    players      smallint         NOT NULL,
    score        double precision NOT NULL,
    created_at   timestamptz      NOT NULL DEFAULT now(),

    FOREIGN KEY (song_id, event_id) REFERENCES songs (id, event_id) ON DELETE CASCADE,
    CONSTRAINT rehearsal_sessions_in_week CHECK (date BETWEEN week_start AND week_start + 6),
    CONSTRAINT rehearsal_sessions_times CHECK (
        start_minute >= 360 AND end_minute <= 1440
        AND start_minute % 30 = 0
        AND end_minute - start_minute = 90
    ),
    CONSTRAINT rehearsal_sessions_players CHECK (players > 0)
);

CREATE INDEX rehearsal_sessions_event_date_idx ON rehearsal_sessions (event_id, date);
CREATE INDEX rehearsal_sessions_song_idx ON rehearsal_sessions (song_id);
CREATE INDEX rehearsal_sessions_week_idx ON rehearsal_sessions (week_start);
CREATE INDEX rehearsal_sessions_room_date_idx ON rehearsal_sessions (room_id, date);

-- Players booked for a session (free then, and not booked for another song
-- at the same time). Kept when a member later leaves the club, like
-- sign-ups, so past schedules stay as they were.
CREATE TABLE rehearsal_session_attendees (
    session_id uuid NOT NULL REFERENCES rehearsal_sessions (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    PRIMARY KEY (session_id, user_id)
);

CREATE INDEX rehearsal_session_attendees_user_idx ON rehearsal_session_attendees (user_id);

-- +goose Down
DROP TABLE rehearsal_session_attendees;
DROP TABLE rehearsal_sessions;
DROP TABLE schedule_weeks;
