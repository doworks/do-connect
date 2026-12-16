package handlers_test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"golang.org/x/crypto/bcrypt"
)

// addMembership puts user into org with role.
func addMembership(t *testing.T, app *handlers.App, userID, orgID, roleID uuid.UUID) {
	t.Helper()
	require.NoError(t, app.DB.Create(&models.UserOrganization{UserID: userID, OrganizationID: orgID, RoleID: &roleID}).Error)
}

// --- I-1: roles need role permissions ---

func TestRoles_AgentCannotListOrChangeRoles(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	agentRole := testutil.CreateAgentRole(t, app.DB, org.ID)
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&agentRole.ID))

	list := testutil.NewGETRequest(t)
	testutil.SetAuthContext(list, org.ID, agent.ID)
	require.NoError(t, app.ListRoles(list))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(list))

	get := testutil.NewGETRequest(t)
	testutil.SetAuthContext(get, org.ID, agent.ID)
	testutil.SetPathParam(get, "id", agentRole.ID.String())
	require.NoError(t, app.GetRole(get))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(get))

	create := testutil.NewJSONRequest(t, map[string]any{
		"name": "everything", "is_default": true, "permissions": []string{"users:write", "roles:write"},
	})
	testutil.SetAuthContext(create, org.ID, agent.ID)
	require.NoError(t, app.CreateRole(create))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(create))
	var count int64
	app.DB.Model(&models.CustomRole{}).Where("organization_id = ? AND name = ?", org.ID, "everything").Count(&count)
	assert.Zero(t, count)

	update := testutil.NewJSONRequest(t, map[string]any{"permissions": []string{"users:write"}})
	testutil.SetAuthContext(update, org.ID, agent.ID)
	testutil.SetPathParam(update, "id", agentRole.ID.String())
	require.NoError(t, app.UpdateRole(update))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(update))

	del := testutil.NewRequest(t)
	testutil.SetAuthContext(del, org.ID, agent.ID)
	testutil.SetPathParam(del, "id", agentRole.ID.String())
	require.NoError(t, app.DeleteRole(del))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(del))
}

func TestRoles_CannotGivePermissionsYouLack(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleWithKeys(t, app.DB, org.ID, "role-editor", []string{"roles:read", "roles:write", "chat:read"})
	editor := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))

	req := testutil.NewJSONRequest(t, map[string]any{"name": "more", "permissions": []string{"chat:read", "users:write"}})
	testutil.SetAuthContext(req, org.ID, editor.ID)
	require.NoError(t, app.CreateRole(req))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))

	req = testutil.NewJSONRequest(t, map[string]any{"name": "same", "permissions": []string{"chat:read"}})
	testutil.SetAuthContext(req, org.ID, editor.ID)
	require.NoError(t, app.CreateRole(req))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
}

// --- I-4: organizations list ---

func TestListOrganizations_OnlyOwnOrganizations(t *testing.T) {
	app := newTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	stranger := testutil.CreateTestOrganization(t, app.DB)
	roleA := testutil.CreateAdminRole(t, app.DB, orgA.ID)
	roleB := testutil.CreateAgentRole(t, app.DB, orgB.ID)
	user := testutil.CreateTestUser(t, app.DB, orgA.ID, testutil.WithRoleID(&roleA.ID))
	addMembership(t, app, user.ID, orgB.ID, roleB.ID)

	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, orgA.ID, user.ID)
	require.NoError(t, app.ListOrganizations(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data struct {
			Organizations []handlers.OrganizationResponse `json:"organizations"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	ids := map[uuid.UUID]bool{}
	for _, o := range resp.Data.Organizations {
		ids[o.ID] = true
	}
	assert.True(t, ids[orgA.ID])
	assert.True(t, ids[orgB.ID])
	assert.False(t, ids[stranger.ID], "organizations the caller doesn't belong to must not be listed")
}

// --- I-5: credentials of people in several organizations ---

func TestUpdateUser_AdminCannotChangeCredentialsOfMultiOrgUser(t *testing.T) {
	app := newTestApp(t)
	home := testutil.CreateTestOrganization(t, app.DB)
	other := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, home.ID)
	admin := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithRoleID(&adminRole.ID))
	agentRole := testutil.CreateAgentRole(t, app.DB, home.ID)
	target := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithRoleID(&agentRole.ID))
	otherRole := testutil.CreateAdminRole(t, app.DB, other.ID)
	addMembership(t, app, target.ID, other.ID, otherRole.ID)

	for name, body := range map[string]map[string]any{
		"password":   {"password": "taken-over-123"},
		"email":      {"email": testutil.UniqueEmail("changed")},
		"deactivate": {"is_active": false},
	} {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, home.ID, admin.ID)
		testutil.SetPathParam(req, "id", target.ID.String())
		require.NoError(t, app.UpdateUser(req))
		assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req), name)
	}

	var stored models.User
	require.NoError(t, app.DB.Where("id = ?", target.ID).First(&stored).Error)
	assert.Equal(t, target.Email, stored.Email)
	assert.True(t, stored.IsActive)
	assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("password123")))

	// The name is still the admin's to change.
	req := testutil.NewJSONRequest(t, map[string]any{"full_name": "Renamed"})
	testutil.SetAuthContext(req, home.ID, admin.ID)
	testutil.SetPathParam(req, "id", target.ID.String())
	require.NoError(t, app.UpdateUser(req))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	// A single-organization user's password can still be reset by the admin.
	solo := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithRoleID(&agentRole.ID))
	req = testutil.NewJSONRequest(t, map[string]any{"password": "reset-by-admin-1"})
	testutil.SetAuthContext(req, home.ID, admin.ID)
	testutil.SetPathParam(req, "id", solo.ID.String())
	require.NoError(t, app.UpdateUser(req))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
}

func TestUpdateUser_SelfPasswordChangeNeedsCurrentPassword(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)

	req := testutil.NewJSONRequest(t, map[string]any{"password": "new-password-1"})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", user.ID.String())
	require.NoError(t, app.UpdateUser(req))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

	req = testutil.NewJSONRequest(t, map[string]any{"password": "new-password-1", "current_password": "wrong"})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", user.ID.String())
	require.NoError(t, app.UpdateUser(req))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

	req = testutil.NewJSONRequest(t, map[string]any{"password": "new-password-1", "current_password": "password123"})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", user.ID.String())
	require.NoError(t, app.UpdateUser(req))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
}

func TestDeleteUser_MultiOrgUserIsOnlyRemovedFromThisOrg(t *testing.T) {
	app := newTestApp(t)
	home := testutil.CreateTestOrganization(t, app.DB)
	other := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, home.ID)
	admin := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithRoleID(&adminRole.ID))
	target := testutil.CreateTestUser(t, app.DB, home.ID, testutil.WithRoleID(&adminRole.ID))
	otherRole := testutil.CreateAgentRole(t, app.DB, other.ID)
	addMembership(t, app, target.ID, other.ID, otherRole.ID)

	req := testutil.NewRequest(t)
	testutil.SetAuthContext(req, home.ID, admin.ID)
	testutil.SetPathParam(req, "id", target.ID.String())
	require.NoError(t, app.DeleteUser(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	var stored models.User
	require.NoError(t, app.DB.Where("id = ?", target.ID).First(&stored).Error, "account must survive")
	assert.Equal(t, other.ID, stored.OrganizationID, "home moves to an organization they still belong to")
	assert.False(t, app.HasPermission(target.ID, "users", "read", home.ID))
	assert.True(t, app.HasPermission(target.ID, "chat", "read", other.ID))
}

// --- I-6: removed members lose access ---

func TestRemoveMember_FromHomeOrgRevokesEverything(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	adminRole := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))
	target := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&adminRole.ID))
	key := createTestAPIKey(t, app, org.ID, target.ID, "removed member key")
	device := models.MobileDevice{OrganizationID: org.ID, UserID: target.ID, TokenHash: uuid.New().String()[:32], LastSeenAt: time.Now()}
	require.NoError(t, app.DB.Create(&device).Error)

	// Warm the permission cache, as a live session would.
	require.True(t, app.HasPermission(target.ID, "users", "read", org.ID))

	// A session started before removal.
	before := testutil.NewJSONRequest(t, map[string]any{"email": target.Email, "password": "password123"})
	require.NoError(t, app.Login(before))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(before))
	refresh := testutil.GetResponseCookie(before, "whm_refresh")
	require.NotEmpty(t, refresh)

	req := testutil.NewRequest(t)
	testutil.SetAuthContext(req, org.ID, admin.ID)
	testutil.SetPathParam(req, "member_id", target.ID.String())
	require.NoError(t, app.RemoveOrganizationMember(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	assert.False(t, app.HasPermission(target.ID, "users", "read", org.ID), "no home-org fallback after removal")

	var storedKey models.APIKey
	require.NoError(t, app.DB.Where("id = ?", key.ID).First(&storedKey).Error)
	assert.False(t, storedKey.IsActive)

	var storedDevice models.MobileDevice
	require.NoError(t, app.DB.Where("id = ?", device.ID).First(&storedDevice).Error)
	assert.NotNil(t, storedDevice.RevokedAt)

	ref := testutil.NewJSONRequest(t, map[string]any{"refresh_token": refresh})
	require.NoError(t, app.RefreshToken(ref))
	assert.Equal(t, fasthttp.StatusUnauthorized, testutil.GetResponseStatusCode(ref))

	login := testutil.NewJSONRequest(t, map[string]any{"email": target.Email, "password": "password123"})
	require.NoError(t, app.Login(login))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(login))

	ws := testutil.NewGETRequest(t)
	testutil.SetAuthContext(ws, org.ID, target.ID)
	require.NoError(t, app.GetWSToken(ws))
	assert.Equal(t, fasthttp.StatusUnauthorized, testutil.GetResponseStatusCode(ws))
}

// --- I-7: API keys stay in their organization and with a current member ---

func newRealAPIKey(t *testing.T, app *handlers.App, orgID, userID uuid.UUID) string {
	t.Helper()
	buf := make([]byte, 16)
	_, err := rand.Read(buf)
	require.NoError(t, err)
	key := "whm_" + hex.EncodeToString(buf)
	hash, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.MinCost)
	require.NoError(t, err)
	require.NoError(t, app.DB.Create(&models.APIKey{
		OrganizationID: orgID, UserID: userID, Name: "k", KeyPrefix: key[4:20], KeyHash: string(hash), IsActive: true,
	}).Error)
	return key
}

func TestAPIKey_PinnedToItsOrganization(t *testing.T) {
	app := newTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	roleA := testutil.CreateAdminRole(t, app.DB, orgA.ID)
	roleB := testutil.CreateAdminRole(t, app.DB, orgB.ID)
	user := testutil.CreateTestUser(t, app.DB, orgA.ID, testutil.WithRoleID(&roleA.ID))
	addMembership(t, app, user.ID, orgB.ID, roleB.ID)
	key := newRealAPIKey(t, app, orgA.ID, user.ID)

	auth := middleware.AuthWithDB(testutil.TestJWTSecret, app.DB)

	req := testutil.NewGETRequest(t)
	testutil.SetHeader(req, "X-API-Key", key)
	testutil.SetHeader(req, "X-Organization-ID", orgB.ID.String())
	require.NotNil(t, auth(req))
	require.NoError(t, app.GetCurrentOrganization(req))
	var resp struct {
		Data handlers.OrganizationResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.Equal(t, orgA.ID, resp.Data.ID, "the organization header is ignored for API keys")

	// Once the owner is removed from the key's organization the key stops working.
	require.NoError(t, app.DB.Where("user_id = ? AND organization_id = ?", user.ID, orgA.ID).Delete(&models.UserOrganization{}).Error)
	req = testutil.NewGETRequest(t)
	testutil.SetHeader(req, "X-API-Key", key)
	assert.Nil(t, auth(req))
	assert.Equal(t, fasthttp.StatusUnauthorized, testutil.GetResponseStatusCode(req))
}

func TestAPIKey_StopsWhenOwnerDisabled(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateAdminRole(t, app.DB, org.ID)
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	key := newRealAPIKey(t, app, org.ID, user.ID)
	auth := middleware.AuthWithDB(testutil.TestJWTSecret, app.DB)

	req := testutil.NewGETRequest(t)
	testutil.SetHeader(req, "X-API-Key", key)
	require.NotNil(t, auth(req))

	require.NoError(t, app.DB.Model(&models.User{}).Where("id = ?", user.ID).Update("is_active", false).Error)
	req = testutil.NewGETRequest(t)
	testutil.SetHeader(req, "X-API-Key", key)
	assert.Nil(t, auth(req))
}

// --- I-8: super admin / active changes drop cached permissions ---

func TestUpdateUser_SuperAdminChangeTakesEffectAtOnce(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	super := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithSuperAdmin())
	other := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithSuperAdmin())
	require.True(t, app.IsSuperAdmin(other.ID)) // cached

	req := testutil.NewJSONRequest(t, map[string]any{"is_super_admin": false})
	testutil.SetAuthContext(req, org.ID, super.ID)
	testutil.SetPathParam(req, "id", other.ID.String())
	require.NoError(t, app.UpdateUser(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	assert.False(t, app.IsSuperAdmin(other.ID))
}

// --- I-10: adding existing users by email on a shared server ---

func TestAddMember_SharedServerUsesInvitationsOnly(t *testing.T) {
	app := newTestApp(t)
	app.Config.Cloud.Shared = true
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	elsewhere := testutil.CreateTestOrganization(t, app.DB)
	existing := testutil.CreateTestUser(t, app.DB, elsewhere.ID)

	answer := func(email string) (int, string) {
		req := testutil.NewJSONRequest(t, map[string]any{"email": email})
		testutil.SetAuthContext(req, org.ID, admin.ID)
		require.NoError(t, app.AddOrganizationMember(req))
		return testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req))
	}
	s1, b1 := answer(existing.Email)
	s2, b2 := answer(testutil.UniqueEmail("nobody"))
	assert.Equal(t, fasthttp.StatusBadRequest, s1)
	assert.Equal(t, s1, s2)
	assert.Equal(t, b1, b2, "same answer whether or not the email exists")
	assert.False(t, app.HasPermission(existing.ID, "chat", "read", org.ID))
}

// --- I-12: deleting another organization's team ---

func TestDeleteTeam_OtherOrgTeamUntouched(t *testing.T) {
	app := newTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	roleA := testutil.CreateAdminRole(t, app.DB, orgA.ID)
	adminA := testutil.CreateTestUser(t, app.DB, orgA.ID, testutil.WithRoleID(&roleA.ID))
	memberB := testutil.CreateTestUser(t, app.DB, orgB.ID)
	team := models.Team{OrganizationID: orgB.ID, Name: "B team"}
	require.NoError(t, app.DB.Create(&team).Error)
	require.NoError(t, app.DB.Create(&models.TeamMember{TeamID: team.ID, UserID: memberB.ID}).Error)

	req := testutil.NewRequest(t)
	testutil.SetAuthContext(req, orgA.ID, adminA.ID)
	testutil.SetPathParam(req, "id", team.ID.String())
	require.NoError(t, app.DeleteTeam(req))
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(req))

	var count int64
	app.DB.Model(&models.TeamMember{}).Where("team_id = ?", team.ID).Count(&count)
	assert.Equal(t, int64(1), count)
}

// --- I-14: no reviving another organization's deleted account ---

func TestCreateUser_DoesNotReviveOtherOrgsDeletedUser(t *testing.T) {
	app := newTestApp(t)
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	roleB := testutil.CreateAdminRole(t, app.DB, orgB.ID)
	adminB := testutil.CreateTestUser(t, app.DB, orgB.ID, testutil.WithRoleID(&roleB.ID))
	gone := testutil.CreateTestUser(t, app.DB, orgA.ID)
	require.NoError(t, app.DB.Delete(&models.User{}, "id = ?", gone.ID).Error)

	req := testutil.NewJSONRequest(t, map[string]any{"email": gone.Email, "password": "whatever-123", "full_name": "Copy"})
	testutil.SetAuthContext(req, orgB.ID, adminB.ID)
	require.NoError(t, app.CreateUser(req))
	assert.Equal(t, fasthttp.StatusConflict, testutil.GetResponseStatusCode(req))

	var stored models.User
	require.NoError(t, app.DB.Unscoped().Where("id = ?", gone.ID).First(&stored).Error)
	assert.True(t, stored.DeletedAt.Valid, "the other organization's account stays deleted")
	assert.Equal(t, orgA.ID, stored.OrganizationID)
}

// --- I-15: hold music / ringback files ---

func TestOrgSettings_AudioFileMustBeOwnUpload(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	other := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateAdminRole(t, app.DB, org.ID)
	admin := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))

	save := func(field, value string) int {
		req := testutil.NewJSONRequest(t, map[string]any{field: value})
		testutil.SetAuthContext(req, org.ID, admin.ID)
		require.NoError(t, app.UpdateOrganizationSettings(req))
		return testutil.GetResponseStatusCode(req)
	}

	for _, bad := range []string{
		"../../etc/passwd", "sub/file.ogg", `..\x.ogg`,
		"org_" + other.ID.String() + "_hold_music.ogg",
	} {
		assert.Equal(t, fasthttp.StatusBadRequest, save("hold_music_file", bad), bad)
		assert.Equal(t, fasthttp.StatusBadRequest, save("ringback_file", bad), bad)
	}
	assert.Equal(t, fasthttp.StatusOK, save("hold_music_file", "org_"+org.ID.String()+"_hold_music.ogg"))
	assert.Equal(t, fasthttp.StatusOK, save("ringback_file", ""))
}

// --- I-11: per-email sign-in limit ---

func TestLogin_PerEmailLimit(t *testing.T) {
	app := newTestApp(t)
	app.Config.RateLimit.Enabled = true
	app.Config.RateLimit.LoginMaxAttempts = 2
	app.Config.RateLimit.WindowSeconds = 60
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)

	statuses := make([]int, 0, 3)
	for i := 0; i < 3; i++ {
		req := testutil.NewJSONRequest(t, map[string]any{"email": user.Email, "password": "wrong-guess"})
		require.NoError(t, app.Login(req))
		statuses = append(statuses, testutil.GetResponseStatusCode(req))
	}
	assert.Equal(t, []int{fasthttp.StatusUnauthorized, fasthttp.StatusUnauthorized, fasthttp.StatusTooManyRequests}, statuses)
}
