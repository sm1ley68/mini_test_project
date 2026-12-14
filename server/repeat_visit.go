package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"sort"
	"time"
)

type repeatQuote struct {
	Windows int          `json:"windows"`
	Rate    int64        `json:"rate"`
	Total   int64        `json:"total"`
	Today   string       `json:"today"`
	Extras  []*ExtraLine `json:"extras,omitempty"`
	CRM     bool         `json:"crm"`
}

func (order *Order) activeRepeat() *RepeatBooking {
	if order == nil {
		return nil
	}
	for i := len(order.Bookings) - 1; i >= 0; i-- {
		item := &order.Bookings[i]
		if !item.Cancelled && item.Visit != nil && item.Visit.Slot.Start.After(time.Now()) {
			return item
		}
	}
	return nil
}

func repeatBlocker(lead Lead, today string) string {
	if lead.Status == "closed" || lead.Order == nil || lead.Order.latest() == nil {
		return "Для повторного визита нужен открытый согласованный заказ."
	}
	if lead.Order.activeRepeat() != nil {
		return ""
	}
	work := lead.Order.Deferred
	if work == nil || work.Reminder == "" || work.Reminder > today || work.Booked != "" {
		return "Предложение можно подготовить в день согласованного напоминания или позже."
	}
	if lead.Order.offerPending() {
		return "Сначала согласуйте текущую версию сметы."
	}
	return ""
}

func (a *App) repeatQuote(ctx context.Context, lead Lead) (repeatQuote, error) {
	if active := lead.Order.activeRepeat(); active != nil {
		return repeatQuote{Windows: active.Windows, Rate: active.Rate, Total: active.Total, Today: a.today(), Extras: active.Extras, CRM: a.crm != nil}, nil
	}
	work := lead.Order.Deferred
	service, err := a.store.service(ctx, lead.Service.ID)
	if err != nil {
		return repeatQuote{}, err
	}
	extras := work.Extras
	if work.Oven != nil && findExtra(extras, ovenCode) == nil {
		extras = append(append([]*ExtraLine(nil), extras...), work.Oven)
	}
	quote := repeatQuote{Windows: work.Windows, Rate: windowRate(service), Today: a.today(), Extras: extras, CRM: a.crm != nil}
	quote.Total = int64(quote.Windows) * quote.Rate
	for _, line := range quote.Extras {
		quote.Total += int64(line.Count) * line.Rate
	}
	return quote, nil
}

func repeatVisitID(leadID string, revision int) string {
	hash := sha256.Sum256([]byte(fmt.Sprintf("deferred:%s:%d", leadID, revision)))
	hash[6] = hash[6]&15 | 128
	hash[8] = hash[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", hash[:4], hash[4:6], hash[6:8], hash[8:10], hash[10:16])
}

func (a *App) repeatVisitSpec(ctx context.Context, lead Lead, main visitRecord) (visitRequest, repeatQuote, error) {
	quote, err := a.repeatQuote(ctx, lead)
	if err != nil {
		return visitRequest{}, quote, err
	}
	revision := lead.Order.latest().Revision
	id := repeatVisitID(lead.ID, revision)
	if active := lead.Order.activeRepeat(); active != nil {
		id, revision = active.OrderID, active.Visit.Revision
	}
	estimate := Estimate{Windows: quote.Windows, Extras: quote.Extras, Oven: findExtra(quote.Extras, ovenCode)}
	work := workFor(estimate)
	work.Repeat = true
	spec := visitRequest{
		OrderID: id, ParentOrderID: lead.ID, Revision: revision, Number: lead.Number,
		Customer: lead.Customer, Contact: lead.Contact, Address: lead.Fields["address"].Value,
		Work: work, Total: quote.Total,
	}
	if main.Booking != nil {
		spec.NotBefore = main.Booking.Slot.End.Format(time.RFC3339Nano)
	}
	return spec, quote, nil
}

func (lead *Lead) recordRepeat(orderID string, booking *visitBooking, quote repeatQuote, location *time.Location) {
	day := booking.Slot.Start.In(location).Format(time.DateOnly)
	if work := lead.Order.Deferred; work != nil {
		work.Booked = day
	}
	for i := range lead.Order.Bookings {
		item := &lead.Order.Bookings[i]
		if item.OrderID == orderID && !item.Cancelled {
			item.Visit, item.Day = booking, day
			return
		}
	}
	lead.Order.Bookings = append(lead.Order.Bookings, RepeatBooking{
		OrderID: orderID, Visit: booking, Day: day, At: time.Now(),
		Windows: quote.Windows, Rate: quote.Rate, Total: quote.Total, Extras: quote.Extras,
	})
	lead.Events = append(lead.Events, Event{At: time.Now(), Action: "book_repeat"})
}

type reminderRow struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	Customer string `json:"customer"`
	Date     string `json:"date"`
}

func (a *App) listReminders(w http.ResponseWriter, r *http.Request) {
	reminders := []reminderRow{}
	today := a.today()
	err := a.store.walkOpenOrders(r.Context(), func(lead Lead) {
		work := lead.Order.Deferred
		if work != nil && work.Reminder != "" && work.Reminder <= today && work.Booked == "" {
			reminders = append(reminders, reminderRow{ID: lead.ID, Number: lead.Number, Customer: lead.Customer, Date: work.Reminder})
		}
	})
	if err != nil {
		a.storeError(w, err)
		return
	}
	sort.SliceStable(reminders, func(i, j int) bool { return reminders[i].Date < reminders[j].Date })
	respond(w, http.StatusOK, reminders)
}
