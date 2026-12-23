-- name: GetScheduleSettings :one
SELECT * FROM schedule_settings
WHERE id;

-- name: SaveScheduleSettings :one
-- Insert the single row, or replace every value of the existing one.
INSERT INTO schedule_settings (
    id, weight_availability, weight_mark, weight_fairness, weight_practiced,
    threshold_normal, threshold_important, sessions_per_week, sessions_per_day
) VALUES (
    true, @weight_availability, @weight_mark, @weight_fairness, @weight_practiced,
    @threshold_normal, @threshold_important, @sessions_per_week, @sessions_per_day
)
ON CONFLICT (id) DO UPDATE
SET weight_availability = excluded.weight_availability,
    weight_mark         = excluded.weight_mark,
    weight_fairness     = excluded.weight_fairness,
    weight_practiced    = excluded.weight_practiced,
    threshold_normal    = excluded.threshold_normal,
    threshold_important = excluded.threshold_important,
    sessions_per_week   = excluded.sessions_per_week,
    sessions_per_day    = excluded.sessions_per_day,
    updated_at          = now()
RETURNING *;

-- name: DeleteScheduleSettings :exec
DELETE FROM schedule_settings;
