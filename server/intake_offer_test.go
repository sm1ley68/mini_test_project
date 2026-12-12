package main

import (
	"testing"
	"time"
)

func TestAutomaticOfferUsesEligibleOption(t *testing.T) {
	lead := demoOrderLead()
	fields := lead.Fields
	fields["date"] = Value{Value: "2026-12-15"}
	fields["address"] = Value{Value: "Лесная, 19"}
	lead.ReadyAtIntake = true
	now := time.Now()

	request := Analysis{Service: lead.Service, Text: "Уборка после ремонта, 70 м², четыре окна. Бюджет 15 тысяч. Два окна можем оставить на потом."}
	describeOrderRequest(&request)
	if request.Intent == nil || request.WindowChoiceNeeded {
		t.Fatalf("Unexpected draft: %+v", request)
	}
	if err := makeAutomaticOffer(&lead, request, request.Intent, "full", now); err == nil {
		t.Fatal("automatic offer exceeded the client's budget")
	}
	if err := makeAutomaticOffer(&lead, request, request.Intent, "fit", now); err != nil {
		t.Fatal(err)
	}
	if lead.Order.Offer.Estimate.Total != 1430000 || !lead.Order.Offer.Automatic || !lead.Order.offerPending() {
		t.Fatalf("Incorrect offer: %+v", lead.Order.Offer)
	}
	if err := lead.Order.confirm("", "2026-12-12", now); err != nil {
		t.Fatal(err)
	}
	if lead.Order.Assignment.Windows != 2 || lead.Order.Deferred.Windows != 2 {
		t.Fatalf("Incorrect confirmed scope: %+v", lead.Order)
	}
}

func TestAutomaticOfferAsksForUnavailableData(t *testing.T) {
	lead := demoOrderLead()
	lead.ReadyAtIntake = true
	for _, test := range []struct {
		text  string
		check func(Analysis) bool
	}{
		{"Уборка после ремонта, 70 м² и окна.", func(a Analysis) bool { return a.WindowCountNeeded }},
		{"Уборка после ремонта, 70 м². Плюс помойте балкон.", func(a Analysis) bool { return a.Unpriced != "" }},
		{"Уборка после ремонта, 70 м², четыре окна, бюджет 15 тысяч.", func(a Analysis) bool { return a.WindowChoiceNeeded }},
	} {
		draft := Analysis{Service: lead.Service, Text: test.text}
		describeOrderRequest(&draft)
		if !test.check(draft) {
			t.Fatalf("Missing blocker for %+v", draft)
		}
		if err := makeAutomaticOffer(&lead, draft, draft.Intent, "", time.Now()); err == nil {
			t.Fatalf("unguarded automatic offer: %s", test.text)
		}
	}
}
