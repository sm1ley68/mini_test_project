package main

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const defaultWindowRate = 85000
const maxOrderMoney = 103000000000

type OrderIntent struct {
	Budget          int64 `json:"budget"`
	Windows         int   `json:"windows"`
	RequiredWindows int   `json:"requiredWindows"`
}

type Estimate struct {
	Kind          string    `json:"kind"`
	Service       string    `json:"service"`
	Area          string    `json:"area"`
	Base          int64     `json:"base"`
	Windows       int       `json:"windows"`
	Rate          int64     `json:"rate"`
	Total         int64     `json:"total"`
	Oven          *OvenLine `json:"oven,omitempty"`
	TariffVersion int       `json:"tariffVersion,omitempty"`
}

type BudgetPlan struct {
	Full   *Estimate `json:"full"`
	Fit    *Estimate `json:"fit"`
	OverBy int64     `json:"overBy"`
}

type Offer struct {
	Token         string    `json:"token"`
	Revision      int       `json:"revision"`
	Estimate      Estimate  `json:"estimate"`
	Requested     int       `json:"requested"`
	Budget        int64     `json:"budget"`
	Created       time.Time `json:"created"`
	Automatic     bool      `json:"automatic,omitempty"`
	RequestedOven *OvenLine `json:"requestedOven,omitempty"`
}

type Confirmation struct {
	Revision int       `json:"revision"`
	Estimate Estimate  `json:"estimate"`
	At       time.Time `json:"at"`
}

type Assignment struct {
	Revision int       `json:"revision"`
	Kind     string    `json:"kind"`
	Area     string    `json:"area"`
	Windows  int       `json:"windows"`
	Ovens    int       `json:"ovens,omitempty"`
	Total    int64     `json:"total"`
	Invoice  *int64    `json:"invoice"`
	At       time.Time `json:"at"`
}

type DeferredWork struct {
	Windows  int       `json:"windows"`
	Reminder string    `json:"reminder,omitempty"`
	Booked   string    `json:"booked,omitempty"`
	Oven     *OvenLine `json:"oven,omitempty"`
}

type RepeatBooking struct {
	Windows int       `json:"windows"`
	Rate    int64     `json:"rate"`
	Day     string    `json:"day"`
	At      time.Time `json:"at"`
}

type Order struct {
	Intent        OrderIntent     `json:"intent"`
	Selection     string          `json:"selection,omitempty"`
	Offer         *Offer          `json:"offer,omitempty"`
	Confirmations []Confirmation  `json:"confirmations"`
	Assignment    *Assignment     `json:"assignment,omitempty"`
	Deferred      *DeferredWork   `json:"deferred,omitempty"`
	Bookings      []RepeatBooking `json:"bookings,omitempty"`
	Oven          *OvenLine       `json:"oven,omitempty"`
}

type OrderAudit struct {
	Status             string   `json:"status"`
	Revision           int      `json:"revision,omitempty"`
	Notes              []string `json:"notes"`
	AssignmentMismatch bool     `json:"assignmentMismatch"`
	WindowDelta        int      `json:"windowDelta"`
	OvenDelta          int      `json:"ovenDelta,omitempty"`
	TotalDelta         int64    `json:"totalDelta"`
	InvoiceDelta       *int64   `json:"invoiceDelta"`
}

func windowRate(service Service) int64 {
	if service.WindowRate > 0 {
		return service.WindowRate
	}
	return defaultWindowRate
}

func (intent OrderIntent) validate() error {
	if intent.Budget < 0 || intent.Budget > maxOrderMoney || intent.Windows < 0 || intent.Windows > 30 ||
		intent.RequiredWindows < 0 || intent.RequiredWindows > intent.Windows {
		return errors.New("Проверьте бюджет, число окон и сколько из них обязательно помыть сейчас.")
	}
	return nil
}

func planBudget(service Service, fields Fields, intent OrderIntent, extras ...*OvenLine) BudgetPlan {
	quote := summarize(service, fields).Quote
	if service.ID != "cleaning" || quote == nil {
		return BudgetPlan{}
	}
	rate := windowRate(service)
	var oven *OvenLine
	if len(extras) > 0 {
		oven = extras[0]
	}
	line := func(windows int, included *OvenLine) *Estimate {
		total := quote.Total + int64(windows)*rate
		if included != nil {
			total += int64(included.Count) * included.Rate
		}
		return &Estimate{
			Kind: fields["kind"].Value, Service: fieldsLabel(service, fields["kind"].Value), Area: quote.Area,
			Base: quote.Total, Windows: windows, Rate: rate, Total: total, Oven: included, TariffVersion: service.Version,
		}
	}
	full := line(intent.Windows, oven)
	plan := BudgetPlan{Full: full}
	if intent.Budget == 0 || full.Total <= intent.Budget {
		return plan
	}
	plan.OverBy = full.Total - intent.Budget
	included := oven
	if oven != nil && oven.Optional && intent.Budget < line(intent.RequiredWindows, oven).Total {
		included = nil
	}
	minimum := line(intent.RequiredWindows, included).Total
	if intent.Budget < minimum {
		return plan
	}
	count := min(intent.Windows, intent.RequiredWindows+int((intent.Budget-minimum)/rate))
	plan.Fit = line(count, included)
	return plan
}

func fieldsLabel(service Service, value string) string {
	for _, field := range service.Fields {
		if field.Key == "kind" {
			return field.Options[value]
		}
	}
	return ""
}

func chosenEstimate(plan BudgetPlan, choice string) *Estimate {
	switch choice {
	case "full":
		return plan.Full
	case "fit":
		return plan.Fit
	default:
		return nil
	}
}

func submittedOrder(service Service, fields Fields, intent *OrderIntent, selection string) (*Order, error) {
	if intent == nil && selection == "" {
		return nil, nil
	}
	if service.ID != "cleaning" || intent == nil {
		return nil, errors.New("Подбор сметы доступен для клининга.")
	}
	if err := intent.validate(); err != nil {
		return nil, err
	}
	plan := planBudget(service, fields, *intent)
	if selection != "" && (chosenEstimate(plan, selection) == nil || (selection == "full" && plan.OverBy > 0)) {
		return nil, errors.New("Этот вариант больше не подходит. Пересчитайте смету или передайте запрос менеджеру.")
	}
	return &Order{Intent: *intent, Selection: selection, Confirmations: []Confirmation{}}, nil
}

func (order *Order) bookedWindows() int {
	count := 0
	for _, booking := range order.Bookings {
		count += booking.Windows
	}
	return count
}

func (order *Order) latest() *Confirmation {
	if n := len(order.Confirmations); n > 0 {
		return &order.Confirmations[n-1]
	}
	return nil
}

func (order *Order) offerPending() bool {
	if order.Offer == nil {
		return false
	}
	latest := order.latest()
	return latest == nil || latest.Revision != order.Offer.Revision
}

func (order *Order) audit() OrderAudit {
	result := OrderAudit{Status: "review", Notes: []string{}}
	confirmed := order.latest()
	if confirmed == nil {
		result.Notes = append(result.Notes, "Клиент ещё не подтвердил смету.")
		return result
	}
	result.Revision = confirmed.Revision
	a := order.Assignment
	if a == nil {
		result.Notes = append(result.Notes, "Задание бригаде ещё не записано.")
		return result
	}
	e := confirmed.Estimate
	result.Status = "match"
	if a.Kind != e.Kind || a.Area != e.Area {
		result.Notes = append(result.Notes, "Вид уборки или площадь отличаются от сметы.")
	}
	result.WindowDelta = a.Windows - e.Windows
	if result.WindowDelta != 0 {
		result.Notes = append(result.Notes, "Количество окон в задании отличается от сметы.")
	}
	result.OvenDelta = a.Ovens - e.Oven.count()
	if result.OvenDelta != 0 {
		result.Notes = append(result.Notes, "Количество духовок в задании отличается от сметы.")
	}
	result.TotalDelta = a.Total - e.Total
	if result.TotalDelta != 0 {
		result.Notes = append(result.Notes, "Сумма в задании отличается от сметы.")
	}
	result.AssignmentMismatch = len(result.Notes) > 0
	if a.Invoice != nil {
		delta := *a.Invoice - e.Total
		result.InvoiceDelta = &delta
		if delta != 0 {
			result.Notes = append(result.Notes, "Сумма счёта отличается от сметы.")
		}
	}
	if len(result.Notes) > 0 {
		result.Status = "mismatch"
	}
	return result
}

func assignmentFrom(c *Confirmation, invoice *int64, now time.Time) *Assignment {
	return &Assignment{
		Revision: c.Revision, Kind: c.Estimate.Kind, Area: c.Estimate.Area,
		Windows: c.Estimate.Windows, Ovens: c.Estimate.Oven.count(), Total: c.Estimate.Total, Invoice: invoice, At: now,
	}
}

func (order *Order) confirm(reminder, today string, now time.Time) error {
	offer := order.Offer
	if offer == nil {
		return errors.New("Смета больше не доступна.")
	}
	if !order.offerPending() {
		return nil
	}
	if !now.Before(offer.Created.Add(7 * 24 * time.Hour)) {
		return errors.New("Срок действия сметы истёк. Запросите актуальную ссылку у менеджера.")
	}
	deferred := offer.Requested - offer.Estimate.Windows - order.bookedWindows()
	if deferred < 0 {
		return errors.New("Состав изменился после повторной записи. Запросите актуальную смету.")
	}
	if reminder != "" {
		valid, ok := normalize(Field{Kind: "date"}, reminder, today)
		if !ok || valid == "" || deferred == 0 {
			return errors.New("Укажите дату напоминания для оставшихся работ.")
		}
	}
	c := Confirmation{Revision: offer.Revision, Estimate: offer.Estimate, At: now}
	order.Confirmations = append(order.Confirmations, c)
	if order.Assignment == nil {
		order.Assignment = assignmentFrom(&c, nil, now)
	}
	order.Deferred = nil
	var deferredOven *OvenLine
	if offer.Estimate.Oven == nil {
		deferredOven = offer.RequestedOven
	}
	if deferred > 0 || deferredOven != nil {
		order.Deferred = &DeferredWork{Windows: deferred, Reminder: reminder, Oven: deferredOven}
	}
	return nil
}

var budgetHint = regexp.MustCompile(`(?i)(?:бюджет\s*(?:до|[:—-]|не более)?|не больше|не более|уложиться\s+в)\s*([0-9][0-9 \x{00a0}\x{202f}]*)\s*(тыс(?:\.|яч[аи]?)?)?`)
var windowHint = regexp.MustCompile(`(?i)([0-9]+|одно|один|два|две|три|четыре|пять|шесть|семь|восемь|девять|десять)\s+(?:окн[оа]|окон)`)
var bareDeferredWindows = regexp.MustCompile(`(?i)([0-9]+|одно|один|два|две|три|четыре|пять|шесть|семь|восемь|девять|десять)\s+(?:из них\s+)?(?:(?:можем|можно)\s+)?(?:оставить|отложить)\s+(?:на потом|позже|в другой раз)`)
var deferHint = regexp.MustCompile(`(?i)на потом|позже|отлож|в другой раз`)
var allRequired = regexp.MustCompile(`(?i)(?:все|всё).{0,30}(?:обязательн|сразу|за один раз)`)

func inferIntent(text string) *OrderIntent {
	var intent OrderIntent
	if match := budgetHint.FindStringSubmatch(text); match != nil {
		number := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, match[1])
		rubles, err := strconv.ParseInt(number, 10, 64)
		if err == nil && rubles <= maxOrderMoney/100 {
			if match[2] != "" {
				rubles *= 1000
			}
			if rubles <= maxOrderMoney/100 {
				intent.Budget = rubles * 100
			}
		}
	}
	hits := windowHint.FindAllStringSubmatchIndex(text, -1)
	strict := allRequired.FindString(text)
	if confirmed := windowHint.FindStringSubmatch(strict); confirmed != nil {
		intent.Windows = countWord(confirmed[1])
		intent.RequiredWindows = intent.Windows
	} else if len(hits) > 0 {
		first := hits[0]
		intent.Windows = countWord(text[first[2]:first[3]])
		intent.RequiredWindows = intent.Windows
		optional := 0
		if len(hits) == 1 {
			if match := bareDeferredWindows.FindStringSubmatch(text[first[1]:]); match != nil {
				optional = countWord(match[1])
			}
		}
		if len(hits) == 2 {
			last := hits[1]
			later := countWord(text[last[2]:last[3]])
			switch {
			case correction.MatchString(text[first[1]:last[0]]):
				intent.Windows, intent.RequiredWindows = later, later
			case deferHint.MatchString(text[last[1]:]):
				optional = later
			case later != intent.Windows:
				intent.Windows, intent.RequiredWindows = 0, 0
			}
		}
		if len(hits) > 2 {
			intent.Windows, intent.RequiredWindows = 0, 0
		}
		if optional <= intent.Windows && strict == "" {
			intent.RequiredWindows -= optional
		}
	}
	if intent.validate() != nil || intent.Windows == 0 && intent.Budget == 0 {
		return nil
	}
	return &intent
}

func countWord(text string) int {
	if n, err := strconv.Atoi(text); err == nil {
		return n
	}
	return map[string]int{
		"один": 1, "одно": 1, "два": 2, "две": 2, "три": 3, "четыре": 4,
		"пять": 5, "шесть": 6, "семь": 7, "восемь": 8, "девять": 9, "десять": 10,
	}[strings.ToLower(text)]
}

func (a *Assignment) validate(service Service) error {
	area, validArea := normalize(Field{Kind: "number"}, a.Area, "")
	if a.Windows < 0 || a.Windows > 30 || a.Ovens < 0 || a.Ovens > 10 || a.Total < 0 || a.Total > maxOrderMoney ||
		(a.Invoice != nil && (*a.Invoice < 0 || *a.Invoice > maxOrderMoney)) ||
		!validArea || area == "" || fieldsLabel(service, a.Kind) == "" {
		return fmt.Errorf("Проверьте вид уборки, площадь, количество окон и суммы.")
	}
	a.Area = area
	return nil
}
