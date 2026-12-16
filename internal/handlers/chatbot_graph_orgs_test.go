package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/assignment"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// otherOrgTeam is a team in another organization with an agent ready to take chats.
func otherOrgTeam(t *testing.T, app *App) *models.Team {
	t.Helper()
	other := testutil.CreateTestOrganization(t, app.DB)
	team := &models.Team{
		BaseModel:          models.BaseModel{ID: uuid.New()},
		OrganizationID:     other.ID,
		Name:               "Other Team " + uuid.NewString()[:8],
		IsActive:           true,
		AssignmentStrategy: models.AssignmentStrategyRoundRobin,
	}
	require.NoError(t, app.DB.Create(team).Error)
	agent := testutil.CreateTestUser(t, app.DB, other.ID)
	require.NoError(t, app.DB.Model(agent).Update("is_available", true).Error)
	require.NoError(t, app.DB.Create(&models.TeamMember{TeamID: team.ID, UserID: agent.ID, Role: models.TeamRoleAgent}).Error)
	return team
}

func TestRunChatGraph_Transfer_OtherOrganizationsTeamGoesToTheQueue(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)
	if app.Redis != nil {
		app.Assigner = assignment.New(app.DB, app.Redis, app.Log)
	}
	team := otherOrgTeam(t, app)
	flow := newTransferFlow(t, app, org, account, map[string]any{"team_id": team.ID.String()})

	require.NoError(t, app.runChatGraph(account, contact, session, flow, "help", "", nil))

	var transfer models.AgentTransfer
	require.NoError(t, app.DB.Where("organization_id = ? AND contact_id = ?", org.ID, contact.ID).First(&transfer).Error)
	assert.Nil(t, transfer.TeamID, "not put in the other organization's team")
	assert.Nil(t, transfer.AgentID, "not given to the other organization's agent")
}

func TestAssignToTeam_RefusesAnotherOrganizationsTeam(t *testing.T) {
	app := newProcessorTestApp(t)
	if app.Redis == nil {
		t.Skip("needs Redis")
	}
	assigner := assignment.New(app.DB, app.Redis, app.Log)
	team := otherOrgTeam(t, app)
	assert.Nil(t, assigner.AssignToTeam(team.ID, uuid.New(), nil, assignment.ChatLoadCounter))
	assert.NotNil(t, assigner.AssignToTeam(team.ID, team.OrganizationID, nil, assignment.ChatLoadCounter), "its own organization still assigns")
}

func TestCheckFlowTransferTeams(t *testing.T) {
	app, org, _, _, _ := newGraphTestFixtures(t)
	own := &models.Team{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Own " + uuid.NewString()[:8], IsActive: true}
	require.NoError(t, app.DB.Create(own).Error)
	foreign := otherOrgTeam(t, app)
	graph := func(teamID string) map[string]any {
		return map[string]any{"nodes": []any{
			map[string]any{"id": "m", "type": "message", "config": map[string]any{"team_id": foreign.ID.String()}},
			map[string]any{"id": "t", "type": "transfer", "config": map[string]any{"team_id": teamID}},
		}}
	}
	assert.NoError(t, app.checkFlowTransferTeams(org.ID, graph(own.ID.String())))
	assert.NoError(t, app.checkFlowTransferTeams(org.ID, graph("_general")))
	assert.NoError(t, app.checkFlowTransferTeams(org.ID, graph("")))
	assert.NoError(t, app.checkFlowTransferTeams(org.ID, nil))
	assert.Error(t, app.checkFlowTransferTeams(org.ID, graph(foreign.ID.String())))
}

func TestRunChatGraph_WhatsAppFlow_IgnoresAnotherOrganizationsForm(t *testing.T) {
	app, org, account, contact, session := newGraphTestFixtures(t)
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent = append(sent, string(body))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"messages":[{"id":"wamid.test"}]}`))
	}))
	t.Cleanup(srv.Close)
	app.WhatsApp = whatsapp.NewWithBaseURL(app.Log, srv.URL)

	other := testutil.CreateTestOrganization(t, app.DB)
	require.NoError(t, app.DB.Create(&models.WhatsAppFlow{
		OrganizationID:  other.ID,
		WhatsAppAccount: "other",
		MetaFlowID:      "meta-flow-123",
		Name:            "Other form",
		Screens:         models.JSONBArray{map[string]any{"id": "OTHER_SCREEN"}},
	}).Error)
	flow := newWhatsAppFlowFlow(t, app, org, account)

	require.NoError(t, app.runChatGraph(account, contact, session, flow, "start", "", nil))
	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, sent)
	assert.False(t, strings.Contains(strings.Join(sent, "\n"), "OTHER_SCREEN"))
}
