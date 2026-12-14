-- +goose Up
-- Open/closed for sign-up is not stored: it follows from signup_deadline,
-- so there is no second value to keep in step and no job to flip it on time.
-- CANCELLED is the soft cancel: the row stays (undo, notifications, history).
CREATE TYPE event_status AS ENUM ('ACTIVE', 'CANCELLED');

CREATE TABLE events (
    id                   uuid         PRIMARY KEY DEFAULT uuidv7(),
    title                text         NOT NULL,
    description          text         NOT NULL DEFAULT '',
    location             text,
    -- rehearsal_start_date .. performance_date is the availability calendar
    -- and the scheduling window (Phase 4-5).
    rehearsal_start_date date         NOT NULL,
    dress_rehearsal_date date,
    performance_date     date         NOT NULL,
    signup_deadline      timestamptz  NOT NULL,
    status               event_status NOT NULL DEFAULT 'ACTIVE',
    cancelled_at         timestamptz,
    created_at           timestamptz  NOT NULL DEFAULT now(),
    updated_at           timestamptz  NOT NULL DEFAULT now(),

    -- The service checks these first and explains which field is wrong;
    -- the constraints only stop a bug from saving impossible dates.
    CONSTRAINT events_dates_order CHECK (rehearsal_start_date <= performance_date),
    CONSTRAINT events_dress_rehearsal_in_range CHECK (
        dress_rehearsal_date IS NULL
        OR dress_rehearsal_date BETWEEN rehearsal_start_date AND performance_date
    ),
    CONSTRAINT events_cancelled_at_matches_status CHECK (
        (status = 'CANCELLED') = (cancelled_at IS NOT NULL)
    )
);

-- The event list is sorted by performance date.
CREATE INDEX events_performance_date_idx ON events (performance_date);

-- +goose Down
DROP TABLE events;
DROP TYPE event_status;
