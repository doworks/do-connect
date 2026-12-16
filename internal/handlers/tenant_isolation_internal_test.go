package handlers

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolationAccount stores an account for orgID with the given number and WABA.
func isolationAccount(t *testing.T, app *App, orgID uuid.UUID, phoneID, wabaID string) *models.WhatsAppAccount {
	t.Helper()
	acc := &models.WhatsAppAccount{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		OrganizationID: orgID,
		Name:           "iso-" + uuid.NewString()[:8],
		PhoneID:        phoneID,
		BusinessID:     wabaID,
		AccessToken:    "tok",
		APIVersion:     "v18.0",
		Status:         "active",
	}
	require.NoError(t, app.DB.Create(acc).Error)
	return acc
}

func isolationMessage(t *testing.T, app *App, orgID uuid.UUID, accountName, wamid string) *models.Message {
	t.Helper()
	contact := testutil.CreateTestContact(t, app.DB, orgID)
	msg := &models.Message{
		BaseModel:         models.BaseModel{ID: uuid.New()},
		OrganizationID:    orgID,
		WhatsAppAccount:   accountName,
		ContactID:         contact.ID,
		WhatsAppMessageID: wamid,
		Direction:         models.DirectionOutgoing,
		MessageType:       models.MessageTypeText,
		Content:           "hello",
		Status:            models.MessageStatusSent,
	}
	require.NoError(t, app.DB.Create(msg).Error)
	return msg
}

// Where old servers still have two accounts with one number, incoming events go
// to the oldest, every time.
func TestGetWhatsAppAccountCached_OldestAccountKeepsTheNumber(t *testing.T) {
	app := webhookTestApp(t)
	orgOld := testutil.CreateTestOrganization(t, app.DB)
	orgNew := testutil.CreateTestOrganization(t, app.DB)
	phone := "dup-" + uuid.NewString()[:8]

	older := isolationAccount(t, app, orgOld.ID, phone, "w1")
	require.NoError(t, app.DB.Model(older).Update("created_at", time.Now().Add(-time.Hour)).Error)
	// The newer one gets the smaller ID, so ordering by ID alone would pick it.
	newer := &models.WhatsAppAccount{
		BaseModel:      models.BaseModel{ID: uuid.MustParse("00000000-0000-4000-8000-" + uuid.NewString()[24:])},
		OrganizationID: orgNew.ID, Name: "iso-new-" + uuid.NewString()[:8],
		PhoneID: phone, BusinessID: "w2", AccessToken: "tok", Status: "active",
	}
	require.NoError(t, app.DB.Create(newer).Error)
	app.InvalidateWhatsAppAccountCache(phone)

	got, err := app.getWhatsAppAccountCached(phone)
	require.NoError(t, err)
	assert.Equal(t, older.ID, got.ID)
	assert.Equal(t, orgOld.ID, got.OrganizationID)
}

// A status for one organisation's number never changes another's message.
func TestProcessStatusUpdate_OnlyOwnOrganisation(t *testing.T) {
	app := webhookTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	accA := isolationAccount(t, app, orgA.ID, "iso-a-"+uuid.NewString()[:8], "wa")
	accB := isolationAccount(t, app, orgB.ID, "iso-b-"+uuid.NewString()[:8], "wb")
	wamid := "wamid." + uuid.NewString()
	msgA := isolationMessage(t, app, orgA.ID, accA.Name, wamid)

	app.processStatusUpdate(accB.PhoneID, WebhookStatus{ID: wamid, Status: "failed",
		Errors: []WebhookStatusError{{Code: 1, Title: "x"}}})

	var after models.Message
	require.NoError(t, app.DB.First(&after, "id = ?", msgA.ID).Error)
	assert.Equal(t, models.MessageStatusSent, after.Status)

	app.processStatusUpdate(accA.PhoneID, WebhookStatus{ID: wamid, Status: "delivered"})
	require.NoError(t, app.DB.First(&after, "id = ?", msgA.ID).Error)
	assert.Equal(t, models.MessageStatusDelivered, after.Status)
}

// A reaction only lands on the organisation's own messages, and wildcards in
// the reacted-to ID match nothing.
func TestHandleIncomingReaction_OnlyOwnOrganisation(t *testing.T) {
	app := webhookTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	accA := isolationAccount(t, app, orgA.ID, "iso-a-"+uuid.NewString()[:8], "wa")
	accB := isolationAccount(t, app, orgB.ID, "iso-b-"+uuid.NewString()[:8], "wb")
	suffix := uuid.NewString()
	wamid := "wamid.HBgLOTczMzMzFQIAERgS" + suffix
	msgA := isolationMessage(t, app, orgA.ID, accA.Name, wamid)
	ownB := isolationMessage(t, app, orgB.ID, accB.Name, "wamid.own-"+uuid.NewString())

	// Same message ID, and the suffix match, from another organisation's number.
	app.handleIncomingReaction(accB, "97333333333", wamid, "👍", "")
	app.handleIncomingReaction(accB, "97333333333", "wamid.xxFQIAEhgU"+suffix, "👍", "")
	// A wildcard suffix in the organisation's own chats.
	app.handleIncomingReaction(accB, "97333333333", "wamid.xxFQIAEhgU%", "😀", "")

	for _, id := range []uuid.UUID{msgA.ID, ownB.ID} {
		var m models.Message
		require.NoError(t, app.DB.First(&m, "id = ?", id).Error)
		assert.Nil(t, m.Metadata["reactions"], "message %s must not get the reaction", id)
	}

	app.handleIncomingReaction(accA, "97333333333", wamid, "👍", "")
	var got models.Message
	require.NoError(t, app.DB.First(&got, "id = ?", msgA.ID).Error)
	assert.NotNil(t, got.Metadata["reactions"])
}

// Template status updates change only the templates of the WABA's own
// organisation, even when another organisation uses the same account name.
func TestProcessTemplateStatusUpdate_OnlyOwnOrganisation(t *testing.T) {
	app := webhookTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	waba := "waba-" + uuid.NewString()[:8]
	accB := isolationAccount(t, app, orgB.ID, "iso-b-"+uuid.NewString()[:8], waba)
	name := "tpl_" + uuid.NewString()[:8]
	mk := func(orgID uuid.UUID) *models.Template {
		tpl := &models.Template{
			BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgID, WhatsAppAccount: accB.Name,
			Name: name, Language: "en", Category: "UTILITY", Status: "PENDING", BodyContent: "hi",
		}
		require.NoError(t, app.DB.Create(tpl).Error)
		return tpl
	}
	tplA, tplB := mk(orgA.ID), mk(orgB.ID)

	app.processTemplateStatusUpdate(waba, "APPROVED", name, "en", "")

	var a, b models.Template
	require.NoError(t, app.DB.First(&a, "id = ?", tplA.ID).Error)
	require.NoError(t, app.DB.First(&b, "id = ?", tplB.ID).Error)
	assert.Equal(t, "PENDING", a.Status)
	assert.Equal(t, "APPROVED", b.Status)
}

// A call event from one organisation's number never ends another's call.
func TestProcessCallWebhook_OrphanedEventOnlyOwnOrganisation(t *testing.T) {
	app := webhookTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	accA := isolationAccount(t, app, orgA.ID, "iso-a-"+uuid.NewString()[:8], "wa")
	accB := isolationAccount(t, app, orgB.ID, "iso-b-"+uuid.NewString()[:8], "wb")
	contact := testutil.CreateTestContact(t, app.DB, orgA.ID)
	callID := "wacid." + uuid.NewString()
	callLog := &models.CallLog{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgA.ID, WhatsAppAccount: accA.Name,
		ContactID: contact.ID, WhatsAppCallID: callID, CallerPhone: contact.PhoneNumber,
		Direction: models.CallDirectionOutgoing, Status: models.CallStatusAnswered,
	}
	require.NoError(t, app.DB.Create(callLog).Error)

	event := map[string]any{"id": callID, "event": "terminate", "direction": "BUSINESS_INITIATED", "duration": 5}
	app.processCallWebhook(accB.PhoneID, event)

	var after models.CallLog
	require.NoError(t, app.DB.First(&after, "id = ?", callLog.ID).Error)
	assert.Equal(t, models.CallStatusAnswered, after.Status)

	app.processCallWebhook(accA.PhoneID, event)
	require.NoError(t, app.DB.First(&after, "id = ?", callLog.ID).Error)
	assert.NotEqual(t, models.CallStatusAnswered, after.Status)
}

// An incoming message is a duplicate only if its organisation already has it.
func TestProcessQueuedMessage_DuplicateCheckIsPerOrganisation(t *testing.T) {
	app := webhookTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	accA := isolationAccount(t, app, orgA.ID, "iso-a-"+uuid.NewString()[:8], "wa")
	accB := isolationAccount(t, app, orgB.ID, "iso-b-"+uuid.NewString()[:8], "wb")
	wamid := "wamid." + uuid.NewString()
	isolationMessage(t, app, orgA.ID, accA.Name, wamid)

	row := &models.IncomingWebhook{BaseModel: models.BaseModel{ID: uuid.New()}, PhoneNumberID: accB.PhoneID, WhatsAppMessageID: wamid, Body: "{}"}
	require.NoError(t, app.DB.Create(row).Error)
	msg := IncomingTextMessage{ID: wamid, From: "97300000001", Type: "text"}
	msg.Text = &struct {
		Body string `json:"body"`
	}{Body: "hi"}
	app.processQueuedMessage(row, msg)
	app.WaitForBackgroundTasks()

	var inB int64
	app.DB.Model(&models.Message{}).Where("organization_id = ? AND whats_app_message_id = ?", orgB.ID, wamid).Count(&inB)
	assert.Equal(t, int64(1), inB, "organisation B's message is saved although A has one with the same ID")
}
