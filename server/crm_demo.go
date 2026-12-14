package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type demoCRM struct {
	store *Store
	tz    *time.Location
}

func startDemoCRM(store *Store, tz *time.Location) (*crmClient, *http.Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	token := newUUID()
	demo := demoCRM{store: store, tz: tz}
	server := mcp.NewServer(&mcp.Implementation{Name: "cleaning-crm-demo", Version: "1.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: listSlotsTool, Description: "Find visits that fit the job duration, travel and crew workload."}, demo.options)
	mcp.AddTool(server, &mcp.Tool{Name: getBookingTool, Description: "Find the visit by external order ID."}, demo.lookup)
	mcp.AddTool(server, &mcp.Tool{Name: createVisitTool, Description: "Book a free crew slot once per external order ID."}, demo.book)
	mcp.AddTool(server, &mcp.Tool{Name: moveVisitTool, Description: "Atomically replace a booking when the new slot fits."}, demo.move)
	mcp.AddTool(server, &mcp.Tool{Name: cancelVisitTool, Description: "Release a future booking by its current ID."}, demo.cancel)
	mcp.AddTool(server, &mcp.Tool{Name: listAgendaTool, Description: "Read scheduled visits and daily crew workload."}, demo.agenda)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	expected := "Bearer " + token
	httpServer := &http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		handler.ServeHTTP(w, r)
	})}
	go httpServer.Serve(listener)
	return newCRM("http://"+listener.Addr().String()+"/mcp", token), httpServer, nil
}

func (d demoCRM) dates(span visitRange) (time.Time, time.Time, error) {
	from, err := time.ParseInLocation(time.DateOnly, span.From, d.tz)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("invalid calendar start")
	}
	to, err := time.ParseInLocation(time.DateOnly, span.To, d.tz)
	if err != nil || to.Before(from) || to.After(from.AddDate(0, 0, 6)) {
		return time.Time{}, time.Time{}, errors.New("invalid calendar range")
	}
	return from, to, nil
}

type demoDays map[string]map[string][]demoStop

func demoVisits(ctx context.Context, db queryDB, from, to time.Time, exclude string) (demoDays, error) {
	rows, err := db.Query(ctx, `SELECT booking, request->>'address', order_number,
		COALESCE(NULLIF(request->>'parentOrderId', ''), order_id::text), request ? 'parentOrderId'
		FROM demo_crm_visits WHERE starts_at >= $1 AND starts_at < $2 AND order_id::text <> $3 ORDER BY starts_at`,
		from, to.AddDate(0, 0, 1), exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	booked := demoDays{}
	for rows.Next() {
		var booking visitBooking
		var address string
		entry := agendaEntry{State: "booked"}
		if err := rows.Scan(&booking, &address, &entry.Number, &entry.OrderID, &entry.Repeat); err != nil {
			return nil, err
		}
		entry.Slot = booking.Slot
		day := entry.Slot.Start.In(from.Location()).Format(time.DateOnly)
		crew := entry.Slot.Crew
		if booked[day] == nil {
			booked[day] = map[string][]demoStop{}
		}
		booked[day][crew] = append(booked[day][crew], demoStop{entry: entry, address: address})
	}
	return booked, rows.Err()
}

func (d demoCRM) agenda(ctx context.Context, _ *mcp.CallToolRequest, span visitRange) (*mcp.CallToolResult, agendaResult, error) {
	from, to, err := d.dates(span)
	if err != nil {
		return nil, agendaResult{}, err
	}
	booked, err := demoVisits(ctx, d.store.db, from, to, "")
	if err != nil {
		return nil, agendaResult{}, err
	}
	result := agendaResult{Entries: []agendaEntry{}}
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		for _, crew := range demoCrews {
			stops := booked[day.Format(time.DateOnly)][crew.name]
			result.Loads = append(result.Loads, demoLoad(day, crew, stops))
			for _, stop := range stops {
				result.Entries = append(result.Entries, stop.entry)
			}
		}
	}
	return nil, result, nil
}

func demoSupports(minutes int, address string) bool {
	if minutes <= 0 || !enough(address, 2, 200) {
		return false
	}
	for _, crew := range demoCrews {
		if minutes+2*demoTravelMinutes(crew.base, address) <= demoCapacityMinutes {
			return true
		}
	}
	return false
}

func (d demoCRM) options(ctx context.Context, _ *mcp.CallToolRequest, input visitSearch) (*mcp.CallToolResult, visitOptions, error) {
	minutes := demoWorkMinutes(input.Work)
	result := visitOptions{Slots: []visitSlot{}, DurationMinutes: minutes, Unsupported: !demoSupports(minutes, input.Address)}
	if result.Unsupported {
		return nil, result, nil
	}
	from, to, err := d.dates(input.Range)
	if err != nil {
		return nil, result, err
	}
	booked, err := demoVisits(ctx, d.store.db, from, to, input.ExcludeOrderID)
	if err != nil {
		return nil, result, err
	}
	now := time.Now()
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		var plans []demoPlan
		for _, crew := range demoCrews {
			plans = append(plans, demoDayPlan(day, crew, booked[day.Format(time.DateOnly)][crew.name]))
		}
		result.Slots = append(result.Slots, demoOffers(day, now, minutes, input.Address, plans)...)
	}
	return nil, result, nil
}

func demoBooking(ctx context.Context, db queryDB, orderID string) (visitResult, error) {
	if !uuid.MatchString(orderID) {
		return visitResult{}, errors.New("invalid order ID")
	}
	booking, err := readJSON[visitBooking](db.QueryRow(ctx, "SELECT booking FROM demo_crm_visits WHERE order_id=$1", orderID))
	if errors.Is(err, notFound) {
		return visitResult{Status: "not_booked"}, nil
	}
	return visitResult{Status: "booked", Booking: &booking}, err
}

func (d demoCRM) lookup(ctx context.Context, _ *mcp.CallToolRequest, in visitLookup) (*mcp.CallToolResult, visitResult, error) {
	result, err := demoBooking(ctx, d.store.db, in.OrderID)
	return nil, result, err
}

func (d demoCRM) book(ctx context.Context, _ *mcp.CallToolRequest, in visitRequest) (*mcp.CallToolResult, visitResult, error) {
	in.BookingID = ""
	result, err := d.reserve(ctx, in)
	return nil, result, err
}

func (d demoCRM) move(ctx context.Context, _ *mcp.CallToolRequest, in visitRequest) (*mcp.CallToolResult, visitResult, error) {
	if in.BookingID == "" {
		return nil, visitResult{Status: "changed"}, nil
	}
	result, err := d.reserve(ctx, in)
	return nil, result, err
}

func lockCRMOrder(ctx context.Context, db visitDB, id string) error {
	_, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", id)
	return err
}

func (d demoCRM) cancel(ctx context.Context, _ *mcp.CallToolRequest, input visitCancel) (*mcp.CallToolResult, visitResult, error) {
	tx, err := d.store.db.Begin(ctx)
	if err != nil {
		return nil, visitResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockCRMOrder(ctx, tx, input.OrderID); err != nil {
		return nil, visitResult{}, err
	}
	current, err := demoBooking(ctx, tx, input.OrderID)
	if err != nil {
		return nil, visitResult{}, err
	}
	if current.Booking == nil {
		return nil, current, nil
	}
	if current.Booking.ID != input.BookingID || !current.Booking.Slot.Start.After(time.Now()) {
		return nil, visitResult{Status: "changed"}, nil
	}
	if _, err = tx.Exec(ctx, "DELETE FROM demo_crm_visits WHERE order_id=$1", input.OrderID); err != nil {
		return nil, visitResult{}, err
	}
	return nil, visitResult{Status: "not_booked"}, tx.Commit(ctx)
}

func (d demoCRM) reserve(ctx context.Context, in visitRequest) (visitResult, error) {
	tx, err := d.store.db.Begin(ctx)
	if err != nil {
		return visitResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockCRMOrder(ctx, tx, in.OrderID); err != nil {
		return visitResult{}, err
	}
	existing, err := demoBooking(ctx, tx, in.OrderID)
	if err != nil {
		return visitResult{}, err
	}
	if in.BookingID == "" && existing.Booking != nil {
		return existing, nil
	}
	if in.BookingID != "" {
		if existing.Booking == nil || !existing.Booking.Slot.Start.After(time.Now()) {
			return visitResult{Status: "changed"}, nil
		}
		if existing.Booking.ID != in.BookingID {
			if existing.Booking.Slot.ID == in.SlotID && existing.Booking.Revision == in.Revision {
				return existing, nil
			}
			return visitResult{Status: "changed"}, nil
		}
	}
	minutes := demoWorkMinutes(in.Work)
	if !demoSupports(minutes, in.Address) {
		return visitResult{Status: "unsupported"}, nil
	}
	unavailable := visitResult{Status: "slot_taken"}
	parts := strings.Split(in.SlotID, "/")
	if len(parts) != 4 || in.Number < 1 || in.Revision < 1 || in.Total < 1 || !validContact(in.Contact) {
		return unavailable, nil
	}
	start, err := time.ParseInLocation(time.DateOnly+" 1504", parts[0]+" "+parts[1], d.tz)
	now := time.Now().In(d.tz)
	if err != nil || start.Minute()%30 != 0 || parts[0] > now.AddDate(0, 0, 29).Format(time.DateOnly) {
		return unavailable, nil
	}
	if in.NotBefore != "" {
		earliest, err := time.Parse(time.RFC3339Nano, in.NotBefore)
		if err != nil || start.Before(earliest) {
			return unavailable, nil
		}
	}
	var crew demoCrew
	for _, option := range demoCrews {
		if strconv.Itoa(option.id) == parts[2] {
			crew = option
			break
		}
	}
	slot := demoSlot(start, crew, minutes)
	if crew.id == 0 || slot.ID != in.SlotID {
		return unavailable, nil
	}
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, d.tz)
	// Different start times for the same crew can overlap or leave too little travel time.
	dayKey := day.Year()*10000 + int(day.Month())*100 + day.Day()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1::int, $2::int)", 81900+crew.id, dayKey); err != nil {
		return visitResult{}, err
	}
	booked, err := demoVisits(ctx, tx, day, day, in.OrderID)
	if err != nil {
		return visitResult{}, err
	}
	plan := demoDayPlan(day, crew, booked[parts[0]][crew.name])
	if _, fits := plan.projectedLoad(time.Now(), start, minutes, in.Address); !fits {
		return unavailable, nil
	}
	booking := visitBooking{ID: newUUID(), Slot: slot, Revision: in.Revision}
	_, err = tx.Exec(ctx, `INSERT INTO demo_crm_visits (order_id, slot_id, starts_at, order_number, request, booking)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (order_id) DO UPDATE SET slot_id=EXCLUDED.slot_id, starts_at=EXCLUDED.starts_at,
		order_number=EXCLUDED.order_number, request=EXCLUDED.request, booking=EXCLUDED.booking`, in.OrderID, slot.ID, slot.Start, in.Number, in, booking)
	if err != nil {
		return visitResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return visitResult{}, err
	}
	return visitResult{Status: "booked", Booking: &booking}, nil
}
