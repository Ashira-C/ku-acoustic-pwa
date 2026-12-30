-- +goose Up
-- Settings of the weekly rehearsal scheduler that the ADMIN can tune
-- (Phase 5): score weights, the share of a band that must be free, and how
-- many sessions a song gets. At most one row (id is always true). No row
-- means the defaults in the Go code (schedule.DefaultSettings), so the
-- defaults are written in one place and resetting is deleting the row.
CREATE TABLE schedule_settings (
    id                  boolean          PRIMARY KEY DEFAULT true,
    weight_availability double precision NOT NULL,
    weight_mark         double precision NOT NULL,
    weight_fairness     double precision NOT NULL,
    weight_practiced    double precision NOT NULL,
    threshold_normal    double precision NOT NULL,
    threshold_important double precision NOT NULL,
    sessions_per_week   smallint         NOT NULL,
    sessions_per_day    smallint         NOT NULL,
    updated_at          timestamptz      NOT NULL DEFAULT now(),

    CONSTRAINT schedule_settings_single_row CHECK (id),
    -- The service checks the same rules and explains what is wrong; these
    -- only stop a bug from saving settings the scheduler cannot use.
    CONSTRAINT schedule_settings_weights CHECK (
        weight_availability > 0 AND weight_availability <= 1000
        AND weight_mark BETWEEN 0 AND 1000
        AND weight_fairness BETWEEN 0 AND 1000
        AND weight_practiced BETWEEN 0 AND 1000
    ),
    CONSTRAINT schedule_settings_thresholds CHECK (
        threshold_normal > 0.5 AND threshold_normal <= 1
        AND threshold_important > 0.5 AND threshold_important <= threshold_normal
    ),
    CONSTRAINT schedule_settings_limits CHECK (
        sessions_per_week BETWEEN 1 AND 14
        AND sessions_per_day BETWEEN 1 AND 4
        AND sessions_per_day <= sessions_per_week
    )
);

-- +goose Down
DROP TABLE schedule_settings;
