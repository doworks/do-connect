package whatsapp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync/atomic"
)

var simulateRecipient atomic.Pointer[func(phone string) bool]

// SetSimulateRecipient lets a demo server keep messages to made-up numbers on the
// server: when fn returns true for a recipient's phone number, a send is recorded
// as sent but never reaches Meta. It is off (nil) unless the server's [demo]
// section turns it on; see internal/demo.
func SetSimulateRecipient(fn func(phone string) bool) {
	if fn == nil {
		simulateRecipient.Store(nil)
		return
	}
	simulateRecipient.Store(&fn)
}

// SimulatedIDPrefix starts the message ID of every simulated message, and of
// sample messages a demo server is seeded with.
const SimulatedIDPrefix = "wamid.SIMULATED."

// simulatedResponse answers a Meta messages request without sending it, when the
// request is for a simulated recipient or acts on a simulated message (a read
// receipt or typing indicator). ok is false for every other request.
func simulatedResponse(body any) (response []byte, ok bool) {
	payload, isMap := body.(map[string]any)
	if !isMap {
		return nil, false
	}
	if id, _ := payload["message_id"].(string); strings.HasPrefix(id, SimulatedIDPrefix) {
		return []byte(`{"success":true}`), true
	}
	to, _ := payload["to"].(string)
	simulate := simulateRecipient.Load()
	if to == "" || simulate == nil || !(*simulate)(to) {
		return nil, false
	}
	response, err := json.Marshal(map[string]any{
		"messaging_product": "whatsapp",
		"contacts":          []map[string]string{{"input": to, "wa_id": to}},
		"messages":          []map[string]string{{"id": NewSimulatedID()}},
	})
	if err != nil {
		return nil, false
	}
	return response, true
}

// NewSimulatedID returns a fresh message ID for a simulated message.
func NewSimulatedID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return SimulatedIDPrefix + strings.ToUpper(hex.EncodeToString(b))
}
