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

func (chat agentChat) forManager(reason string) agentPrompt {
	if chat.Contact == "" {
		return agentPrompt{Step: "contact", Text: reason + " Оставьте контакт, чтобы менеджер мог вам ответить.", ReviewReason: reason}
	}
	return agentPrompt{Step: "handoff", Text: reason + " Передать заявку менеджеру?", ReviewReason: reason}
}

func (chat agentChat) prompt() agentPrompt {
	switch chat.Finished {
	case "confirmed":
		return agentPrompt{Step: "done", Text: "Смета согласована."}
	case "handoff":
		return agentPrompt{Step: "done", Text: "Заявка передана менеджеру. Он свяжется с вами по указанному контакту."}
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
		return chat.forManager("Стоимость ремонта мастер определит после диагностики.")
	}
	if draft.Unpriced != "" {
		return chat.forManager(fmt.Sprintf("Менеджеру нужно оценить работу вне прайса «%s».", draft.Unpriced))
	}
	if draft.Fields["kind"].Value == "" {
		for _, field := range draft.Service.Fields {
			if field.Key == "kind" {
				return fieldPrompt(field, "Какая уборка нужна?")
			}
		}
	}
	if draft.Fields["area"].Value == "" {
		return agentPrompt{Step: "area", Text: "Какая площадь уборки в квадратных метрах?"}
	}
	if draft.WindowCountNeeded && intent.Windows == 0 && !chat.WindowResolved {
		return agentPrompt{Step: "window_count", Text: "Сколько окон нужно помыть?"}
	}
	plan := planBudget(draft.Service, draft.Fields, intent)
	if plan.Full == nil {
		return chat.forManager("Менеджеру нужно уточнить стоимость этого вида уборки.")
	}
	estimate := plan.Full
	if plan.OverBy > 0 {
		estimate = plan.Fit
	}
	if estimate == nil {
		possible := intent
		possible.RequiredWindows = 0
		fit := planBudget(draft.Service, draft.Fields, possible).Fit
		if draft.WindowChoiceNeeded && !chat.WindowResolved && fit != nil {
			return agentPrompt{Step: "window_choice", SuggestedWindow: fit.Windows,
				Text:    fmt.Sprintf("При вашем бюджете можем включить мойку %d шт. из %d. Все окна обязательны сейчас или часть можно отложить?", fit.Windows, intent.Windows),
				Options: []agentOption{{Value: "all", Label: "Все окна обязательны"}, {Value: "defer", Label: "Часть можно отложить"}}}
		}
		return chat.forManager(fmt.Sprintf("Обязательный состав стоит %s, бюджет — %s. Менеджеру нужно согласовать цену или объём.", rublesText(plan.Full.Total), rublesText(intent.Budget)))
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
		Estimate: estimate, Remaining: intent.Windows - estimate.Windows, FullTotal: plan.Full.Total}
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
		ReadyAtIntake: summarize(draft.Service, draft.Fields).Ready, Events: []Event{{At: now, Action: "submitted"}},
	}
	if input.Action == "handoff" && prompt.Step == "handoff" {
		lead.ManagerReason = prompt.ReviewReason
		if draft.Intent != nil {
			lead.Order = &Order{Intent: chat.intent(), Confirmations: []Confirmation{}}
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
	if prompt.Estimate.Windows < intent.Windows {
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

func (a *App) agentDraft(r *http.Request, service Service, text string) Analysis {
	draft := Analysis{Service: service, Text: text, Date: a.today()}
	draft.Mode, draft.Fields = a.extractFields(r.Context(), service, text, draft.Date)
	if service.ID == "cleaning" {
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
	service, err := a.store.service(r.Context(), serviceID)
	if err != nil {
		a.storeError(w, err)
		return
	}
	chat := agentChat{ID: newUUID(), Version: 1, Draft: a.agentDraft(r, service, text),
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
		revised := a.agentDraft(r, chat.Draft.Service, text)
		for key, previous := range chat.Draft.Fields {
			if previous.Source == "customer" && revised.Fields[key].Value == "" {
				revised.Fields[key] = previous
			}
		}
		chat.Draft = revised
		chat.WindowResolved = false
		chat.addTurn("Изменение запроса.", text)
	case "answer":
		var answer string
		answer, err = chat.answer(prompt, input, today)
		if err == nil {
			chat.addTurn(prompt.Text, answer)
		}
	case "confirm", "handoff":
		lead, err = chat.finalize(prompt, input, today, time.Now())
	default:
		err = errors.New("Выберите действие в диалоге.")
	}
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err = a.store.updateAgentChat(r.Context(), &chat, lead); err != nil {
		a.storeError(w, err)
		return
	}
	var order *Order
	if lead != nil {
		order = lead.Order
	}
	respond(w, http.StatusOK, chat.view(today, order))
}
