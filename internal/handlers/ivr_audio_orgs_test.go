package handlers

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func TestServeIVRAudio_OnlyTheOrganizationsFiles(t *testing.T) {
	app := newProcessorTestApp(t)
	dir := t.TempDir()
	app.Config = &config.Config{Calling: config.CallingConfig{AudioDir: dir, HoldMusicFile: "hold_music.opus"}}
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithRoleID(&testutil.CreateAdminRole(t, app.DB, org.ID).ID))
	other := testutil.CreateTestOrganization(t, app.DB)

	own := orgAudioPrefix(org.ID) + "greeting.ogg"
	theirs := orgAudioPrefix(other.ID) + "greeting.ogg"
	legacyUsed := uuid.NewString() + ".ogg"
	legacyTheirs := uuid.NewString() + ".ogg"
	for _, name := range []string{own, theirs, legacyUsed, legacyTheirs, "hold_music.opus"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("audio"), 0o644))
	}
	flow := func(orgID uuid.UUID, file string) {
		require.NoError(t, app.DB.Create(&models.IVRFlow{
			BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgID, WhatsAppAccount: "acct", Name: "Menu",
			Menu: models.JSONB{"nodes": []any{map[string]any{"id": "g", "config": map[string]any{"audio_file": file}}}},
		}).Error)
	}
	flow(org.ID, legacyUsed)
	flow(other.ID, legacyTheirs)

	serve := func(name string) int {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetPathParam(req, "filename", name)
		require.NoError(t, app.ServeIVRAudio(req))
		return testutil.GetResponseStatusCode(req)
	}
	assert.Equal(t, fasthttp.StatusOK, serve(own), "own upload")
	assert.Equal(t, fasthttp.StatusOK, serve(legacyUsed), "older upload one of its flows uses")
	assert.Equal(t, fasthttp.StatusOK, serve("hold_music.opus"), "server default")
	assert.Equal(t, fasthttp.StatusNotFound, serve(theirs), "another organization's upload")
	assert.Equal(t, fasthttp.StatusNotFound, serve(legacyTheirs), "another organization's older upload")
}

func TestResolveTeamName_OnlyTheOrganizationsTeams(t *testing.T) {
	app := newProcessorTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	other := testutil.CreateTestOrganization(t, app.DB)
	own := &models.Team{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID, Name: "Front desk"}
	theirs := &models.Team{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: other.ID, Name: "Their team"}
	require.NoError(t, app.DB.Create(own).Error)
	require.NoError(t, app.DB.Create(theirs).Error)

	assert.Equal(t, "Front desk", resolveTeamName(app.DB, org.ID, own.ID.String()))
	assert.Equal(t, theirs.ID.String(), resolveTeamName(app.DB, org.ID, theirs.ID.String()))
	assert.Equal(t, "_general", resolveTeamName(app.DB, org.ID, "_general"))
}
