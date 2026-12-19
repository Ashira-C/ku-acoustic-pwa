-- +goose Up
-- Urgent events may rehearse on Saturday and Sunday (decided 2026-12-15);
-- the scheduler (Phase 5) uses weekend free time only for these events.
ALTER TABLE events ADD COLUMN weekend_rehearsals boolean NOT NULL DEFAULT false;

-- A member's free time, one row per free range of a day. One set per member,
-- shared by every event (not per event), so moving an event's rehearsal
-- dates loses nothing. A day without rows means "not free" (Phase 0 default).
-- Times are minutes after midnight on :00 / :30, between 06:00 and 24:00.
CREATE TABLE availability_ranges (
    user_id      uuid     NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    date         date     NOT NULL,
    start_minute smallint NOT NULL,
    end_minute   smallint NOT NULL,
    PRIMARY KEY (user_id, date, start_minute),

    -- The service merges overlapping ranges and explains what is wrong;
    -- this only stops a bug from saving impossible times.
    CONSTRAINT availability_ranges_times CHECK (
        start_minute >= 360 AND end_minute <= 1440
        AND start_minute < end_minute
        AND start_minute % 30 = 0 AND end_minute % 30 = 0
    )
);

-- Weeks (Monday to Sunday) a member has submitted. Tells "not free all week"
-- apart from "has not filled it in" (Sunday reminder, Phase 7).
CREATE TABLE availability_weeks (
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    week_start   date        NOT NULL,
    submitted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, week_start),

    CONSTRAINT availability_weeks_monday CHECK (extract(isodow FROM week_start) = 1)
);

-- +goose Down
DROP TABLE availability_weeks;
DROP TABLE availability_ranges;
ALTER TABLE events DROP COLUMN weekend_rehearsals;
