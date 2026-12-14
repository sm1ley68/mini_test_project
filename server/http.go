package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type App struct {
	store         *Store
	ai            Extractor
	crm           *crmClient
	demo          bool
	demoAccess    bool
	location      *time.Location
	password      [32]byte
	sessionKey    []byte
	secureCookies bool
	logger        *slog.Logger
	loginLimit    limiter
	analysisLimit limiter
	aiSlots       chan struct{}
}

type window struct {
	count   int
	expires time.Time
}

type limiter struct {
	mu      sync.Mutex
	clients map[string]window
}

func (l *limiter) allow(r *http.Request, max int) bool {
	addr, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		addr = r.RemoteAddr
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clients == nil {
		l.clients = make(map[string]window)
	}
	if len(l.clients) >= 1024 {
		for key, value := range l.clients {
			if !now.Before(value.expires) {
				delete(l.clients, key)
			}
		}
	}
	slot, found := l.clients[addr]
	if !found && len(l.clients) >= 1024 {
		return false
	}
	if !now.Before(slot.expires) {
		slot = window{expires: now.Add(time.Minute)}
	}
	if slot.count >= max {
		return false
	}
	slot.count++
	l.clients[addr] = slot
	return true
}

func (a *App) routes(frontend http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("GET /api/services", a.listServices)
	mux.HandleFunc("POST /api/services/{id}/analysis", a.analyze)
	mux.HandleFunc("POST /api/leads", a.submit)
	mux.HandleFunc("POST /api/agent/chats", a.startAgentChat)
	mux.HandleFunc("GET /api/agent/chats/{id}", a.getAgentChat)
	mux.HandleFunc("POST /api/agent/chats/{id}/turn", a.advanceAgentChat)
	mux.HandleFunc("POST /api/analyses/{id}/budget", a.budget)
	mux.HandleFunc("GET /api/estimates/{token}", a.estimate)
	mux.HandleFunc("POST /api/estimates/{token}/confirmation", a.confirmEstimate)
	mux.HandleFunc("GET /api/estimates/{token}/visit", a.estimateVisit)
	mux.HandleFunc("POST /api/estimates/{token}/visit", a.bookEstimateVisit)
	mux.HandleFunc("GET /api/session", a.session)
	mux.HandleFunc("POST /api/session", a.login)
	mux.HandleFunc("DELETE /api/session", a.logout)
	mux.HandleFunc("GET /api/manager/leads", a.manager(a.listLeads))
	mux.HandleFunc("GET /api/manager/leads/{id}", a.manager(a.orderLead))
	mux.HandleFunc("GET /api/manager/leads/{id}/visit", a.manager(a.managerVisit))
	mux.HandleFunc("POST /api/manager/leads/{id}/visit", a.manager(a.changeManagerVisit))
	mux.HandleFunc("GET /api/manager/leads/{id}/{kind}/visit", a.manager(a.managerVisit))
	mux.HandleFunc("POST /api/manager/leads/{id}/{kind}/visit", a.manager(a.changeManagerVisit))
	mux.HandleFunc("GET /api/manager/reminders", a.manager(a.listReminders))
	mux.HandleFunc("POST /api/manager/leads/{id}/order", a.manager(a.changeOrder))
	mux.HandleFunc("POST /api/manager/leads/{id}/budget", a.manager(a.managerBudget))
	mux.HandleFunc("GET /api/manager/leads/{id}/repeat", a.manager(a.repeatPreview))
	mux.HandleFunc("GET /api/manager/order-audit", a.manager(a.auditOrders))
	mux.HandleFunc("GET /api/manager/schedule", a.manager(a.managerSchedule))
	mux.HandleFunc("GET /api/manager/automation", a.manager(a.automationState))
	mux.HandleFunc("GET /api/manager/automation/examples", a.manager(a.automationExamples))
	mux.HandleFunc("POST /api/manager/automation/draft", a.manager(a.saveAutomation))
	mux.HandleFunc("POST /api/manager/automation/check", a.manager(a.checkAutomation))
	mux.HandleFunc("POST /api/manager/automation/publish", a.manager(a.publishAutomation))
	mux.HandleFunc("POST /api/manager/automation/demo", a.manager(a.automationDemo))
	mux.HandleFunc("PATCH /api/manager/leads/{id}", a.manager(a.patchLead))
	mux.HandleFunc("PUT /api/manager/services/{id}", a.manager(a.putService))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		problem(w, http.StatusNotFound, "Запрос не найден.")
	})
	mux.Handle("/", frontend)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Intake-Request") != "1" {
				problem(w, http.StatusForbidden, "Откройте приложение и повторите действие.")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	body := http.MaxBytesReader(w, r.Body, 16<<10)
	parser := json.NewDecoder(body)
	parser.DisallowUnknownFields()
	if err := parser.Decode(target); err == nil && errors.Is(parser.Decode(new(any)), io.EOF) {
		return true
	}
	problem(w, http.StatusBadRequest, "Проверьте данные запроса.")
	return false
}

func (a *App) storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, notFound):
		problem(w, http.StatusNotFound, "Запись не найдена или срок формы истёк.")
	case errors.Is(err, conflict):
		problem(w, http.StatusConflict, "Запись уже обновили. Загрузите свежие данные и повторите действие.")
	default:
		a.logger.Error("database request failed", "error", err)
		problem(w, http.StatusServiceUnavailable, "Сервис временно недоступен. Повторите попытку.")
	}
}

func (a *App) health(w http.ResponseWriter, r *http.Request) {
	if err := a.store.db.Ping(r.Context()); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) today() string {
	return time.Now().In(a.location).Format(time.DateOnly)
}

func (a *App) listServices(w http.ResponseWriter, r *http.Request) {
	services, err := a.store.services(r.Context())
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"services": services, "today": a.today()})
}

func newUUID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 15) | 64
	id[8] = (id[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

var uuid = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func (a *App) analyze(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Text   string `json:"text"`
		Manual bool   `json:"manual"`
	}
	if !decode(w, r, &input) {
		return
	}
	text := strings.TrimSpace(input.Text)
	if !enough(text, 0, 2400) || (!input.Manual && !enough(text, 4, 2400)) {
		problem(w, http.StatusBadRequest, "Опишите задачу в 4–2400 символах.")
		return
	}
	if !a.analysisLimit.allow(r, 24) {
		problem(w, http.StatusTooManyRequests, "Слишком много попыток. Повторите через минуту.")
		return
	}
	service, err := a.store.service(r.Context(), r.PathValue("id"))
	if err != nil {
		a.storeError(w, err)
		return
	}
	analysis := Analysis{ID: newUUID(), Service: service, Text: text, Date: a.today(), Mode: "manual", Fields: make(Fields)}
	if service.ID == "cleaning" && !input.Manual {
		describeOrderRequest(&analysis)
	}
	if !input.Manual {
		analysis.Mode, analysis.Fields = a.extractFields(r.Context(), service, text, analysis.Date)
	}
	if err = a.store.saveAnalysis(r.Context(), analysis); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusCreated, struct {
		Analysis
		Summary Summary `json:"summary"`
	}{analysis, summarize(analysis.Service, analysis.Fields)})
}

func (a *App) extractFields(ctx context.Context, service Service, text, date string) (string, Fields) {
	mode, fields, _ := a.extractIntake(ctx, service, text, date, nil)
	return mode, fields
}

func (a *App) extractIntake(ctx context.Context, service Service, text, date string, rules map[string]PricingRule) (string, Fields, []workCandidate) {
	mode := "rules"
	fields := validatedCandidates(service, ruleExtraction(service, text, date), text, date, "rules")
	if a.ai != nil {
		select {
		case a.aiSlots <- struct{}{}:
			var result []Candidate
			var works []workCandidate
			var err error
			if polza, ok := a.ai.(Polza); ok && rules != nil {
				result, works, err = polza.extractIntake(ctx, service, withoutContacts(text), date, rules)
			} else {
				result, err = a.ai.Extract(ctx, service, withoutContacts(text), date)
			}
			<-a.aiSlots
			if err == nil {
				model := validatedCandidates(service, result, text, date, "model")
				if len(model) > 0 || len(works) > 0 {
					maps.Copy(fields, model)
					return "polza", fields, works
				}
			} else {
				a.logger.Warn("Polza extraction fell back to rules", "error", err)
			}
		default:
		}
		mode = "fallback"
	}
	return mode, fields, nil
}

type leadReceipt struct {
	Number int64 `json:"number"`
	Ready  bool  `json:"ready"`
}

func (a *App) submit(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AnalysisID string            `json:"analysisId"`
		Customer   string            `json:"customer"`
		Contact    string            `json:"contact"`
		Values     map[string]string `json:"values"`
		Intent     *OrderIntent      `json:"intent"`
		Selection  string            `json:"selection"`
	}
	if !decode(w, r, &input) {
		return
	}
	input.Customer, input.Contact = strings.TrimSpace(input.Customer), strings.TrimSpace(input.Contact)
	if !uuid.MatchString(input.AnalysisID) || !enough(input.Customer, 2, 80) || !validContact(input.Contact) {
		problem(w, http.StatusBadRequest, "Проверьте имя и укажите телефон или email.")
		return
	}
	if existing, err := a.store.lead(r.Context(), input.AnalysisID); err == nil {
		respond(w, http.StatusOK, leadReceipt{existing.Number, existing.ReadyAtIntake})
		return
	} else if !errors.Is(err, notFound) {
		a.storeError(w, err)
		return
	}
	draft, err := a.store.analysis(r.Context(), input.AnalysisID)
	if errors.Is(err, notFound) {
		// A parallel submission may have consumed the draft after our first lookup.
		if lead, lookupErr := a.store.lead(r.Context(), input.AnalysisID); lookupErr == nil {
			respond(w, http.StatusOK, leadReceipt{lead.Number, lead.ReadyAtIntake})
			return
		}
	}
	if err != nil {
		a.storeError(w, err)
		return
	}
	fields, err := applyValues(draft.Service, draft.Fields, input.Values, "customer", draft.Date)
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	summary := summarize(draft.Service, fields)
	order, err := submittedOrder(draft.Service, fields, input.Intent, input.Selection)
	if err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	now := time.Now()
	lead := Lead{
		ID: draft.ID, Service: draft.Service, Text: draft.Text, Fields: fields,
		Customer: input.Customer, Contact: input.Contact, Status: "new", Date: draft.Date, Mode: draft.Mode,
		ReadyAtIntake: summary.Ready, Order: order, Events: []Event{{At: now, Action: "submitted"}},
	}
	lead.ManagerReason = managerReason(draft, fields, input.Intent)
	lead, err = a.store.createLead(r.Context(), lead)
	if err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusCreated, leadReceipt{lead.Number, lead.ReadyAtIntake})
}

func (a *App) listLeads(w http.ResponseWriter, r *http.Request) {
	leads, err := a.store.leads(r.Context())
	if err != nil {
		a.storeError(w, err)
		return
	}
	if err = a.attachVisitStates(r.Context(), leads); err != nil {
		a.storeError(w, err)
		return
	}
	respond(w, http.StatusOK, leads)
}

func (a *App) patchLead(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version int               `json:"version"`
		Action  string            `json:"action"`
		Values  map[string]string `json:"values"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !uuid.MatchString(id) {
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
	lead, err := readLead(tx.QueryRow(ctx, "SELECT "+leadColumns+" FROM leads WHERE id=$1 FOR UPDATE", id))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if lead.Version != input.Version {
		a.storeError(w, conflict)
		return
	}
	if input.Action == "close" {
		if err = a.checkCloseVisit(ctx, tx, lead); err != nil {
			if errors.Is(err, errActiveVisit) || errors.Is(err, errActiveRepeat) {
				problem(w, http.StatusConflict, err.Error())
			} else {
				a.crmUnavailable(w, getBookingTool)
			}
			return
		}
	}
	if err := updateLead(&lead, input.Action, input.Values); err != nil {
		problem(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	lead, err = updateStoredLead(ctx, tx, lead)
	if err != nil {
		a.storeError(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.storeError(w, err)
		return
	}
	a.respondManagerLead(w, r, lead)
}

func updateLead(lead *Lead, action string, values map[string]string) error {
	ready := summarize(lead.Service, lead.Fields).Ready
	if lead.Status == "closed" && action != "reopen" {
		return errors.New("Сначала верните заявку в очередь.")
	}
	switch action {
	case "edit":
		fields, err := applyValues(lead.Service, lead.Fields, values, "manager", lead.Date)
		if err != nil {
			return err
		}
		lead.Fields = fields
		isReady := summarize(lead.Service, fields).Ready
		if (lead.Status == "waiting" && isReady) || (lead.Status == "accepted" && !isReady) {
			lead.Status = "new"
		}
	case "accept":
		if !ready || lead.Status == "accepted" {
			return errors.New("Проверьте обязательные поля и статус заявки.")
		}
		lead.Status = "accepted"
	case "clarify":
		if ready || lead.Status != "new" {
			return errors.New("Уточнения можно отметить у новой неполной заявки.")
		}
		lead.Status = "waiting"
		lead.Clarifications++
	case "close":
		lead.Status = "closed"
	case "reopen":
		if lead.Status != "closed" {
			return errors.New("Заявка уже в очереди.")
		}
		lead.Status = "new"
	default:
		return errors.New("Действие с заявкой не найдено.")
	}
	lead.Events = append(lead.Events, Event{At: time.Now(), Action: action})
	return nil
}

func (a *App) putService(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version    int              `json:"version"`
		Name       string           `json:"name"`
		Required   []string         `json:"required"`
		Rates      map[string]int64 `json:"rates"`
		WindowRate *int64           `json:"windowRate"`
	}
	if !decode(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if !enough(name, 2, 80) {
		problem(w, http.StatusBadRequest, "Введите название услуги.")
		return
	}
	service, err := a.store.service(r.Context(), r.PathValue("id"))
	if err != nil {
		a.storeError(w, err)
		return
	}
	if input.Version != service.Version {
		a.storeError(w, conflict)
		return
	}
	required := make(map[string]bool)
	for _, key := range input.Required {
		required[key] = true
	}
	for i := range service.Fields {
		field := &service.Fields[i]
		field.Required = required[field.Key]
		delete(required, field.Key)
	}
	if len(required) != 0 || len(service.Rates) != len(input.Rates) {
		problem(w, http.StatusBadRequest, "Проверьте список параметров и ставок.")
		return
	}
	for key, value := range input.Rates {
		if _, ok := service.Rates[key]; !ok || value < 0 || value > 100000000 {
			problem(w, http.StatusBadRequest, "Проверьте ставки в прайсе.")
			return
		}
		service.Rates[key] = value
	}
	if input.WindowRate != nil {
		if service.ID != "cleaning" || *input.WindowRate < 1 || *input.WindowRate > 100000000 {
			problem(w, http.StatusBadRequest, "Проверьте ставку за одно окно.")
			return
		}
		service.WindowRate = *input.WindowRate
	}
	service.Name = name
	if err := a.store.updateService(r.Context(), service); err != nil {
		a.storeError(w, err)
		return
	}
	service.Version++
	respond(w, http.StatusOK, service)
}

const sessionCookie = "intake_session"

func (a *App) localDemoRequest(r *http.Request) bool {
	if !a.demoAccess {
		return false
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *App) sign(value string) string {
	mac := hmac.New(sha256.New, a.sessionKey)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *App) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	payload, signature, ok := strings.Cut(cookie.Value, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(a.sign(payload))) {
		return false
	}
	unix, _, _ := strings.Cut(payload, "-")
	expires, err := strconv.ParseInt(unix, 10, 64)
	return err == nil && time.Now().Unix() < expires
}

func (a *App) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/api", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: a.secureCookies, MaxAge: maxAge,
	})
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if a.demoAccess {
		problem(w, http.StatusForbidden, "Откройте кабинет по локальному адресу демо.")
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !a.loginLimit.allow(r, 12) {
		problem(w, http.StatusTooManyRequests, "Слишком много попыток входа. Повторите через минуту.")
		return
	}
	digest := sha256.Sum256([]byte(input.Password))
	if subtle.ConstantTimeCompare(digest[:], a.password[:]) != 1 {
		problem(w, http.StatusUnauthorized, "Пароль не подошёл.")
		return
	}
	const age = 8 * time.Hour
	payload := strconv.FormatInt(time.Now().Add(age).Unix(), 10) + "-" + newUUID()
	a.setCookie(w, payload+"."+a.sign(payload), int(age.Seconds()))
	respond(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (a *App) logout(w http.ResponseWriter, _ *http.Request) {
	a.setCookie(w, "", -1)
	respond(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (a *App) session(w http.ResponseWriter, r *http.Request) {
	demo := a.localDemoRequest(r)
	respond(w, http.StatusOK, map[string]bool{"authenticated": demo || a.signedIn(r), "demoAccess": demo})
}

func (a *App) manager(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.localDemoRequest(r) && !a.signedIn(r) {
			problem(w, http.StatusUnauthorized, "Войдите в кабинет менеджера.")
			return
		}
		next(w, r)
	}
}
