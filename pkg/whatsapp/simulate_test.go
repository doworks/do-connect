package whatsapp_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The made-up number the tests treat as a demo contact; no other test uses it.
const simulatedPhone = "97300000999"

func simulateServer(t *testing.T) (*whatsapp.Client, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "wamid.real"}}})
	}))
	t.Cleanup(server.Close)
	client := whatsapp.NewWithTimeout(testutil.NopLogger(), 5*time.Second)
	client.HTTPClient = &http.Client{Transport: &testServerTransport{serverURL: server.URL}}
	whatsapp.SetSimulateRecipient(func(phone string) bool { return phone == simulatedPhone })
	t.Cleanup(func() { whatsapp.SetSimulateRecipient(nil) })
	return client, &hits
}

func simulateAccount() *whatsapp.Account {
	return &whatsapp.Account{PhoneID: "123456789", BusinessID: "987654321", APIVersion: "v21.0", AccessToken: "test-token"}
}

func TestSimulate_SendsToADemoNumberStayOnTheServer(t *testing.T) {
	client, hits := simulateServer(t)
	ctx := testutil.TestContext(t)

	id, err := client.SendTextMessage(ctx, simulateAccount(), whatsapp.Recipient{Phone: simulatedPhone}, "hello")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(id, whatsapp.SimulatedIDPrefix), id)

	id, err = client.SendTemplateMessage(ctx, simulateAccount(), whatsapp.Recipient{Phone: simulatedPhone}, "reminder", "en", nil)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(id, whatsapp.SimulatedIDPrefix), id)

	assert.Equal(t, int32(0), hits.Load(), "nothing may reach Meta")
}

func TestSimulate_EveryOtherNumberIsSentForReal(t *testing.T) {
	client, hits := simulateServer(t)

	id, err := client.SendTextMessage(testutil.TestContext(t), simulateAccount(), whatsapp.Recipient{Phone: "97300000111"}, "hello")
	require.NoError(t, err)
	assert.Equal(t, "wamid.real", id)
	assert.Equal(t, int32(1), hits.Load())
}

func TestSimulate_ReadReceiptsForSimulatedMessagesStayOnTheServer(t *testing.T) {
	client, hits := simulateServer(t)
	ctx := testutil.TestContext(t)

	require.NoError(t, client.MarkMessageRead(ctx, simulateAccount(), whatsapp.NewSimulatedID()))
	assert.Equal(t, int32(0), hits.Load())

	require.NoError(t, client.MarkMessageRead(ctx, simulateAccount(), "wamid.real-incoming"))
	assert.Equal(t, int32(1), hits.Load())
}

func TestSimulate_OffByDefault(t *testing.T) {
	client, hits := simulateServer(t)
	whatsapp.SetSimulateRecipient(nil)

	_, err := client.SendTextMessage(testutil.TestContext(t), simulateAccount(), whatsapp.Recipient{Phone: simulatedPhone}, "hello")
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
}
