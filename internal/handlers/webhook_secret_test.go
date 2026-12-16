package handlers_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// On a shared server only the server's own Meta App Secret signs webhooks; a
// company can't sign events with a secret of its choosing.
func TestApp_WebhookHandler_SharedServerUsesOnlyServerSecret(t *testing.T) {
	app := newAppForWebhook(t, "")
	app.Config.Cloud.Shared = true
	app.Config.WhatsApp.AppSecret = "server-secret"
	org := testutil.CreateTestOrganization(t, app.DB)
	tenantPhone := "shared-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, tenantPhone, "biz-"+tenantPhone, "tenant-secret")
	noSecretPhone := "shared-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, noSecretPhone, "biz-"+noSecretPhone, "")

	body := makeMessagesPayload(tenantPhone)
	assert.Equal(t, fasthttp.StatusForbidden, postWebhook(t, app, body, signWebhook(body, "tenant-secret")),
		"a company's own secret doesn't count on a shared server")
	assert.Equal(t, fasthttp.StatusOK, postWebhook(t, app, body, signWebhook(body, "server-secret")))

	unsigned := makeMessagesPayload(noSecretPhone)
	assert.Equal(t, fasthttp.StatusForbidden, postWebhook(t, app, unsigned, ""),
		"an unsigned webhook is refused even for a number without a secret")
	assert.Equal(t, fasthttp.StatusOK, postWebhook(t, app, unsigned, signWebhook(unsigned, "server-secret")))

	var refused int64
	app.DB.Model(&models.RefusedWebhook{}).Where("organization_id = ?", org.ID).Count(&refused)
	assert.Equal(t, int64(2), refused, "refused events are kept for the admins")

	// A number nobody has: still refused unless signed.
	unknown := makeMessagesPayload("unknown-" + uuid.NewString()[:8])
	assert.Equal(t, fasthttp.StatusForbidden, postWebhook(t, app, unknown, ""))
}

// A shared server without a server secret can't verify anything, so it refuses.
func TestApp_WebhookHandler_SharedServerWithoutSecretRefuses(t *testing.T) {
	app := newAppForWebhook(t, "")
	app.Config.Cloud.Shared = true
	org := testutil.CreateTestOrganization(t, app.DB)
	phone := "shared-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, phone, "biz-"+phone, "tenant-secret")

	body := makeMessagesPayload(phone)
	assert.Equal(t, fasthttp.StatusForbidden, postWebhook(t, app, body, signWebhook(body, "tenant-secret")))
}

// On a one-company server, a number without its own secret is not checked
// with the server's secret (it may belong to another Meta app); a number with
// its own secret is checked with it.
func TestApp_WebhookHandler_OneCompanyServerKeepsAccountSecrets(t *testing.T) {
	app := newAppForWebhook(t, "")
	app.Config.WhatsApp.AppSecret = "server-secret"
	org := testutil.CreateTestOrganization(t, app.DB)
	phone := "single-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, phone, "biz-"+phone, "")
	ownPhone := "single-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, ownPhone, "biz-"+ownPhone, "own-secret")

	body := makeMessagesPayload(phone)
	assert.Equal(t, fasthttp.StatusOK, postWebhook(t, app, body, signWebhook(body, "another-apps-secret")))

	own := makeMessagesPayload(ownPhone)
	assert.Equal(t, fasthttp.StatusOK, postWebhook(t, app, own, signWebhook(own, "own-secret")))
	assert.Equal(t, fasthttp.StatusForbidden, postWebhook(t, app, own, signWebhook(own, "server-secret")))
}

// Accepting a refused event can't bring in changes for another company's WABA.
func TestApp_AcceptRefusedWebhook_OtherWABARefused(t *testing.T) {
	app := newAppForWebhook(t, "")
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	phone := "acc-" + uuid.NewString()[:8]
	createWebhookTestAccount(t, app, org.ID, phone, "biz-"+phone, "secret")
	var account models.WhatsAppAccount
	require.NoError(t, app.DB.Where("phone_id = ?", phone).First(&account).Error)

	body, _ := json.Marshal(map[string]any{
		"object": "whatsapp_business_account",
		"entry": []map[string]any{{
			"id": "someone-elses-waba",
			"changes": []map[string]any{{
				"field": "message_template_status_update",
				"value": map[string]any{"event": "APPROVED", "message_template_name": "t", "message_template_language": "en"},
			}},
		}},
	})
	row := models.RefusedWebhook{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, AccountID: account.ID,
		PhoneNumberID: phone, Reason: "wrong_signature", Body: string(body),
	}
	require.NoError(t, app.DB.Create(&row).Error)

	req := testutil.NewJSONRequest(t, map[string]any{})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", account.ID.String())
	testutil.SetPathParam(req, "event_id", row.ID.String())
	require.NoError(t, app.AcceptRefusedWebhook(req))
	assert.Equal(t, fasthttp.StatusUnprocessableEntity, testutil.GetResponseStatusCode(req))

	var after models.RefusedWebhook
	require.NoError(t, app.DB.First(&after, "id = ?", row.ID).Error)
	assert.Nil(t, after.AcceptedAt)
}
