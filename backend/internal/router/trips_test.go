package router_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/models"
)

type tripFixture struct {
	school, base             string
	admin, tm                string // tokens
	route, pickupOnlyRoute   string
	stops                    []string
	bus1, bus2, busMaint     string
	driver1, driver2         string
	driver1Tok, driver2Tok   string
	student                  string
	today, tomorrow, dayFrom string
}

func (e *env) dateIn(schoolID string, days int) string {
	e.t.Helper()
	var d string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT ((now() AT TIME ZONE timezone)::date + $2::int)::text FROM schools WHERE id = $1`, schoolID, days).Scan(&d); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func newTripFixture(e *env) *tripFixture {
	e.t.Helper()
	f := &tripFixture{school: e.school("AAA")}
	f.base = "/api/v1/schools/" + f.school
	e.user(&f.school, models.RoleSchoolAdmin, "admin@a.test", "")
	e.user(&f.school, models.RoleTransportManager, "tm@a.test", "")
	f.admin, f.tm = e.login("admin@a.test"), e.login("tm@a.test")
	f.today, f.tomorrow, f.dayFrom = e.dateIn(f.school, 0), e.dateIn(f.school, 1), e.dateIn(f.school, 2)

	f.route, f.stops = e.routeWithStops(f.admin, f.school, "RS-01", false, "Gandhipuram", "Peelamedu", "Singanallur")
	f.pickupOnlyRoute, _ = e.routeWithStops(f.admin, f.school, "RS-02", true, "Ukkadam")
	bus := func(n string) string {
		r := e.do("POST", f.base+"/buses", f.tm, map[string]any{"vehicle_number": n, "capacity": 40})
		e.expect(r, 201, "")
		return r.data()["id"].(string)
	}
	f.bus1, f.bus2, f.busMaint = bus("TN-38-AB-1234"), bus("TN-38-CD-5678"), bus("TN-38-EF-9999")
	e.expect(e.do("PATCH", f.base+"/buses/"+f.busMaint+"/status", f.tm, map[string]string{"status": "maintenance"}), 200, "")
	driver := func(name, mobile string) string {
		r := e.do("POST", f.base+"/drivers", f.tm, map[string]any{"name": name, "mobile": mobile})
		e.expect(r, 201, "")
		return r.data()["id"].(string)
	}
	f.driver1, f.driver2 = driver("Kumar", "9000000001"), driver("Ravi", "9000000005")
	f.driver1Tok, f.driver2Tok = e.otpLogin("9000000001", "driver"), e.otpLogin("9000000005", "driver")

	f.student = e.do("POST", f.base+"/students", f.admin, map[string]any{"admission_no": "A-1", "name": "Asha"}).data()["id"].(string)
	e.expect(e.do("PUT", f.base+"/students/"+f.student+"/assignment", f.admin,
		map[string]any{"route_id": f.route, "pickup_stop_id": f.stops[1], "drop_stop_id": f.stops[1]}), 200, "")
	return f
}

func (f *tripFixture) trip(date, tripType, route, bus, driver string) map[string]any {
	return map[string]any{"trip_date": date, "trip_type": tripType, "route_id": route, "bus_id": bus, "driver_id": driver}
}

// tripAt is f.trip with an explicit scheduled window — use this whenever a
// test cares about overlap conflicts (f.trip alone has no schedule, and so no
// automatic conflict protection at all — see validateTrip).
func (f *tripFixture) tripAt(date, tripType, route, bus, driver, start, end string) map[string]any {
	b := f.trip(date, tripType, route, bus, driver)
	b["scheduled_start_time"], b["scheduled_end_time"] = start, end
	return b
}

func TestTripAssignmentRules(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	trips := f.base + "/trips"

	morning := e.do("POST", trips, f.tm, f.tripAt(f.today, "morning_pickup", f.route, f.bus1, f.driver1, "07:30", "08:15"))
	e.expect(morning, 201, "")
	m := morning.data()
	if m["status"] != "scheduled" || m["student_count"] != float64(1) || m["route"].(map[string]any)["code"] != "RS-01" {
		t.Fatalf("trip = %v", m)
	}
	if m["scheduled_start_at"] == nil || m["scheduled_end_at"] == nil {
		t.Errorf("scheduled window should be set: %v", m)
	}

	// A route, bus or driver with an OVERLAPPING trip is rejected (rule 3,
	// now time-based rather than "any trip that day"): each new trip below
	// overlaps the 07:30–08:15 trip above on the dimension named.
	for _, c := range []struct {
		body  map[string]any
		field string
	}{
		{f.tripAt(f.today, "morning_pickup", f.route, f.bus2, f.driver2, "08:00", "08:30"), "route_id"},
		{f.tripAt(f.today, "morning_pickup", f.pickupOnlyRoute, f.bus1, f.driver2, "08:00", "08:30"), "bus_id"},
		{f.tripAt(f.today, "morning_pickup", f.pickupOnlyRoute, f.bus2, f.driver1, "08:00", "08:30"), "driver_id"},
	} {
		r := e.do("POST", trips, f.tm, c.body)
		e.expect(r, 409, "trip_conflict")
		if r.Body["error"].(map[string]any)["fields"].(map[string]any)[c.field] == nil {
			t.Errorf("conflict should name %s: %v", c.field, r.Body)
		}
	}

	// The whole point of this feature: the SAME route, bus and driver can run
	// a second, later trip the same day as long as it doesn't overlap the
	// first (07:30–08:15) — back-to-back (08:15 start) is allowed too.
	second := e.do("POST", trips, f.tm, f.tripAt(f.today, "morning_pickup", f.route, f.bus1, f.driver1, "08:15", "09:00"))
	e.expect(second, 201, "")
	// A third trip on a DIFFERENT route, same bus+driver, later still — the
	// user-facing scenario this feature exists for.
	third := e.do("POST", trips, f.tm, f.tripAt(f.today, "morning_pickup", f.pickupOnlyRoute, f.bus1, f.driver1, "09:30", "10:00"))
	e.expect(third, 201, "")
	// But a trip overlapping either of those two is still rejected.
	e.expect(e.do("POST", trips, f.tm, f.tripAt(f.today, "morning_pickup", f.pickupOnlyRoute, f.bus1, f.driver2, "08:30", "09:00")), 409, "trip_conflict")

	// Evening Drop is a separate trip (rule 4): same bus and driver are fine,
	// and so is a trip with no schedule at all (legacy-compatible: never
	// forced to invent a time, simply has no overlap protection of its own).
	e.expect(e.do("POST", trips, f.tm, f.trip(f.today, "evening_drop", f.route, f.bus1, f.driver1)), 201, "")

	// Validation.
	yesterday := e.dateIn(f.school, -1)
	e.expect(e.do("POST", trips, f.tm, f.trip(yesterday, "morning_pickup", f.pickupOnlyRoute, f.bus2, f.driver2)), 400, "validation_failed")
	e.expect(e.do("POST", trips, f.tm, f.trip(f.today, "morning_pickup", f.pickupOnlyRoute, f.busMaint, f.driver2)), 400, "validation_failed")
	e.expect(e.do("POST", trips, f.tm, f.trip(f.today, "evening_drop", f.pickupOnlyRoute, f.bus2, f.driver2)), 400, "validation_failed")
	e.expect(e.do("POST", trips, f.tm, f.trip(f.today, "afternoon", f.pickupOnlyRoute, f.bus2, f.driver2)), 400, "validation_failed")

	// Cancelling frees the slot.
	id := m["id"].(string)
	e.expect(e.do("POST", trips+"/"+id+"/cancel", f.tm, map[string]string{"reason": ""}), 400, "validation_failed")
	e.expect(e.do("POST", trips+"/"+id+"/cancel", f.tm, map[string]string{"reason": "Holiday"}), 200, "")
	e.expect(e.do("POST", trips+"/"+id+"/cancel", f.tm, map[string]string{"reason": "again"}), 409, "invalid_transition")
	// f.route already has "second" (08:15-09:00, still active) on it — this
	// feature allows that, so a schedule-less request would correctly clash
	// with it (nothing to compare against); give this one a clear window.
	e.expect(e.do("POST", trips, f.tm, f.tripAt(f.today, "morning_pickup", f.route, f.bus2, f.driver2, "11:00", "11:30")), 201, "")

	list := e.do("GET", trips+"?date="+f.today, f.tm, nil)
	if n := len(list.list()); n != 5 {
		t.Errorf("trips today = %d, want 5 (incl. cancelled)", n)
	}
	if n := len(e.do("GET", trips+"?date="+f.today+"&status=cancelled", f.tm, nil).list()); n != 1 {
		t.Errorf("cancelled filter = %d", n)
	}

	// Other schools cannot see trips.
	b := e.school("BBB")
	e.user(&b, models.RoleSchoolAdmin, "admin@b.test", "")
	other := e.login("admin@b.test")
	e.expect(e.do("GET", trips+"/"+id, other, nil), 404, "not_found")
	e.expect(e.do("GET", "/api/v1/schools/"+b+"/trips/"+id, other, nil), 404, "not_found")
}

func TestDriverTripFlow(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	trips := f.base + "/trips"
	morning := e.do("POST", trips, f.tm, f.trip(f.today, "morning_pickup", f.route, f.bus1, f.driver1)).data()["id"].(string)
	evening := e.do("POST", trips, f.tm, f.trip(f.today, "evening_drop", f.route, f.bus1, f.driver1)).data()["id"].(string)
	future := e.do("POST", trips, f.tm, f.trip(f.tomorrow, "morning_pickup", f.route, f.bus1, f.driver1)).data()["id"].(string)

	// Today's trips: own only, Morning Pickup first, with stops and per-stop counts.
	mine := e.do("GET", "/api/v1/driver/trips", f.driver1Tok, nil)
	e.expect(mine, 200, "")
	if len(mine.list()) != 2 || mine.list()[0].(map[string]any)["trip_type"] != "morning_pickup" {
		t.Fatalf("driver trips = %v", mine.list())
	}
	stops := mine.list()[0].(map[string]any)["stops"].([]any)
	if len(stops) != 3 || stops[1].(map[string]any)["student_count"] != float64(1) {
		t.Errorf("stops = %v", stops)
	}
	if raw := strings.ToLower(stringify(mine.Body)); strings.Contains(raw, "asha") {
		t.Error("drivers must not see student names")
	}
	if n := len(e.do("GET", "/api/v1/driver/trips", f.driver2Tok, nil).list()); n != 0 {
		t.Errorf("driver 2 sees %d trips", n)
	}
	// Another driver's trip does not exist for them (rule 7).
	e.expect(e.do("GET", "/api/v1/driver/trips/"+morning, f.driver2Tok, nil), 404, "not_found")
	e.expect(e.do("POST", "/api/v1/driver/trips/"+morning+"/confirm", f.driver2Tok, nil), 404, "not_found")

	act := func(id, action string) resp {
		return e.do("POST", "/api/v1/driver/trips/"+id+"/"+action, f.driver1Tok, nil)
	}
	e.expect(act(morning, "start"), 409, "invalid_transition") // must confirm first
	e.expect(act(morning, "confirm"), 200, "")
	started := act(morning, "start")
	e.expect(started, 200, "")
	if started.data()["status"] != "started" || started.data()["started_at"] == nil {
		t.Errorf("after start: %v", started.data())
	}
	// Only one trip in progress per driver.
	e.expect(act(evening, "confirm"), 200, "")
	e.expect(act(evening, "start"), 409, "another_trip_in_progress")
	e.expect(act(morning, "end"), 200, "")
	e.expect(act(morning, "end"), 409, "invalid_transition")
	e.expect(act(evening, "start"), 200, "")

	// Tomorrow's trip can be confirmed but not started today.
	e.expect(act(future, "confirm"), 200, "")
	e.expect(act(future, "start"), 409, "not_trip_day")

	// Changing the driver of a confirmed trip resets it to scheduled for the new driver.
	upd := e.do("PUT", trips+"/"+future, f.tm, f.trip(f.tomorrow, "morning_pickup", f.route, f.bus1, f.driver2))
	e.expect(upd, 200, "")
	if upd.data()["status"] != "scheduled" || upd.data()["driver"].(map[string]any)["name"] != "Ravi" {
		t.Errorf("after driver change: %v", upd.data())
	}
	// Started trips cannot be edited.
	e.expect(e.do("PUT", trips+"/"+evening, f.tm, f.trip(f.today, "evening_drop", f.route, f.bus2, f.driver1)), 409, "invalid_transition")

	detail := e.do("GET", trips+"/"+morning, f.tm, nil)
	var seq []string
	for _, h := range detail.data()["history"].([]any) {
		seq = append(seq, h.(map[string]any)["to_status"].(string))
	}
	if got := strings.Join(seq, ","); got != "scheduled,confirmed,started,completed" {
		t.Errorf("history = %s", got)
	}
}

func TestTripOverrideAndCopy(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	trips := f.base + "/trips"
	id := e.do("POST", trips, f.tm, f.trip(f.today, "morning_pickup", f.route, f.bus1, f.driver1)).data()["id"].(string)
	e.expect(e.do("POST", trips, f.tm, f.trip(f.today, "evening_drop", f.route, f.bus2, f.driver2)), 201, "")

	// Override needs a reason and is audited.
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "started"}), 400, "validation_failed")
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "started", "reason": "Driver phone not working"}), 200, "")
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "completed", "reason": "Reached school"}), 200, "")
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "started", "reason": "x"}), 409, "invalid_transition")
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'trip.override'`).Scan(&n)
	if n != 2 {
		t.Errorf("override audit entries = %d", n)
	}

	// Copy today to the next two days; a clash on one day is skipped, not fatal.
	e.expect(e.do("POST", trips, f.tm, f.trip(f.tomorrow, "morning_pickup", f.pickupOnlyRoute, f.bus1, f.driver2)), 201, "")
	cp := e.do("POST", trips+"/copy", f.tm, map[string]any{"from_date": f.today, "to_dates": []string{f.tomorrow, f.dayFrom}})
	e.expect(cp, 200, "")
	// Tomorrow's morning copy clashes (bus1 already used); the other three copies are created.
	if cp.data()["created"] != float64(3) || len(cp.data()["skipped"].([]any)) != 1 {
		t.Fatalf("copy = %v", cp.data())
	}
	again := e.do("POST", trips+"/copy", f.tm, map[string]any{"from_date": f.today, "to_dates": []string{f.dayFrom}})
	if again.data()["created"] != float64(0) {
		t.Errorf("copying twice must not duplicate: %v", again.data())
	}
	e.expect(e.do("POST", trips+"/copy", f.tm, map[string]any{"from_date": f.today, "to_dates": []string{f.today}}), 400, "validation_failed")

	// A completed trip can be cancelled to correct the record (reason required), without telling parents.
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "cancelled"}), 400, "validation_failed")
	r := e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "cancelled", "reason": "Marked completed by mistake"})
	e.expect(r, 200, "")
	if r.data()["status"] != "cancelled" || r.data()["cancel_reason"] != "Marked completed by mistake" {
		t.Errorf("cancelled completed trip = %v", r.data())
	}
	var parentNotes int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE trip_id = $1 AND type = 'trip_cancelled'`, id).Scan(&parentNotes)
	if parentNotes != 0 {
		t.Errorf("parents notified about a corrected completed trip: %d", parentNotes)
	}
	e.expect(e.do("POST", trips+"/"+id+"/override", f.tm, map[string]string{"status": "cancelled", "reason": "x"}), 409, "invalid_transition")
}

func TestBulkTripsAndCalendar(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	trips := f.base + "/trips"
	yesterday, far := e.dateIn(f.school, -1), e.dateIn(f.school, 91)

	// Tomorrow's Morning Pickup slot already uses driver1.
	e.expect(e.do("POST", trips, f.tm, f.trip(f.tomorrow, "morning_pickup", f.pickupOnlyRoute, f.bus2, f.driver1)), 201, "")
	bulk := map[string]any{"dates": []string{f.today, f.tomorrow, f.dayFrom, yesterday, far},
		"trip_types": []string{"morning_pickup", "evening_drop"}, "route_id": f.route, "bus_id": f.bus1, "driver_id": f.driver1}
	r := e.do("POST", trips+"/bulk", f.tm, bulk)
	e.expect(r, 200, "")
	// 5 dates × 2 types = 10: yesterday and day 91 (×2) and tomorrow's morning are skipped.
	if r.data()["created"] != float64(5) || len(r.data()["skipped"].([]any)) != 5 {
		t.Fatalf("bulk = %v", r.data())
	}
	var driverClash bool
	for _, s := range r.data()["skipped"].([]any) {
		sk := s.(map[string]any)
		if sk["trip_date"] == f.tomorrow && sk["trip_type"] == "morning_pickup" {
			// Caught by validateTrip's own pre-check now (it runs for every
			// trip, schedule or none, not just insertTripIfFree's ON CONFLICT
			// fallback), so the reason is its field-level message, not the
			// raw TripSlotClash string.
			driverClash = sk["reason"] == "driver: This driver already has an overlapping trip at that time." && sk["route_code"] == "RS-01"
		}
	}
	if !driverClash {
		t.Errorf("tomorrow's skip should name the driver: %v", r.data()["skipped"])
	}
	// Running it again creates nothing.
	if again := e.do("POST", trips+"/bulk", f.tm, bulk); again.data()["created"] != float64(0) {
		t.Errorf("bulk twice must not duplicate: %v", again.data())
	}
	// Route, bus and driver are checked once: an unusable one is a 400, not 10 skips.
	bad := map[string]any{"dates": []string{f.tomorrow}, "trip_types": []string{"evening_drop"},
		"route_id": f.pickupOnlyRoute, "bus_id": f.busMaint, "driver_id": f.driver2}
	r = e.do("POST", trips+"/bulk", f.tm, bad)
	e.expect(r, 400, "validation_failed")
	if fl := r.Body["error"].(map[string]any)["fields"].(map[string]any); fl["route_id"] == nil || fl["bus_id"] == nil {
		t.Errorf("fields = %v", fl)
	}
	for _, body := range []map[string]any{
		{"dates": []string{}, "trip_types": []string{"morning_pickup"}, "route_id": f.route, "bus_id": f.bus2, "driver_id": f.driver2},
		{"dates": []string{f.tomorrow}, "trip_types": []string{"special_trip"}, "route_id": f.route, "bus_id": f.bus2, "driver_id": f.driver2},
		{"dates": []string{f.tomorrow, f.tomorrow}, "trip_types": []string{"evening_drop"}, "route_id": f.route, "bus_id": f.bus2, "driver_id": f.driver2},
	} {
		e.expect(e.do("POST", trips+"/bulk", f.tm, body), 400, "validation_failed")
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action = 'trip.bulk_create'`).Scan(&n)
	if n != 2 {
		t.Errorf("bulk audit entries = %d, want 2", n)
	}

	// Calendar: counts per date and trip type.
	cal := e.do("GET", trips+"/calendar?from="+f.today+"&to="+f.dayFrom, f.tm, nil)
	e.expect(cal, 200, "")
	got := map[string]float64{}
	for _, d := range cal.Body["data"].([]any) {
		m := d.(map[string]any)
		got[m["trip_date"].(string)+" "+m["trip_type"].(string)] = m["assigned"].(float64)
	}
	if got[f.tomorrow+" morning_pickup"] != 1 || got[f.tomorrow+" evening_drop"] != 1 || got[f.today+" morning_pickup"] != 1 || len(got) != 6 {
		t.Errorf("calendar = %v", got)
	}
	e.expect(e.do("GET", trips+"/calendar?from="+f.dayFrom+"&to="+f.today, f.tm, nil), 400, "validation_failed")
	e.expect(e.do("GET", trips+"/calendar?from="+f.today+"&to="+far, f.tm, nil), 400, "validation_failed")

	// Upcoming list, earliest first.
	up := e.do("GET", trips+"?from="+f.today+"&sort=asc", f.tm, nil).list()
	date := func(i int) any { return up[i].(map[string]any)["trip_date"] }
	if len(up) != 6 || date(0) != f.today || date(5) != f.dayFrom {
		t.Errorf("upcoming = %v", up)
	}
}

func TestParentSeesChildTrips(t *testing.T) {
	e := newEnv(t)
	f := newTripFixture(e)
	e.expect(e.do("POST", f.base+"/parents", f.admin, map[string]any{
		"name": "Meena", "mobile": "9000000002", "children": []map[string]string{{"student_id": f.student, "relationship": "mother"}},
	}), 201, "")
	other := e.do("POST", f.base+"/students", f.admin, map[string]any{"admission_no": "A-2", "name": "Bala"}).data()["id"].(string)
	e.do("POST", f.base+"/trips", f.tm, f.trip(f.today, "morning_pickup", f.route, f.bus1, f.driver1))
	e.do("POST", f.base+"/trips", f.tm, f.trip(f.today, "evening_drop", f.route, f.bus2, f.driver2))

	ptok := e.otpLogin("9000000002", "parent")
	r := e.do("GET", "/api/v1/parent/children/"+f.student+"/trips", ptok, nil)
	e.expect(r, 200, "")
	if len(r.list()) != 2 {
		t.Fatalf("parent trips = %v", r.list())
	}
	first := r.list()[0].(map[string]any)
	if first["trip_type"] != "morning_pickup" || first["bus_number"] != "TN-38-AB-1234" || first["child_stop_name"] != "Peelamedu" {
		t.Errorf("trip = %v", first)
	}
	if strings.Contains(stringify(r.Body), "9000000001") {
		t.Error("parents must not get the driver's mobile")
	}
	e.expect(e.do("GET", "/api/v1/parent/children/"+other+"/trips", ptok, nil), 404, "not_found")
	e.expect(e.do("GET", "/api/v1/driver/trips", ptok, nil), 403, "forbidden")
}

// stringify flattens a response body so tests can check what it does not contain.
func stringify(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
