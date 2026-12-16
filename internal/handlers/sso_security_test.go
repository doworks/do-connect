package handlers_test

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// ssoCallback stores a state for orgID and runs the callback for provider.
func ssoCallback(t *testing.T, app *handlers.App, orgID uuid.UUID, provider string) *fastglue.Request {
	t.Helper()
	nonce := "n-" + uuid.New().String()[:12]
	state := handlers.SSOState{OrgID: orgID.String(), Provider: provider, Nonce: nonce, ExpiresAt: time.Now().Add(5 * time.Minute)}
	stored, _ := json.Marshal(state)
	require.NoError(t, app.Redis.Set(context.Background(), "sso:state:"+nonce, stored, 5*time.Minute).Err())

	req := testutil.NewGETRequest(t)
	testutil.SetPathParam(req, "provider", provider)
	testutil.SetQueryParam(req, "code", "c")
	testutil.SetQueryParam(req, "state", nonce)
	require.NoError(t, app.CallbackSSO(req))
	return req
}

func ssoLocation(req *fastglue.Request) string {
	return string(req.RequestCtx.Response.Header.Peek("Location"))
}

func TestSSO_SettingsNeedSSOPermission(t *testing.T) {
	app := newSSOApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	agentRole := testutil.CreateAgentRole(t, app.DB, org.ID)
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&agentRole.ID))
	require.NoError(t, app.DB.Create(&models.SSOProvider{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Provider: "google",
		ClientID: "id", ClientSecret: "s", IsEnabled: true,
	}).Error)

	get := testutil.NewGETRequest(t)
	testutil.SetAuthContext(get, org.ID, agent.ID)
	require.NoError(t, app.GetSSOSettings(get))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(get))

	put := testutil.NewJSONRequest(t, map[string]any{"client_id": "evil", "is_enabled": true})
	testutil.SetAuthContext(put, org.ID, agent.ID)
	testutil.SetPathParam(put, "provider", "google")
	require.NoError(t, app.UpdateSSOProvider(put))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(put))

	del := testutil.NewRequest(t)
	testutil.SetAuthContext(del, org.ID, agent.ID)
	testutil.SetPathParam(del, "provider", "google")
	require.NoError(t, app.DeleteSSOProvider(del))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(del))

	var stored models.SSOProvider
	require.NoError(t, app.DB.Where("organization_id = ? AND provider = ?", org.ID, "google").First(&stored).Error)
	assert.Equal(t, "id", stored.ClientID)
}

func TestSSO_InitPicksOrganizationBySlug(t *testing.T) {
	app := newSSOApp(t)
	require.NoError(t, app.DB.Exec("DELETE FROM sso_providers").Error)
	fake := newFakeOAuth(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, orgA.ID, fake)
	createCustomSSOProvider(t, app, orgB.ID, fake)

	// Without an org the provider is ambiguous.
	req := testutil.NewGETRequest(t)
	req.RequestCtx.Request.SetRequestURI("http://example.test/api/auth/sso/custom/init")
	testutil.SetPathParam(req, "provider", "custom")
	require.NoError(t, app.InitSSO(req))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

	// With orgB's slug the state is orgB's.
	req = testutil.NewGETRequest(t)
	req.RequestCtx.Request.SetRequestURI("http://example.test/api/auth/sso/custom/init?org=" + orgB.Slug)
	req.RequestCtx.Request.SetHost("example.test")
	testutil.SetPathParam(req, "provider", "custom")
	require.NoError(t, app.InitSSO(req))
	require.Equal(t, fasthttp.StatusTemporaryRedirect, testutil.GetResponseStatusCode(req))
	parsed, err := url.Parse(ssoLocation(req))
	require.NoError(t, err)
	got, err := app.Redis.Get(context.Background(), "sso:state:"+parsed.Query().Get("state")).Bytes()
	require.NoError(t, err)
	var stored handlers.SSOState
	require.NoError(t, json.Unmarshal(got, &stored))
	assert.Equal(t, orgB.ID.String(), stored.OrgID)
}

func TestSSO_CallbackRefusesUserOfAnotherOrganization(t *testing.T) {
	app := newSSOApp(t)
	fake := newFakeOAuth(t)
	email := testutil.UniqueEmail("sso-other-org")
	fake.UserEmail = email
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, orgA.ID, fake, func(p *models.SSOProvider) { p.AllowAutoCreate = true })
	// The person exists only in orgB.
	testutil.CreateTestUser(t, app.DB, orgB.ID, testutil.WithEmail(email))

	req := ssoCallback(t, app, orgA.ID, "custom")
	assert.Contains(t, ssoLocation(req), "not+a+member")
	assert.Empty(t, testutil.GetResponseCookie(req, "whm_access"))
}

func TestSSO_CallbackSessionIsForTheSignInOrganization(t *testing.T) {
	app := newSSOApp(t)
	fake := newFakeOAuth(t)
	email := testutil.UniqueEmail("sso-member")
	fake.UserEmail = email
	home := testutil.CreateTestOrganization(t, app.DB)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, orgA.ID, fake, func(p *models.SSOProvider) { p.AllowAutoCreate = false })
	user := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithEmail(email))
	role := testutil.CreateAgentRole(t, app.DB, orgA.ID)
	require.NoError(t, app.DB.Create(&models.UserOrganization{UserID: user.ID, OrganizationID: orgA.ID, RoleID: &role.ID}).Error)

	req := ssoCallback(t, app, orgA.ID, "custom")
	require.Contains(t, ssoLocation(req), "/auth/sso/callback")
	claims := parseAccessCookie(t, req)
	assert.Equal(t, orgA.ID, claims.OrganizationID)
}

func TestSSO_CallbackRefusesUnverifiedEmail(t *testing.T) {
	app := newSSOApp(t)
	fake := newFakeOAuth(t)
	email := testutil.UniqueEmail("sso-unverified")
	fake.UserEmail = email
	no := false
	fake.EmailVerified = &no
	org := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, org.ID, fake)
	testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithEmail(email))

	req := ssoCallback(t, app, org.ID, "custom")
	assert.Contains(t, ssoLocation(req), "not+verified")
	assert.Empty(t, testutil.GetResponseCookie(req, "whm_access"))
}

func TestSSO_CallbackRefusesDifferentLinkedAccount(t *testing.T) {
	app := newSSOApp(t)
	fake := newFakeOAuth(t)
	email := testutil.UniqueEmail("sso-linked")
	fake.UserEmail = email
	fake.UserID = "someone-else"
	org := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, org.ID, fake)
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithEmail(email))
	require.NoError(t, app.DB.Model(user).Updates(map[string]any{"sso_provider": "custom", "sso_provider_id": "the-real-one"}).Error)

	req := ssoCallback(t, app, org.ID, "custom")
	assert.Contains(t, ssoLocation(req), "linked+to+a+different")
	assert.Empty(t, testutil.GetResponseCookie(req, "whm_access"))
}

func TestSSO_SharedServerRefusesCustomProvider(t *testing.T) {
	app := newSSOApp(t)
	app.Config.Cloud.Shared = true
	fake := newFakeOAuth(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	createCustomSSOProvider(t, app, org.ID, fake)

	put := testutil.NewJSONRequest(t, map[string]any{
		"client_id": "id", "client_secret": "s", "is_enabled": true,
		"auth_url": fake.AuthURL(), "token_url": fake.TokenURL(), "user_info_url": fake.UserInfoURL(),
	})
	testutil.SetAuthContext(put, org.ID, ssoAdmin(t, app, org.ID))
	testutil.SetPathParam(put, "provider", "custom")
	require.NoError(t, app.UpdateSSOProvider(put))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(put))

	init := testutil.NewGETRequest(t)
	init.RequestCtx.Request.SetRequestURI("http://example.test/api/auth/sso/custom/init?org=" + org.Slug)
	testutil.SetPathParam(init, "provider", "custom")
	require.NoError(t, app.InitSSO(init))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(init))

	email := testutil.UniqueEmail("sso-shared")
	fake.UserEmail = email
	testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithEmail(email))
	cb := ssoCallback(t, app, org.ID, "custom")
	assert.Empty(t, testutil.GetResponseCookie(cb, "whm_access"))
}
