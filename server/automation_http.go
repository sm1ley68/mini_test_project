package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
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

func replayCase(snapshot handoffSnapshot, tariff Service, rules map[string]PricingRule) replayDecision {
	draft := snapshot.Draft
	draft.Service, draft.WorkRules = tariff, rules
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
	draft.Extras = collectExtraWork(text, nil, nil)
	describeOrderRequest(&draft)
	return handoffSnapshot{Draft: draft}
}

func selectedWork(code string) string {
	if code == "" {
		return ovenCode
	}
	return code
}

func editableWorkCode(code string) bool {
	switch code {
	case "cleaning", "basic_cleaning", "cleaning_rate", "windows", "window_cleaning", "other_work", "ambiguous_work":
		return false
	}
	return workCodePattern.MatchString(code)
}

func (a *App) automationState(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code := selectedWork(r.URL.Query().Get("code"))
	var result struct {
		Groups []handoffGroup `json:"groups"`
		Active *PricingRule   `json:"active"`
		Draft  *PricingRule   `json:"draft"`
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
	rules, err := activeWorkRules(ctx, a.store.db)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if rule, ok := rules[code]; ok {
		result.Active = &rule
	}
	result.Draft, err = readPricingRule(a.store.db.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft' AND work_code=$1", code))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if result.Draft != nil {
		replay, err := readJSON[ruleReplay](a.store.db.QueryRow(ctx, `SELECT result FROM automation_replays
			WHERE rule_version=$1 AND active_version=$2 AND tariff_version=$3 AND catalog_signature=$4 ORDER BY created_at DESC LIMIT 1`,
			result.Draft.Version, ruleVersion(result.Active), service.Version, catalogSignature(rules)))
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

func validatePricingRule(rule *PricingRule) error {
	if rule.Code == "" && rule.Label == "" {
		*rule = legacyOvenRule(rule.Version, rule.Rate, rule.Minutes, rule.UnknownType)
	}
	rule.Label, rule.Unit = strings.TrimSpace(rule.Label), strings.TrimSpace(rule.Unit)
	rule.Variant = workPhrase(rule.Variant)
	if rule.Code == ovenCode {
		switch {
		case ovenHousehold.MatchString(rule.Variant):
			rule.Variant = "household"
		case ovenIndustrial.MatchString(rule.Variant):
			rule.Variant = "industrial"
		}
	}
	if !editableWorkCode(rule.Code) || !enough(rule.Label, 3, 80) || !enough(rule.Unit, 1, 16) {
		return errors.New("Укажите название работы и единицу расчёта.")
	}
	if rule.Basis != "fixed" && rule.Basis != "unit" {
		return errors.New("Выберите фиксированную цену или ставку за единицу.")
	}
	if rule.Basis == "fixed" {
		rule.Unit, rule.MaxCount = "за работу", 1
	}
	if rule.Rate < 1 || rule.Rate > 10_000_000 || rule.Minutes < 5 || rule.Minutes > 240 || rule.MaxCount < 1 || rule.MaxCount > 100 {
		return errors.New("Проверьте цену, минуты и максимальное количество. Лимит количества — 100.")
	}
	for _, action := range []string{rule.UnknownType, rule.UnknownCount} {
		if action != "ask" && action != "manager" {
			return errors.New("Выберите действия для неизвестного варианта и количества.")
		}
	}
	if !enough(rule.Variant, 0, 60) || len(rule.Aliases) > 12 {
		return errors.New("Допустимо до 12 фраз распознавания и вариант до 60 символов.")
	}
	var aliases []string
	for _, phrase := range rule.Aliases {
		phrase = workPhrase(phrase)
		if !enough(phrase, 4, 120) {
			return errors.New("Фраза распознавания должна содержать от 4 до 120 символов.")
		}
		if !slices.Contains(aliases, phrase) {
			aliases = append(aliases, phrase)
		}
	}
	if rule.Code != ovenCode && len(aliases) == 0 {
		return errors.New("Укажите хотя бы одну фразу из примеров заявки, по которой можно распознать работу.")
	}
	rule.Aliases = aliases
	return nil
}

func (a *App) saveAutomation(w http.ResponseWriter, r *http.Request) {
	var input PricingRule
	if !decode(w, r, &input) {
		return
	}
	if err := validatePricingRule(&input); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	rule, err := a.store.saveWorkDraft(r.Context(), input.Version, input)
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
	draft, err := readPricingRule(tx.QueryRow(ctx, "SELECT "+ruleColumns+" FROM automation_rules WHERE status='draft' AND version=$1", input.Version))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if draft == nil {
		a.storeError(w, conflict)
		return
	}
	rules, err := activeWorkRules(ctx, tx)
	if err != nil {
		a.storeError(w, err)
		return
	}
	active := rules[draft.Code]
	next := maps.Clone(rules)
	next[draft.Code] = *draft
	examples, err := handoffExamples(ctx, tx, "missing_rate", draft.Code, 250)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if len(examples) == 0 {
		problem(w, http.StatusUnprocessableEntity, "Нужна хотя бы одна заявка по этой работе, переданная менеджеру из-за отсутствующей ставки.")
		return
	}
	report := ruleReplay{ID: newUUID(), Rule: draft.Version, ActiveRule: active.Version, TariffVersion: service.Version}
	row := func(example handoffExample, control bool) replayRow {
		return replayRow{Example: example, Control: control, Before: replayCase(example.Snapshot, service, rules),
			After: replayCase(example.Snapshot, service, next)}
	}
	for _, example := range examples {
		report.Rows = append(report.Rows, row(example, false))
	}
	for _, text := range []string{
		"Нужна уборка после ремонта, 70 м².",
		"Нужна уборка после ремонта, 70 м². Бюджет 5 тысяч.",
	} {
		snapshot := sampleSnapshot(service, text, a.today())
		report.Rows = append(report.Rows, row(handoffExample{Text: text, Snapshot: snapshot, Demo: true}, true))
	}
	if _, err := tx.Exec(ctx, "INSERT INTO automation_replays (id,rule_version,active_version,tariff_version,result,catalog_signature) VALUES ($1,$2,$3,$4,$5,$6)",
		report.ID, report.Rule, report.ActiveRule, report.TariffVersion, report, catalogSignature(rules)); err != nil {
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
	rule, err := a.store.publishWorkRule(r.Context(), input.Version, input.ReplayID, fmt.Sprintf("staff-%x", digest[:6]))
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
		"Генеральная уборка 70 м². Помойте 2 холодильника изнутри.",
		"Нужна уборка после ремонта, 55 м². Помойте холодильник изнутри.",
		"Генеральная уборка 65 м². Нужна чистка дивана.",
		"Генеральная уборка 50 м². Нужно почистить 2 дивана.",
		"Генеральная уборка 60 м². Нужно убрать балкон.",
	}
	now := time.Now()
	for i, text := range texts {
		snapshot := sampleSnapshot(service, text, a.today())
		cause := evaluateCleaning(snapshot.Draft, false).Cause
		if cause == nil || cause.Category != "missing_rate" {
			a.storeError(w, errors.New("invalid extra work demo snapshot"))
			return
		}
		snapshot.Cause = *cause
		id := fmt.Sprintf("ba7e449b-905b-4275-8ac1-3a65c118e%03d", i)
		lead := Lead{ID: id, Service: service, Text: text, Fields: snapshot.Draft.Fields, Date: a.today(),
			Customer: fmt.Sprintf("Пример %d · %s", i+1, cause.Label), Contact: "demo@example.test", Status: "new", Mode: "rules",
			ManagerReason: cause.Reason, Extras: snapshot.Draft.extraWorks(), Events: []Event{{At: now, Action: "submitted"}}}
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
