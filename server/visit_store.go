package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type visitDB interface {
	queryDB
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type visitRecord struct {
	Booking  *visitBooking
	Revision int
	Address  string
	Reason   string
}

type leadVisitState struct {
	Status   string        `json:"status"`
	Reason   string        `json:"reason,omitempty"`
	Booking  *visitBooking `json:"booking,omitempty"`
	TimeZone string        `json:"timeZone"`
}

func findVisit(ctx context.Context, db queryDB, id string) (visitRecord, error) {
	var visit visitRecord
	err := db.QueryRow(ctx, "SELECT booking, revision, address, reason FROM visit_states WHERE order_id=$1", id).
		Scan(&visit.Booking, &visit.Revision, &visit.Address, &visit.Reason)
	if errors.Is(err, notFound) {
		err = nil
	}
	return visit, err
}

func saveVisit(ctx context.Context, db visitDB, id string, visit visitRecord) error {
	_, err := db.Exec(ctx, `INSERT INTO visit_states (order_id, booking, revision, address, reason)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (order_id) DO UPDATE SET
		booking=EXCLUDED.booking, revision=EXCLUDED.revision, address=EXCLUDED.address, reason=EXCLUDED.reason`,
		id, visit.Booking, visit.Revision, visit.Address, visit.Reason)
	return err
}

func (a *App) queueVisitIssue(ctx context.Context, id, reason string) error {
	_, err := a.store.db.Exec(ctx, `INSERT INTO visit_states (order_id, reason) VALUES ($1, $2)
		ON CONFLICT (order_id) DO UPDATE SET reason=EXCLUDED.reason
		WHERE visit_states.booking IS NULL AND (visit_states.reason='' OR visit_states.reason=$3)`, id, reason, noSlotsReason)
	return err
}

func outdatedVisit(lead Lead, visit visitRecord) bool {
	if visit.Booking == nil || !visit.Booking.Slot.Start.After(time.Now()) || lead.Order == nil || lead.Order.latest() == nil {
		return false
	}
	return visit.Revision != lead.Order.latest().Revision || visit.Address != lead.Fields["address"].Value
}

func (a *App) setVisitState(lead *Lead, visit visitRecord) {
	if lead.Status == "closed" || lead.Order == nil || lead.Order.latest() == nil || lead.Order.offerPending() {
		return
	}
	state := &leadVisitState{Booking: visit.Booking, Reason: visit.Reason, Status: "awaiting", TimeZone: a.location.String()}
	switch {
	case visit.Reason != "":
		state.Status = "attention"
	case visit.Booking != nil && outdatedVisit(*lead, visit):
		state.Status, state.Reason = "attention", "Смета или адрес изменились. Подтвердите время заново."
	case visit.Booking != nil:
		state.Status = "booked"
	case a.crm == nil || lead.Fields["address"].Value == "":
		state.Status, state.Reason = "attention", "Согласуйте время выезда с клиентом."
	}
	lead.VisitState = state
}

func (a *App) attachVisitStates(ctx context.Context, leads []Lead) error {
	ids := make([]string, len(leads))
	for i := range leads {
		ids[i] = leads[i].ID
	}
	rows, err := a.store.db.Query(ctx, `SELECT order_id::text, booking, revision, address, reason
		FROM visit_states WHERE order_id::text = ANY($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	visits := make(map[string]visitRecord)
	for rows.Next() {
		var id string
		var visit visitRecord
		if err = rows.Scan(&id, &visit.Booking, &visit.Revision, &visit.Address, &visit.Reason); err != nil {
			return err
		}
		visits[id] = visit
	}
	for i := range leads {
		a.setVisitState(&leads[i], visits[leads[i].ID])
	}
	return rows.Err()
}

func (a *App) respondManagerLead(w http.ResponseWriter, r *http.Request, lead Lead) {
	visit, err := findVisit(r.Context(), a.store.db, lead.ID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	a.setVisitState(&lead, visit)
	respond(w, http.StatusOK, lead)
}
