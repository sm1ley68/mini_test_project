package main

import (
	"testing"
	"time"
)

func TestOvenIsOnlyDeferredWithExplicitConsent(t *testing.T) {
	draft := sampleSnapshot(presets()[0], "Уборка после ремонта, 70 м². Плюс бытовую духовку изнутри. Можно уложиться в 13 тысяч?", testDay).Draft
	draft.OvenRule = &OvenRule{Version: 3, Rate: 120000, Minutes: 30}
	if decision := evaluateCleaning(draft, false); decision.Step != "oven_choice" {
		t.Fatalf("want explicit consent prompt, got %+v", decision)
	}
	draft.Oven.Deferral = "no"
	if got := evaluateCleaning(draft, false); got.Cause == nil || got.Cause.Code != "budget" {
		t.Fatalf("mandatory oven must stay in the budget check: %+v", got)
	}
	draft.Oven.Deferral = "yes"
	draft.Fields["date"], draft.Fields["address"] = Value{Value: testDay}, Value{Value: "Лесная, 19"}
	chat := agentChat{Draft: draft, Contact: "test@example.test", Name: "Тест"}
	prompt := chat.prompt()
	if prompt.Step != "confirm" || prompt.DeferredOvens != 1 || prompt.Estimate.Total != 1260000 {
		t.Fatalf("incorrect portable estimate: %+v", prompt)
	}
	lead, err := chat.finalize(prompt, agentTurn{Action: "confirm"}, testDay, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if lead.Order.Deferred.Oven.count() != 1 || lead.Order.Assignment.Ovens != 0 || workFor(lead.Order.Offer.Estimate).OvenMinutes != 0 {
		t.Fatalf("deferred oven appeared in the assignment: %+v", lead.Order)
	}
}

func TestOvenClassificationIsConservative(t *testing.T) {
	scope := requestedOven("После ремонта. Помойте две бытовые духовки изнутри.")
	if scope == nil || scope.Count != 2 || scope.Kind != "household" {
		t.Fatalf("known count and type rejected: %+v", scope)
	}
	for _, text := range []string{
		"Шкафы вымыть внутри, духовку снаружи.",
		"Не нужно мыть духовку изнутри.",
		"Помойте бытовую духовку изнутри. И промышленную духовку изнутри.",
	} {
		if got := requestedOven(text); got != nil {
			t.Errorf("uncertain request was auto-priced: %q %+v", text, got)
		}
	}
}
