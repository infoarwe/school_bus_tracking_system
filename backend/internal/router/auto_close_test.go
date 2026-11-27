package router_test

import (
	"context"
	"testing"
)

func TestAutoCloseTrips(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	trips, settings := f.base+"/trips", f.base+"/settings/auto-close"
	create := func(body map[string]any) string {
		r := e.do("POST", trips, f.admin, body)
		e.expect(r, 201, "")
		return r.data()["id"].(string)
	}
	morning := create(f.trip(f.today, "morning_pickup", f.route, f.bus1, f.driver1))
	evening := create(f.trip(f.today, "evening_drop", f.route, f.bus2, f.driver2))
	waiting := create(f.trip(f.today, "morning_pickup", f.pickupOnlyRoute, f.bus2, f.driver2)) // never confirmed: left alone
	e.expect(e.do("POST", "/api/v1/driver/trips/"+morning+"/confirm", f.driver1Tok, nil), 200, "")
	e.expect(e.do("POST", "/api/v1/driver/trips/"+morning+"/start", f.driver1Tok, nil), 200, "")
	e.expect(e.do("POST", "/api/v1/driver/trips/"+evening+"/confirm", f.driver2Tok, nil), 200, "")
	status := func(id string) any { return e.do("GET", trips+"/"+id, f.admin, nil).data()["status"] }

	// Defaults: both jobs off, 10:00 and 19:00. Admins only.
	s := e.do("GET", settings, f.admin, nil)
	e.expect(s, 200, "")
	if d := s.data(); d["morning_enabled"] != false || d["morning_time"] != "10:00" || d["evening_time"] != "19:00" {
		t.Fatalf("defaults = %v", d)
	}
	e.expect(e.do("GET", settings, f.tm, nil), 403, "")
	e.expect(e.do("PUT", settings, f.admin, map[string]any{"morning_time": "25:00", "evening_time": "19:00"}), 400, "validation_failed")

	// Run the morning job by hand: only the open Morning Pickup trip is completed.
	r := e.do("POST", settings+"/run", f.admin, map[string]any{"slot": "morning"})
	e.expect(r, 200, "")
	if r.data()["trip_count"] != float64(1) || status(morning) != "completed" || status(evening) != "confirmed" || status(waiting) != "scheduled" {
		t.Fatalf("morning run = %v; statuses %v %v %v", r.data(), status(morning), status(evening), status(waiting))
	}

	// Scheduled: both jobs on at 00:00, so they are due now. The evening job closes the confirmed Evening Drop.
	e.expect(e.do("PUT", settings, f.admin, map[string]any{"morning_enabled": true, "morning_time": "00:00",
		"evening_enabled": true, "evening_time": "00:00"}), 200, "")
	ctx := context.Background()
	if err := e.api.RunDueAutoClose(ctx); err != nil {
		t.Fatal(err)
	}
	if status(evening) != "completed" || status(waiting) != "scheduled" {
		t.Errorf("after scheduled run: evening %v, waiting %v", status(evening), status(waiting))
	}
	// Each scheduled job runs once a day, however often the job ticks.
	if err := e.api.RunDueAutoClose(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM auto_close_runs WHERE school_id = $1 AND NOT manual`, f.school); n != 2 {
		t.Errorf("scheduled runs = %d, want 2 (morning + evening, once each)", n)
	}
	runs := e.do("GET", settings, f.admin, nil).data()["recent_runs"].([]any)
	if len(runs) != 3 {
		t.Errorf("recent runs = %v", runs)
	}

	// Recorded as done by the system, audited, and parents are not told.
	var role, reason string
	_ = e.pool.QueryRow(ctx, `SELECT changed_by_role, reason FROM trip_status_history WHERE trip_id = $1 ORDER BY created_at DESC LIMIT 1`,
		evening).Scan(&role, &reason)
	if role != "system" || reason != "Auto-closed by the evening job (00:00)" {
		t.Errorf("history = %q %q", role, reason)
	}
	if n := e.count(`SELECT count(*) FROM audit_logs WHERE action = 'trip.auto_complete' AND school_id = $1`, f.school); n != 2 {
		t.Errorf("auto_complete audit entries = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE trip_id IN ($1, $2) AND type = 'trip_completed'`, morning, evening); n != 0 {
		t.Errorf("parents notified %d times", n)
	}
}
