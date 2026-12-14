-- name: CreateEvent :one
INSERT INTO events (
    title, description, location,
    rehearsal_start_date, dress_rehearsal_date, performance_date,
    signup_deadline, weekend_rehearsals
)
VALUES (
    @title, @description, @location,
    @rehearsal_start_date, @dress_rehearsal_date, @performance_date,
    @signup_deadline, @weekend_rehearsals
)
RETURNING *;

-- name: GetEventByID :one
SELECT * FROM events
WHERE id = @id;

-- name: LockEventByID :one
-- Held until the transaction ends, so two managers editing the same event
-- take turns and the date rules are checked against the latest values.
SELECT * FROM events
WHERE id = @id
FOR UPDATE;

-- name: ListEventsByStatus :many
-- Latest performance first; the club has a few dozen events a year, so the
-- whole list is sent at once (no paging).
SELECT * FROM events
WHERE status = @status
ORDER BY performance_date DESC, created_at DESC;

-- name: UpdateEvent :exec
UPDATE events
SET title                = @title,
    description          = @description,
    location             = @location,
    rehearsal_start_date = @rehearsal_start_date,
    dress_rehearsal_date = @dress_rehearsal_date,
    performance_date     = @performance_date,
    signup_deadline      = @signup_deadline,
    weekend_rehearsals   = @weekend_rehearsals,
    updated_at           = now()
WHERE id = @id;

-- name: SetEventStatus :exec
UPDATE events
SET status       = @status::event_status,
    cancelled_at = CASE WHEN @status::event_status = 'CANCELLED' THEN now() END,
    updated_at   = now()
WHERE id = @id;
