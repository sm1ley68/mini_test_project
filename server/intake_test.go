package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const testDay = "2026-12-12"

func TestLocalExtraction(t *testing.T) {
	cleaning, repair := presets()[0], presets()[1]
	cases := []struct {
		name    string
		service Service
		text    string
		missing []string
		amount  int64
	}{
		{"corrected area", cleaning, cleaning.Example, []string{"date", "address"}, 1260000},
		{"correction without unit", cleaning, "Уборка после ремонта, 50 м². Точнее, 70. На выходных.", []string{"date", "address"}, 1260000},
		{"two areas", cleaning, "Генеральная уборка, 50 м² или 70 м².", []string{"area", "date", "address"}, 0},
		{"ready cleaning", cleaning, "Генеральная уборка 60 м². Адрес: Лесная, 12. Удобно завтра.", nil, 840000},
		{"invalid date", cleaning, "Уборка после ремонта, 50 м². Адрес: Лесная, 10. Удобно 31.02.", []string{"date"}, 900000},
		{"ready repair", repair, repair.Example, nil, 0},
		{"incomplete repair", repair, "Нужно починить телевизор.", []string{"model", "symptom"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := validatedCandidates(tc.service, ruleExtraction(tc.service, tc.text, testDay), tc.text, testDay, "rules")
			summary := summarize(tc.service, fields)
			if !reflect.DeepEqual(append([]string(nil), summary.Missing...), tc.missing) {
				t.Fatalf("unexpected missing fields: %v", summary.Missing)
			}
			if tc.amount == 0 && summary.Quote != nil || tc.amount != 0 && (summary.Quote == nil || summary.Quote.Total != tc.amount) {
				t.Fatalf("unexpected quote: %+v", summary.Quote)
			}
			if strings.Contains(tc.name, "correct") && fields["area"].Previous != "50 м²" {
				t.Fatalf("original value lost: %+v", fields["area"])
			}
		})
	}
}

func TestModelEvidenceAndAmbiguity(t *testing.T) {
	service := presets()[0]
	text := "Нужна уборка после ремонта, 50 м² или 70 м², лучше на выходных."
	fields := validatedCandidates(service, []Candidate{
		{Key: "area", Value: "70", Evidence: "70 м²"},
		{Key: "address", Value: "Пушкина 10", Evidence: "Пушкина 10"},
		{Key: "date", Value: "2026-12-13", Evidence: "на выходных"},
		{Key: "kind", Value: "renovation", Evidence: "после ремонта"},
	}, text, testDay, "model")
	if len(fields) != 1 || fields["kind"].Value != "renovation" {
		t.Fatalf("accepted unsupported values: %+v", fields)
	}
}

func TestManagerTransitions(t *testing.T) {
	lead := Lead{
		Service: presets()[1], Fields: Fields{}, Date: testDay, Status: "new",
	}
	if err := updateLead(&lead, "accept", nil); err == nil {
		t.Fatal("accepted incomplete lead")
	}
	if err := updateLead(&lead, "clarify", nil); err != nil || lead.Clarifications != 1 || lead.Status != "waiting" {
		t.Fatalf("unexpected clarification: %s %d %v", lead.Status, lead.Clarifications, err)
	}
	values := map[string]string{"device": "tv", "model": "LG 42", "symptom": "Нет изображения"}
	if err := updateLead(&lead, "edit", values); err != nil || lead.Status != "new" || lead.Fields["model"].Source != "manager" {
		t.Fatalf("unexpected edit: %s %+v %v", lead.Status, lead.Fields, err)
	}
	if err := updateLead(&lead, "accept", nil); err != nil || lead.Status != "accepted" || len(lead.Events) != 3 {
		t.Fatalf("unexpected acceptance: %s %+v %v", lead.Status, lead.Events, err)
	}
}

func TestPolzaRequest(t *testing.T) {
	const model = "anthropic/claude-haiku-5.5"
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected provider request")
			w.WriteHeader(400)
			return
		}
		var payload struct {
			Model  string `json:"model"`
			Format struct {
				Type   string `json:"type"`
				Schema struct {
					Strict bool `json:"strict"`
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != model || payload.Format.Type != "json_schema" || !payload.Format.Schema.Strict {
			t.Errorf("missing configured model or schema: %+v, %v", payload, err)
		}
		io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"fields\":[{\"key\":\"area\",\"value\":\"70\",\"evidence\":\"70 м²\",\"previous\":\"50 м²\"}]}"}}]}`)
	}))
	defer provider.Close()
	p := Polza{Key: "test-key", Model: model, URL: provider.URL + "/api/v1/chat/completions", Client: provider.Client()}
	service := presets()[0]
	got, err := p.Extract(context.Background(), service, service.Example, testDay)
	if err != nil || len(got) != 1 || got[0].Previous != "50 м²" {
		t.Fatalf("provider payload: %+v, %v", got, err)
	}
}

type failingExtractor struct{ t *testing.T }

type fixedExtractor []Candidate

func (extractor fixedExtractor) Extract(context.Context, Service, string, string) ([]Candidate, error) {
	return []Candidate(extractor), nil
}

func TestModelKeepsFactsFromRules(t *testing.T) {
	app := App{
		ai:      fixedExtractor{{Key: "kind", Value: "renovation", Evidence: "строительная пыль"}},
		aiSlots: make(chan struct{}, 1),
	}
	mode, fields := app.extractFields(context.Background(), presets()[0], "В квартире строительная пыль. Площадь 70 квадратов.", testDay)
	if mode != "polza" || fields["kind"].Source != "model" || fields["area"].Value != "70" || fields["area"].Source != "rules" {
		t.Fatalf("want type from the model and area from rules, got %s, %+v", mode, fields)
	}
}

func (f failingExtractor) Extract(_ context.Context, _ Service, text, _ string) ([]Candidate, error) {
	if strings.Contains(text, "fixture@example.test") || strings.Contains(text, "70001234567") {
		f.t.Error("contact reached the model")
	}
	return nil, errors.New("provider timeout")
}

func TestProviderErrorFallsBack(t *testing.T) {
	app := App{ai: failingExtractor{t}, aiSlots: make(chan struct{}, 1), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	service := presets()[0]
	mode, fields := app.extractFields(context.Background(), service, service.Example+" fixture@example.test 70001234567", testDay)
	if mode != "fallback" || fields["area"].Value != "70" || fields["area"].Source != "rules" {
		t.Fatalf("fallback not applied: %s, %+v", mode, fields)
	}
}
