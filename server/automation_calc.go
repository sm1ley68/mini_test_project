package main

import (
	"fmt"
	"regexp"
	"strings"
)

const ovenCode = "oven_inside"
const ovenLabel = "Мытьё духовки изнутри"

type OvenRule struct {
	Version     int64  `json:"version"`
	Rate        int64  `json:"rate"`
	Minutes     int    `json:"minutes"`
	UnknownType string `json:"unknownType"`
}

type OvenWork struct {
	Kind     string `json:"kind,omitempty"`
	Count    int    `json:"count,omitempty"`
	Evidence string `json:"evidence"`
	Deferral string `json:"deferral,omitempty"`
}

type OvenLine struct {
	Count    int   `json:"count"`
	Rate     int64 `json:"rate"`
	Minutes  int   `json:"minutes"`
	Version  int64 `json:"version"`
	Optional bool  `json:"optional,omitempty"`
}

func (line *OvenLine) count() int {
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
}

type cleaningDecision struct {
	Step     string
	Text     string
	Cause    *handoffCause
	Plan     BudgetPlan
	Estimate *Estimate
	Suggest  int
	Oven     *OvenLine
}

func decisionHandoff(category, code, reason string) cleaningDecision {
	return cleaningDecision{Step: "handoff", Text: reason, Cause: &handoffCause{Category: category, Code: code, Reason: reason}}
}

func evaluateCleaning(draft Analysis, windowResolved bool) cleaningDecision {
	if draft.Unpriced != "" {
		return decisionHandoff("missing_rate", "other_work", fmt.Sprintf("Менеджеру нужно оценить работу вне прайса «%s».", draft.Unpriced))
	}
	var oven *OvenLine
	if draft.Oven != nil {
		work, rule := draft.Oven, draft.OvenRule
		switch {
		case rule == nil:
			return decisionHandoff("missing_rate", ovenCode, "В прайсе нет ставки на мытьё духовки изнутри. Менеджеру нужно оценить эту работу.")
		case work.Kind == "industrial":
			return decisionHandoff("manager_decision", "oven_industrial", "Мойка промышленной духовки требует отдельной оценки менеджера.")
		case work.Kind == "" && rule.UnknownType == "manager":
			return decisionHandoff("missing_data", "oven_type", "Менеджеру нужно уточнить тип духовки.")
		case work.Kind == "":
			return cleaningDecision{Step: "oven_type", Text: "Духовка бытовая или промышленная?"}
		case work.Count == 0:
			return cleaningDecision{Step: "oven_count", Text: "Сколько духовок нужно помыть изнутри?"}
		case work.Count > 10:
			return decisionHandoff("manager_decision", "oven_quantity", "Менеджеру нужно оценить объём мойки духовок.")
		}
		oven = &OvenLine{Count: work.Count, Rate: rule.Rate, Minutes: rule.Minutes, Version: rule.Version, Optional: work.Deferral == "yes"}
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
	plan := planBudget(draft.Service, draft.Fields, intent, oven)
	if plan.Full == nil {
		return decisionHandoff("missing_rate", "cleaning_rate", "Менеджеру нужно уточнить стоимость этого вида уборки.")
	}
	estimate := plan.Full
	if plan.OverBy > 0 {
		estimate = plan.Fit
	}
	if estimate != nil {
		return cleaningDecision{Step: "estimate", Estimate: estimate, Plan: plan, Oven: oven}
	}
	possible := intent
	possible.RequiredWindows = 0
	if draft.WindowChoiceNeeded && !windowResolved {
		if fit := planBudget(draft.Service, draft.Fields, possible, oven).Fit; fit != nil {
			return cleaningDecision{Step: "window_choice", Suggest: fit.Windows,
				Text: fmt.Sprintf("При вашем бюджете можем включить мойку %d шт. из %d. Все окна обязательны сейчас или часть можно отложить?", fit.Windows, intent.Windows)}
		}
	}
	if draft.Oven != nil && draft.Oven.Deferral == "" {
		optional := *oven
		optional.Optional = true
		if planBudget(draft.Service, draft.Fields, intent, &optional).Fit != nil ||
			(draft.WindowChoiceNeeded && !windowResolved && planBudget(draft.Service, draft.Fields, possible, &optional).Fit != nil) {
			return cleaningDecision{Step: "oven_choice", Text: "Полный состав выходит за бюджет. Можно отложить мытьё духовки?"}
		}
	}
	decision := decisionHandoff("manager_decision", "budget", fmt.Sprintf("Обязательный состав стоит %s, бюджет — %s. Менеджеру нужно согласовать цену или объём.", rublesText(plan.Full.Total), rublesText(intent.Budget)))
	decision.Oven = oven
	return decision
}
