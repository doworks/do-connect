package handlers_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/calling"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// Live-call controls only reach the caller's own organisation's calls.
func TestApp_CallControls_OnlyOwnOrganisationsCalls(t *testing.T) {
	app := newTestApp(t)
	app.CallManager = calling.NewManager(&config.CallingConfig{}, nil, app.DB, app.Redis, nil, nil, nil, app.Log)

	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	require.NoError(t, app.DB.Model(&models.Organization{}).Where("id = ?", orgB.ID).
		Update("settings", models.JSONB{"calling_enabled": true}).Error)
	userB := createAdminUser(t, app, orgB.ID)
	teamB := createTeam(t, app, orgB.ID, "team-"+uuid.NewString()[:8])

	contact := testutil.CreateTestContact(t, app.DB, orgA.ID)
	callA := &models.CallLog{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgA.ID, WhatsAppAccount: "a",
		ContactID: contact.ID, WhatsAppCallID: "wacid." + uuid.NewString(), CallerPhone: contact.PhoneNumber,
		Direction: models.CallDirectionOutgoing, Status: models.CallStatusAnswered,
	}
	require.NoError(t, app.DB.Create(callA).Error)

	for name, call := range map[string]func() int{
		"hold": func() int {
			req := testutil.NewJSONRequest(t, map[string]any{})
			testutil.SetAuthContext(req, orgB.ID, userB.ID)
			testutil.SetPathParam(req, "id", callA.ID.String())
			require.NoError(t, app.HoldCall(req))
			return testutil.GetResponseStatusCode(req)
		},
		"resume": func() int {
			req := testutil.NewJSONRequest(t, map[string]any{})
			testutil.SetAuthContext(req, orgB.ID, userB.ID)
			testutil.SetPathParam(req, "id", callA.ID.String())
			require.NoError(t, app.ResumeCall(req))
			return testutil.GetResponseStatusCode(req)
		},
		"hang up": func() int {
			req := testutil.NewJSONRequest(t, map[string]any{})
			testutil.SetAuthContext(req, orgB.ID, userB.ID)
			testutil.SetPathParam(req, "id", callA.ID.String())
			require.NoError(t, app.HangupOutgoingCall(req))
			return testutil.GetResponseStatusCode(req)
		},
		"transfer": func() int {
			req := testutil.NewJSONRequest(t, map[string]any{"call_log_id": callA.ID.String(), "team_id": teamB.ID.String()})
			testutil.SetAuthContext(req, orgB.ID, userB.ID)
			require.NoError(t, app.InitiateAgentTransfer(req))
			return testutil.GetResponseStatusCode(req)
		},
	} {
		assert.Equal(t, fasthttp.StatusNotFound, call(), name)
	}

	var after models.CallLog
	require.NoError(t, app.DB.First(&after, "id = ?", callA.ID).Error)
	assert.Empty(t, after.DisconnectedBy)
}
