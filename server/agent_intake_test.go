package main

import (
	"strings"
	"testing"
	"time"
)

func testAgent(service Service, text string) *agentChat {
	draft := Analysis{Service: service, Text: text, Date: testDay}
	draft.Fields = validatedCandidates(service, ruleExtraction(service, text, testDay), text, testDay, "rules")
	if service.ID == "cleaning" {
		describeOrderRequest(&draft)
	}
	return &agentChat{ID: newUUID(), Draft: draft}
}

func answerAgent(t *testing.T, chat *agentChat, step, value string) {
	t.Helper()
	prompt := chat.prompt()
	if prompt.Step != step {
		t.Fatalf("want %s, got %+v", step, prompt)
	}
	if _, err := chat.answer(prompt, agentTurn{Action: "answer", Value: value}, testDay); err != nil {
		t.Fatal(err)
	}
}

func TestAgentAutomaticallyAgreesBudgetOption(t *testing.T) {
	chat := testAgent(presets()[0], "Нужна уборка после ремонта, 70 м², четыре окна. Бюджет 15 тысяч.")
	answerAgent(t, chat, "window_choice", "defer")
	answerAgent(t, chat, "date", "2026-12-14")
	answerAgent(t, chat, "address", "Лесная, 19")
	prompt := chat.prompt()
	if prompt.Step != "contact" {
		t.Fatalf("want contact, got %+v", prompt)
	}
	if _, err := chat.answer(prompt, agentTurn{Name: "Тест", Contact: "intake@example.test"}, testDay); err != nil {
		t.Fatal(err)
	}
	prompt = chat.prompt()
	if prompt.Step != "confirm" || prompt.Estimate.Total != 1430000 || prompt.Remaining != 2 || prompt.FullTotal != 1600000 {
		t.Fatalf("wrong quote: %+v", prompt)
	}
	lead, err := chat.finalize(prompt, agentTurn{Action: "confirm", Reminder: "2026-12-26"}, testDay, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !lead.AutoConfirmed || lead.Order.Assignment.Windows != 2 || lead.Order.Deferred.Reminder != "2026-12-26" {
		t.Fatalf("unconfirmed or incomplete order: %+v", lead.Order)
	}
	if chat.prompt().Step != "done" || strings.Contains(chat.prompt().Text, "забронирован") {
		t.Fatal("estimate confirmation must not reserve a time slot")
	}
}

func TestAgentEscalatesConflictWithoutVisitDetails(t *testing.T) {
	chat := testAgent(presets()[0], "Уборка после ремонта, 70 м² и четыре окна. Бюджет 15 тысяч. Все четыре окна обязательны.")
	prompt := chat.prompt()
	if prompt.Step != "contact" || !strings.Contains(prompt.ReviewReason, "16 000 ₽") || !strings.Contains(prompt.ReviewReason, "15 000 ₽") {
		t.Fatalf("unexpected handoff reason: %+v", prompt)
	}
	if _, err := chat.answer(prompt, agentTurn{Name: "Клиент", Contact: "fixture@example.test"}, testDay); err != nil {
		t.Fatal(err)
	}
	lead, err := chat.finalize(chat.prompt(), agentTurn{Action: "handoff"}, testDay, time.Now())
	if err != nil || lead.AutoConfirmed || lead.Order.Offer != nil || lead.ManagerReason == "" {
		t.Fatalf("conflict should be routed to staff without an offer: %+v %v", lead, err)
	}
}

func TestAgentCollectsRepairInputsAndEscalatesPrice(t *testing.T) {
	chat := testAgent(presets()[1], "Нужно починить телевизор.")
	answerAgent(t, chat, "model", "LG 42")
	answerAgent(t, chat, "symptom", "Нет изображения")
	prompt := chat.prompt()
	if prompt.Step != "contact" || !strings.Contains(prompt.ReviewReason, "после диагностики") {
		t.Fatalf("repair should wait for diagnostics: %+v", prompt)
	}
}
