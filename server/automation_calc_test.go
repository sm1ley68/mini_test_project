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
	draft.Extras[0].Deferral = "no"
	if got := evaluateCleaning(draft, false); got.Cause == nil || got.Cause.Code != "budget" {
		t.Fatalf("mandatory oven must stay in the budget check: %+v", got)
	}
	draft.Extras[0].Deferral = "yes"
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

func TestDiscoveredWorkUsesCatalogRule(t *testing.T) {
	const serviceText = "Генеральная уборка 50 м². Ещё обработайте паром радиаторы отопления."
	const code = "radiator_steam_cleaning"
	candidate := workCandidate{Code: code, Label: "Паровая обработка радиаторов", Evidence: "обработайте паром радиаторы отопления"}
	snapshot := sampleSnapshot(presets()[0], serviceText, testDay)
	snapshot.Draft.Extras = collectExtraWork(serviceText, []workCandidate{candidate}, nil)
	describeOrderRequest(&snapshot.Draft)
	decision := evaluateCleaning(snapshot.Draft, false)
	if decision.Cause == nil || decision.Cause.Code != code || decision.Cause.Evidence != candidate.Evidence {
		t.Fatalf("new work lost its identity: %+v", decision)
	}
	rule := PricingRule{Code: code, Label: candidate.Label, Aliases: []string{"радиаторы отопления"},
		Basis: "fixed", Rate: 100000, Minutes: 30, UnknownType: "ask", UnknownCount: "ask", Unit: "за работу"}
	if err := validatePricingRule(&rule); err != nil {
		t.Fatal(err)
	}
	snapshot.Draft.WorkRules = map[string]PricingRule{code: rule}
	decision = evaluateCleaning(snapshot.Draft, false)
	if decision.Estimate == nil || decision.Estimate.Total != 800000 || workFor(*decision.Estimate).ExtraMinutes != 30 {
		t.Fatalf("configured work missing from estimate or CRM: %+v", decision)
	}
	if jobs := collectExtraWork("Генеральная уборка. Просьба обработать паром радиаторы отопления.", nil, snapshot.Draft.WorkRules); len(jobs) != 1 || jobs[0].Code != code {
		t.Fatalf("published aliases must also work during provider fallback: %+v", jobs)
	}
	if jobs := collectExtraWork("В спальне обработайте паром радиаторы отопления — не нужно.", []workCandidate{candidate}, nil); len(jobs) != 0 {
		t.Fatalf("a negated request produced a priced extra: %+v", jobs)
	}
}
