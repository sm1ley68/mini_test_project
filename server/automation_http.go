package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"time"
)

type replayDecision struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
	Total  int64  `json:"total,omitempty"`
}

type replayRow struct {
	Example handoffExample `json:"example"`
	Before  replayDecision `json:"before"`
	After   replayDecision `json:"after"`
	Control bool           `json:"control,omitempty"`
}

type ruleReplay struct {
	ID            string      `json:"id"`
	Rule          int64       `json:"rule"`
	ActiveRule    int64       `json:"activeRule"`
	TariffVersion int         `json:"tariffVersion"`
	Rows          []replayRow `json:"rows"`
}

func replayCase(snapshot handoffSnapshot, tariff Service, rule *OvenRule) replayDecision {
	draft := snapshot.Draft
	draft.Service, draft.OvenRule = tariff, rule
	decision := evaluateCleaning(draft, snapshot.WindowResolved)
	switch decision.Step {
	case "estimate":
		return replayDecision{Status: "estimate", Reason: "Смету можно рассчитать по прайсу.", Total: decision.Estimate.Total}
	case "handoff":
		return replayDecision{Status: "manager", Reason: decision.Text}
	default:
		return replayDecision{Status: "question", Reason: decision.Text}
	}
}

func sampleSnapshot(service Service, text, today string) handoffSnapshot {
	draft := Analysis{Service: service, Text: text, Date: today, Mode: "rules"}
	draft.Fields = validatedCandidates(service, ruleExtraction(service, text, today), text, today, "rules")
	draft.Oven = requestedOven(text)
	describeOrderRequest(&draft)
	return handoffSnapshot{Draft: draft}
}

func (a *App) automationState(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var result struct {
		Groups []handoffGroup `json:"groups"`
		Active *OvenRule      `json:"active"`
		Draft  *OvenRule      `json:"draft"`
		Replay *ruleReplay    `json:"replay,omitempty"`
		Demo   bool           `json:"demo"`
	}
	result.Demo = a.demo
	var err error
	if result.Groups, err = a.store.handoffGroups(ctx); err != nil {
		a.storeError(w, err)
		return
	}
	service, err := a.store.service(ctx, "cleaning")
	if err != nil {
		a.storeError(w, err)
		return
	}
	result.Active, err = a.store.activeOvenRule(ctx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	result.Draft, err = readOvenRule(a.store.db.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft'"))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if result.Draft != nil {
		replay, err := readJSON[ruleReplay](a.store.db.QueryRow(ctx, `SELECT result FROM automation_replays
			WHERE rule_version=$1 AND active_version=$2 AND tariff_version=$3 ORDER BY created_at DESC LIMIT 1`,
			result.Draft.Version, ruleVersion(result.Active), service.Version))
		if err == nil {
			result.Replay = &replay
		} else if !errors.Is(err, notFound) {
			a.storeError(w, err)
			return
		}
	}
	respond(w, http.StatusOK, result)
}

func (a *App) automationExamples(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	examples, err := handoffExamples(r.Context(), a.store.db, query.Get("category"), query.Get("code"), 12)
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, examples)
}

func (a *App) saveAutomation(w http.ResponseWriter, r *http.Request) {
	var input OvenRule
	if !decode(w, r, &input) {
		return
	}
	if input.Rate < 1 || input.Rate > 10_000_000 || input.Minutes < 5 || input.Minutes > 240 {
		problem(w, http.StatusUnprocessableEntity, "Укажите ставку до 100 000 ₽ и длительность от 5 до 240 минут за штуку.")
		return
	}
	if input.UnknownType != "ask" && input.UnknownType != "manager" {
		problem(w, http.StatusUnprocessableEntity, "Выберите действие для неизвестного типа духовки.")
		return
	}
	rule, err := a.store.saveOvenDraft(r.Context(), input.Version, input)
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, rule)
}

func (a *App) checkAutomation(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version int64 `json:"version"`
	}
	if !decode(w, r, &input) {
		return
	}
	ctx := r.Context()
	tx, err := a.store.db.Begin(ctx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	service, err := lockedTariff(ctx, tx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	draft, err := readOvenRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft' AND version=$1", input.Version))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if draft == nil {
		a.storeError(w, conflict)
		return
	}
	active, err := readOvenRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='active'"))
	if err != nil {
		a.storeError(w, err)
		return
	}
	examples, err := handoffExamples(ctx, tx, "missing_rate", ovenCode, 250)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if len(examples) == 0 {
		problem(w, http.StatusUnprocessableEntity, "Нужна хотя бы одна заявка с духовкой, переданная менеджеру из-за отсутствующей ставки.")
		return
	}
	report := ruleReplay{ID: newUUID(), Rule: draft.Version, ActiveRule: ruleVersion(active), TariffVersion: service.Version}
	row := func(example handoffExample, control bool) replayRow {
		return replayRow{Example: example, Control: control, Before: replayCase(example.Snapshot, service, active),
			After: replayCase(example.Snapshot, service, draft)}
	}
	for _, example := range examples {
		report.Rows = append(report.Rows, row(example, false))
	}
	for _, text := range []string{
		"Нужна уборка после ремонта, 70 м².",
		"Нужна уборка после ремонта, 70 м². Плюс помойте бытовую духовку изнутри. Бюджет 5 тысяч.",
	} {
		snapshot := sampleSnapshot(service, text, a.today())
		report.Rows = append(report.Rows, row(handoffExample{Text: text, Snapshot: snapshot, Demo: true}, true))
	}
	if _, err := tx.Exec(ctx, "INSERT INTO automation_replays (id,rule_version,active_version,tariff_version,result) VALUES ($1,$2,$3,$4,$5)",
		report.ID, report.Rule, report.ActiveRule, report.TariffVersion, report); err != nil {
		a.storeError(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, report)
}

func (a *App) publishAutomation(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version  int64  `json:"version"`
		ReplayID string `json:"replayId"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !uuid.MatchString(input.ReplayID) {
		problem(w, http.StatusUnprocessableEntity, "Сначала проверьте черновик на прошлых заявках.")
		return
	}
	cookie, _ := r.Cookie(sessionCookie)
	digest := sha256.Sum256([]byte(cookie.Value))
	rule, err := a.store.publishOvenRule(r.Context(), input.Version, input.ReplayID, fmt.Sprintf("staff-%x", digest[:6]))
	if errors.Is(err, conflict) {
		problem(w, http.StatusConflict, "Черновик или прайс изменились. Проверьте текущую версию ещё раз.")
		return
	}
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, rule)
}

func (a *App) automationDemo(w http.ResponseWriter, r *http.Request) {
	if !a.demo {
		a.storeError(w, notFound)
		return
	}
	ctx := r.Context()
	tx, err := a.store.db.Begin(ctx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	service, err := lockedTariff(ctx, tx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	texts := []string{
		"Нужна уборка после ремонта, 70 м². Плюс помойте бытовую духовку изнутри.",
		"Генеральная уборка, площадь 55 квадратов. И ещё одна бытовая духовка изнутри. Хотелось бы уложиться в 12 тысяч.",
		"Генеральная уборка 80 м². Заодно помойте две бытовые духовки изнутри.",
		"Нужна уборка после ремонта, 60 м². Ещё духовку изнутри.",
		"Генеральная уборка, 85 м². Нужно помыть промышленную духовку изнутри.",
	}
	now := time.Now()
	for i, text := range texts {
		snapshot := sampleSnapshot(service, text, a.today())
		cause := evaluateCleaning(snapshot.Draft, false).Cause
		if cause == nil || cause.Code != ovenCode {
			a.storeError(w, errors.New("invalid oven demo snapshot"))
			return
		}
		snapshot.Cause = *cause
		id := fmt.Sprintf("ba7e449b-905b-4275-8ac1-3a65c118e%03d", i)
		lead := Lead{ID: id, Service: service, Text: text, Fields: snapshot.Draft.Fields, Date: a.today(),
			Customer: fmt.Sprintf("Пример %d · духовка", i+1), Contact: "demo@example.test", Status: "new", Mode: "rules",
			ManagerReason: cause.Reason, Oven: snapshot.Draft.Oven, Events: []Event{{At: now, Action: "submitted"}}}
		result, err := tx.Exec(ctx, "INSERT INTO leads (id,payload) VALUES ($1,$2) ON CONFLICT (id) DO NOTHING", id, lead)
		if err != nil {
			a.storeError(w, err)
			return
		}
		if result.RowsAffected() == 0 {
			continue
		}
		if err := insertHandoff(ctx, tx, id, 1, snapshot, true); err != nil {
			a.storeError(w, err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]bool{"ok": true})
}
