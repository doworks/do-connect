package calling

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func isolationManager(t *testing.T) *Manager {
	t.Helper()
	db := testutil.SetupTestDB(t)
	rd := testutil.SetupTestRedis(t)
	if rd == nil {
		t.Skip("TEST_REDIS_URL not set")
	}
	return &Manager{
		sessions: make(map[string]*CallSession),
		log:      testutil.NopLogger(),
		db:       db,
		redis:    rd,
		config:   &config.CallingConfig{AudioDir: "/srv/audio", HoldMusicFile: "hold.ogg", RingbackFile: "ring.ogg", TransferTimeoutSecs: 60},
	}
}

type countingTransport struct {
	used atomic.Int32
	err  error
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.used.Add(1)
	if c.err != nil {
		return nil, c.err
	}
	return http.DefaultTransport.RoundTrip(r)
}

// IVR and transfer callbacks go through the server's SSRF-safe client only.
func TestSendHTTPCallback_UsesTheSafeClient(t *testing.T) {
	m := &Manager{log: testutil.NopLogger()}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	// No client set: nothing is sent.
	_, err := m.sendHTTPCallback(srv.URL, "GET", nil, "", 0)
	require.Error(t, err)
	assert.Zero(t, hits.Load())

	refusing := &countingTransport{err: errors.New("connection to private address is not allowed")}
	m.SetHTTPClient(&http.Client{Transport: refusing})
	_, err = m.sendHTTPCallback(srv.URL, "GET", nil, "", 0)
	require.Error(t, err)
	assert.Equal(t, int32(1), refusing.used.Load())
	assert.Zero(t, hits.Load(), "the refused address is never reached")

	for _, bad := range []string{"file:///etc/passwd", "gopher://127.0.0.1:6379/_INFO", "/relative"} {
		_, err = m.sendHTTPCallback(bad, "GET", nil, "", 0)
		assert.Error(t, err, bad)
	}
	assert.Equal(t, int32(1), refusing.used.Load(), "non-http addresses are refused before any request")

	allowing := &countingTransport{}
	m.SetHTTPClient(&http.Client{Transport: allowing})
	res, err := m.sendHTTPCallback(srv.URL, "GET", nil, "", 0)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "ok", res.Body)
}

// A callback follows only a few redirects.
func TestSendHTTPCallback_LimitsRedirects(t *testing.T) {
	var hops atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()
	m := &Manager{log: testutil.NopLogger()}
	m.SetHTTPClient(&http.Client{})

	_, err := m.sendHTTPCallback(srv.URL, "GET", nil, "", 0)
	require.Error(t, err)
	assert.LessOrEqual(t, hops.Load(), int32(maxCallbackRedirects+1))
}

// goto_flow (and any flow looked up for a call) only finds the call's own
// organisation's flows.
func TestGetIVRFlowCached_OnlyOwnOrganisation(t *testing.T) {
	m := isolationManager(t)
	orgA := testutil.CreateTestOrganization(t, m.db)
	orgB := testutil.CreateTestOrganization(t, m.db)
	flow := &models.IVRFlow{
		BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: orgA.ID, WhatsAppAccount: "a",
		Name: "menu-" + uuid.NewString()[:8], IsActive: true,
	}
	require.NoError(t, m.db.Create(flow).Error)

	assert.Nil(t, m.getIVRFlowCached(orgB.ID, flow.ID), "another organisation's flow, from the database")
	require.NotNil(t, m.getIVRFlowCached(orgA.ID, flow.ID))
	assert.Nil(t, m.getIVRFlowCached(orgB.ID, flow.ID), "another organisation's flow, from the cache")
}

// Hold music and ringback settings only reach the organisation's own uploads or
// the server's default files, inside the audio folder.
func TestApplyOrgOverrides_AudioFilesStayInsideAndOwn(t *testing.T) {
	m := &Manager{log: testutil.NopLogger(), config: &config.CallingConfig{AudioDir: "/srv/audio", HoldMusicFile: "hold.ogg", RingbackFile: "ring.ogg"}}
	org, other := uuid.New(), uuid.New()
	defaults := func() orgCallingSettings {
		return orgCallingSettings{HoldMusicFile: "/srv/audio/hold.ogg", RingbackFile: "/srv/audio/ring.ogg"}
	}

	for _, bad := range []string{
		"../../etc/passwd",
		"/etc/passwd",
		"org_" + other.String() + "_hold_music.ogg",
		"../org_" + other.String() + "_hold_music.ogg",
		"someone-elses-upload.ogg",
	} {
		s := defaults()
		m.applyOrgOverrides(&s, org, map[string]any{"hold_music_file": bad, "ringback_file": bad})
		assert.Equal(t, "/srv/audio/hold.ogg", s.HoldMusicFile, bad)
		assert.Equal(t, "/srv/audio/ring.ogg", s.RingbackFile, bad)
	}

	s := defaults()
	own := "org_" + org.String() + "_hold_music.ogg"
	m.applyOrgOverrides(&s, org, map[string]any{"hold_music_file": own, "ringback_file": "hold.ogg"})
	assert.Equal(t, filepath.Join("/srv/audio", own), s.HoldMusicFile)
	assert.Equal(t, "/srv/audio/hold.ogg", s.RingbackFile, "a server default file is allowed")

	s = defaults()
	m.applyOrgOverrides(&s, org, map[string]any{"hold_music_file": "sub/../" + own})
	assert.Equal(t, filepath.Join("/srv/audio", own), s.HoldMusicFile, "only the base name is used")
}

// IVR nodes play only bare file names from the audio folder, and an
// organisation's upload only in that organisation's calls.
func TestIVRAudioPath_OnlyBareNamesAndOwnUploads(t *testing.T) {
	m := &Manager{log: testutil.NopLogger(), config: &config.CallingConfig{AudioDir: "/srv/audio"}}
	org, other := uuid.New(), uuid.New()

	for _, ok := range []string{
		"0b6f3c1e-5d0a-4c55-9a3e-2f1d2b7c9e10.ogg",
		"tts_abc123.ogg",
		"org_" + org.String() + "_" + uuid.NewString() + ".ogg",
	} {
		assert.Equal(t, filepath.Join("/srv/audio", ok), m.ivrAudioPath(org, ok), ok)
	}

	for _, bad := range []string{
		"org_" + other.String() + "_" + uuid.NewString() + ".ogg",
		"org_" + org.String() + ".ogg",
		"../secret.ogg",
		"sub/greeting.ogg",
		"/etc/passwd",
		"..\\greeting.ogg",
		"..",
		"",
	} {
		assert.Empty(t, m.ivrAudioPath(org, bad), bad)
	}

	assert.Empty(t, m.ivrAudioPath(uuid.Nil, "org_"+org.String()+"_x.ogg"), "no organisation, no org uploads")
	m.config.AudioDir = ""
	assert.Empty(t, m.ivrAudioPath(org, "tts_abc123.ogg"), "no audio folder configured")
}
