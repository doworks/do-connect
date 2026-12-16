package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func runCustomAction(t *testing.T, app *handlers.App, code string) (handlers.ActionResult, time.Duration) {
	t.Helper()
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	action := createTestCustomAction(t, app, org.ID, "Script", models.ActionTypeJavascript,
		map[string]any{"code": code}, true, 0)

	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": contact.ID.String()})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", action.ID.String())
	started := time.Now()
	require.NoError(t, app.ExecuteCustomAction(req))
	took := time.Since(started)
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var resp struct {
		Data handlers.ActionResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	return resp.Data, took
}

func TestCustomActionJavaScriptIsStoppedAfterASecond(t *testing.T) {
	app := newTestApp(t)
	result, took := runCustomAction(t, app, "while (true) {}")
	assert.False(t, result.Success)
	assert.Less(t, took, 5*time.Second)

	result, _ = runCustomAction(t, app, "function f(n) { return f(n + 1) } return f(0)")
	assert.False(t, result.Success, "endless recursion stops at the call depth limit")

	result, _ = runCustomAction(t, app, "return { message: 'still fine' }")
	assert.True(t, result.Success)
	assert.Equal(t, "still fine", result.Message)
}

func TestCustomActionJavaScriptCodeSizeIsCapped(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)
	req := testutil.NewJSONRequest(t, map[string]any{
		"name":        "Big",
		"action_type": "javascript",
		"config":      map[string]any{"code": "// " + strings.Repeat("x", 70<<10)},
	})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.CreateCustomAction(req))
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
}

func TestCustomActionJavaScriptOffOnSharedServer(t *testing.T) {
	app := newTestApp(t)
	app.Config.Cloud.Shared = true
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)

	t.Run("can't be created", func(t *testing.T) {
		req := testutil.NewJSONRequest(t, map[string]any{
			"name": "Copy", "action_type": "javascript", "config": map[string]any{"code": "return {}"},
		})
		testutil.SetAuthContext(req, org.ID, user.ID)
		require.NoError(t, app.CreateCustomAction(req))
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
		assert.Contains(t, string(testutil.GetResponseBody(req)), "JavaScript actions aren't available")
	})

	t.Run("a webhook can't be turned into one, an existing one can't be changed", func(t *testing.T) {
		hook := createTestCustomAction(t, app, org.ID, "Hook", models.ActionTypeWebhook,
			map[string]any{"url": "https://example.com/hook"}, true, 0)
		req := testutil.NewJSONRequest(t, map[string]any{"action_type": "javascript", "config": map[string]any{"code": "return {}"}})
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetPathParam(req, "id", hook.ID.String())
		require.NoError(t, app.UpdateCustomAction(req))
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

		script := createTestCustomAction(t, app, org.ID, "Old script", models.ActionTypeJavascript,
			map[string]any{"code": "return {}"}, true, 0)
		req = testutil.NewJSONRequest(t, map[string]any{"name": "Renamed"})
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetPathParam(req, "id", script.ID.String())
		require.NoError(t, app.UpdateCustomAction(req))
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

		// Turning it into a webhook is how a company moves off JavaScript.
		req = testutil.NewJSONRequest(t, map[string]any{"action_type": "webhook", "config": map[string]any{"url": "https://example.com/hook"}})
		testutil.SetAuthContext(req, org.ID, user.ID)
		testutil.SetPathParam(req, "id", script.ID.String())
		require.NoError(t, app.UpdateCustomAction(req))
		assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	})

	t.Run("an existing one doesn't run", func(t *testing.T) {
		result, _ := runCustomAction(t, app, "return { message: 'ran' }")
		assert.False(t, result.Success)
		assert.Equal(t, "JavaScript actions aren't available on this server", result.Message)
	})
}

func TestCustomActionWebhookAnswerIsCapped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"big":"` + strings.Repeat("a", 2<<20) + `"}`))
	}))
	defer server.Close()

	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)
	contact := testutil.CreateTestContact(t, app.DB, org.ID)
	action := createTestCustomAction(t, app, org.ID, "Hook", models.ActionTypeWebhook,
		map[string]any{"url": server.URL}, true, 0)

	req := testutil.NewJSONRequest(t, map[string]any{"contact_id": contact.ID.String()})
	testutil.SetAuthContext(req, org.ID, user.ID)
	testutil.SetPathParam(req, "id", action.ID.String())
	require.NoError(t, app.ExecuteCustomAction(req))
	var resp struct {
		Data handlers.ActionResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.True(t, resp.Data.Success)
	assert.Nil(t, resp.Data.Data, "an answer over 1 MB isn't read whole")
}
