package handlers_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func TestImportContacts_OwnerMustBeInTheOrganization(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&testutil.CreateAdminRole(t, app.DB, org.ID).ID))
	colleague := testutil.CreateTestUser(t, app.DB, org.ID)
	stranger := testutil.CreateTestUser(t, app.DB, testutil.CreateTestOrganization(t, app.DB).ID)

	csv := "phone_number,assigned_user_id\n" +
		"97333000001," + stranger.ID.String() + "\n" +
		"97333000002," + colleague.ID.String() + "\n"
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	require.NoError(t, form.WriteField("table", "contacts"))
	part, err := form.CreateFormFile("file", "contacts.csv")
	require.NoError(t, err)
	_, _ = part.Write([]byte(csv))
	require.NoError(t, form.Close())
	req := testutil.NewRequest(t)
	req.RequestCtx.Request.Header.SetMethod("POST")
	req.RequestCtx.Request.Header.SetContentType(form.FormDataContentType())
	req.RequestCtx.Request.SetBody(body.Bytes())
	testutil.SetAuthContext(req, org.ID, admin.ID)
	require.NoError(t, app.ImportData(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req)))

	var resp struct {
		Data struct {
			Created int `json:"created"`
			Errors  int `json:"errors"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.Equal(t, 1, resp.Data.Created)
	assert.Equal(t, 1, resp.Data.Errors)
	var owned int64
	app.DB.Model(&models.Contact{}).Where("organization_id = ? AND assigned_user_id = ?", org.ID, stranger.ID).Count(&owned)
	assert.Zero(t, owned)
}

func TestListContacts_OwnerNamesOnlyFromTheOrganization(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&testutil.CreateAdminRole(t, app.DB, org.ID).ID), testutil.WithFullName("Own Admin"))
	stranger := testutil.CreateTestUser(t, app.DB, testutil.CreateTestOrganization(t, app.DB).ID, testutil.WithFullName("Someone Else"))
	mine := testutil.CreateTestContact(t, app.DB, org.ID)
	odd := testutil.CreateTestContact(t, app.DB, org.ID)
	require.NoError(t, app.DB.Model(&models.Contact{}).Where("id = ?", mine.ID).Update("assigned_user_id", admin.ID).Error)
	require.NoError(t, app.DB.Model(&models.Contact{}).Where("id = ?", odd.ID).Update("assigned_user_id", stranger.ID).Error)

	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, org.ID, admin.ID)
	require.NoError(t, app.ListContacts(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Contacts []handlers.ContactResponse `json:"contacts"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	names := map[uuid.UUID]string{}
	for _, c := range resp.Data.Contacts {
		names[c.ID] = c.AssignedUserName
	}
	assert.Equal(t, "Own Admin", names[mine.ID])
	assert.Empty(t, names[odd.ID])
}

func TestGetMessages_CursorFromAnotherOrganizationIsIgnored(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&testutil.CreateAdminRole(t, app.DB, org.ID).ID))
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	other := testutil.CreateTestOrganization(t, app.DB)
	otherContact := testutil.CreateTestContact(t, app.DB, other.ID)

	now := time.Now()
	msg := func(orgID, contactID uuid.UUID, at time.Time) *models.Message {
		m := &models.Message{
			BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgID, ContactID: contactID,
			WhatsAppAccount: "acct", Direction: models.DirectionIncoming, MessageType: models.MessageTypeText,
			Content: "hi", Status: models.MessageStatusReceived,
		}
		require.NoError(t, app.DB.Create(m).Error)
		require.NoError(t, app.DB.Model(&models.Message{}).Where("id = ?", m.ID).Update("created_at", at).Error)
		return m
	}
	msg(org.ID, contact.ID, now.Add(-time.Minute))
	cursor := msg(other.ID, otherContact.ID, now.Add(-time.Hour))

	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, org.ID, admin.ID)
	testutil.SetPathParam(req, "id", contact.ID.String())
	testutil.SetQueryParam(req, "before_id", cursor.ID.String())
	require.NoError(t, app.GetMessages(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Messages []json.RawMessage `json:"messages"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.Len(t, resp.Data.Messages, 1)
}
