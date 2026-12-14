package main

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"
)

const noSlotsReason = "В выбранный период не нашлось свободного времени."

func (a *App) estimateVisit(w http.ResponseWriter, r *http.Request) {
	lead, ok := a.publicLead(w, r)
	if ok {
		a.readVisit(w, r, lead, false)
	}
}

func (a *App) managerVisit(w http.ResponseWriter, r *http.Request) {
	if kind := r.PathValue("kind"); kind != "" && kind != "repeat" {
		http.NotFound(w, r)
		return
	}
	lead, ok := a.managerLead(w, r)
	if ok {
		a.readVisit(w, r, lead, r.PathValue("kind") == "repeat")
	}
}

func (a *App) bookEstimateVisit(w http.ResponseWriter, r *http.Request) {
	lead, ok := a.publicLead(w, r)
	if ok {
		a.changeVisit(w, r, lead, false)
	}
}

func (a *App) changeManagerVisit(w http.ResponseWriter, r *http.Request) {
	if kind := r.PathValue("kind"); kind != "" && kind != "repeat" {
		http.NotFound(w, r)
		return
	}
	lead, ok := a.managerLead(w, r)
	if ok {
		a.changeVisit(w, r, lead, r.PathValue("kind") == "repeat")
	}
}

func (a *App) mainVisitSpec(lead Lead) visitRequest {
	offer := lead.Order.Offer
	return visitRequest{
		OrderID: lead.ID, Number: lead.Number, Revision: offer.Revision,
		Customer: lead.Customer, Contact: lead.Contact, Address: lead.Fields["address"].Value,
		Work: workFor(offer.Estimate), Total: offer.Estimate.Total,
	}
}

func (a *App) readVisit(w http.ResponseWriter, r *http.Request, lead Lead, repeat bool) {
	ctx := r.Context()
	if a.crm == nil || lead.Status == "closed" || (!repeat && (lead.Order == nil || lead.Order.latest() == nil)) {
		respond(w, http.StatusOK, visitView{})
		return
	}
	record, err := findVisit(ctx, a.store.db, lead.ID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	var spec visitRequest
	preferred := lead.Fields["date"].Value
	if repeat {
		if reason := repeatBlocker(lead, a.today()); reason != "" {
			problem(w, http.StatusUnprocessableEntity, reason)
			return
		}
		spec, _, err = a.repeatVisitSpec(ctx, lead, record)
		if err != nil {
			a.storeError(w, err)
			return
		}
		preferred = a.today()
		if earliest, err := time.Parse(time.RFC3339Nano, spec.NotBefore); err == nil {
			preferred = max(preferred, earliest.In(a.location).Format(time.DateOnly))
		}
	} else if canSchedule(lead) {
		spec = a.mainVisitSpec(lead)
	} else {
		spec.OrderID = lead.ID
	}
	view, err := a.scheduleRange(r.URL.Query().Get("from"), preferred)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, ok := a.loadVisit(w, r, spec.OrderID)
	if !ok {
		return
	}
	view.Booking = existing.Booking
	if !repeat && !canSchedule(lead) {
		view.MoveBlocked = true
		view.Enabled = view.Booking != nil
		respond(w, http.StatusOK, view)
		return
	}
	if !repeat {
		view.Reason = record.Reason
	}
	if view.Booking != nil {
		record.Booking = view.Booking
		if record.Revision == 0 {
			record.Revision = view.Booking.Revision
		}
		view.Recheck = !repeat && outdatedVisit(lead, record)
		if !view.Booking.Slot.Start.After(time.Now()) || (!view.Recheck && r.URL.Query().Get("move") != "1") {
			respond(w, http.StatusOK, view)
			return
		}
	}
	search := visitSearch{Range: *view.Range, Work: spec.Work, Address: spec.Address}
	if view.Booking != nil {
		search.ExcludeOrderID = spec.OrderID
	}
	options, err := callCRM[visitOptions](ctx, a.crm, listSlotsTool, search)
	if err != nil || options.Slots == nil || len(options.Slots) > 250 {
		a.crmUnavailable(w, listSlotsTool)
		return
	}
	now := time.Now()
	earliest, _ := time.Parse(time.RFC3339Nano, spec.NotBefore)
	for _, slot := range options.Slots {
		day := slot.Start.In(a.location).Format(time.DateOnly)
		if validVisitSlot(slot) && slot.Start.After(now) && !slot.Start.Before(earliest) && day >= view.Range.From && day <= view.Range.To {
			view.Slots = append(view.Slots, slot)
		}
	}
	sort.SliceStable(view.Slots, func(i, j int) bool { return view.Slots[i].Start.Before(view.Slots[j].Start) })
	view.Unsupported, view.DurationMinutes = options.Unsupported, options.DurationMinutes
	if !repeat && view.Booking == nil {
		reason := ""
		if options.Unsupported {
			reason = "CRM не может подобрать бригаду для этого состава или адреса."
		} else if len(view.Slots) == 0 {
			reason = noSlotsReason
		}
		if reason != "" {
			if err = a.queueVisitIssue(ctx, lead.ID, reason); err != nil {
				a.storeError(w, err)
				return
			}
			if view.Reason == "" {
				view.Reason = reason
			}
		} else if record.Reason == noSlotsReason {
			_, err = a.store.db.Exec(ctx, "UPDATE visit_states SET reason='' WHERE order_id=$1 AND reason=$2", lead.ID, noSlotsReason)
			if err != nil {
				a.storeError(w, err)
				return
			}
			view.Reason = ""
		}
	}
	respond(w, http.StatusOK, view)
}

type changeVisitInput struct {
	Action    string `json:"action"`
	SlotID    string `json:"slotId"`
	BookingID string `json:"bookingId"`
	Total     int64  `json:"total,omitempty"`
}

func (a *App) changeVisit(w http.ResponseWriter, r *http.Request, original Lead, repeat bool) {
	var input changeVisitInput
	if !decode(w, r, &input) {
		return
	}
	if input.Action == "" {
		input.Action = "book"
	}
	switch input.Action {
	case "book", "move":
		if !enough(input.SlotID, 1, 200) {
			problem(w, http.StatusBadRequest, "Выберите свободное время.")
			return
		}
	case "cancel", "handoff":
		if repeat && input.Action == "handoff" {
			problem(w, http.StatusBadRequest, "Повторную запись согласует менеджер.")
			return
		}
	default:
		problem(w, http.StatusBadRequest, "Действие с выездом не найдено.")
		return
	}
	if (input.Action == "move" || input.Action == "cancel") && !enough(input.BookingID, 1, 200) {
		problem(w, http.StatusBadRequest, "Обновите данные записи.")
		return
	}
	ctx := r.Context()
	tx, err := a.store.db.Begin(ctx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	lead, err := readLead(tx.QueryRow(ctx, "SELECT "+leadColumns+" FROM leads WHERE id=$1 FOR UPDATE", original.ID))
	if err != nil {
		a.storeError(w, err)
		return
	}
	token := r.PathValue("token")
	if lead.Status == "closed" || (token != "" && (lead.Order == nil || lead.Order.Offer == nil || lead.Order.Offer.Token != token)) {
		problem(w, http.StatusConflict, "Смета изменилась или заявка закрыта. Обновите страницу.")
		return
	}
	record, err := findVisit(ctx, tx, lead.ID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if input.Action == "handoff" {
		if lead.Order == nil || lead.Order.latest() == nil {
			problem(w, http.StatusConflict, "Сначала согласуйте смету.")
			return
		}
		record.Reason = "Клиент попросил помочь с подбором времени."
		if err = saveVisit(ctx, tx, lead.ID, record); err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			a.storeError(w, err)
			return
		}
		respond(w, http.StatusOK, map[string]string{"reason": record.Reason})
		return
	}
	if a.crm == nil {
		problem(w, http.StatusUnprocessableEntity, "Для этой заявки время согласует менеджер.")
		return
	}
	if input.Action == "cancel" {
		id := lead.ID
		var active *RepeatBooking
		if repeat {
			active = lead.Order.activeRepeat()
			if active == nil {
				respond(w, http.StatusOK, map[string]bool{"cancelled": true})
				return
			}
			id = active.OrderID
		}
		result, err := callCRM[visitResult](ctx, a.crm, cancelVisitTool, visitCancel{OrderID: id, BookingID: input.BookingID})
		if err != nil {
			a.crmUnavailable(w, cancelVisitTool)
			return
		}
		if result.Status != "not_booked" {
			problem(w, http.StatusConflict, "Запись изменилась или выезд уже начался. Обновите расписание.")
			return
		}
		if active != nil {
			active.Cancelled = true
			if lead.Order.Deferred != nil && lead.Order.Deferred.Booked == active.Day {
				lead.Order.Deferred.Booked = ""
			}
			_, err = updateStoredLead(ctx, tx, lead)
		} else {
			err = saveVisit(ctx, tx, lead.ID, visitRecord{})
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			a.storeError(w, err)
			return
		}
		respond(w, http.StatusOK, map[string]bool{"cancelled": true})
		return
	}
	if !repeat && !canSchedule(lead) {
		problem(w, http.StatusConflict, "Сначала подтвердите смету и проверьте адрес.")
		return
	}

	var spec visitRequest
	var quote repeatQuote
	if repeat {
		if reason := repeatBlocker(lead, a.today()); reason != "" {
			problem(w, http.StatusConflict, reason)
			return
		}
		spec, quote, err = a.repeatVisitSpec(ctx, lead, record)
		if err != nil {
			a.storeError(w, err)
			return
		}
		if input.Total != quote.Total {
			problem(w, http.StatusConflict, "Цена изменилась. Подготовьте повторное предложение заново.")
			return
		}
	} else {
		spec = a.mainVisitSpec(lead)
		if input.Action == "book" && outdatedVisit(lead, record) {
			problem(w, http.StatusConflict, "Подтвердите время заново через перенос выезда.")
			return
		}
	}
	spec.SlotID, spec.BookingID = input.SlotID, input.BookingID
	tool := createVisitTool
	if input.Action == "move" {
		tool = moveVisitTool
	}
	result, err := callCRM[visitResult](ctx, a.crm, tool, spec)
	if err != nil {
		a.crmUnavailable(w, tool)
		return
	}
	switch result.Status {
	case "slot_taken":
		problem(w, http.StatusConflict, "Это окно уже занято. Выберите другое время.")
		return
	case "unsupported":
		problem(w, http.StatusUnprocessableEntity, "Для этого состава работ время согласует менеджер.")
		return
	case "changed":
		problem(w, http.StatusConflict, "Запись изменилась или выезд уже начался. Обновите расписание.")
		return
	}
	if result.Status != "booked" || !validVisitBooking(result.Booking) ||
		(input.Action == "move" && result.Booking.Slot.ID != spec.SlotID) {
		a.crmUnavailable(w, tool)
		return
	}
	if result.Booking.Revision != 0 && result.Booking.Revision != spec.Revision {
		problem(w, http.StatusConflict, "CRM вернула бронь по прежней смете. Обновите расписание.")
		return
	}
	if repeat {
		lead.recordRepeat(spec.OrderID, result.Booking, quote, a.location)
		_, err = updateStoredLead(ctx, tx, lead)
	} else {
		// An idempotent retry may return a previously selected slot.
		if record.Booking != nil && record.Booking.ID == result.Booking.ID && input.Action == "book" {
			if record.Address != spec.Address {
				problem(w, http.StatusConflict, "Адрес изменился. Подтвердите время заново через перенос.")
				return
			}
		}
		err = saveVisit(ctx, tx, lead.ID, visitRecord{Booking: result.Booking, Revision: spec.Revision, Address: spec.Address})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, result.Booking)
}

// A live booking must be resolved explicitly before archiving the order.
func (a *App) checkCloseVisit(ctx context.Context, db queryDB, lead Lead) error {
	if lead.Order == nil || lead.Order.latest() == nil {
		return nil
	}
	if lead.Order.activeRepeat() != nil {
		return errActiveRepeat
	}
	stored, err := findVisit(ctx, db, lead.ID)
	if err != nil {
		return err
	}
	if stored.Booking != nil && stored.Booking.Slot.Start.After(time.Now()) {
		return errActiveVisit
	}
	if a.crm == nil {
		return nil
	}
	current, err := callCRM[visitResult](ctx, a.crm, getBookingTool, visitLookup{OrderID: lead.ID})
	if err != nil {
		return err
	}
	if current.Status == "booked" && validVisitBooking(current.Booking) {
		if current.Booking.Slot.Start.After(time.Now()) {
			return errActiveVisit
		}
	} else if current.Status != "not_booked" {
		return errors.New("invalid CRM booking state")
	}
	return nil
}

var errActiveVisit = errors.New("Сначала отмените будущий выезд в панели заказа.")
var errActiveRepeat = errors.New("Сначала отмените будущий повторный выезд.")
