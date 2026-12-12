package main

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

var windowMention = regexp.MustCompile(`(?i)(?:^|[^а-яё])(?:окн[аоуе]|окон|окнами|окнах)(?:$|[^а-яё])`)
var unsupportedCleaning = regexp.MustCompile(`(?i)(?:^|[^а-яё])((?:балкон|лоджи|духовк|холодильник|диван|ков[её]р|ковр|вытяжк|вывоз мусор|стен|потолк|жалюзи|штор)[а-яё]*)(?:$|[^а-яё])`)
var extraCleaning = regexp.MustCompile(`(?i)(?:а также|и ещё|и еще|плюс|дополнительно|заодно|ещё нужно|еще нужно)[^.!?\n]*`)

func describeOrderRequest(analysis *Analysis) {
	analysis.Intent = inferIntent(analysis.Text)
	if windowMention.MatchString(analysis.Text) {
		analysis.WindowCountNeeded = analysis.Intent == nil || analysis.Intent.Windows == 0
		analysis.WindowChoiceNeeded = !analysis.WindowCountNeeded &&
			analysis.Intent.RequiredWindows == analysis.Intent.Windows && !allRequired.MatchString(analysis.Text)
	}
	if match := unsupportedCleaning.FindStringSubmatch(analysis.Text); match != nil {
		analysis.Unpriced = match[1]
		return
	}
	for _, extra := range extraCleaning.FindAllString(analysis.Text, -1) {
		if !windowMention.MatchString(extra) {
			analysis.Unpriced = extra
			return
		}
	}
}

func createOffer(revision int, estimate Estimate, intent OrderIntent, now time.Time) *Offer {
	return &Offer{Token: newUUID(), Revision: revision, Estimate: estimate, Requested: intent.Windows, Budget: intent.Budget, Created: now}
}

func offerBlocker(draft Analysis, fields Fields, intent *OrderIntent) string {
	switch {
	case draft.Service.ID != "cleaning":
		return "Стоимость ремонта определит мастер после диагностики."
	case draft.Unpriced != "":
		return fmt.Sprintf("Нужно оценить работу вне прайса «%s».", draft.Unpriced)
	case draft.WindowCountNeeded && (intent == nil || intent.Windows == 0):
		return "Уточните, сколько окон нужно помыть."
	case summarize(draft.Service, fields).Quote == nil:
		return "Для сметы нужны вид уборки, площадь и ставка в прайсе."
	}
	return ""
}

func managerReason(draft Analysis, fields Fields, intent *OrderIntent) string {
	if reason := offerBlocker(draft, fields, intent); reason != "" {
		return reason
	}
	if intent != nil {
		plan := planBudget(draft.Service, fields, *intent)
		if plan.OverBy > 0 && plan.Fit == nil {
			return "Обязательные работы дороже бюджета. Нужно согласовать стоимость или состав."
		}
	}
	summary := summarize(draft.Service, fields)
	if len(summary.Missing) > 0 {
		return "Клиент оставил заявку с незаполненными параметрами."
	}
	return ""
}

func makeAutomaticOffer(lead *Lead, draft Analysis, input *OrderIntent, choice string, now time.Time) error {
	if reason := offerBlocker(draft, lead.Fields, input); reason != "" {
		return errors.New(reason)
	}
	if !lead.ReadyAtIntake {
		return errors.New("Заполните обязательные поля, чтобы согласовать смету онлайн.")
	}
	if draft.Intent != nil && input == nil {
		return errors.New("Проверьте параметры бюджета и мойки окон.")
	}
	intent := OrderIntent{}
	if input != nil {
		intent = *input
	}
	plan := planBudget(lead.Service, lead.Fields, intent)
	if choice == "" && plan.OverBy == 0 {
		choice = "full"
	}
	estimate := chosenEstimate(plan, choice)
	if estimate == nil || (choice == "full" && plan.OverBy > 0) {
		return errors.New("Подходящего варианта для автоматического согласования пока нет.")
	}
	if lead.Order == nil {
		lead.Order = &Order{Confirmations: []Confirmation{}}
	}
	lead.Order.Intent, lead.Order.Selection = intent, choice
	lead.Order.Offer = createOffer(1, *estimate, intent, now)
	lead.Order.Offer.Automatic = true
	lead.Events = append(lead.Events, Event{At: now, Action: "auto_estimate"})
	return nil
}
