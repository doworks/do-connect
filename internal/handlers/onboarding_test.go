package handlers_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// signedUpAdmin signs a company up and confirms it, returning its admin.
func signedUpAdmin(t *testing.T, app *handlers.App, fakeCode func(email string) string) models.User {
	t.Helper()
	email := testutil.UniqueEmail("onb")
	signup(t, app, email)
	req := verify(t, app, email, fakeCode(email))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var user models.User
	require.NoError(t, app.DB.Where("email = ?", email).First(&user).Error)
	return user
}

func getOnboarding(t *testing.T, app *handlers.App, orgID, userID uuid.UUID) *fastglue.Request {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, orgID, userID)
	require.NoError(t, app.GetOnboarding(req))
	return req
}

func putOnboarding(t *testing.T, app *handlers.App, orgID, userID uuid.UUID, body map[string]any) *fastglue.Request {
	t.Helper()
	req := testutil.NewJSONRequest(t, body)
	req.RequestCtx.Request.Header.SetMethod("PUT")
	testutil.SetAuthContext(req, orgID, userID)
	require.NoError(t, app.UpdateOnboarding(req))
	return req
}

func TestOnboarding_AdminReadsAndSaves(t *testing.T) {
	app, fake := newSignupApp(t)
	admin := signedUpAdmin(t, app, func(e string) string { return lastCode(t, fake, e) })

	req := getOnboarding(t, app, admin.OrganizationID, admin.ID)
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var state handlers.OnboardingState
	testutil.ParseEnvelopeResponse(t, req, &state)
	assert.True(t, state.Applies)
	assert.False(t, state.Completed)
	assert.Equal(t, 1, state.Step)
	assert.Equal(t, "Acme Trading", state.CompanyName)
	assert.Equal(t, 14, state.TrialDays)
	assert.Equal(t, 14, state.TrialDaysLeft)
	assert.False(t, state.WhatsAppConnected)

	req = putOnboarding(t, app, admin.OrganizationID, admin.ID, map[string]any{
		"country": "bh", "timezone": "Asia/Bahrain", "industry": "school", "step": 2,
	})
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	testutil.ParseEnvelopeResponse(t, req, &state)
	assert.Equal(t, "BH", state.Country)
	assert.Equal(t, "Asia/Bahrain", state.Timezone)
	assert.Equal(t, "school", state.Industry)
	assert.Equal(t, 2, state.Step)

	// The time zone is the company's own setting, used by reports and calling hours.
	var org models.Organization
	require.NoError(t, app.DB.Where("id = ?", admin.OrganizationID).First(&org).Error)
	assert.Equal(t, "Asia/Bahrain", org.Settings["timezone"])

	req = putOnboarding(t, app, admin.OrganizationID, admin.ID, map[string]any{"completed": true, "step": 4})
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	testutil.ParseEnvelopeResponse(t, req, &state)
	assert.True(t, state.Completed)

	// Unknown values are refused.
	for _, body := range []map[string]any{
		{"timezone": "Mars/Base"},
		{"timezone": "Local"},
		{"industry": "bakery"},
		{"country": "BHR"},
		{"step": 5},
		{"company_name": "  "},
	} {
		req = putOnboarding(t, app, admin.OrganizationID, admin.ID, body)
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req), "%v", body)
	}
}

func TestOnboarding_AgentCannotReadOrWrite(t *testing.T) {
	app, fake := newSignupApp(t)
	admin := signedUpAdmin(t, app, func(e string) string { return lastCode(t, fake, e) })

	var agentRole models.CustomRole
	require.NoError(t, app.DB.Where("organization_id = ? AND name = ?", admin.OrganizationID, "agent").First(&agentRole).Error)
	agent := testutil.CreateTestUser(t, app.DB, admin.OrganizationID, testutil.WithRoleID(&agentRole.ID))

	req := getOnboarding(t, app, admin.OrganizationID, agent.ID)
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
	req = putOnboarding(t, app, admin.OrganizationID, agent.ID, map[string]any{"timezone": "UTC"})
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
}

func TestOnboarding_OtherCompanyCannotReadOrWrite(t *testing.T) {
	app, fake := newSignupApp(t)
	victim := signedUpAdmin(t, app, func(e string) string { return lastCode(t, fake, e) })
	other := signedUpAdmin(t, app, func(e string) string { return lastCode(t, fake, e) })
	require.NotEqual(t, victim.OrganizationID, other.OrganizationID)

	// Asking for the other company by header falls back to the caller's own.
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, other.OrganizationID, other.ID)
	testutil.SetHeader(req, "X-Organization-ID", victim.OrganizationID.String())
	require.NoError(t, app.GetOnboarding(req))
	var state handlers.OnboardingState
	testutil.ParseEnvelopeResponse(t, req, &state)

	req = testutil.NewJSONRequest(t, map[string]any{"timezone": "Asia/Tokyo", "company_name": "Taken over"})
	req.RequestCtx.Request.Header.SetMethod("PUT")
	testutil.SetAuthContext(req, other.OrganizationID, other.ID)
	testutil.SetHeader(req, "X-Organization-ID", victim.OrganizationID.String())
	require.NoError(t, app.UpdateOnboarding(req))

	var org models.Organization
	require.NoError(t, app.DB.Where("id = ?", victim.OrganizationID).First(&org).Error)
	assert.Equal(t, "Acme Trading", org.Name)
	assert.Nil(t, org.Settings["timezone"])

	// Claiming the other company in the token without membership is refused.
	req = getOnboarding(t, app, victim.OrganizationID, other.ID)
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
	req = putOnboarding(t, app, victim.OrganizationID, other.ID, map[string]any{"timezone": "Asia/Tokyo"})
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
	require.NoError(t, app.DB.Where("id = ?", victim.OrganizationID).First(&org).Error)
	assert.Nil(t, org.Settings["timezone"])
}

func TestOnboarding_ExistingCompaniesNeverSeeIt(t *testing.T) {
	app, _ := newSignupApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))

	req := getOnboarding(t, app, org.ID, admin.ID)
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var state handlers.OnboardingState
	testutil.ParseEnvelopeResponse(t, req, &state)
	assert.False(t, state.Applies)

	req = putOnboarding(t, app, org.ID, admin.ID, map[string]any{"timezone": "Asia/Tokyo"})
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(req))
}
