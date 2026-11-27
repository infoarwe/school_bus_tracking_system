# CLAUDE.md

Guidance for Claude (and humans) working on **school_bus_tracking_system** (School Bus Tracking Software, Version 1).

Local project folder: `C:\projects\school_bus_tracking_system`

Source documents (in `uploads/hearth/`): Complete Module List v1, User Roles & Permissions v1, Project Flow v1. When this file and those documents disagree, the documents win; update this file.

## Scope of this repo

This repo holds the **Go API** and the **React admin web** only. The Android Driver and Parent apps are built by a separate **mobile team** against our API. For anything the apps need (auth, driver trips, GPS upload, WebSocket, parent tracking, push), our deliverable is a working endpoint plus its documentation in `backend/api/openapi.yaml`, ready on an environment the mobile team can reach. Handoffs are listed in `docs/SPRINT_PLAN.md` (tag `API`).

## Product in one line

Schools create routes with ordered stops, assign each student to a route and stop, assign a driver + bus + route + trip **per day**, and parents watch the bus live with ETA and automatic stop notifications.

Core flow: **Route → Stops → Student → Parent → Daily Driver/Bus Assignment → Live GPS → ETA → Notifications**

## Tech stack

Stated in the source documents:
- **Backend:** Go (location ingestion, APIs, real-time engine)
- **Live location cache:** Redis (current bus location)
- **Real-time delivery:** WebSocket (to parent app and admin web)
- **Mobile apps:** Android (Driver app, Parent app), with background GPS and push notifications. **Built by a separate mobile team, not in this repo.**
- **Admin:** Web app (Super Admin, School Admin, Transport Manager)

Chosen:
- Primary database: PostgreSQL 17 (pgx/v5), migrations with goose (SQL files embedded in the binary)
- Backend libraries: chi router, go-redis v9, log/slog
- Admin web: React 19 + TypeScript + Vite, Ant Design, React Router, axios, in `frontend/`
- Push provider: FCM HTTP v1. **Each school has its own branded apps (own name, logo) and its own Firebase project**: the School/Super Admin uploads the school's service-account JSON in Settings → Push notifications (`PUT /schools/{id}/settings/push`); it is validated, stored AES-GCM encrypted (`schools.fcm_credentials_enc`), never returned or audit-logged. `notify.SchoolSenders` sends each push through its school's project (cached per key version). Optional server-wide fallback key file for schools without one: `backend/secrets/firebase-service-account.json` (git-ignored) or `FCM_CREDENTIALS_FILE`; a broken fallback file stops the API at start-up; one Firebase project for all schools (shared apps). Without it pushes are only logged (`notify.LogSender`).
- Android apps: Kotlin, built by the mobile team (not in this repo)
- Maps & GPS: Google Maps is the **only** map/geocoding provider, with **a different key per school** (Settings → Maps, `PUT /schools/{id}/settings/maps`). The browser key draws admin maps (`GoogleRouteMap`/`GoogleLiveMap` via `RouteMap`/`LiveMap` → `MapProvider`); a school without one sees a clear configuration message (`MapsConfigError`), never a fallback to another map service. **No environment variables**: keys live per school in the database (not a shared `VITE_GOOGLE_MAPS_API_KEY` — each school brings its own Google Cloud project/key, restricted to its own domain).
- Place search (`components/LocationSearch.tsx`, used by the stop form and the Special Trip/Outing waypoint editor): Google **Places Autocomplete (New)** only, with the school's browser key, suggestions as you type (session tokens; the key needs "Maps JavaScript API" **and** "Places API (New)" enabled, HTTP-referrer restricted to the admin web's domain). Without a key: `MapsConfigError` — a clear "Google Maps is not configured for this school" message, not a fallback to another geocoding service. The CSP's connect-src allows only `https://*.googleapis.com` and related Google domains (`deploy/nginx/templates/sbts.conf.template`). The server key is for ETA routing (Sprint 6): stored AES-GCM encrypted with `DATA_ENCRYPTION_KEY` (`internal/secrets`), never returned by the API or written to the audit log.
- Deployment: Docker on Linux behind Nginx; monitoring with Prometheus + Grafana. Files in `deploy/` (Compose, Nginx HTTPS/WSS, backup script, `deploy/README.md`); monitoring not set up yet.
- File storage (school logos): `internal/storage` `Store` interface; only local disk today (`STORAGE_DRIVER=local`, `UPLOAD_DIR`, a Docker volume in deployment, backed up by `deploy/scripts/backup.sh`). S3/MinIO = a new `Store` implementation, no handler changes.

Not yet decided (fill in when chosen):
- OTP/SMS provider: `TODO` (dev uses a fixed OTP via `OTP_DEV_CODE`; real SMS needed before go-live)
- Server/host and DNS name for the shared dev environment (S2-13): `TODO` (deployment files are ready in `deploy/`)

## Repository layout

- `backend/`: Go API
  - `cmd/api`: HTTP server entry point; `cmd/migrate`: migration runner
  - `internal/config`: env config; `internal/database`: Postgres, Redis, `migrations/*.sql`
  - `internal/httpx`: shared JSON response/error helpers; `internal/middleware`; `internal/handlers`; `internal/router`; `internal/models`
- `frontend/`: React admin web (`src/{components,context,layouts,pages,routes,services,styles,utils}`); `src/routes/menu.tsx` lists the sidebar pages
- `backend/api/openapi.yaml`: the API contract, embedded and served at `/docs` (Swagger UI) and `/openapi.yaml`
- `docker-compose.yml`: local Postgres + Redis
- `deploy/`: server deployment (Compose for Postgres + Redis + API + Nginx, `backend/Dockerfile`, `deploy/nginx/`, backups); read `deploy/README.md`
- `docs/SPRINT_PLAN.md`: sprint and task plan; tick tasks there as they complete

## Commands

Local ports: API **8085**, web **5180**, Postgres **5433** (host), Redis **6379**. The defaults 8080/5173/5432 are taken on the main dev machine by other services.

```sh
docker compose up -d                       # Postgres + Redis
cd backend && cp .env.example .env         # first time only
go run ./cmd/migrate up                    # also: down, status, redo
go run ./cmd/seed                          # demo schools + users (idempotent; refuses in production)
go run ./cmd/admin create-super-admin --email … --name …   # first Super Admin on an empty DB (any env; password prompted, never a flag; audited)
go run ./cmd/api                           # http://localhost:8085/health, API docs at /docs
go run ./cmd/simulate -end                 # drive the demo bus along its route (needs OTP_DEV_CODE); see -h
go run ./cmd/loadtest -buses 200 -parents 1000 -yes   # S9-03 load test; creates data: throwaway stack only (deploy/README.md)
go vet ./... && go test ./...              # integration tests skip unless TEST_DATABASE_URL is set:
TEST_DATABASE_URL='postgres://sbts:sbts@localhost:5433/sbts_test?sslmode=disable' go test -p 1 ./...
cd frontend && npm install && npm run dev  # http://localhost:5180 (proxies /api, /health)
npm run lint && npm run format:check && npm run build
```

## Roles

| Role | Platform | Scope |
|---|---|---|
| Super Admin | Web | Global. Manages schools/tenants, school admins, global settings, subscriptions, audit logs. Mandatory 2FA recommended. |
| School Admin | Web | One school. Students, parents, routes, stops, buses, drivers, assignments, announcements, reports. |
| Transport Manager | Web | One school, transport only. Drivers, buses, routes, daily assignments, live monitoring, trip override, delays, emergencies, route notifications. No high-level school config; student data limited to transport needs. |
| Driver | Android | Own assigned trips only. Login, take an available route + bus for a date (self-assignment), confirm/start/end trip, share GPS, report delay/breakdown/emergency. |
| Parent | Android | Linked children only. Track bus, ETA, status, notifications, switch child. Cannot change any assignment. |
| Student | (record) | Data record linked to parent, route, stop. No login in V1. |

Hierarchy: Super Admin → School Admin → Transport Manager → Driver. Parent sees only linked Students → Route → Stop → Bus Trip.

### Permission matrix

| Feature | Super | School | Transport | Driver | Parent |
|---|---|---|---|---|---|
| Manage Schools | ✓ | — | — | — | — |
| Manage School Admins | ✓ | — | — | — | — |
| Manage Students | ✓ | ✓ | View | — | View linked |
| Manage Parents | ✓ | ✓ | View | — | Own |
| Manage Routes / Stops | ✓ | ✓ | ✓ | View | View assigned |
| Manage Buses | ✓ | ✓ | ✓ | View assigned | View assigned |
| Manage Drivers | ✓ | ✓ | ✓ | Own profile | — |
| Daily Trip Assignment | ✓ | ✓ | ✓ | View | View |
| Live Bus Tracking | ✓ | ✓ | ✓ | Own trip | Linked child |
| Trip History | ✓ | ✓ | ✓ | Own trips | Linked child |
| Delay / Emergency | ✓ | ✓ | ✓ | Report | View |
| School Notification | ✓ | ✓ | — | — | Receive |
| Route Notification | ✓ | ✓ | ✓ | — | Receive |
| Global Settings | ✓ | Limited | — | — | — |
| Audit Logs | ✓ | School | Transport | Own activity | — |

### Authentication

- Parent: mobile number + OTP.
- Driver: mobile number + OTP, or secure staff auth.
- School Admin / Transport Manager: secure login, OTP/2FA optional.
- Super Admin: strong auth, 2FA recommended as mandatory.
- All: token expiry, logout, device/session control, account suspension.

## Non-negotiable rules

These come straight from the documents. Code that breaks one is a bug.

1. **Multi-tenant isolation.** Every operational user belongs to one school, except Super Admin. Every query and API is scoped by school. A School Admin can never see another school's data.
2. **RBAC is enforced on the backend.** Hiding UI is not enough; every protected API (and every WebSocket subscription) validates role **and** school scope.
3. **Daily assignment, never permanent.** `Driver + Bus + Route + Date + Trip Type = Daily Assignment`. There is no mandatory permanent Driver → Bus → Route mapping. Assignments are separate from master records.
4. **Morning Pickup and Evening Drop are separate trip types**, with their own assignments and clearly distinguished in the parent app.
5. **Routes have ordered stops.** A student belongs to exactly one route and a specific stop (pickup and drop stop as applicable). When assigning, only stops of the selected route are offered. Parents never pick routes.
6. **Parents see only linked children**, and live location only for the relevant child's trip/route. Never expose other students' personal data.
7. **Drivers see only their assigned/current trips.** They cannot pick students or edit routes or student assignments. GPS is shared only while a trip is active. When choosing a route (self-assignment) they see each route's stops, times, student **count** and whether it is available, taken or theirs, never who took it.
8. **Stop status is GPS + geofence driven.** Upcoming / Approaching / Reached / Crossed are computed automatically, not set by hand.
9. **ETA is from the current bus position to the child's assigned stop.**
10. **Audit log** all important create/update/delete/assignment actions. Super Admin critical actions require confirmation and are recorded.

## Domain model (fields from the documents)

- **School**: profile, contacts, working days, transport config, status.
- **Route**: name, number/code, starting point, school, status, direction/trip type support.
- **Stop**: name, latitude, longitude, sequence, pickup time, drop time, geofence radius.
- **Bus**: vehicle number, capacity, status (active / inactive / maintenance), optional GPS device info.
- **Driver**: profile, mobile number, identity details, status (active / inactive / suspended).
- **Student**: name, student ID/admission number, class, section, status, transport status.
- **Parent**: guardian details, mobile number (OTP identity), linked to one or more students.
- **StudentAssignment**: student → route + pickup stop + drop stop, with history.
- **DailyAssignment / Trip**: date, driver, bus, route, trip type (Morning Pickup / Evening Drop), status lifecycle, history.
- **Notification / Announcement**: title, message, optional attachment, target (Entire School or Specific Route), scheduled or manual, delivery status, history.
- **DelayEvent**: trip, minutes, reason (Traffic, Bus Breakdown, Road Block, Weather, Driver Issue, Other).
- **AuditLog**.

Example route: School → Gandhipuram → Peelamedu → Hope College → Singanallur → School.
Example assignment: 07-Oct-2026, Driver Kumar + Bus TN-38-AB-1234 + Route RS-01 + Morning Pickup.

## End-to-end flow

1. Admin creates routes and adds ordered stops.
2. Admin registers students, assigns route then stop.
3. Admin registers drivers and buses.
4. The driver takes an available route and a free bus for the date and trip type in the Driver app (self-assignment, no approval; School Admins and Transport Managers are notified). Admin/Transport Manager can still create or change the daily assignment (driver + bus + route + trip) as an override. *Owner decision, 2026-10-11: changes the source documents' flow, where staff create every assignment.*
5. Driver app: login → see today's trip → confirm → start trip.
6. Driver GPS → Go backend → Redis current location → WebSocket → Parent app + Admin web.
7. GPS + geofence → ETA and Upcoming / Approaching / Reached / Crossed per stop.
8. Trip events → automatic push notifications.
9. Admin sends school-wide or route-specific announcements as needed.
10. Driver ends trip.

## Real-time and tracking

- Background location service on the driver app while a trip is active.
- Backend ingests locations, writes current location to Redis, fans out over authenticated WebSockets.
- Parent and admin maps update without manual refresh. Show location, status, distance, ETA, optional speed (e.g. `Bus: TN-38-AB-1234 | Status: Moving | ETA: 8 minutes | Distance: 2.4 km`).
- Track last-seen timestamp; flag stale/offline buses.
- Handle GPS accuracy issues and temporary signal loss without firing false Reached/Crossed events.
- Live location history kept only where retention is enabled.

## Notifications

Automatic: Bus Started, Bus Approaching, Bus Reached Stop, Bus Crossed Stop, Bus Delayed, School Reached, Trip Completed.

Manual: School Announcement, Route Announcement, Bus Breakdown, Traffic Delay, Pickup Change, Emergency Message, Holiday, Other.

Reference copy:
- "Bus Started from School"
- "Bus is approaching your stop. Estimated arrival: 8 minutes."
- "Bus reached your stop."
- "Bus has crossed your stop."
- "Bus Delayed by 15 Minutes. Please expect a delay in reaching your pickup location."
- "Important Bus Update: Your school bus has experienced a breakdown. Please wait for further instructions from the school."
- "Parents are requested to pick up their children from school."

Targeting: Entire School (all parents across routes) or Specific Route (parents of students on that route). Delay/breakdown notifications go to affected-route parents.

## Parent app: multiple children

After login, list all linked children. Switching child must refresh route, stop, bus, ETA, trip status and notifications for that child.

## Modules (V1)

| # | Module | Platform | Priority |
|---|---|---|---|
| 1 | Authentication & User Management | Web + Apps | Core |
| 2 | School Management | Admin Web | Core |
| 3 | Driver Management | Admin Web | Core |
| 4 | Bus / Vehicle Management | Admin Web | Core |
| 5 | Route Management | Admin Web | Core |
| 6 | Stop Management | Admin Web | Core |
| 7 | Student Management | Admin Web | Core |
| 8 | Parent Management | Admin Web | Core |
| 9 | Student Route & Stop Assignment | Admin Web | Core |
| 10 | Daily Trip Assignment | Admin Web | Core |
| 11 | Driver Mobile App | Android | Core |
| 12 | Parent Mobile App | Android | Core |
| 13 | Live GPS Tracking | Backend + Apps + Web | Core |
| 14 | Real-Time WebSocket | Backend | Core |
| 15 | ETA & Distance | Backend + Apps | Core |
| 16 | Geofence & Stop Detection | Backend | Core |
| 17 | Trip & Journey Management | Web + Apps | Core |
| 18 | Push Notifications | Backend + Apps | Core |
| 19 | School / Route Announcements | Admin Web + Parent | Core |
| 20 | Delay & Breakdown Management | Web + Apps | Core |
| 21 | Dashboard | Admin Web | Core |
| 22 | Reports & History | Admin Web | Core |
| 23 | Audit Logs | Admin Web | Important |
| 24 | Settings & Configuration | Admin Web | Important |
| 25 | Security & Access Control | All | Core |

Dashboard shows: totals (buses, drivers, students, active routes), live buses, trips started/completed, delayed buses, offline/stale buses, route-wise summary, alerts.

Reports: trip, bus journey, driver trip, route performance, delay, assignment, notification and location history.

Security extras: secure WebSocket auth, API rate limiting and abuse protection, configurable data retention and privacy.

## Build order

Follow the documented dependency flow:

1. Foundation: Users → Roles → Schools
2. Transport master: Drivers → Buses → Routes → Stops
3. Student master: Students → Parents → Route → Stop Assignment
4. Operations: Date → Driver + Bus + Route → Trip
5. Tracking: Driver GPS → Go → Redis → WebSocket → Parent/Web
6. Intelligence: Geofence → Stop Event → ETA → Trip Status
7. Communication: Trip Event → Push Notification
8. Administration: Dashboard → Reports → Audit Logs

## Out of scope for V1

Advanced analytics, attendance automation and additional integrations. Do not build these until the core tracking flow is stable. Students have no login in V1.

## Coding conventions

### API

- **Every endpoint change updates `backend/api/openapi.yaml` in the same change** (path, request/response schemas, error codes, an example), and adds a line to its Changelog. `go test ./api` validates the spec. Mobile-facing endpoints are a contract: no breaking changes without telling the mobile team; add fields or a new version instead.
- REST under `/api/v1`, plural nouns, kebab-case paths (`/api/v1/daily-trips`). `/health` sits outside the version prefix.
- JSON fields in `snake_case`. Timestamps are RFC 3339 UTC; calendar dates (trip date) are `YYYY-MM-DD`.
- Success: `{"data": ...}`. Lists: `{"data": [...], "meta": {"page", "page_size", "total"}}`, with `?page=1&page_size=20` (max 100).
- Error: `{"error": {"code": "snake_case_code", "message": "Human text", "fields": {"field": "reason"}}}`. Always use the helpers in `backend/internal/httpx`.
- Status codes: 400 validation, 401 unauthenticated, 403 wrong role/school, 404 not found **or out of tenant scope** (never reveal another school's records exist), 409 conflict, 429 rate limited, 500 unexpected.
- Auth (from Sprint 1): `Authorization: Bearer <access token>`.
- Every request gets an `X-Request-ID`; include it in logs.

### Auth and tenant scoping (how rules 1 and 2 are implemented)

- School-owned admin resources live under `/api/v1/schools/{schoolID}/...`. The `SchoolScope` middleware lets a non-Super-Admin reach only their own school (others get 404). Handlers take the school ID from the URL (already checked), never from the request body, and every store query filters by it.
- Driver/Parent app endpoints (from Sprint 3) are caller-scoped instead (e.g. `/api/v1/driver/trips`): the school and user come from the token's principal.
- `middleware.Authenticate` re-loads session, user status and school status from the DB on every request; role and school come from the DB, not the JWT. `RequireRoles(...)` guards each route.
- Audit: write through `a.audit(ctx, q, r, store.AuditEntry{...})` inside the same transaction as the change.
- Sessions: 15 min JWT access token + 30 day opaque refresh token (stored hashed, rotated on every refresh).
- Integration tests in `internal/router/router_test.go` cover isolation and permissions; add a case there for every new school-scoped resource.
- `internal/router/isolation_test.go` (S9-02) walks every route: a new endpoint fails it until it is classified (public / super / school / caller). For each one it checks, as every role of school A, that school B's paths 404, that B's record IDs answer exactly like random IDs, and that none of B's rows change. When adding a route with a new `{xxxID}` parameter, add a school-B record for it in `newTenant`.
- Rate limits (S9-01, `internal/ratelimit`, Redis fixed windows, fail open if Redis is down): per IP on all `/api/v1`, per user after `Authenticate`, a stricter per-IP budget on the auth endpoints, and per-account limits in the Login/2FA/OTP-verify handlers (`a.allow`). Over the limit: `429 rate_limited` + `Retry-After`. Client IP = `middleware.ClientIP`; proxy headers are used only with `TRUST_PROXY_HEADERS=true` (behind Nginx).

### Domain implementation notes

- A driver is a `drivers` row plus a `users` row (role `driver`) that holds name + mobile for OTP login; create/update both in one transaction. Only an `active` driver can log in: setting `inactive`/`suspended` suspends the user and revokes sessions.
- Driver mobiles are unique per role across all schools (one login identity per number).
- Bus `vehicle_number` is unique per school ignoring spaces/hyphens/case.
- Stops: `sequence` is always 1..N with no gaps (insert at position, delete renumbers, reorder takes the full ID list). Always call `store.LockRoute` first in the transaction. Geofence radius 25-1000 m, default 100.
- Drivers, buses and routes are deactivated, never deleted (trip history references them). A stop cannot be deleted while a current assignment uses it (409 `stop_in_use`).
- A parent is a `parents` row plus a `users` row (role `parent`), same pattern as drivers; `parent_students` links them to students (father/mother/guardian). Inactive parent = suspended login.
- Student assignment (`student_assignments`): one current row per student (`ended_at IS NULL`); changing it ends the old row (history). `validateAssignment` enforces rule 5: stops must belong to the route; pickup stop required iff the route runs Morning Pickup, drop stop iff Evening Drop. `transport_status = not_using` ends the assignment.
- Students and parents: Super Admin and School Admin manage; Transport Manager is read-only and never receives `students.notes` (`transportView`).
- App endpoints (`/api/v1/driver/...`, `/api/v1/parent/...`) look everything up from the caller's user ID; a parent only ever gets students linked to them (others are 404).
- CSV import (`POST /students/import`) is all-or-nothing with a savepoint per row; `?dry_run=true` validates only.
- Trips (`trips`): one row per Driver + Bus + Route + Date + Trip Type. A route, bus or driver may now have more than one non-cancelled trip on the same date and trip type, as long as their `scheduled_start_at`/`scheduled_end_at` windows (nullable; null = no overlap protection, e.g. a trip predating this field) don't overlap — enforced transactionally by `trips_{route,bus,driver}_no_overlap` (`EXCLUDE USING gist`, half-open `[)` ranges, `btree_gist`), not a flat per-day unique index. `trips_driver_started_key` still allows one started trip per driver at a time. Status flow: scheduled → confirmed (driver) → started (driver, only on `trip_date` in the school time zone) → completed; admins cancel open trips and can override (reason required). Every change goes through `changeTripStatus` (history + audit). "Today" is always `store.SchoolToday` (school time zone), never server time.
- Trip Planner (`TripPlannerPage`, menu Operations): month calendar from `GET /trips/calendar` (counts per date + trip type vs. active routes with stops), upcoming list (`GET /trips?from=today&sort=asc`), and `POST /trips/bulk` (one route + bus + driver × dates × Morning/Evening; route/bus/driver validated once → 400, then each slot inserted via `insertTripIfFree` or skipped with the clash named; audited `trip.bulk_create`). Copy-day uses the same `insertTripIfFree`. A route+date+type slot with exactly one existing, fully-unassigned trip (left by Unassign) is filled in via `store.UpdateTripAssignment` instead of being rejected as a duplicate route conflict or skipped — including taking on the new request's own schedule even if it doesn't overlap the trip's old one (never leaving it orphaned while a second trip gets created alongside it). `validateTrip`'s `allowReassign` flag is true for `POST /trips`/`/trips/bulk`/`/trips/copy`, false for `UpdateTrip` and driver route-slot claims. `store.FindUnassignedSlot` only falls back to requiring an overlapping window when *more than one* unassigned candidate exists for the same slot (ambiguous, rarer). A genuine conflict (a different, still-assigned trip, or a busy bus/driver) is still rejected.
- Live tracking (`internal/tracking`): `POST /driver/trips/{id}/locations` → `tracking.Filter` (drops accuracy > 100 m, jumps > 150 km/h, bad timestamps, duplicates) → history in `trip_locations` only if the school's `location_retention_days` > 0 → current position in Redis (`trip:{id}:loc`, `school:{id}:live`) → event on `school:{id}:events`. Every API instance runs a `Hub` that PSUBSCRIBEs and fans events out to its WebSocket clients. Publish trip status changes **after** the DB commit (`publishTripStatus`).
- WebSocket `/api/v1/ws?access_token=`: `LoadPrincipal` on connect, `RecheckSession` every minute (close 4401). Subscriptions: `school` (staff only) or `trip` (`authorizeTripWatch`: staff → own school, driver → own trip, parent → `ParentCanSeeTrip`). Unauthorized trips answer `not_found`.
- Stop detection (`tracking/progress.go`, pure and unit-tested): per trip, stops in travel order (Morning Pickup 1→N then the school as `stop_id "school"`; Evening Drop N→1). upcoming → approaching (within the school's `approach_distance_m`) → reached (inside the stop's geofence for 2 consecutive fixes) → crossed (outside radius + 30 m for 2 fixes). Fixes less accurate than max(radius, 50 m) neither count nor reset. Reaching one of the next 2 stops marks skipped ones crossed + `missed`. State lives in Redis (`trip:{id}:progress`); events go to `trip_stop_events` (unique per trip/stop/type) and out as `stop_status` + `progress` WebSocket events.
- ETA (`tracking/eta.go`): the estimate (distance along remaining stops × 1.3 at the smoothed speed, clamped 4–15 m/s, + 45 s per stop) recomputed on every fix, scaled by Google's traffic factor (Google time ÷ our estimate from the same spot, clamped 0.5–3) when a Google Routes answer (≤ two intervals old, at least 3 min) covers the stops ahead. Google (school's encrypted server key, background, Redis lock, `trip:{id}:google_eta`) is called **once per the school's `google_eta_refresh_seconds` per trip** (Settings → Live tracking, default 300, 0 = off, else 5–3600 s; billing); passing a stop needs no new call. Never block a driver's upload on Google.
- Admin live map (`LiveTrackingPage`, `GoogleLiveMap`): bus markers are SVG badges (`components/busMarker.ts`) with a heading pointer and the bus number; the selected bus shows the planned road path (`GET /trips/{id}/planned-path`: Google Routes with the school's server key, cached in Redis by stop coordinates for 180 days from last use (one call per set of stop positions); straight lines without a key) and the travelled path (`/track` + live trail from `useLiveBuses`), red where it is more than 150 m off the planned path (only against a Google path). The route leaves the map when the trip ends.
- Route snapshot (`handlers/route_snapshot.go`, table `trip_route_snapshots`): when a trip becomes `completed` (`publishTripStatus` → `snapshotRouteLater`, background), the stored GPS track is simplified to an encoded polyline + distance and drawn over the planned route with Google **Maps Static API** (school's server key, one call per trip), saved through `storage.Store` at `school_{school_id}/trips/{trip_id}.png`. Staff: `GET/POST /trips/{id}/route-snapshot`, `GET .../image`; the admin web shows it in Daily Trips → Details. No GPS history (retention 0) → `no_gps`, no image.
- Parent tracking screen: `GET /parent/children/{id}/live` (trip, bus, child's stop status + ETA); then WebSocket `trip` subscription.
- Notifications (`internal/notify`): `notify.Notify` stores a `notifications` row (unique `dedupe_key` for automatic ones, e.g. `trip:<id>:stop:<id>:approaching`, so each event fires once), inbox rows in `notification_recipients` (per parent and child), and one `push_deliveries` row per device of an **active session**. Recipients: `store.TripRiders` (parents of students riding the trip, optionally one stop), `RouteRiders`, `SchoolParents`. One push per parent naming their children. `notify.Worker` sends the queue (FOR UPDATE SKIP LOCKED, oldest first, retries 30 s/2 m/10 m/30 m, invalid tokens deleted). Automatic notifications are sent after commit (`publishTripStatus`, `processProgress`).
- Wording comes from CLAUDE.md "Reference copy" (`notify/messages.go`). Emergencies go to staff only (WebSocket `alert` events with `audience: staff`, delivered only to school-channel subscribers); delays and breakdowns notify the trip's parents. Whole-school announcements: Super Admin / School Admin; route announcements: also Transport Manager. Attachments are links until file storage is chosen.
- Reports (`store/reports.go`): each report is a SQL definition with its own filter list (only those become parameters after the school ID), columns preformatted in the school's time zone. `GET /reports/{key}` = JSON preview (≤500 rows/page) or `?format=csv` (UTF-8 BOM, formula-injection-safe cells, audit-logged as `report.export`). Add a report by adding a `ReportDef`; `TestReportsAll` runs every one. Clickable cells: mark columns with `linked(...)` and select the record IDs after the visible columns in the order of `links` (trip, route, bus, driver); the preview returns them as `data.links`, the CSV never does. Trip-based reports LEFT JOIN route/bus/driver (Special Trips and unassigned trips have none).
- Audit viewer: `/schools/{id}/audit-logs` (Transport Manager: transport entity types only) and `/audit-logs` (Super Admin, platform-wide). Deactivating a school is a critical action: requires `confirm_code` = the school code.
- Clear school data (Super Admin, Schools → Clear data, `handlers/school_data.go`, `store.ClearSchoolData`): `POST /schools/{id}/clear-data` with `scopes` (trips, notifications, students, routes, buses, drivers; routes need trips + notifications, buses/drivers need trips), `dry_run` for counts, else `confirm_code` = school code; audited `school.clear_data`; 409 while a trip is started. Keeps the school, settings, staff users and audit log; driver/parent logins are deleted (audit rows keep role, lose the user link), parents' devices leave their push topics first. A new table referencing routes/buses/drivers/students/users must be handled there (`TestClearSchoolData`).
- Background jobs (`internal/jobs`, run by every API instance): stale sweep every 30 s (`bus_stale` once per outage, per-school `stale_after_seconds`), GPS history retention hourly.
- Auto-close (Settings → Auto-close, `handlers/auto_close.go`, `store/auto_close.go`, migration 00021): per school a morning job (default 10:00, today's Morning Pickup) and an evening job (default 19:00, all of today's trips), both off by default, complete trips still `started`/`confirmed` (never `scheduled`). `jobs.AutoClose` calls `RunDueAutoClose` every minute; a scheduled run is claimed by inserting its `auto_close_runs` row (partial unique per school/day/slot), so it runs once even with several instances and catches up later the same day. History role `system`, audit `trip.auto_complete`, live update + route image after commit, **no parent notification**. `POST /settings/auto-close/run` runs a job by hand (logged as manual).
- Tests use miniredis (no Redis server needed); WebSocket tests run against `httptest.NewServer`.
- Branding (S8-09, `handlers/branding.go`): app name, colours and logo per school on `schools.brand_*`. Staff read `/schools/{id}/settings/branding`; Super/School Admin change it (audited). Apps call caller-scoped `GET /branding`. Logos: multipart field `logo`, type checked from content (PNG/JPEG/WebP), 16–4096 px, re-encoded (strips metadata; WebP → PNG), stored under a random name; served without a token at `/api/v1/branding/logos/{file}` only while it is some school's current logo. Upload writes the file first and deletes it if the transaction fails; the old file is deleted after commit.
- Driver self-assignment (`handlers/route_slots.go`, `store/route_slots.go`): `GET /driver/route-slots?date&trip_type` (eligible routes with availability, stops, free buses), `POST /driver/route-slots/claim`, `POST /driver/trips/{id}/release`. A claim is an ordinary `trips` row created by the driver and confirmed at once, so tracking, stop detection, parent notifications, alerts and reports need nothing special; `trips.assigned_by` (computed: `created_by` = the driver's user) tells `driver` from `staff`. No migration: the partial unique slot indexes are the concurrency guard (simultaneous claims → one insert wins, the rest `409 route_taken` / `bus_taken` / `already_assigned`). Same request again → `200` with the same trip. Policy: any active driver, any active route of the school with stops that runs the trip type, today … +6 days (school time zone); bus = active and free in the slot; a driver releases only their **own claim** before starting (staff-assigned trips: `409 assigned_by_school`). Claims and releases are audited (`trip.claim`, `trip.release`) and notify School Admins + Transport Managers in the same transaction (`notify.Notify`, dedupe `trip:<id>:claimed|released`, recipients `store.SchoolStaff`; no push, staff have no devices), then go out live as the `staff_notification` WebSocket event (staff only). Parents are not told about claims or releases. Staff inbox: `GET /staff/notifications` + `POST /staff/notifications/read`; the admin web shows it in the header bell (`AlertsContext`).
- Drivers get per-stop student **counts** only, never student names (rule 7 / privacy). Parents get bus number and driver name, never the driver's mobile.

### Backend

- `gofmt`/`goimports`, `go vet`, golangci-lint (`backend/.golangci.yml`). `go.mod` pins `toolchain go1.26.9` (stdlib security fixes); keep it and the `golang:` image in `backend/Dockerfile` on the latest patch release, and run `govulncheck ./...` before releases. Security review findings: `docs/SECURITY_REVIEW.md`.
- New web passwords: `auth.PasswordProblem` (8 characters to 72 bytes, the bcrypt limit).
- Handlers stay thin: decode → validate → call service → respond with `httpx`.
- Pass `context.Context` through to every DB/Redis call. Wrap errors with `fmt.Errorf("...: %w", err)`.
- Schema changes only via new goose migrations; never edit an applied one. Every table has `id uuid default gen_random_uuid()`, `created_at`, `updated_at` (with the `set_updated_at()` trigger), and `school_id` when tenant-owned.
- Table-driven tests with `httptest`.

### Frontend

- TypeScript strict; ESLint + Prettier (no semicolons, single quotes, 100 cols).
- All HTTP goes through `src/services/api.ts`; errors arrive as `ApiError` (`status`, `code`, `fields`, `requestId`). Network failures, timeouts, proxy errors and 5xx get safe messages there (5xx include the request ID as a reference; server text is never shown). Show errors with `errorMessage(e)`; on forms use `applyApiErrors(form, e, rename?)`, which puts field errors on the fields and returns the rest.
- List pages: `useServerList` + `<ListEmpty list={list} empty="…" />` as the table's `emptyText` (load error with Try again / no matches / first-use hint).
- Theme tokens are in `main.tsx` (primary `#1d4ed8` for contrast; school-bus amber only on maps). Sidebar groups come from `group` in `routes/menu.tsx`. Pages keep the `PageHeader` + breadcrumb (from the menu) pattern; mobile gets a drawer menu.
- Forms that create linked records in several calls (`StudentRegisterForm`) keep what was saved and retry only the remaining steps; never re-create on retry. Look up parents by mobile (`utils/mobile.ts`) before creating one: a mobile number is one login.
- Route setup: "Add route" opens `/routes/{id}?setup=1` (Details → Stops → Review); the review (`routeIssues`) flags missing/out-of-order times and stops < 50 m apart. `?new=1` on Routes/Students opens the create form (dashboard quick actions).
- One file per page in `src/pages`, registered in `src/routes`. Ant Design components; avoid custom CSS unless needed.

## School Bus Tracking Software – Tech Stack
Driver Mobile App – Android + Kotlin
Parent Mobile App – Android + Kotlin
Web Admin Panel – React + TypeScript
Backend API – Go (Golang)
Real-Time Communication – WebSocket
Live Location Cache – Redis
Main Database – PostgreSQL
Push Notifications – Firebase Cloud Messaging (FCM)
Map & GPS – Google Maps API
Background Location – Android Foreground Service
Authentication – JWT
Server – Linux + Nginx
Deployment – Docker
API Format – REST API + WebSocket
Monitoring/Logs – Prometheus + Grafana
Core stack:
Android Kotlin + React + Go + WebSocket + Redis + PostgreSQL + FCM + Google Maps.
