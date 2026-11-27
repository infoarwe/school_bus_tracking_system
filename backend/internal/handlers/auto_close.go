package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/auth"
	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/httpx"
	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/models"
	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/store"
	"github.com/pavithra-thiyagarajan/school-bus-tracking/backend/internal/validate"
)

// Auto-close (Settings → Auto-close): two daily jobs per school complete the
// trips a driver left open — started, or confirmed but never ended. The morning
// job closes today's Morning Pickup trips, the evening job all of today's
// remaining trips. Each closed trip gets a status-history line and an audit entry
// (actor "system" for scheduled runs). Parents are not notified: a "Trip
// completed" push hours after the trip would only confuse them.

const autoCloseRecentRuns = 10

type autoCloseResponse struct {
	*store.AutoCloseSettings
	RecentRuns []store.AutoCloseRun `json:"recent_runs"`
}

func (a *API) GetAutoCloseSettings(w http.ResponseWriter, r *http.Request) {
	schoolID := chi.URLParam(r, "schoolID")
	s, err := store.GetAutoCloseSettings(r.Context(), a.Store.Pool, schoolID)
	if err != nil {
		storeError(w, r, err, nil)
		return
	}
	runs, err := store.RecentAutoCloseRuns(r.Context(), a.Store.Pool, schoolID, autoCloseRecentRuns)
	if err != nil {
		internalError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, autoCloseResponse{s, runs})
}

func (a *API) UpdateAutoCloseSettings(w http.ResponseWriter, r *http.Request) {
	schoolID := chi.URLParam(r, "schoolID")
	var req store.AutoCloseSettings
	if !httpx.Decode(w, r, &req) {
		return
	}
	v := validate.New()
	for field, val := range map[string]string{"morning_time": req.MorningTime, "evening_time": req.EveningTime} {
		_, err := time.Parse("15:04", val)
		v.Check(err == nil, field, "must be a time HH:MM")
	}
	if !v.OK() {
		httpx.ValidationError(w, v.Errors())
		return
	}
	ctx := r.Context()
	err := a.Store.InTx(ctx, func(q store.DBTX) error {
		before, err := store.GetAutoCloseSettings(ctx, q, schoolID)
		if err != nil {
			return err
		}
		if err := store.SetAutoCloseSettings(ctx, q, schoolID, req); err != nil {
			return err
		}
		return a.audit(ctx, q, r, store.AuditEntry{
			SchoolID: &schoolID, Action: "settings.auto_close_update", EntityType: "school", EntityID: &schoolID,
			Before: before, After: req,
		})
	})
	if err != nil {
		storeError(w, r, err, nil)
		return
	}
	a.GetAutoCloseSettings(w, r)
}

// RunAutoCloseNow runs one job for today right away (button in Settings). It does
// not count as the day's scheduled run, which still happens at its time.
func (a *API) RunAutoCloseNow(w http.ResponseWriter, r *http.Request) {
	schoolID := chi.URLParam(r, "schoolID")
	var req struct {
		Slot string `json:"slot"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	v := validate.New()
	v.OneOf("slot", req.Slot, store.AutoCloseMorning, store.AutoCloseEvening)
	if !v.OK() {
		httpx.ValidationError(w, v.Errors())
		return
	}
	ctx := r.Context()
	today, err := store.SchoolToday(ctx, a.Store.Pool, schoolID)
	if err != nil {
		storeError(w, r, err, nil)
		return
	}
	n, err := a.autoClose(ctx, r, schoolID, today, req.Slot, "")
	if err != nil {
		internalError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"slot": req.Slot, "run_date": today, "trip_count": n})
}

// RunDueAutoClose runs every scheduled job whose time has come (background job,
// every minute, on every API instance; each run is claimed once).
func (a *API) RunDueAutoClose(ctx context.Context) error {
	due, err := store.DueAutoCloseJobs(ctx, a.Store.Pool)
	if err != nil {
		return err
	}
	for _, d := range due {
		n, err := a.autoClose(ctx, nil, d.SchoolID, d.Today, d.Slot, d.Time)
		if err != nil {
			slog.Error("auto-close", "err", err, "school_id", d.SchoolID, "slot", d.Slot)
			continue
		}
		if n > 0 {
			slog.Info("auto-close: trips completed", "school_id", d.SchoolID, "slot", d.Slot, "trips", n)
		}
	}
	return nil
}

// autoClose completes the open trips of one job. r is the admin's request for a
// manual run, nil for a scheduled one (at = the job's HH:MM). Returns how many
// trips it completed (0 when another instance already ran the scheduled job).
func (a *API) autoClose(ctx context.Context, r *http.Request, schoolID, date, slot, at string) (int, error) {
	manual := r != nil
	var runBy *string
	role := "system"
	reason := fmt.Sprintf("Auto-closed by the %s job (%s)", slot, at)
	if manual {
		p := auth.FromContext(ctx)
		runBy, role = &p.UserID, string(p.Role)
		reason = fmt.Sprintf("Auto-closed: %s job run by hand", slot)
	}

	var closed []string
	err := a.Store.InTx(ctx, func(q store.DBTX) error {
		runID, ok, err := store.ClaimAutoCloseRun(ctx, q, schoolID, date, slot, manual, runBy)
		if err != nil || !ok {
			return err
		}
		ids, err := store.OpenTripsToClose(ctx, q, schoolID, date, slot)
		if err != nil {
			return err
		}
		for _, id := range ids {
			t, err := store.GetTrip(ctx, q, schoolID, id)
			if err != nil {
				return err
			}
			from := t.Status
			if err := store.SetTripStatus(ctx, q, t.ID, from, models.TripCompleted, ""); err != nil {
				return err
			}
			if err := store.InsertTripHistory(ctx, q, store.TripHistoryEntry{
				TripID: t.ID, SchoolID: schoolID, From: &from, To: models.TripCompleted, ByUserID: runBy, ByRole: role, Reason: reason,
			}); err != nil {
				return err
			}
			entry := store.AuditEntry{
				SchoolID: &schoolID, Action: "trip.auto_complete", EntityType: "trip", EntityID: &t.ID,
				Before: map[string]string{"status": from}, After: map[string]string{"status": models.TripCompleted, "reason": reason},
			}
			if manual {
				err = a.audit(ctx, q, r, entry)
			} else {
				entry.ActorRole = role
				err = store.InsertAudit(ctx, q, entry)
			}
			if err != nil {
				return err
			}
			closed = append(closed, t.ID)
		}
		return store.FinishAutoCloseRun(ctx, q, runID, len(closed))
	})
	if err != nil {
		return 0, err
	}
	// After commit: live views drop the trips; route images are made as for any completed trip.
	for _, id := range closed {
		t, err := store.GetTrip(ctx, a.Store.Pool, schoolID, id)
		if err != nil {
			slog.Warn("auto-close: reload trip", "err", err, "trip_id", id)
			continue
		}
		if err := a.Live.TripStatusChanged(ctx, schoolID, id, t.Status); err != nil {
			slog.Warn("auto-close: live update", "err", err, "trip_id", id)
		}
		a.snapshotRouteLater(t)
	}
	return len(closed), nil
}
