package main

import (
	"testing"
	"time"
)

func demoOrderLead() Lead {
	return Lead{
		Service: presets()[0],
		Fields:  Fields{"kind": {Value: "renovation"}, "area": {Value: "70"}},
		Order:   &Order{Intent: OrderIntent{Budget: 1500000, Windows: 4, RequiredWindows: 2}},
	}
}

func TestBudgetConstraints(t *testing.T) {
	lead := demoOrderLead()
	intent := inferIntent("Нужна уборка после ремонта, 70 м² и четыре окна. Бюджет до 15 000 ₽. Два окна можем оставить на потом.")
	if intent == nil || *intent != lead.Order.Intent {
		t.Fatalf("unexpected extracted constraints: %+v", intent)
	}
	for _, request := range []struct {
		windows int
		amount  int64
		fit     bool
	}{
		{2, 1430000, true},
		{3, 0, false},
		{4, 0, false},
	} {
		intent.RequiredWindows = request.windows
		plan := planBudget(lead.Service, lead.Fields, *intent)
		if plan.Full.Total != 1600000 || plan.OverBy != 100000 || (plan.Fit != nil) != request.fit {
			t.Fatalf("unexpected budget plan for %+v: %+v", request, plan)
		}
		if request.fit && (plan.Fit.Windows != 2 || plan.Fit.Total != request.amount) {
			t.Fatalf("unexpected option: %+v", plan.Fit)
		}
	}
	bare := inferIntent("Нужны четыре окна, два можем оставить на потом. Бюджет до 15000.")
	if bare == nil || *bare != lead.Order.Intent {
		t.Fatalf("deferred quantity without noun lost: %+v", bare)
	}
	allRequired := inferIntent("Мойка четырёх комнат и четыре окна. Два окна можем оставить на потом. Все четыре окна обязательны.")
	if allRequired == nil || allRequired.RequiredWindows != 4 {
		t.Fatalf("explicit constraints lost: %+v", allRequired)
	}
}

func TestOrderConfirmationAndAuditVersions(t *testing.T) {
	lead := demoOrderLead()
	order := lead.Order
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	const today = "2026-12-12"

	full := chosenEstimate(planBudget(lead.Service, lead.Fields, order.Intent), "full")
	if err := applyOrderAction(&lead, orderAction{Action: "record_assignment", Assignment: &Assignment{
		Kind: "renovation", Area: "70", Windows: 4, Total: full.Total, Invoice: &full.Total,
	}}, 0, today, now); err != nil {
		t.Fatal(err)
	}
	if result := order.audit(); result.Status != "review" {
		t.Fatalf("unconfirmed assignment treated as checked: %+v", result)
	}
	if err := applyOrderAction(&lead, orderAction{Action: "publish_estimate", Intent: &order.Intent, Choice: "fit"}, 0, today, now); err != nil {
		t.Fatal(err)
	}
	if err := order.confirm(today, today, now); err != nil {
		t.Fatal(err)
	}
	if err := order.confirm("", today, now); err != nil || len(order.Confirmations) != 1 || order.Deferred.Reminder != today {
		t.Fatal("confirmation is not idempotent")
	}
	if result := order.audit(); result.Status != "mismatch" || result.WindowDelta != 2 || result.TotalDelta != 170000 || *result.InvoiceDelta != 170000 {
		t.Fatalf("incorrect audit: %+v", result)
	}

	if err := applyOrderAction(&lead, orderAction{Action: "sync_assignment"}, 0, today, now); err != nil {
		t.Fatal(err)
	}
	if result := order.audit(); result.Status != "mismatch" || result.WindowDelta != 0 || result.TotalDelta != 0 || *result.InvoiceDelta != 170000 {
		t.Fatalf("assignment sync hid invoice discrepancy: %+v", result)
	}
	if err := applyOrderAction(&lead, orderAction{Action: "publish_estimate", Intent: &order.Intent, Choice: "full"}, 0, today, now); err != nil {
		t.Fatal(err)
	}
	if order.latest().Revision != 1 {
		t.Fatal("issued estimate replaced the confirmed revision before confirmation")
	}
	if err := order.confirm("", today, now); err != nil {
		t.Fatal(err)
	}
	if result := order.audit(); result.Status != "mismatch" || result.Revision != 2 || result.WindowDelta != -2 || order.Deferred != nil {
		t.Fatalf("new confirmation did not update ground truth: %+v", result)
	}
	if err := applyOrderAction(&lead, orderAction{Action: "sync_assignment"}, 0, today, now); err != nil || order.audit().Status != "match" {
		t.Fatalf("updated assignment should match confirmed revision: %v", err)
	}
}

func TestDeferredRequiresConsentDueDateAndValidRate(t *testing.T) {
	lead := demoOrderLead()
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	const today = "2026-12-12"
	if err := applyOrderAction(&lead, orderAction{Action: "publish_estimate", Intent: &lead.Order.Intent, Choice: "fit"}, 0, today, now); err != nil {
		t.Fatal(err)
	}
	if err := lead.Order.confirm("2026-12-13", today, now); err != nil {
		t.Fatal(err)
	}
	action := orderAction{Action: "book_repeat", RepeatDate: "2026-12-15", RepeatRate: 90000}
	if err := applyOrderAction(&lead, action, 90000, today, now); err == nil {
		t.Fatal("booked before reminder was due")
	}
	if err := applyOrderAction(&lead, action, 85000, "2026-12-13", now); err == nil {
		t.Fatal("booked with a stale price")
	}
	if err := applyOrderAction(&lead, action, 90000, "2026-12-13", now); err != nil {
		t.Fatal(err)
	}
	if err := applyOrderAction(&lead, action, 90000, "2026-12-13", now); err == nil || lead.Order.bookedWindows() != 2 {
		t.Fatal("booking was duplicated")
	}
}
