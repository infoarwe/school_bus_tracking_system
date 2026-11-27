package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Auto-close jobs (Settings → Auto-close): complete trips a driver left open.
const (
	AutoCloseMorning = "morning" // today's Morning Pickup trips
	AutoCloseEvening = "evening" // all of today's remaining trips
)

// AutoCloseSettings are a school's two daily jobs; times are HH:MM in the school's time zone.
type AutoCloseSettings struct {
	MorningEnabled bool   `json:"morning_enabled"`
	MorningTime    string `json:"morning_time"`
	EveningEnabled bool   `json:"evening_enabled"`
	EveningTime    string `json:"evening_time"`
}

// AutoCloseRun is one run of a job, scheduled or started by hand.
type AutoCloseRun struct {
	RunDate   string  `json:"run_date"`
	Slot      string  `json:"slot"`
	Manual    bool    `json:"manual"`
	RunByName *string `json:"run_by_name"`
	TripCount int     `json:"trip_count"`
	RanAt     string  `json:"ran_at"` // RFC 3339
}

func GetAutoCloseSettings(ctx context.Context, q DBTX, schoolID string) (*AutoCloseSettings, error) {
	var s AutoCloseSettings
	err := q.QueryRow(ctx, `
		SELECT auto_close_morning_enabled, to_char(auto_close_morning_time, 'HH24:MI'),
			auto_close_evening_enabled, to_char(auto_close_evening_time, 'HH24:MI')
		FROM schools WHERE id = $1`, schoolID).
		Scan(&s.MorningEnabled, &s.MorningTime, &s.EveningEnabled, &s.EveningTime)
	if err != nil {
		return nil, mapErr(err)
	}
	return &s, nil
}

func SetAutoCloseSettings(ctx context.Context, q DBTX, schoolID string, s AutoCloseSettings) error {
	_, err := q.Exec(ctx, `
		UPDATE schools SET auto_close_morning_enabled = $2, auto_close_morning_time = $3::time,
			auto_close_evening_enabled = $4, auto_close_evening_time = $5::time
		WHERE id = $1`, schoolID, s.MorningEnabled, s.MorningTime, s.EveningEnabled, s.EveningTime)
	return mapErr(err)
}

// RecentAutoCloseRuns lists a school's latest runs, newest first.
func RecentAutoCloseRuns(ctx context.Context, q DBTX, schoolID string, limit int) ([]AutoCloseRun, error) {
	rows, err := q.Query(ctx, `
		SELECT r.run_date::text, r.slot, r.manual, u.name, r.trip_count,
			to_char(r.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM auto_close_runs r LEFT JOIN users u ON u.id = r.run_by
		WHERE r.school_id = $1 ORDER BY r.created_at DESC LIMIT $2`, schoolID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutoCloseRun{}
	for rows.Next() {
		var r AutoCloseRun
		if err := rows.Scan(&r.RunDate, &r.Slot, &r.Manual, &r.RunByName, &r.TripCount, &r.RanAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DueAutoClose is a scheduled job whose time has come today and has not run yet.
type DueAutoClose struct {
	SchoolID, Slot, Today, Time string
}

// DueAutoCloseJobs lists, for active schools, each enabled job whose time (school
// time zone) has passed today without a run. A job missed while the server was
// down still runs later the same day.
func DueAutoCloseJobs(ctx context.Context, q DBTX) ([]DueAutoClose, error) {
	rows, err := q.Query(ctx, `
		WITH s AS (
			SELECT id, (now() AT TIME ZONE timezone) AS local,
				auto_close_morning_enabled, auto_close_morning_time,
				auto_close_evening_enabled, auto_close_evening_time
			FROM schools WHERE status = 'active'),
		jobs AS (
			SELECT id, 'morning' AS slot, local, auto_close_morning_time AS at FROM s WHERE auto_close_morning_enabled
			UNION ALL
			SELECT id, 'evening', local, auto_close_evening_time FROM s WHERE auto_close_evening_enabled)
		SELECT j.id, j.slot, j.local::date::text, to_char(j.at, 'HH24:MI') FROM jobs j
		WHERE j.local::time >= j.at
			AND NOT EXISTS (SELECT 1 FROM auto_close_runs r
				WHERE r.school_id = j.id AND r.run_date = j.local::date AND r.slot = j.slot AND NOT r.manual)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueAutoClose
	for rows.Next() {
		var d DueAutoClose
		if err := rows.Scan(&d.SchoolID, &d.Slot, &d.Today, &d.Time); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClaimAutoCloseRun records a run. For a scheduled run it returns ok=false when
// another API instance already claimed that school, day and job.
func ClaimAutoCloseRun(ctx context.Context, q DBTX, schoolID, date, slot string, manual bool, runBy *string) (id string, ok bool, err error) {
	err = q.QueryRow(ctx, `
		INSERT INTO auto_close_runs (school_id, run_date, slot, manual, run_by) VALUES ($1, $2::date, $3, $4, $5)
		ON CONFLICT DO NOTHING RETURNING id`, schoolID, date, slot, manual, runBy).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

func FinishAutoCloseRun(ctx context.Context, q DBTX, id string, tripCount int) error {
	_, err := q.Exec(ctx, `UPDATE auto_close_runs SET trip_count = $2 WHERE id = $1`, id, tripCount)
	return err
}

// OpenTripsToClose lists, locked, the trips of a school on a date that a job
// completes: started or confirmed; Morning Pickup only for the morning job.
func OpenTripsToClose(ctx context.Context, q DBTX, schoolID, date, slot string) ([]string, error) {
	rows, err := q.Query(ctx, `
		SELECT id FROM trips WHERE school_id = $1 AND trip_date = $2::date AND status IN ('started', 'confirmed')
			AND ($3 <> 'morning' OR trip_type = 'morning_pickup')
		ORDER BY id FOR UPDATE`, schoolID, date, slot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
