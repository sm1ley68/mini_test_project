package main

import (
	"errors"
	"net/http"
	"sort"
	"time"
)

type visitView struct {
	Enabled         bool          `json:"enabled"`
	Today           string        `json:"today,omitempty"`
	LastDay         string        `json:"lastDay,omitempty"`
	TimeZone        string        `json:"timeZone,omitempty"`
	Range           *visitRange   `json:"range,omitempty"`
	Slots           []visitSlot   `json:"slots,omitempty"`
	Booking         *visitBooking `json:"booking,omitempty"`
	DurationMinutes int           `json:"durationMinutes,omitempty"`
	Unsupported     bool          `json:"unsupported,omitempty"`
}

func (a *App) scheduleRange(requested, preferred string) (visitView, error) {
	now := time.Now().In(a.location)
	today, last := now.Format(time.DateOnly), now.AddDate(0, 0, 29).Format(time.DateOnly)
	if requested == "" {
		requested = today
		if preferred >= today && preferred <= last {
			requested = preferred
		}
	}
	from, err := time.ParseInLocation(time.DateOnly, requested, a.location)
	if err != nil || requested < today || requested > last {
		return visitView{}, errors.New("Выберите дату в ближайшие 30 дней.")
	}
	to := from.AddDate(0, 0, 6).Format(time.DateOnly)
	return visitView{Enabled: true, Today: today, LastDay: last, TimeZone: a.location.String(),
		Range: &visitRange{From: requested, To: min(to, last)}}, nil
}

func canSchedule(lead Lead) bool {
	return lead.Service.ID == "cleaning" && lead.Status != "closed" && lead.Fields["address"].Value != "" &&
		lead.Order != nil && lead.Order.Offer != nil && !lead.Order.offerPending()
}

func workFor(estimate Estimate) visitWork {
	work := visitWork{Kind: estimate.Kind, Area: estimate.Area, Windows: estimate.Windows}
	if estimate.Oven != nil {
		work.OvenMinutes = estimate.Oven.Count * estimate.Oven.Minutes
	}
	for _, line := range estimate.Extras {
		if line.Code != "" && line.Code != ovenCode {
			work.ExtraMinutes += line.Count * line.Minutes
		}
	}
	return work
}

func validVisitSlot(slot visitSlot) bool {
	return enough(slot.ID, 1, 200) && enough(slot.Crew, 1, 120) && !slot.Start.IsZero() && slot.End.After(slot.Start)
}

func validVisitBooking(booking *visitBooking) bool {
	return booking != nil && enough(booking.ID, 1, 200) && validVisitSlot(booking.Slot)
}

func (a *App) crmUnavailable(w http.ResponseWriter, tool string) {
	a.logger.Warn("CRM MCP request failed", "tool", tool)
	problem(w, http.StatusServiceUnavailable, "CRM временно недоступна. Повторите попытку.")
}

func (a *App) loadVisit(w http.ResponseWriter, r *http.Request, leadID string) (visitResult, bool) {
	existing, err := callCRM[visitResult](r.Context(), a.crm, getBookingTool, visitLookup{OrderID: leadID})
	if err != nil || (existing.Status != "not_booked" && (existing.Status != "booked" || !validVisitBooking(existing.Booking))) {
		a.crmUnavailable(w, getBookingTool)
		return visitResult{}, false
	}
	return existing, true
}

func (a *App) estimateVisit(w http.ResponseWriter, r *http.Request) {
	lead, ok := a.publicLead(w, r)
	if !ok {
		return
	}
	if a.crm == nil {
		respond(w, http.StatusOK, visitView{})
		return
	}
	view, err := a.scheduleRange(r.URL.Query().Get("from"), lead.Fields["date"].Value)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, ok := a.loadVisit(w, r, lead.ID)
	if !ok {
		return
	}
	if existing.Status == "booked" {
		view.Booking = existing.Booking
		respond(w, http.StatusOK, view)
		return
	}
	if !canSchedule(lead) {
		respond(w, http.StatusOK, visitView{})
		return
	}
	options, err := callCRM[visitOptions](r.Context(), a.crm, listSlotsTool,
		visitSearch{Range: *view.Range, Work: workFor(lead.Order.Offer.Estimate), Address: lead.Fields["address"].Value})
	if err != nil || options.Slots == nil || len(options.Slots) > 250 {
		a.crmUnavailable(w, listSlotsTool)
		return
	}
	now := time.Now()
	for _, slot := range options.Slots {
		day := slot.Start.In(a.location).Format(time.DateOnly)
		if validVisitSlot(slot) && slot.Start.After(now) && day >= view.Range.From && day <= view.Range.To {
			view.Slots = append(view.Slots, slot)
		}
	}
	sort.SliceStable(view.Slots, func(i, j int) bool { return view.Slots[i].Start.Before(view.Slots[j].Start) })
	view.Unsupported = options.Unsupported
	view.DurationMinutes = options.DurationMinutes
	respond(w, http.StatusOK, view)
}

func (a *App) managerVisit(w http.ResponseWriter, r *http.Request) {
	lead, ok := a.managerLead(w, r)
	if !ok {
		return
	}
	if a.crm == nil {
		respond(w, http.StatusOK, visitView{})
		return
	}
	if existing, ok := a.loadVisit(w, r, lead.ID); ok {
		respond(w, http.StatusOK, visitView{Enabled: true, TimeZone: a.location.String(), Booking: existing.Booking})
	}
}

func (a *App) bookEstimateVisit(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SlotID string `json:"slotId"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !enough(input.SlotID, 1, 200) {
		problem(w, http.StatusBadRequest, "Выберите свободное время.")
		return
	}
	original, ok := a.publicLead(w, r)
	if !ok {
		return
	}
	if a.crm == nil {
		problem(w, http.StatusUnprocessableEntity, "Для этой заявки время согласует менеджер.")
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
	if !canSchedule(lead) || lead.Order.Offer.Token != r.PathValue("token") {
		problem(w, http.StatusConflict, "Смета изменилась или заявка закрыта. Обновите страницу.")
		return
	}
	offer := lead.Order.Offer
	result, err := callCRM[visitResult](ctx, a.crm, createVisitTool, visitRequest{
		OrderID: lead.ID, Number: lead.Number, Revision: offer.Revision, SlotID: input.SlotID,
		Customer: lead.Customer, Contact: lead.Contact, Address: lead.Fields["address"].Value,
		Work: workFor(offer.Estimate), Total: offer.Estimate.Total,
	})
	if err == nil {
		switch result.Status {
		case "booked":
			if validVisitBooking(result.Booking) {
				respond(w, http.StatusOK, result.Booking)
				return
			}
		case "slot_taken":
			problem(w, http.StatusConflict, "Это окно уже занято. Выберите другое время.")
			return
		case "unsupported":
			problem(w, http.StatusUnprocessableEntity, "Для этого состава работ время согласует менеджер.")
			return
		}
	}
	a.crmUnavailable(w, createVisitTool)
}

func (a *App) managerSchedule(w http.ResponseWriter, r *http.Request) {
	view, err := a.scheduleRange(r.URL.Query().Get("from"), "")
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	result := struct {
		visitView
		Entries []agendaEntry `json:"entries"`
		Loads   []crewLoad    `json:"loads,omitempty"`
	}{visitView: view, Entries: []agendaEntry{}}
	if a.crm == nil {
		result.Enabled = false
		respond(w, http.StatusOK, result)
		return
	}
	agenda, err := callCRM[agendaResult](r.Context(), a.crm, listAgendaTool, *view.Range)
	if err != nil || agenda.Entries == nil || len(agenda.Entries) > 500 {
		a.crmUnavailable(w, listAgendaTool)
		return
	}
	for _, entry := range agenda.Entries {
		day := entry.Slot.Start.In(a.location).Format(time.DateOnly)
		if validVisitSlot(entry.Slot) && day >= view.Range.From && day <= view.Range.To {
			if !uuid.MatchString(entry.OrderID) {
				entry.OrderID = ""
			}
			result.Entries = append(result.Entries, entry)
		}
	}
	sort.SliceStable(result.Entries, func(i, j int) bool { return result.Entries[i].Slot.Start.Before(result.Entries[j].Slot.Start) })
	for _, load := range agenda.Loads {
		if load.Day >= view.Range.From && load.Day <= view.Range.To && load.CapacityMinutes > 0 {
			result.Loads = append(result.Loads, load)
		}
	}
	respond(w, http.StatusOK, result)
}
