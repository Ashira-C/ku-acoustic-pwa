-- +goose Up
-- What the management team should know about a week's schedule (Phase 5):
-- written with the schedule, in the same transaction. The status endpoint
-- shows them, and the mailbox (Phase 7) will turn them into notifications.
-- A week that should have been made but has no schedule_weeks row at all
-- is the other kind of failure; it needs no row here (see the status
-- endpoint).
CREATE TYPE schedule_issue_kind AS ENUM ('NO_ROOMS', 'SONG_WITHOUT_PLAYERS', 'SONG_UNSCHEDULED');

CREATE TABLE schedule_issues (
    id         uuid                PRIMARY KEY DEFAULT uuidv7(),
    week_start date                NOT NULL REFERENCES schedule_weeks (week_start) ON DELETE CASCADE,
    kind       schedule_issue_kind NOT NULL,
    song_id    uuid,
    event_id   uuid,

    -- An issue about a song that is later deleted goes with it.
    FOREIGN KEY (song_id, event_id) REFERENCES songs (id, event_id) ON DELETE CASCADE,
    -- NO_ROOMS is about the whole week; the others are about one song.
    CONSTRAINT schedule_issues_song CHECK (
        (kind = 'NO_ROOMS') = (song_id IS NULL AND event_id IS NULL)
    )
);

CREATE INDEX schedule_issues_week_idx ON schedule_issues (week_start);
CREATE INDEX schedule_issues_song_idx ON schedule_issues (song_id);

-- +goose Down
DROP TABLE schedule_issues;
DROP TYPE schedule_issue_kind;
