-- +goose Up
-- The mailbox (Phase 7): one row per member and message. Rows hold what
-- happened (type, event, week), not the text: the frontend words it in Thai
-- like every other label, so the wording can change without touching old rows.
CREATE TYPE notification_type AS ENUM (
    'EVENT_CANCELLED',       -- to members who signed up for the event
    'EVENT_RESTORED',        -- to the same members: the cancellation was undone
    'AVAILABILITY_REMINDER', -- Sunday: free time for the coming week not sent yet
    'SCHEDULE_UPDATE',       -- the week's rehearsals of an event are out
    'SCHEDULE_ISSUES',       -- management team: made, but some songs have no session
    'SCHEDULE_FAILED'        -- management team: the week has no schedule
);

CREATE TABLE notifications (
    -- uuidv7 grows with time, so "newest first" and paging both use the id.
    id         uuid              PRIMARY KEY DEFAULT uuidv7(),
    -- RESTRICT: members and events are never deleted, only made inactive or
    -- cancelled. The title is read from the event, so it is always current.
    user_id    uuid              NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    type       notification_type NOT NULL,
    event_id   uuid              REFERENCES events (id) ON DELETE RESTRICT,
    week_start date,
    created_at timestamptz       NOT NULL DEFAULT now(),
    -- NULL = unread.
    read_at    timestamptz,

    CONSTRAINT notifications_event CHECK (
        (event_id IS NOT NULL) = (type IN ('EVENT_CANCELLED', 'EVENT_RESTORED', 'SCHEDULE_UPDATE'))
    ),
    CONSTRAINT notifications_week CHECK (
        (week_start IS NULL) = (type IN ('EVENT_CANCELLED', 'EVENT_RESTORED'))
    ),
    CONSTRAINT notifications_week_monday CHECK (extract(isodow FROM week_start) = 1)
);

-- A member's inbox, newest first.
CREATE INDEX notifications_user_idx ON notifications (user_id, id DESC);
-- The unread count on every page; read rows are not in this index.
CREATE INDEX notifications_unread_idx ON notifications (user_id) WHERE read_at IS NULL;
-- Weekly messages come from jobs that may run twice: one per member, kind,
-- week and event. Cancelling an event again later is a new message, so
-- messages without a week are not limited.
CREATE UNIQUE INDEX notifications_weekly_key
    ON notifications (user_id, type, week_start, event_id) NULLS NOT DISTINCT
    WHERE week_start IS NOT NULL;

-- +goose Down
DROP TABLE notifications;
DROP TYPE notification_type;
