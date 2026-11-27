-- +goose Up
-- Auto-close (Settings → Auto-close): two daily jobs per school that complete
-- trips the driver left open (started, or confirmed but never ended). Morning job:
-- today's Morning Pickup trips; evening job: all of today's remaining trips.
-- Times are in the school's time zone. Off until an admin turns them on.
ALTER TABLE schools ADD COLUMN auto_close_morning_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE schools ADD COLUMN auto_close_morning_time    time    NOT NULL DEFAULT '10:00';
ALTER TABLE schools ADD COLUMN auto_close_evening_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE schools ADD COLUMN auto_close_evening_time    time    NOT NULL DEFAULT '19:00';

-- One row per run. A scheduled run is claimed by inserting its row (unique per
-- school, day and job), so it happens once a day even with several API instances.
CREATE TABLE auto_close_runs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    school_id   uuid        NOT NULL REFERENCES schools (id),
    run_date    date        NOT NULL,
    slot        text        NOT NULL CHECK (slot IN ('morning', 'evening')),
    manual      boolean     NOT NULL DEFAULT false,
    run_by      uuid        REFERENCES users (id) ON DELETE SET NULL,
    trip_count  int         NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX auto_close_runs_scheduled_key ON auto_close_runs (school_id, run_date, slot) WHERE NOT manual;
CREATE INDEX auto_close_runs_school_idx ON auto_close_runs (school_id, created_at DESC);
CREATE TRIGGER auto_close_runs_set_updated_at BEFORE UPDATE ON auto_close_runs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down
DROP TABLE auto_close_runs;
ALTER TABLE schools DROP COLUMN auto_close_evening_time;
ALTER TABLE schools DROP COLUMN auto_close_evening_enabled;
ALTER TABLE schools DROP COLUMN auto_close_morning_time;
ALTER TABLE schools DROP COLUMN auto_close_morning_enabled;
