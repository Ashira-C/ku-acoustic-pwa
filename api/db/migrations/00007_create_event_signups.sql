-- +goose Up
-- One row per (event, member, part): a member who signs up for two parts has
-- two rows. Rows are kept when a member later leaves the club or loses the part
-- from their profile, so past events still show who signed up.
CREATE TABLE event_signups (
    event_id     uuid        NOT NULL REFERENCES events (id) ON DELETE RESTRICT,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    part_id      uuid        NOT NULL REFERENCES parts (id) ON DELETE RESTRICT,
    signed_up_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, user_id, part_id)
);

-- The PK serves "sign-ups of an event"; this one serves "events of a member".
CREATE INDEX event_signups_user_id_idx ON event_signups (user_id);

-- +goose Down
DROP TABLE event_signups;
