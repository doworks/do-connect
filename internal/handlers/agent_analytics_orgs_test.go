package handlers_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func TestGetAgentAnalytics_OnlyThisOrganizationsAgents(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	role := testutil.CreateTestRoleExact(t, app.DB, org.ID, "Analytics Viewer", false, false, getAnalyticsPermissions(t, app))
	viewer := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&role.ID))
	agent := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithFullName("Own Agent"))

	other := testutil.CreateTestOrganization(t, app.DB)
	stranger := testutil.CreateTestUser(t, app.DB, other.ID, testutil.WithFullName("Someone Else"))

	// A break the agent took while working in another organization.
	require.NoError(t, app.DB.Create(&models.UserAvailabilityLog{
		UserID: agent.ID, OrganizationID: other.ID, IsAvailable: false,
		StartedAt: time.Now().Add(-2 * time.Hour), EndedAt: ptrTime(time.Now().Add(-time.Hour)),
	}).Error)

	ask := func(agentID string) (*handlers.AgentAnalyticsResponse, int) {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, viewer.ID)
		testutil.SetQueryParam(req, "agent_id", agentID)
		require.NoError(t, app.GetAgentAnalytics(req))
		var resp struct {
			Data handlers.AgentAnalyticsResponse `json:"data"`
		}
		_ = json.Unmarshal(testutil.GetResponseBody(req), &resp)
		return &resp.Data, testutil.GetResponseStatusCode(req)
	}

	_, status := ask(stranger.ID.String())
	assert.Equal(t, fasthttp.StatusNotFound, status, "another organization's user")

	data, status := ask(agent.ID.String())
	require.Equal(t, fasthttp.StatusOK, status)
	require.NotNil(t, data.MyStats)
	assert.Equal(t, "Own Agent", data.MyStats.AgentName)
	assert.Zero(t, data.MyStats.BreakCount, "breaks logged in another organization aren't counted")
}

func ptrTime(t time.Time) *time.Time { return &t }
