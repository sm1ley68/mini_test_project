package main

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type agentMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type agentOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type agentPrompt struct {
	Step            string        `json:"step"`
	Text            string        `json:"text"`
	Options         []agentOption `json:"options,omitempty"`
	Estimate        *Estimate     `json:"estimate,omitempty"`
	Remaining       int           `json:"remaining,omitempty"`
	FullTotal       int64         `json:"fullTotal,omitempty"`
	ReviewReason    string        `json:"reviewReason,omitempty"`
	SuggestedWindow int           `json:"suggestedWindow,omitempty"`
	DeferredOvens   int           `json:"deferredOvens,omitempty"`
	DeferredExtras  []*ExtraLine  `json:"deferredExtras,omitempty"`
	WorkCode        string        `json:"-"`
	Cause           *handoffCause `json:"-"`
}

type agentChat struct {
	ID             string         `json:"id"`
	Version        int            `json:"version"`
	Draft          Analysis       `json:"draft"`
	Messages       []agentMessage `json:"messages"`
	WindowResolved bool           `json:"windowResolved"`
	Name           string         `json:"name"`
	Contact        string         `json:"contact"`
	Finished       string         `json:"finished"`
	Number         int64          `json:"number"`
	Manual         *handoffCause  `json:"manual,omitempty"`
}

type agentTurn struct {
	Version  int    `json:"version"`
	Action   string `json:"action"`
	Value    string `json:"value"`
	Name     string `json:"name"`
	Contact  string `json:"contact"`
	Reminder string `json:"reminder"`
}

type agentView struct {
	ID              string         `json:"id"`
	Version         int            `json:"version"`
	Request         string         `json:"request"`
	Messages        []agentMessage `json:"messages"`
	Prompt          agentPrompt    `json:"prompt"`
	Today           string         `json:"today"`
	DefaultReminder string         `json:"defaultReminder"`
	Number          int64          `json:"number,omitempty"`
	EstimateToken   string         `json:"estimateToken,omitempty"`
	RepeatDate      string         `json:"repeatDate,omitempty"`
}

func (chat agentChat) view(today string, order *Order) agentView {
	day, _ := time.Parse(time.DateOnly, today)
	view := agentView{ID: chat.ID, Version: chat.Version, Request: chat.Draft.Text, Messages: chat.Messages,
		Prompt: chat.prompt(), Today: today, DefaultReminder: day.AddDate(0, 0, 14).Format(time.DateOnly), Number: chat.Number}
	if chat.Finished == "confirmed" && order != nil {
		if confirmed := order.latest(); confirmed != nil {
			view.Prompt.Estimate = &confirmed.Estimate
			if order.Deferred != nil && order.Deferred.Booked == "" {
				view.Prompt.Remaining = order.Deferred.Windows
				view.Prompt.DeferredOvens = order.Deferred.Oven.count()
				view.Prompt.DeferredExtras = order.Deferred.Extras
			}
			if repeat := order.activeRepeat(); repeat != nil {
				view.RepeatDate = repeat.Day
			}
			if order.Offer != nil && order.Offer.Revision == confirmed.Revision {
				view.EstimateToken = order.Offer.Token
			}
		}
	}
	return view
}

func (chat agentChat) intent() OrderIntent {
	if chat.Draft.Intent == nil {
		return OrderIntent{}
	}
	return *chat.Draft.Intent
}

func (chat agentChat) forManager(cause *handoffCause) agentPrompt {
	if chat.Contact == "" {
		return agentPrompt{Step: "contact", Text: cause.Reason + " Оставьте контакт, чтобы менеджер мог вам ответить.", ReviewReason: cause.Reason, Cause: cause}
	}
	return agentPrompt{Step: "handoff", Text: cause.Reason + " Передать заявку менеджеру?", ReviewReason: cause.Reason, Cause: cause}
}

func (chat agentChat) prompt() agentPrompt {
	switch chat.Finished {
	case "confirmed":
		return agentPrompt{Step: "done", Text: "Смета согласована."}
	case "handoff":
		return agentPrompt{Step: "done", Text: "Заявка передана менеджеру. Он свяжется с вами по указанному контакту."}
	}
	if chat.Manual != nil {
		return chat.forManager(chat.Manual)
	}
	draft, intent := chat.Draft, chat.intent()
	if draft.Service.ID == "repair" {
		for _, field := range draft.Service.Fields {
			if !field.Required || draft.Fields[field.Key].Value != "" {
				continue
			}
			question := map[string]string{
				"device": "Какое устройство нужно отремонтировать?", "model": "Какая марка и модель устройства?",
				"symptom": "Что случилось с устройством?", "date": "На какую дату вам удобно показать устройство?",
			}[field.Key]
			return fieldPrompt(field, question)
		}
		return chat.forManager(&handoffCause{Category: "manager_decision", Code: "diagnosis", Reason: "Стоимость ремонта мастер определит после диагностики."})
	}
	decision := evaluateCleaning(draft, chat.WindowResolved)
	switch decision.Step {
	case "handoff":
		return chat.forManager(decision.Cause)
	case "kind":
		for _, field := range draft.Service.Fields {
			if field.Key == "kind" {
				return fieldPrompt(field, decision.Text)
			}
		}
	case "window_choice":
		return agentPrompt{Step: decision.Step, Text: decision.Text, SuggestedWindow: decision.Suggest,
			Options: []agentOption{{Value: "all", Label: "Все окна обязательны"}, {Value: "defer", Label: "Часть можно отложить"}}}
	case "oven_type":
		return agentPrompt{Step: decision.Step, Text: decision.Text, WorkCode: decision.WorkCode,
			Options: []agentOption{{Value: "household", Label: "Бытовая"}, {Value: "industrial", Label: "Промышленная"}}}
	case "oven_choice":
		return agentPrompt{Step: decision.Step, Text: decision.Text, WorkCode: decision.WorkCode,
			Options: []agentOption{{Value: "no", Label: "Духовка нужна сейчас"}, {Value: "yes", Label: "Духовку можно отложить"}}}
	case "extra_variant":
		return agentPrompt{Step: decision.Step, Text: decision.Text, WorkCode: decision.WorkCode,
			Options: []agentOption{{Value: "yes", Label: "Подходит"}, {Value: "no", Label: "Другой вариант"}}}
	case "extra_choice":
		return agentPrompt{Step: decision.Step, Text: decision.Text, WorkCode: decision.WorkCode,
			Options: []agentOption{{Value: "no", Label: "Нужно выполнить сейчас"}, {Value: "yes", Label: "Можно отложить"}}}
	}
	if decision.Estimate == nil {
		return agentPrompt{Step: decision.Step, Text: decision.Text, WorkCode: decision.WorkCode}
	}
	for _, field := range draft.Service.Fields {
		if !field.Required || draft.Fields[field.Key].Value != "" {
			continue
		}
		switch field.Key {
		case "date":
			return agentPrompt{Step: "date", Text: "На какую дату вам удобно запланировать уборку?"}
		case "address":
			return agentPrompt{Step: "address", Text: "На какой адрес нужна уборка?"}
		}
	}
	if chat.Contact == "" {
		return agentPrompt{Step: "contact", Text: "Как к вам обращаться? Оставьте телефон или почту для связи по заказу."}
	}
	return agentPrompt{Step: "confirm", Text: "Смета готова. Подтвердите состав работ и стоимость.",
		Estimate: decision.Estimate, Remaining: intent.Windows - decision.Estimate.Windows, FullTotal: decision.Plan.Full.Total,
		DeferredOvens:  decision.Oven.count() - decision.Estimate.Oven.count(),
		DeferredExtras: deferredExtras(decision.Extras, decision.Estimate.Extras)}
}

func fieldPrompt(field Field, question string) agentPrompt {
	prompt := agentPrompt{Step: field.Key, Text: question}
	for value, label := range field.Options {
		prompt.Options = append(prompt.Options, agentOption{Value: value, Label: label})
	}
	sort.Slice(prompt.Options, func(i, j int) bool { return prompt.Options[i].Label < prompt.Options[j].Label })
	return prompt
}

func rublesText(kopecks int64) string {
	total := strconv.FormatInt(kopecks/100, 10)
	for i := len(total) - 3; i > 0; i -= 3 {
		total = total[:i] + " " + total[i:]
	}
	if kopecks%100 > 0 {
		total += fmt.Sprintf(",%02d", kopecks%100)
	}
	return total + " ₽"
}

func validAgentField(draft *Analysis, key, value, today string) (string, error) {
	for _, field := range draft.Service.Fields {
		if field.Key == key {
			clean, ok := normalize(field, value, today)
			if !ok || clean == "" {
				return "", fmt.Errorf("Проверьте поле «%s».", field.Label)
			}
			fields, err := applyValues(draft.Service, draft.Fields, map[string]string{key: clean}, "customer", today)
			if err != nil {
				return "", err
			}
			draft.Fields = fields
			if label, found := field.Options[clean]; found {
				return label, nil
			}
			return clean, nil
		}
	}
	return "", errors.New("Такого поля в заявке нет.")
}

func (chat *agentChat) answer(prompt agentPrompt, input agentTurn, today string) (string, error) {
	value := strings.TrimSpace(input.Value)
	switch prompt.Step {
	case "kind", "area", "date", "address", "device", "model", "symptom":
		return validAgentField(&chat.Draft, prompt.Step, value, today)
	case "window_count":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 30 {
			return "", errors.New("Укажите количество окон от 0 до 30.")
		}
		intent := chat.intent()
		intent.Windows, intent.RequiredWindows = n, n
		chat.Draft.Intent = &intent
		chat.Draft.WindowCountNeeded = false
		chat.Draft.WindowChoiceNeeded = n > 0
		return fmt.Sprintf("Окон нужно помыть: %d.", n), nil
	case "oven_type", "extra_variant", "oven_count", "extra_count", "oven_choice", "extra_choice":
		return chat.answerWork(prompt, value)
	case "window_choice":
		intent := chat.intent()
		switch value {
		case "all":
			intent.RequiredWindows = intent.Windows
			chat.WindowResolved = true
			chat.Draft.Intent = &intent
			return "Все окна обязательны.", nil
		case "defer":
			intent.RequiredWindows = prompt.SuggestedWindow
			chat.WindowResolved = true
			chat.Draft.Intent = &intent
			return "Часть окон можно отложить.", nil
		default:
			return "", errors.New("Выберите, можно ли отложить часть окон.")
		}
	case "contact":
		name, contact := strings.TrimSpace(input.Name), strings.TrimSpace(input.Contact)
		if !enough(name, 2, 80) || !validContact(contact) {
			return "", errors.New("Проверьте имя и укажите телефон или email.")
		}
		chat.Name, chat.Contact = name, contact
		return "Контакт для заявки добавлен.", nil
	default:
		return "", errors.New("Выберите действие под сообщением.")
	}
}

func (chat *agentChat) answerWork(prompt agentPrompt, value string) (string, error) {
	works := chat.Draft.extraWorks()
	for i := range works {
		work := &works[i]
		if work.Code != prompt.WorkCode {
			continue
		}
		var reply string
		switch prompt.Step {
		case "oven_type":
			if value == "household" {
				work.Variant, reply = value, "Бытовая духовка."
			}
			if value == "industrial" {
				work.Variant, reply = value, "Промышленная духовка."
			}
		case "extra_variant":
			if value == "yes" {
				work.Variant, reply = chat.Draft.rulesForWork()[work.Code].Variant, "Подходит."
			}
			if value == "no" {
				work.Variant, reply = "other", "Другой вариант."
			}
		case "oven_count", "extra_count":
			count, err := strconv.Atoi(value)
			if err != nil || count < 1 || count > 100 {
				return "", errors.New("Укажите целое количество от 1 до 100.")
			}
			work.Count, reply = count, fmt.Sprintf("Количество: %d.", count)
		case "oven_choice", "extra_choice":
			if value == "yes" {
				work.Deferral, reply = value, "Эту работу можно отложить."
			}
			if value == "no" {
				work.Deferral, reply = value, "Работу нужно выполнить сейчас."
			}
		}
		if reply != "" {
			chat.Draft.Extras = works
			return reply, nil
		}
	}
	return "", errors.New("Проверьте ответ по допработе.")
}

func (chat *agentChat) addTurn(prompt, userText string) {
	chat.Messages = append(chat.Messages, agentMessage{Role: "agent", Text: prompt}, agentMessage{Role: "client", Text: userText})
	if len(chat.Messages) > 31 {
		chat.Messages = append([]agentMessage{chat.Messages[0]}, chat.Messages[len(chat.Messages)-30:]...)
	}
}

func (chat *agentChat) finalize(prompt agentPrompt, input agentTurn, today string, now time.Time) (*Lead, error) {
	draft := chat.Draft
	lead := &Lead{ID: chat.ID, Service: draft.Service, Text: draft.Text, Fields: draft.Fields,
		Customer: chat.Name, Contact: chat.Contact, Status: "new", Date: draft.Date, Mode: draft.Mode,
		Oven: draft.Oven, Extras: draft.extraWorks(),
		ReadyAtIntake: summarize(draft.Service, draft.Fields).Ready, Events: []Event{{At: now, Action: "submitted"}},
	}
	if input.Action == "handoff" && prompt.Step == "handoff" {
		lead.ManagerReason = prompt.ReviewReason
		var decision cleaningDecision
		if len(draft.extraWorks()) > 0 {
			decision = evaluateCleaning(draft, chat.WindowResolved)
		}
		if draft.Intent != nil || len(decision.Extras) > 0 {
			lead.Order = &Order{Intent: chat.intent(), Confirmations: []Confirmation{}, Oven: decision.Oven, Extras: decision.Extras}
		}
		chat.Finished = "handoff"
		chat.addTurn(prompt.Text, "Передать менеджеру.")
		return lead, nil
	}
	if input.Action != "confirm" || prompt.Step != "confirm" || prompt.Estimate == nil {
		return nil, errors.New("Сначала завершите уточнение заявки.")
	}
	intent := chat.intent()
	choice := "full"
	if prompt.Estimate.Windows < intent.Windows || prompt.DeferredOvens > 0 || len(prompt.DeferredExtras) > 0 {
		choice = "fit"
	}
	if err := makeAutomaticOffer(lead, draft, &intent, choice, now); err != nil {
		return nil, err
	}
	if err := lead.Order.confirm(input.Reminder, today, now); err != nil {
		return nil, err
	}
	lead.AutoConfirmed = true
	lead.Events = append(lead.Events, Event{At: now, Action: "estimate_confirmed"})
	chat.Finished = "confirmed"
	chat.addTurn(prompt.Text, "Подтвердить смету.")
	return lead, nil
}

func (a *App) agentDraft(r *http.Request, service Service, text string, rules map[string]PricingRule) Analysis {
	if service.ID == "cleaning" && rules == nil {
		rules = map[string]PricingRule{}
	}
	draft := Analysis{Service: service, Text: text, Date: a.today(), WorkRules: rules}
	var candidates []workCandidate
	draft.Mode, draft.Fields, candidates = a.extractIntake(r.Context(), service, text, draft.Date, rules)
	if service.ID == "cleaning" {
		draft.Extras = collectExtraWork(text, candidates, rules)
		describeOrderRequest(&draft)
	}
	return draft
}

func (a *App) startAgentChat(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Text      string `json:"text"`
		ServiceID string `json:"serviceId"`
	}
	if !decode(w, r, &input) {
		return
	}
	text := strings.TrimSpace(input.Text)
	if !enough(text, 4, 2400) {
		problem(w, http.StatusBadRequest, "Опишите задачу в 4–2400 символах.")
		return
	}
	if !a.analysisLimit.allow(r, 24) {
		problem(w, http.StatusTooManyRequests, "Слишком много попыток. Попробуйте через минуту.")
		return
	}
	serviceID := input.ServiceID
	if serviceID == "" {
		serviceID = "cleaning"
	}
	catalog, err := a.store.intakeCatalog(r.Context(), serviceID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	draft := a.agentDraft(r, catalog.Service, text, catalog.Rules)
	chat := agentChat{ID: newUUID(), Version: 1, Draft: draft,
		Messages: []agentMessage{{Role: "client", Text: text}}}
	if err := a.store.createAgentChat(r.Context(), chat); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusCreated, chat.view(a.today(), nil))
}

func (a *App) loadAgentChat(w http.ResponseWriter, r *http.Request) (agentChat, bool) {
	id := r.PathValue("id")
	if !uuid.MatchString(id) {
		a.storeError(w, notFound)
		return agentChat{}, false
	}
	chat, err := a.store.agentChat(r.Context(), id)
	if err != nil {
		a.storeError(w, err)
		return agentChat{}, false
	}
	return chat, true
}

func (a *App) getAgentChat(w http.ResponseWriter, r *http.Request) {
	chat, ok := a.loadAgentChat(w, r)
	if !ok {
		return
	}
	var order *Order
	if chat.Finished == "confirmed" {
		lead, err := a.store.lead(r.Context(), chat.ID)
		if err != nil {
			a.storeError(w, err)
			return
		}
		order = lead.Order
	}
	respond(w, http.StatusOK, chat.view(a.today(), order))
}

func (a *App) advanceAgentChat(w http.ResponseWriter, r *http.Request) {
	var input agentTurn
	if !decode(w, r, &input) {
		return
	}
	chat, ok := a.loadAgentChat(w, r)
	if !ok {
		return
	}
	today := a.today()
	if chat.Version != input.Version {
		a.storeError(w, conflict)
		return
	}
	if chat.Finished != "" {
		problem(w, http.StatusUnprocessableEntity, "Этот диалог завершён. Начните новый запрос.")
		return
	}
	prompt := chat.prompt()
	var lead *Lead
	var err error
	switch input.Action {
	case "revise":
		text := strings.TrimSpace(input.Value)
		if !enough(text, 4, 2400) {
			problem(w, http.StatusBadRequest, "Опишите изменения в запросе.")
			return
		}
		if !a.analysisLimit.allow(r, 24) {
			problem(w, http.StatusTooManyRequests, "Слишком много попыток. Попробуйте через минуту.")
			return
		}
		revised := a.agentDraft(r, chat.Draft.Service, text, chat.Draft.rulesForWork())
		for key, previous := range chat.Draft.Fields {
			if previous.Source == "customer" && revised.Fields[key].Value == "" {
				revised.Fields[key] = previous
			}
		}
		chat.Draft = revised
		chat.WindowResolved = false
		chat.Manual = nil
		chat.addTurn("Изменение запроса.", text)
	case "answer":
		var answer string
		answer, err = chat.answer(prompt, input, today)
		if err == nil {
			chat.addTurn(prompt.Text, answer)
		}
	case "confirm", "handoff":
		lead, err = chat.finalize(prompt, input, today, time.Now())
	case "manual_help":
		field := manualDataField[prompt.Step]
		if field == "" {
			err = errors.New("На этом шаге заявка уже готова к расчёту или передаче.")
			break
		}
		chat.Manual = &handoffCause{Category: "missing_data", Code: prompt.Step, Reason: "Нужно уточнить " + field + "."}
		for _, work := range chat.Draft.extraWorks() {
			if work.Code == prompt.WorkCode {
				chat.Manual.Code, chat.Manual.Label, chat.Manual.Evidence = work.Code, work.Label, work.Evidence
			}
		}
		chat.addTurn(prompt.Text, "Нужна помощь менеджера.")
	default:
		err = errors.New("Выберите действие в диалоге.")
	}
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err = a.store.updateAgentChat(r.Context(), &chat, lead, prompt.Cause); err != nil {
		a.storeError(w, err)
		return
	}
	var order *Order
	if lead != nil {
		order = lead.Order
	}
	respond(w, http.StatusOK, chat.view(today, order))
}

var manualDataField = map[string]string{
	"kind": "вид уборки", "area": "площадь уборки", "date": "желаемую дату", "address": "адрес",
	"window_count": "число окон", "oven_type": "тип духовки", "oven_count": "число духовок",
	"extra_count": "объём допработы", "extra_variant": "вариант допработы",
}
