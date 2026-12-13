package main

import (
	"fmt"
	"regexp"
	"strings"
)

const ovenCode = "oven_inside"
const ovenLabel = "Мытьё духовки изнутри"

type PricingRule struct {
	Version       int64    `json:"version"`
	Code          string   `json:"code"`
	Label         string   `json:"label"`
	Aliases       []string `json:"aliases,omitempty"`
	Basis         string   `json:"basis"`
	Unit          string   `json:"unit"`
	Rate          int64    `json:"rate"`
	Minutes       int      `json:"minutes"`
	Variant       string   `json:"variant,omitempty"`
	UnknownType   string   `json:"unknownType"`
	UnknownCount  string   `json:"unknownCount"`
	MaxCount      int      `json:"maxCount"`
	AllowDeferral bool     `json:"allowDeferral"`
}

type OvenRule = PricingRule

func legacyOvenRule(version, rate int64, minutes int, unknown string) PricingRule {
	return PricingRule{Version: version, Code: ovenCode, Label: ovenLabel, Rate: rate, Minutes: minutes, Basis: "unit", Unit: "шт.",
		Variant: "household", UnknownType: unknown, UnknownCount: "ask", MaxCount: 10, AllowDeferral: true}
}

type OvenWork struct {
	Kind     string `json:"kind,omitempty"`
	Count    int    `json:"count,omitempty"`
	Evidence string `json:"evidence"`
	Deferral string `json:"deferral,omitempty"`
}

type ExtraLine struct {
	Code     string `json:"code,omitempty"`
	Label    string `json:"label,omitempty"`
	Unit     string `json:"unit,omitempty"`
	Count    int    `json:"count"`
	Rate     int64  `json:"rate"`
	Minutes  int    `json:"minutes"`
	Version  int64  `json:"version"`
	Optional bool   `json:"optional,omitempty"`
}
type OvenLine = ExtraLine

func (line *ExtraLine) count() int {
	if line == nil {
		return 0
	}
	return line.Count
}

var ovenWord = regexp.MustCompile(`(?i)(?:^|[^а-яё])((?:духовк|духов[оы]й\s+шкаф)[а-яё]*)(?:$|[^а-яё])`)
var ovenInside = regexp.MustCompile(`(?i)(?:духовк[а-яё]*|духов[оы]й\s+шкаф[а-яё]*)\s+(?:(?:нужно|надо|помыть|отмыть|почистить)\s+){0,2}(?:изнутри|внутри)|(?:внутри|изнутри|внутренн[а-яё]*\s+часть)\s+(?:(?:бытов|домашн|промышленн|профессиональн)[а-яё]*\s+)?(?:духовк|духов[оы]й\s+шкаф)[а-яё]*`)
var ovenHousehold = regexp.MustCompile(`(?i)бытов[а-яё]*|домашн[а-яё]*`)
var ovenIndustrial = regexp.MustCompile(`(?i)промышленн[а-яё]*|профессиональн[а-яё]*`)
var ovenNegation = regexp.MustCompile(`(?i)не (?:надо|нужно|мойте|мыть)|без (?:мойки|чистки|духов)|кроме`)
var ovenCount = regexp.MustCompile(`(?i)(?:^|[^0-9а-яё.,-])(\d+|одну|одна|один|две|два|три|четыре|пять|шесть|семь|восемь|девять|десять)\s+(?:(?:бытов|домашн|промышленн|профессиональн)[а-яё]*\s+)?(?:духов[а-яё]*|духов[а-яё]*\s+шкаф[а-яё]*)`)
var ovenSingular = regexp.MustCompile(`(?i)^(?:духовку|духовка|духовой\s+шкаф)$`)

func requestedOven(text string) *OvenWork {
	var found *OvenWork
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(".!?;\n", r) }) {
		mentions := ovenWord.FindAllStringSubmatch(clause, -1)
		if len(mentions) == 0 || !ovenInside.MatchString(clause) || ovenNegation.MatchString(clause) {
			continue
		}
		if found != nil || len(mentions) > 1 {
			return nil
		}
		found = &OvenWork{Evidence: strings.TrimSpace(clause)}
		switch {
		case ovenIndustrial.MatchString(clause):
			found.Kind = "industrial"
		case ovenHousehold.MatchString(clause):
			found.Kind = "household"
		}
		if count := ovenCount.FindStringSubmatch(clause); count != nil {
			if strings.EqualFold(count[1], "одну") || strings.EqualFold(count[1], "одна") {
				found.Count = 1
			} else {
				found.Count = countWord(strings.ToLower(count[1]))
			}
		} else if ovenSingular.MatchString(mentions[0][1]) {
			found.Count = 1
		}
	}
	return found
}

type handoffCause struct {
	Category string `json:"category"`
	Code     string `json:"code"`
	Reason   string `json:"reason"`
	Label    string `json:"label,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type cleaningDecision struct {
	Step     string
	Text     string
	Cause    *handoffCause
	Plan     BudgetPlan
	Estimate *Estimate
	Suggest  int
	Oven     *OvenLine
	Extras   []*ExtraLine
	WorkCode string
}

func decisionHandoff(category, code, reason string) cleaningDecision {
	return cleaningDecision{Step: "handoff", Text: reason, Cause: &handoffCause{Category: category, Code: code, Reason: reason}}
}

func (draft Analysis) extraWorks() []ExtraWork {
	if len(draft.Extras) > 0 || draft.Oven == nil {
		return draft.Extras
	}
	o := draft.Oven
	return []ExtraWork{{Code: ovenCode, Label: ovenLabel, Count: o.Count, Variant: o.Kind, Evidence: o.Evidence, Deferral: o.Deferral}}
}

func (draft Analysis) rulesForWork() map[string]PricingRule {
	if draft.WorkRules != nil {
		return draft.WorkRules
	}
	if rule := draft.OvenRule; rule != nil {
		return map[string]PricingRule{ovenCode: legacyOvenRule(rule.Version, rule.Rate, rule.Minutes, rule.UnknownType)}
	}
	return nil
}

func evaluateExtra(work ExtraWork, rule PricingRule, known bool) (*ExtraLine, *cleaningDecision) {
	stop := func(category, code, reason string) (*ExtraLine, *cleaningDecision) {
		decision := decisionHandoff(category, code, reason)
		decision.Cause.Label, decision.Cause.Evidence = work.Label, work.Evidence
		return nil, &decision
	}
	question := func(step, text string) (*ExtraLine, *cleaningDecision) {
		return nil, &cleaningDecision{Step: step, Text: text, WorkCode: work.Code}
	}
	if !known {
		if work.Code == "ambiguous_work" {
			return stop("manager_decision", work.Code, "Несколько правил подходят под одну фразу. Менеджеру нужно уточнить состав.")
		}
		return stop("missing_rate", work.Code, fmt.Sprintf("В прайсе нет ставки для «%s». Менеджеру нужно оценить эту работу.", work.Label))
	}
	if work.Code != ovenCode && !workMatchesRule(work, rule) {
		return stop("manager_decision", work.Code, fmt.Sprintf("Запрос на «%s» нужно сверить с условиями действующего правила.", rule.Label))
	}
	if rule.Variant != "" && work.Variant != rule.Variant {
		if work.Variant != "" {
			if work.Code == ovenCode && work.Variant == "industrial" {
				return stop("manager_decision", "oven_industrial", "Мойка промышленной духовки требует отдельной оценки менеджера.")
			}
			return stop("manager_decision", work.Code, fmt.Sprintf("Вариант работы «%s» требует оценки менеджера.", rule.Label))
		}
		if rule.UnknownType == "manager" {
			return stop("missing_data", work.Code, fmt.Sprintf("Менеджеру нужно уточнить вариант работы «%s».", rule.Label))
		}
		if work.Code == ovenCode && rule.Variant == "household" {
			return question("oven_type", "Духовка бытовая или промышленная?")
		}
		return question("extra_variant", fmt.Sprintf("Для работы «%s» подходит вариант «%s»?", rule.Label, rule.Variant))
	}
	count := work.Count
	if rule.Basis == "fixed" {
		count = 1
	}
	if count == 0 {
		if rule.UnknownCount == "manager" {
			return stop("missing_data", work.Code, fmt.Sprintf("Менеджеру нужно уточнить объём работы «%s».", rule.Label))
		}
		if work.Code == ovenCode && rule.Unit == "шт." {
			return question("oven_count", "Сколько духовок нужно помыть изнутри?")
		}
		return question("extra_count", fmt.Sprintf("Укажите количество для работы «%s» в единицах «%s».", rule.Label, rule.Unit))
	}
	if count > rule.MaxCount {
		return stop("manager_decision", work.Code, fmt.Sprintf("Объём работы «%s» превышает лимит автоматического расчёта.", rule.Label))
	}
	return &ExtraLine{Code: work.Code, Label: rule.Label, Unit: rule.Unit, Count: count, Rate: rule.Rate,
		Minutes: rule.Minutes, Version: rule.Version, Optional: rule.AllowDeferral && work.Deferral == "yes"}, nil
}

func evaluateCleaning(draft Analysis, windowResolved bool) cleaningDecision {
	if draft.Unpriced != "" {
		return decisionHandoff("manager_decision", "other_work", fmt.Sprintf("Менеджеру нужно оценить работу вне прайса «%s».", draft.Unpriced))
	}
	var extras []*ExtraLine
	rules, works := draft.rulesForWork(), draft.extraWorks()
	for _, work := range works {
		if _, known := rules[work.Code]; !known {
			_, stop := evaluateExtra(work, PricingRule{}, false)
			return *stop
		}
	}
	for _, work := range works {
		line, stop := evaluateExtra(work, rules[work.Code], true)
		if stop != nil {
			return *stop
		}
		extras = append(extras, line)
	}
	if draft.Fields["kind"].Value == "" {
		return cleaningDecision{Step: "kind", Text: "Какая уборка нужна?"}
	}
	if draft.Fields["area"].Value == "" {
		return cleaningDecision{Step: "area", Text: "Какая площадь уборки в квадратных метрах?"}
	}
	intent := OrderIntent{}
	if draft.Intent != nil {
		intent = *draft.Intent
	}
	if draft.WindowCountNeeded && intent.Windows == 0 {
		return cleaningDecision{Step: "window_count", Text: "Сколько окон нужно помыть?"}
	}
	plan := planBudget(draft.Service, draft.Fields, intent, extras...)
	if plan.Full == nil {
		return decisionHandoff("missing_rate", "cleaning_rate", "Менеджеру нужно уточнить стоимость этого вида уборки.")
	}
	estimate := plan.Full
	if plan.OverBy > 0 {
		estimate = plan.Fit
	}
	oven := findExtra(extras, ovenCode)
	if estimate != nil {
		return cleaningDecision{Step: "estimate", Estimate: estimate, Plan: plan, Oven: oven, Extras: extras}
	}
	possible := intent
	possible.RequiredWindows = 0
	if draft.WindowChoiceNeeded && !windowResolved {
		if fit := planBudget(draft.Service, draft.Fields, possible, extras...).Fit; fit != nil {
			return cleaningDecision{Step: "window_choice", Suggest: fit.Windows,
				Text: fmt.Sprintf("При вашем бюджете можем включить мойку %d шт. из %d. Все окна обязательны сейчас или часть можно отложить?", fit.Windows, intent.Windows)}
		}
	}
	var nextOptional *ExtraWork
	var allowed []*ExtraLine
	for i, line := range extras {
		work := &works[i]
		candidate := *line
		if rules[work.Code].AllowDeferral && work.Deferral == "" {
			candidate.Optional = true
			if nextOptional == nil {
				nextOptional = work
			}
		}
		allowed = append(allowed, &candidate)
	}
	if nextOptional != nil && (planBudget(draft.Service, draft.Fields, intent, allowed...).Fit != nil ||
		(draft.WindowChoiceNeeded && !windowResolved && planBudget(draft.Service, draft.Fields, possible, allowed...).Fit != nil)) {
		step := "extra_choice"
		if nextOptional.Code == ovenCode {
			step = "oven_choice"
		}
		return cleaningDecision{Step: step, WorkCode: nextOptional.Code, Text: fmt.Sprintf("Полный состав выходит за бюджет. Можно отложить работу «%s»?", nextOptional.Label)}
	}
	decision := decisionHandoff("manager_decision", "budget", fmt.Sprintf("Обязательный состав стоит %s, бюджет — %s. Менеджеру нужно согласовать цену или объём.", rublesText(plan.Full.Total), rublesText(intent.Budget)))
	decision.Oven, decision.Extras = oven, extras
	return decision
}
