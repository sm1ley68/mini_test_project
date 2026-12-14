package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Field struct {
	Key      string            `json:"key"`
	Label    string            `json:"label"`
	Kind     string            `json:"kind"`
	Required bool              `json:"required"`
	Options  map[string]string `json:"options,omitempty"`
}

type Service struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Example     string           `json:"example"`
	Policy      string           `json:"policy"`
	Version     int              `json:"version"`
	Fields      []Field          `json:"fields"`
	Rates       map[string]int64 `json:"rates"`
	WindowRate  int64            `json:"windowRate,omitempty"`
}

func presets() []Service {
	return []Service{
		{
			ID: "cleaning", Name: "Уборка квартир", Description: "Узнайте предварительную стоимость и согласуйте визит с менеджером.",
			Example: "Нужна уборка после ремонта, квартира 50 м². Точнее, 70 м². Лучше на выходных.",
			Policy:  "area", Version: 1, Rates: map[string]int64{"renovation": 18000, "deep": 14000, "routine": 10000},
			Fields: []Field{
				{Key: "kind", Label: "Вид уборки", Kind: "select", Required: true, Options: map[string]string{"renovation": "После ремонта", "deep": "Генеральная", "routine": "Поддерживающая"}},
				{Key: "area", Label: "Площадь, м²", Kind: "number", Required: true},
				{Key: "date", Label: "Дата визита", Kind: "date", Required: true},
				{Key: "address", Label: "Адрес", Kind: "text", Required: true},
			},
		},
		{
			ID: "repair", Name: "Ремонт техники", Description: "Опишите поломку. Мастер получит модель и симптомы в одной карточке.",
			Example: "Ноутбук не включается после обновления. Модель Lenovo ThinkPad T480.",
			Policy:  "diagnosis", Version: 1, Rates: map[string]int64{},
			Fields: []Field{
				{Key: "device", Label: "Устройство", Kind: "select", Required: true, Options: map[string]string{"laptop": "Ноутбук", "washer": "Стиральная машина", "tv": "Телевизор", "phone": "Телефон", "other": "Другое"}},
				{Key: "model", Label: "Марка и модель", Kind: "text", Required: true},
				{Key: "symptom", Label: "Что случилось", Kind: "text", Required: true},
				{Key: "date", Label: "Дата визита", Kind: "date"},
			},
		},
	}
}

type Value struct {
	Value    string `json:"value"`
	Source   string `json:"source"`
	Evidence string `json:"evidence,omitempty"`
	Previous string `json:"previous,omitempty"`
}

type Fields map[string]Value

type Quote struct {
	Area  string `json:"area"`
	Rate  int64  `json:"rate"`
	Total int64  `json:"total"`
}

type Summary struct {
	Missing []string `json:"missing"`
	Ready   bool     `json:"ready"`
	Quote   *Quote   `json:"quote"`
}

type Analysis struct {
	ID                 string                 `json:"id"`
	Service            Service                `json:"service"`
	Text               string                 `json:"text"`
	Fields             Fields                 `json:"fields"`
	Mode               string                 `json:"mode"`
	Date               string                 `json:"date"`
	Intent             *OrderIntent           `json:"intent,omitempty"`
	WindowChoiceNeeded bool                   `json:"windowChoiceNeeded,omitempty"`
	WindowCountNeeded  bool                   `json:"windowCountNeeded,omitempty"`
	Unpriced           string                 `json:"unpriced,omitempty"`
	Oven               *OvenWork              `json:"oven,omitempty"`
	OvenRule           *OvenRule              `json:"ovenRule,omitempty"`
	Extras             []ExtraWork            `json:"extras,omitempty"`
	WorkRules          map[string]PricingRule `json:"workRules,omitempty"`
}

type Event struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
}

type Lead struct {
	ID             string          `json:"id"`
	Number         int64           `json:"number"`
	Service        Service         `json:"service"`
	Text           string          `json:"text"`
	Fields         Fields          `json:"fields"`
	Customer       string          `json:"customer"`
	Contact        string          `json:"contact"`
	Status         string          `json:"status"`
	Version        int             `json:"version"`
	Date           string          `json:"date"`
	Created        time.Time       `json:"created"`
	Mode           string          `json:"mode"`
	ReadyAtIntake  bool            `json:"readyAtIntake"`
	Clarifications int             `json:"clarifications"`
	Events         []Event         `json:"events"`
	Summary        Summary         `json:"summary"`
	Order          *Order          `json:"order,omitempty"`
	OrderCheck     *OrderAudit     `json:"orderCheck,omitempty"`
	OrderPlan      *BudgetPlan     `json:"orderPlan,omitempty"`
	ManagerReason  string          `json:"managerReason,omitempty"`
	Oven           *OvenWork       `json:"oven,omitempty"`
	Extras         []ExtraWork     `json:"extras,omitempty"`
	AutoConfirmed  bool            `json:"autoConfirmed,omitempty"`
	VisitState     *leadVisitState `json:"visitState,omitempty"`
}

var areaPattern = regexp.MustCompile(`^[0-9]+([.,][0-9]{1,2})?$`)
var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
var phonePattern = regexp.MustCompile(`^\+?[0-9() -]+$`)
var dayPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func enough(value string, min, max int) bool {
	length := utf8.RuneCountInString(value)
	return length >= min && length <= max
}

func validContact(value string) bool {
	if !enough(value, 5, 120) {
		return false
	}
	if emailPattern.MatchString(value) {
		return true
	}
	n := 0
	for _, c := range value {
		if c >= '0' && c <= '9' {
			n++
		}
	}
	return phonePattern.MatchString(value) && n >= 7 && n <= 16
}

func areaHundredths(value string) (int64, bool) {
	if !areaPattern.MatchString(value) {
		return 0, false
	}
	whole, frac, _ := strings.Cut(strings.ReplaceAll(value, ",", "."), ".")
	fixed, err := strconv.ParseInt(whole+(frac + "00")[:2], 10, 64)
	return fixed, err == nil && fixed >= 100 && fixed <= 100000
}

func normalize(f Field, value, date string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	switch f.Kind {
	case "select":
		_, ok := f.Options[value]
		return value, ok
	case "number":
		n, ok := areaHundredths(value)
		if !ok {
			return "", false
		}
		formatted := fmt.Sprintf("%d.%02d", n/100, n%100)
		return strings.TrimRight(strings.TrimRight(formatted, "0"), "."), true
	case "date":
		_, err := time.Parse(time.DateOnly, value)
		return value, err == nil && dayPattern.MatchString(value) && value >= date
	default:
		return value, enough(value, 2, 200)
	}
}

func applyValues(service Service, base Fields, input map[string]string, origin, date string) (Fields, error) {
	out := make(Fields, len(base))
	for key, entry := range base {
		out[key] = entry
	}
	for key, raw := range input {
		var field *Field
		for i := range service.Fields {
			if service.Fields[i].Key == key {
				field = &service.Fields[i]
				break
			}
		}
		if field == nil {
			return nil, fmt.Errorf("Неизвестный параметр заявки.")
		}
		value, ok := normalize(*field, raw, date)
		if !ok {
			return nil, fmt.Errorf("Проверьте поле «%s».", field.Label)
		}
		prior := out[key]
		if value != prior.Value {
			out[key] = Value{Value: value, Source: origin, Previous: prior.Evidence}
		}
	}
	return out, nil
}

func summarize(service Service, fields Fields) Summary {
	summary := Summary{Missing: make([]string, 0)}
	for _, field := range service.Fields {
		if field.Required && fields[field.Key].Value == "" {
			summary.Missing = append(summary.Missing, field.Key)
		}
	}
	summary.Ready = len(summary.Missing) == 0
	area := fields["area"].Value
	rate := service.Rates[fields["kind"].Value]
	if n, ok := areaHundredths(area); ok && service.Policy == "area" && rate > 0 {
		summary.Quote = &Quote{Area: area, Rate: rate, Total: (n*rate + 50) / 100}
	}
	return summary
}
