package main

import (
	"errors"
	"net/http"
	"time"
)

func (a *App) budget(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Intent OrderIntent       `json:"intent"`
		Values map[string]string `json:"values"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !uuid.MatchString(id) {
		a.storeError(w, notFound)
		return
	}
	if err := input.Intent.validate(); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	draft, err := a.store.analysis(r.Context(), id)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if draft.Service.ID != "cleaning" {
		problem(w, http.StatusUnprocessableEntity, "Подбор сметы доступен для клининга.")
		return
	}
	fields, err := applyValues(draft.Service, draft.Fields, input.Values, "customer", draft.Date)
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if reason := offerBlocker(draft, fields, &input.Intent); reason != "" && (draft.Unpriced != "" || draft.WindowCountNeeded) {
		problem(w, http.StatusUnprocessableEntity, reason)
		return
	}
	respond(w, http.StatusOK, planBudget(draft.Service, fields, input.Intent))
}

type estimateView struct {
	Number         int64        `json:"number"`
	Revision       int          `json:"revision"`
	Estimate       Estimate     `json:"estimate"`
	Remaining      int          `json:"remaining"`
	Budget         int64        `json:"budget"`
	Today          string       `json:"today"`
	Expires        time.Time    `json:"expires"`
	State          string       `json:"state"`
	Reminder       string       `json:"reminder,omitempty"`
	DeferredOvens  int          `json:"deferredOvens,omitempty"`
	DeferredExtras []*ExtraLine `json:"deferredExtras,omitempty"`
}

func publicEstimate(lead Lead, today string, now time.Time) estimateView {
	order, offer := lead.Order, lead.Order.Offer
	view := estimateView{Number: lead.Number, Revision: offer.Revision, Estimate: offer.Estimate,
		Remaining: offer.Requested - offer.Estimate.Windows - order.bookedWindows(),
		Budget:    offer.Budget, Today: today, Expires: offer.Created.Add(7 * 24 * time.Hour), State: "pending"}
	view.DeferredOvens = offer.RequestedOven.count() - offer.Estimate.Oven.count()
	view.DeferredExtras = deferredExtras(offer.RequestedExtras, offer.Estimate.Extras)
	if !order.offerPending() {
		view.State = "confirmed"
		if order.Deferred != nil {
			view.Reminder = order.Deferred.Reminder
		}
	} else if !now.Before(view.Expires) || lead.Status == "closed" {
		view.State = "expired"
	}
	return view
}

func (a *App) publicLead(w http.ResponseWriter, r *http.Request) (Lead, bool) {
	token := r.PathValue("token")
	if !uuid.MatchString(token) {
		a.storeError(w, notFound)
		return Lead{}, false
	}
	lead, err := a.store.leadByOffer(r.Context(), token)
	if err != nil {
		a.storeError(w, err)
		return Lead{}, false
	}
	if lead.Order == nil || lead.Order.Offer == nil {
		a.storeError(w, notFound)
		return Lead{}, false
	}
	return lead, true
}

func (a *App) estimate(w http.ResponseWriter, r *http.Request) {
	if lead, ok := a.publicLead(w, r); ok {
		respond(w, http.StatusOK, publicEstimate(lead, a.today(), time.Now()))
	}
}

func (a *App) confirmEstimate(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Reminder string `json:"reminder"`
	}
	if !decode(w, r, &input) {
		return
	}
	lead, ok := a.publicLead(w, r)
	if !ok {
		return
	}
	now, today := time.Now(), a.today()
	if !lead.Order.offerPending() {
		respond(w, http.StatusOK, publicEstimate(lead, today, now))
		return
	}
	if lead.Status == "closed" {
		problem(w, http.StatusUnprocessableEntity, "Заявка закрыта. Свяжитесь с менеджером.")
		return
	}
	if err := lead.Order.confirm(input.Reminder, today, now); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if lead.Order.Offer.Automatic && !lead.AutoConfirmed {
		withoutManager := true
		for _, event := range lead.Events {
			if event.Action != "submitted" && event.Action != "auto_estimate" {
				withoutManager = false
				break
			}
		}
		lead.AutoConfirmed = withoutManager
	}
	lead.Events = append(lead.Events, Event{At: now, Action: "estimate_confirmed"})
	updated, err := a.store.updateLead(r.Context(), lead)
	if errors.Is(err, conflict) {
		current, err := a.store.leadByOffer(r.Context(), r.PathValue("token"))
		if err == nil && current.Order != nil && !current.Order.offerPending() {
			respond(w, http.StatusOK, publicEstimate(current, today, now))
			return
		}
		a.storeError(w, conflict)
		return
	}
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, publicEstimate(updated, today, now))
}

type orderAction struct {
	Action     string       `json:"action"`
	Version    int          `json:"version"`
	Intent     *OrderIntent `json:"intent"`
	Choice     string       `json:"choice"`
	Assignment *Assignment  `json:"assignment"`
	RepeatDate string       `json:"repeatDate"`
	RepeatRate int64        `json:"repeatRate"`
}

func (a *App) managerLead(w http.ResponseWriter, r *http.Request) (Lead, bool) {
	id := r.PathValue("id")
	if !uuid.MatchString(id) {
		a.storeError(w, notFound)
		return Lead{}, false
	}
	lead, err := a.store.lead(r.Context(), id)
	if err != nil {
		a.storeError(w, err)
		return Lead{}, false
	}
	return lead, true
}

func (a *App) orderLead(w http.ResponseWriter, r *http.Request) {
	if lead, ok := a.managerLead(w, r); ok {
		respond(w, http.StatusOK, lead)
	}
}

func (a *App) managerBudget(w http.ResponseWriter, r *http.Request) {
	var intent OrderIntent
	if !decode(w, r, &intent) {
		return
	}
	lead, ok := a.managerLead(w, r)
	if !ok {
		return
	}
	if err := intent.validate(); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	var lines []*ExtraLine
	if lead.Order != nil {
		lines = extraLines(lead.Order.Extras, lead.Order.Oven)
	}
	if (lead.Oven != nil || len(lead.Extras) > 0) && len(lines) == 0 {
		problem(w, http.StatusUnprocessableEntity, "Допработы в этой заявке требуют отдельной оценки.")
		return
	}
	respond(w, http.StatusOK, planBudget(lead.Service, lead.Fields, intent, lines...))
}

func (a *App) changeOrder(w http.ResponseWriter, r *http.Request) {
	var input orderAction
	if !decode(w, r, &input) {
		return
	}
	lead, ok := a.managerLead(w, r)
	if !ok {
		return
	}
	if input.Version != lead.Version {
		a.storeError(w, conflict)
		return
	}
	if lead.Service.ID != "cleaning" || lead.Status == "closed" {
		problem(w, http.StatusUnprocessableEntity, "Откройте активную заявку на клининг.")
		return
	}
	var rate int64
	if input.Action == "book_repeat" {
		service, err := a.store.service(r.Context(), lead.Service.ID)
		if err != nil {
			a.storeError(w, err)
			return
		}
		rate = windowRate(service)
	}
	if err := applyOrderAction(&lead, input, rate, a.today(), time.Now()); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := a.store.updateLead(r.Context(), lead)
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, updated)
}

func applyOrderAction(lead *Lead, input orderAction, rate int64, today string, now time.Time) error {
	if lead.Order == nil {
		if input.Action != "publish_estimate" {
			return errors.New("Сначала создайте смету.")
		}
		lead.Order = &Order{Confirmations: []Confirmation{}}
	}
	order := lead.Order
	switch input.Action {
	case "publish_estimate":
		if input.Intent == nil {
			return errors.New("Укажите состав работ.")
		}
		if err := input.Intent.validate(); err != nil {
			return err
		}
		extras := extraLines(order.Extras, order.Oven)
		if (lead.Oven != nil || len(lead.Extras) > 0) && len(extras) == 0 {
			return errors.New("Допработы в этой заявке требуют отдельной оценки.")
		}
		estimate := chosenEstimate(planBudget(lead.Service, lead.Fields, *input.Intent, extras...), input.Choice)
		if estimate == nil {
			return errors.New("Для этого варианта пока нельзя составить смету. Проверьте площадь, вид уборки и бюджет.")
		}
		if estimate.Windows+order.bookedWindows() > input.Intent.Windows {
			return errors.New("Часть окон уже записана на повторный визит. Уточните состав новой сметы.")
		}
		revision := 1
		if order.Offer != nil {
			revision = order.Offer.Revision + 1
		}
		order.Intent, order.Selection = *input.Intent, input.Choice
		order.Offer = createOffer(revision, *estimate, *input.Intent, now)
		order.Offer.RequestedOven = order.Oven
		order.Offer.RequestedExtras = order.Extras
	case "record_assignment":
		if input.Assignment == nil {
			return errors.New("Заполните задание.")
		}
		if err := input.Assignment.validate(lead.Service); err != nil {
			return err
		}
		input.Assignment.Revision, input.Assignment.At = 0, now
		order.Assignment = input.Assignment
	case "sync_assignment":
		confirmed := order.latest()
		if confirmed == nil || order.Assignment == nil || !order.audit().AssignmentMismatch {
			return errors.New("Обновление возможно после сверки задания с подтверждённой сметой.")
		}
		// The recorded invoice is an independent source and stays available for inspection.
		order.Assignment = assignmentFrom(confirmed, order.Assignment.Invoice, now)
	case "book_repeat":
		work := order.Deferred
		if work == nil || work.Reminder == "" || work.Reminder > today || work.Booked != "" {
			return errors.New("Повторную запись можно отметить в день согласованного напоминания или позже.")
		}
		if order.offerPending() && order.Offer.Requested-order.Offer.Estimate.Windows-order.bookedWindows() < work.Windows {
			return errors.New("Уточните новую смету до записи отложенных работ.")
		}
		if input.RepeatDate == "" || input.RepeatRate != rate {
			return errors.New("Проверьте дату визита и актуальную ставку повторной заявки.")
		}
		day, ok := normalize(Field{Kind: "date"}, input.RepeatDate, today)
		if !ok {
			return errors.New("Укажите дату визита.")
		}
		work.Booked = day
		order.Bookings = append(order.Bookings, RepeatBooking{Windows: work.Windows, Day: day, Rate: rate, At: now})
	default:
		return errors.New("Действие с заказом не найдено.")
	}
	lead.Events = append(lead.Events, Event{At: now, Action: input.Action})
	return nil
}

func (a *App) repeatPreview(w http.ResponseWriter, r *http.Request) {
	lead, ok := a.managerLead(w, r)
	if !ok {
		return
	}
	if lead.Status == "closed" || lead.Order == nil || lead.Order.Deferred == nil {
		a.storeError(w, notFound)
		return
	}
	today := a.today()
	work := lead.Order.Deferred
	if work.Reminder == "" || work.Reminder > today || work.Booked != "" {
		problem(w, http.StatusUnprocessableEntity, "Предложение можно подготовить в день согласованного напоминания или позже.")
		return
	}
	service, err := a.store.service(r.Context(), lead.Service.ID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"windows": work.Windows, "rate": windowRate(service), "total": int64(work.Windows) * windowRate(service), "today": today,
	})
}

type auditRow struct {
	ID       string     `json:"id"`
	Number   int64      `json:"number"`
	Customer string     `json:"customer"`
	Audit    OrderAudit `json:"audit"`
}

func (a *App) auditOrders(w http.ResponseWriter, r *http.Request) {
	rows := []auditRow{}
	err := a.store.walkOpenOrders(r.Context(), func(lead Lead) {
		rows = append(rows, auditRow{ID: lead.ID, Number: lead.Number, Customer: lead.Customer, Audit: lead.Order.audit()})
	})
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, rows)
}
