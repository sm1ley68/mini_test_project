package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	listSlotsTool   = "crm_list_available_slots"
	getBookingTool  = "crm_get_booking"
	createVisitTool = "crm_create_booking"
	moveVisitTool   = "crm_move_booking"
	cancelVisitTool = "crm_cancel_booking"
	listAgendaTool  = "crm_list_schedule"
)

type visitWork struct {
	Kind         string `json:"kind"`
	Area         string `json:"area"`
	Windows      int    `json:"windows"`
	OvenMinutes  int    `json:"ovenMinutes,omitempty"`
	ExtraMinutes int    `json:"extraMinutes,omitempty"`
	Repeat       bool   `json:"repeat,omitempty"`
}

type visitRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type visitSearch struct {
	Range          visitRange `json:"range"`
	Work           visitWork  `json:"work"`
	Address        string     `json:"address"`
	ExcludeOrderID string     `json:"excludeOrderId,omitempty"`
}

type visitSlot struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Crew  string    `json:"crew"`
}

type visitBooking struct {
	ID       string    `json:"id"`
	Slot     visitSlot `json:"slot"`
	Revision int       `json:"revision,omitempty"`
}

type visitLookup struct {
	OrderID string `json:"orderId"`
}

type visitRequest struct {
	OrderID       string    `json:"orderId"`
	Number        int64     `json:"number"`
	Revision      int       `json:"revision"`
	SlotID        string    `json:"slotId"`
	Customer      string    `json:"customer"`
	Contact       string    `json:"contact"`
	Address       string    `json:"address"`
	Work          visitWork `json:"work"`
	Total         int64     `json:"total"`
	BookingID     string    `json:"bookingId,omitempty"`
	ParentOrderID string    `json:"parentOrderId,omitempty"`
	NotBefore     string    `json:"notBefore,omitempty"`
}

type visitCancel struct {
	OrderID   string `json:"orderId"`
	BookingID string `json:"bookingId"`
}

type visitResult struct {
	Status  string        `json:"status"`
	Booking *visitBooking `json:"booking,omitempty"`
}

type visitOptions struct {
	Slots           []visitSlot `json:"slots"`
	DurationMinutes int         `json:"durationMinutes,omitempty"`
	Unsupported     bool        `json:"unsupported,omitempty"`
}

type agendaEntry struct {
	Slot    visitSlot `json:"slot"`
	State   string    `json:"state"`
	Number  int64     `json:"number,omitempty"`
	OrderID string    `json:"orderId,omitempty"`
	Repeat  bool      `json:"repeat,omitempty"`
}

type agendaResult struct {
	Entries []agendaEntry `json:"entries"`
	Loads   []crewLoad    `json:"loads,omitempty"`
}

type crewLoad struct {
	Day             string `json:"day"`
	Crew            string `json:"crew"`
	Visits          int    `json:"visits"`
	WorkMinutes     int    `json:"workMinutes"`
	TravelMinutes   int    `json:"travelMinutes"`
	CapacityMinutes int    `json:"capacityMinutes"`
}

type crmClient struct {
	endpoint string
	http     *http.Client
}

type crmAuth struct{ token string }

func (auth crmAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	if auth.token != "" {
		copy.Header.Set("Authorization", "Bearer "+auth.token)
	}
	return http.DefaultTransport.RoundTrip(copy)
}

func newCRM(endpoint, token string) *crmClient {
	return &crmClient{endpoint: endpoint, http: &http.Client{
		Transport: crmAuth{token: token}, Timeout: 7 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func callCRM[T any](ctx context.Context, crm *crmClient, tool string, input any) (T, error) {
	var out T
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "vhodjashie", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: crm.endpoint, HTTPClient: crm.http, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		return out, err
	}
	defer session.Close()
	reply, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
	if err != nil {
		return out, err
	}
	if reply.IsError {
		return out, errors.New("CRM rejected the tool call")
	}
	if reply.StructuredContent != nil {
		data, err := json.Marshal(reply.StructuredContent)
		if err != nil {
			return out, err
		}
		return out, json.Unmarshal(data, &out)
	}
	if len(reply.Content) == 1 {
		if content, ok := reply.Content[0].(*mcp.TextContent); ok {
			return out, json.Unmarshal([]byte(content.Text), &out)
		}
	}
	return out, errors.New("CRM sent no structured result")
}
