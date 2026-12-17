package handlers_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/mailer"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// createTestInvitation stores an invitation and returns its link token.
func createTestInvitation(t *testing.T, app *handlers.App, orgID, roleID uuid.UUID, email string, validFor time.Duration) string {
	t.Helper()
	buf := make([]byte, 32)
	_, err := rand.Read(buf)
	require.NoError(t, err)
	token := "inv_" + base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	require.NoError(t, app.DB.Create(&models.Invitation{
		OrganizationID: orgID,
		RoleID:         roleID,
		Email:          email,
		TokenHash:      hex.EncodeToString(sum[:]),
		ExpiresAt:      time.Now().Add(validFor),
		CreatedBy:      uuid.New(),
	}).Error)
	return token
}

func registerWith(t *testing.T, app *handlers.App, body map[string]any) (int, []byte) {
	t.Helper()
	req := testutil.NewJSONRequest(t, body)
	require.NoError(t, app.Register(req))
	return testutil.GetResponseStatusCode(req), testutil.GetResponseBody(req)
}

func TestRegister_OrganizationIDNoLongerJoinsAnOrg(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)
	email := testutil.UniqueEmail("no-invite")

	status, _ := registerWith(t, app, map[string]any{
		"email": email, "password": "securepassword123", "full_name": "X",
		"organization_id": org.ID.String(),
	})
	assert.Equal(t, fasthttp.StatusBadRequest, status)

	var count int64
	app.DB.Model(&models.User{}).Where("email = ?", email).Count(&count)
	assert.Zero(t, count)
}

func TestRegister_InvitationIsSingleUse(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)
	token := createTestInvitation(t, app, org.ID, role.ID, "", time.Hour)

	status, _ := registerWith(t, app, map[string]any{
		"email": testutil.UniqueEmail("first"), "password": "securepassword123", "full_name": "First", "invite": token,
	})
	require.Equal(t, fasthttp.StatusOK, status)

	second := testutil.UniqueEmail("second")
	status, body := registerWith(t, app, map[string]any{
		"email": second, "password": "securepassword123", "full_name": "Second", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, string(body), "no longer valid")
	var count int64
	app.DB.Model(&models.User{}).Where("email = ?", second).Count(&count)
	assert.Zero(t, count)
}

func TestRegister_ExpiredRevokedAndUnknownInvitationsRefused(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)

	expired := createTestInvitation(t, app, org.ID, role.ID, "", -time.Minute)
	revoked := createTestInvitation(t, app, org.ID, role.ID, "", time.Hour)
	sum := sha256.Sum256([]byte(revoked))
	require.NoError(t, app.DB.Model(&models.Invitation{}).Where("token_hash = ?", hex.EncodeToString(sum[:])).
		Update("revoked_at", time.Now()).Error)

	for name, token := range map[string]string{"expired": expired, "revoked": revoked, "unknown": "inv_nope"} {
		status, _ := registerWith(t, app, map[string]any{
			"email": testutil.UniqueEmail(name), "password": "securepassword123", "full_name": "X", "invite": token,
		})
		assert.Equal(t, fasthttp.StatusBadRequest, status, name)
	}
}

func TestRegister_EmailLockedInvitation(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)
	invited := testutil.UniqueEmail("invited")
	token := createTestInvitation(t, app, org.ID, role.ID, invited, time.Hour)

	status, body := registerWith(t, app, map[string]any{
		"email": testutil.UniqueEmail("someone-else"), "password": "securepassword123", "full_name": "X", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, string(body), "different email")

	status, _ = registerWith(t, app, map[string]any{
		"email": invited, "password": "securepassword123", "full_name": "Invited", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusOK, status)
}

func TestRegister_ValidatesEmailAndPassword(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)
	token := createTestInvitation(t, app, org.ID, role.ID, "", time.Hour)

	status, _ := registerWith(t, app, map[string]any{
		"email": "not-an-email", "password": "securepassword123", "full_name": "X", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusBadRequest, status)

	status, _ = registerWith(t, app, map[string]any{
		"email": testutil.UniqueEmail("short"), "password": "short", "full_name": "X", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusBadRequest, status)

	// Neither attempt used up the invitation.
	status, _ = registerWith(t, app, map[string]any{
		"email": testutil.UniqueEmail("ok"), "password": "securepassword123", "full_name": "X", "invite": token,
	})
	assert.Equal(t, fasthttp.StatusOK, status)
}

func TestRegister_UsesInvitationRole(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	testutil.CreateTestRoleExact(t, app.DB, org.ID, "agent", true, true, nil)
	manager := testutil.CreateTestRoleExact(t, app.DB, org.ID, "manager", true, false, nil)
	token := createTestInvitation(t, app, org.ID, manager.ID, "", time.Hour)
	email := testutil.UniqueEmail("as-manager")

	status, _ := registerWith(t, app, map[string]any{
		"email": email, "password": "securepassword123", "full_name": "M", "invite": token,
	})
	require.Equal(t, fasthttp.StatusOK, status)
	var user models.User
	require.NoError(t, app.DB.Where("email = ?", email).First(&user).Error)
	var uo models.UserOrganization
	require.NoError(t, app.DB.Where("user_id = ? AND organization_id = ?", user.ID, org.ID).First(&uo).Error)
	require.NotNil(t, uo.RoleID)
	assert.Equal(t, manager.ID, *uo.RoleID)
}

func TestInvitations_CreateListRevoke(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))
	agentRole := testutil.CreateAgentRole(t, app.DB, org.ID)
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&agentRole.ID))

	// Agents can't create invitations.
	req := testutil.NewJSONRequest(t, map[string]any{"role_id": agentRole.ID.String()})
	testutil.SetAuthContext(req, org.ID, agent.ID)
	require.NoError(t, app.CreateInvitation(req))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))

	// A role from another organization is refused.
	other := testutil.CreateTestOrganization(t, app.DB)
	otherRole := testutil.CreateAdminRole(t, app.DB, other.ID)
	req = testutil.NewJSONRequest(t, map[string]any{"role_id": otherRole.ID.String()})
	testutil.SetAuthContext(req, org.ID, admin.ID)
	require.NoError(t, app.CreateInvitation(req))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

	req = testutil.NewJSONRequest(t, map[string]any{"role_id": agentRole.ID.String(), "email": "invitee@example.com"})
	testutil.SetAuthContext(req, org.ID, admin.ID)
	require.NoError(t, app.CreateInvitation(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var created struct {
		Data handlers.InvitationResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &created))
	assert.NotEmpty(t, created.Data.Token)
	assert.Equal(t, "pending", created.Data.Status)
	assert.WithinDuration(t, time.Now().Add(7*24*time.Hour), created.Data.ExpiresAt, time.Minute)

	// The token itself is not stored.
	var stored models.Invitation
	require.NoError(t, app.DB.Where("id = ?", created.Data.ID).First(&stored).Error)
	assert.NotEqual(t, created.Data.Token, stored.TokenHash)

	// The sign-up page can check it.
	check := testutil.NewJSONRequest(t, map[string]any{"token": created.Data.Token})
	require.NoError(t, app.CheckInvitation(check))
	assert.Contains(t, string(testutil.GetResponseBody(check)), `"status":"pending"`)
	assert.Contains(t, string(testutil.GetResponseBody(check)), org.Name)

	list := testutil.NewGETRequest(t)
	testutil.SetAuthContext(list, org.ID, admin.ID)
	require.NoError(t, app.ListInvitations(list))
	var listed struct {
		Data struct {
			Invitations []handlers.InvitationResponse `json:"invitations"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(list), &listed))
	require.Len(t, listed.Data.Invitations, 1)
	assert.Empty(t, listed.Data.Invitations[0].Token, "the token is shown only once")

	// Another organization's admin can't revoke it.
	otherAdmin := testutil.CreateTestUser(t, app.DB, other.ID, testutil.WithRoleID(&otherRole.ID))
	rev := testutil.NewRequest(t)
	testutil.SetAuthContext(rev, other.ID, otherAdmin.ID)
	testutil.SetPathParam(rev, "id", created.Data.ID.String())
	require.NoError(t, app.RevokeInvitation(rev))
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(rev))

	rev = testutil.NewRequest(t)
	testutil.SetAuthContext(rev, org.ID, admin.ID)
	testutil.SetPathParam(rev, "id", created.Data.ID.String())
	require.NoError(t, app.RevokeInvitation(rev))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(rev))

	check = testutil.NewJSONRequest(t, map[string]any{"token": created.Data.Token})
	require.NoError(t, app.CheckInvitation(check))
	assert.Contains(t, string(testutil.GetResponseBody(check)), `"status":"revoked"`)
	assert.NotContains(t, string(testutil.GetResponseBody(check)), org.Name)
}

// With email set up, an invitation for an address is emailed there with the
// link; without an address, or without email, nothing is sent.
func TestInvitations_EmailedWhenEmailIsSetUp(t *testing.T) {
	app := newTestApp(t)
	fake := &mailer.Fake{}
	app.SetMailer(fake)
	app.Config.Email.AppURL = "https://chat.example.org"
	org := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))
	agentRole := testutil.CreateAgentRole(t, app.DB, org.ID)

	create := func(body map[string]any) handlers.InvitationResponse {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, org.ID, admin.ID)
		require.NoError(t, app.CreateInvitation(req))
		require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req)))
		var out struct {
			Data handlers.InvitationResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &out))
		return out.Data
	}

	inv := create(map[string]any{"role_id": agentRole.ID.String(), "email": "new.agent@example.org", "language": "ar"})
	assert.True(t, inv.Emailed)
	sent := fake.Sent()
	require.Len(t, sent, 1)
	assert.Equal(t, "new.agent@example.org", sent[0].To)
	assert.Contains(t, sent[0].Text, "https://chat.example.org/register?invite="+inv.Token)
	assert.Contains(t, sent[0].Text, "قبول الدعوة")

	open := create(map[string]any{"role_id": agentRole.ID.String()})
	assert.False(t, open.Emailed)
	assert.Len(t, fake.Sent(), 1)

	app.Config.Email.AppURL = ""
	noURL := create(map[string]any{"role_id": agentRole.ID.String(), "email": "other@example.org"})
	assert.False(t, noURL.Emailed)
	assert.Len(t, fake.Sent(), 1)
}

// The answer to registering carries the role's permissions, as Login's does,
// so the web app can open the right first page.
func TestRegister_AnswerCarriesPermissions(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	agent := testutil.CreateAgentRole(t, app.DB, org.ID)
	token := createTestInvitation(t, app, org.ID, agent.ID, "", time.Hour)

	status, body := registerWith(t, app, map[string]any{
		"email": testutil.UniqueEmail("perms"), "password": "securepassword123", "full_name": "P", "invite": token,
	})
	require.Equal(t, fasthttp.StatusOK, status, string(body))
	var resp struct {
		Data struct {
			User struct {
				Role struct {
					Permissions []struct {
						Resource string `json:"resource"`
						Action   string `json:"action"`
					} `json:"permissions"`
				} `json:"role"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	keys := map[string]bool{}
	for _, p := range resp.Data.User.Role.Permissions {
		keys[p.Resource+":"+p.Action] = true
	}
	assert.True(t, keys["chat:read"], "chat:read missing from %v", keys)
}
