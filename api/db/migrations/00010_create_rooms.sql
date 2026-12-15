-- +goose Up
-- Rehearsal rooms (Phase 0: several rooms, managed by the ADMIN). A room
-- takes one song per 1.5-hour session, so there is no capacity column.
-- A room is never deleted, only made inactive: past schedules (Phase 5)
-- keep pointing at it.
CREATE TABLE rooms (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    name       text        NOT NULL,
    active     boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- "ห้อง 1" and "ห้อง 1 " are cleaned by the service; this stops "Room A" and
-- "room a" from both existing.
CREATE UNIQUE INDEX rooms_name_lower_key ON rooms (lower(name));

-- +goose Down
DROP TABLE rooms;
