package handlers_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// refusingTransport stands in for the server's SSRF-safe client refusing an
// internal address.
type refusingTransport struct{ used atomic.Int32 }

func (rt *refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	rt.used.Add(1)
	return nil, errors.New("connection to private address is not allowed")
}

// header_media_url is fetched with the server's SSRF-safe client, never a plain one.
func TestApp_SendTemplateMessage_HeaderMediaURLUsesSafeClient(t *testing.T) {
	mockServer := newMockWhatsAppServer()
	defer mockServer.close()
	app := newMsgTestApp(t, mockServer)
	safe := &refusingTransport{}
	app.HTTPClient = &http.Client{Transport: safe}

	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("secret-internal-data"))
	}))
	defer internal.Close()

	org := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))
	account := createTestAccount(t, app, org.ID)
	contact := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithContactAccount(account.Name))
	tpl := createTestTemplate(t, app, org.ID, account.Name)
	require.NoError(t, app.DB.Model(tpl).Updates(map[string]any{"header_type": "IMAGE", "body_content": "Hello"}).Error)

	send := func(mediaURL string) int {
		req := testutil.NewJSONRequest(t, map[string]any{
			"contact_id":       contact.ID.String(),
			"template_name":    tpl.Name,
			"header_media_url": mediaURL,
		})
		testutil.SetAuthContext(req, org.ID, user.ID)
		require.NoError(t, app.SendTemplateMessage(req))
		return testutil.GetResponseStatusCode(req)
	}

	assert.Equal(t, fasthttp.StatusBadRequest, send(internal.URL+"/image.png"))
	assert.Equal(t, int32(1), safe.used.Load(), "the safe client must be the one used")
	assert.Zero(t, internalHits.Load(), "the internal address must never be reached")

	assert.Equal(t, fasthttp.StatusBadRequest, send("file:///etc/passwd"))
	assert.Equal(t, fasthttp.StatusBadRequest, send("gopher://127.0.0.1:6379/_INFO"))
	assert.Equal(t, int32(1), safe.used.Load(), "non-http addresses are refused before any request")
	assert.Empty(t, mockServer.uploadedMedia)
}

// Sending a template needs the chat write permission, like other sends.
func TestApp_SendTemplateMessage_NeedsChatWrite(t *testing.T) {
	mockServer := newMockWhatsAppServer()
	defer mockServer.close()
	app := newMsgTestApp(t, mockServer)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "viewer", []string{"contacts:read", "chat:read"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	account := createTestAccount(t, app, org.ID)
	contact := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithContactAccount(account.Name))
	tpl := createTestTemplate(t, app, org.ID, account.Name)

	req := testutil.NewJSONRequest(t, map[string]any{
		"contact_id":      contact.ID.String(),
		"template_name":   tpl.Name,
		"template_params": map[string]string{"name": "A", "order_id": "1"},
	})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.SendTemplateMessage(req))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))

	var sent int64
	app.DB.Model(&models.Message{}).Where("contact_id = ?", contact.ID).Count(&sent)
	assert.Zero(t, sent)
}

// Without full contact access, a template goes only to assigned chats.
func TestApp_SendTemplateMessage_AgentOnlyAssignedChats(t *testing.T) {
	mockServer := newMockWhatsAppServer()
	defer mockServer.close()
	app := newMsgTestApp(t, mockServer)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "limited", []string{"chat:read", "chat:write"})
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	account := createTestAccount(t, app, org.ID)
	phone := fmt.Sprintf("97336%06d", time.Now().UnixNano()%1_000_000)
	contact := testutil.CreateTestContactWith(t, app.DB, org.ID, testutil.WithContactAccount(account.Name), testutil.WithPhoneNumber(phone))
	tpl := createTestTemplate(t, app, org.ID, account.Name)

	for _, body := range []map[string]any{
		{"contact_id": contact.ID.String()},
		{"phone_number": contact.PhoneNumber},
	} {
		body["template_name"] = tpl.Name
		body["template_params"] = map[string]string{"name": "A", "order_id": "1"}
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, org.ID, user.ID)
		require.NoError(t, app.SendTemplateMessage(req))
		assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(req))
	}
}
