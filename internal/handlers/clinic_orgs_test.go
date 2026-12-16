package handlers

import (
	"testing"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The clinic system belongs to some organisations only ([clinic] allowed_org_ids);
// for everyone else every clinic request answers as if it weren't set up.
func TestClinicOnlyForAllowedOrganisations(t *testing.T) {
	f := newHeldFixture(t)
	fc, srv := newFakeClinic(t)
	f.clinic(srv.URL)
	fc.reply = staffClinic
	contact := testutil.CreateTestContact(t, f.app.DB, f.org.ID)

	calls := func(t *testing.T) map[string]int {
		t.Helper()
		auth := func(req *fastglue.Request) *fastglue.Request {
			testutil.SetAuthContext(req, f.org.ID, f.user.ID)
			return req
		}
		out := map[string]int{}
		req := f.panel(t, "GET", "context", nil, map[string]string{"phone": "97333112233"})
		out["panel"] = testutil.GetResponseStatusCode(req)

		req = auth(testutil.NewJSONRequest(t, map[string]any{"patient": "PAT-1", "kind": "Photo"}))
		testutil.SetPathParam(req, "message_id", uuid.NewString())
		require.NoError(t, f.app.SaveMessageToClinic(req))
		out["save file"] = testutil.GetResponseStatusCode(req)

		req = auth(testutil.NewGETRequest(t))
		testutil.SetQueryParam(req, "search", "noor")
		require.NoError(t, f.app.SearchClinicStaff(req))
		out["search staff"] = testutil.GetResponseStatusCode(req)

		req = auth(testutil.NewGETRequest(t))
		require.NoError(t, f.app.ListClinicLinks(req))
		out["list links"] = testutil.GetResponseStatusCode(req)

		req = auth(testutil.NewJSONRequest(t, map[string]any{"clinic_user": "noor@clinic.test"}))
		testutil.SetPathParam(req, "id", f.user.ID.String())
		require.NoError(t, f.app.SetClinicUser(req))
		out["link user"] = testutil.GetResponseStatusCode(req)

		req = auth(testutil.NewGETRequest(t))
		testutil.SetPathParam(req, "id", contact.ID.String())
		require.NoError(t, f.app.ContactPhoto(req))
		out["photo"] = testutil.GetResponseStatusCode(req)
		return out
	}
	allNotFound := func(t *testing.T) {
		t.Helper()
		fc.mu.Lock()
		before := len(fc.requests)
		fc.mu.Unlock()
		for name, status := range calls(t) {
			assert.Equal(t, fasthttp.StatusNotFound, status, name)
		}
		fc.mu.Lock()
		assert.Equal(t, before, len(fc.requests), "nothing reaches the clinic system")
		fc.mu.Unlock()
		assert.Empty(t, f.app.contactPhotoURL(f.org.ID, contact.ID, models.JSONB{}))
	}

	t.Run("another organisation's clinic system", func(t *testing.T) {
		f.app.Config.Clinic.AllowedOrgIDs = []string{uuid.NewString()}
		f.app.Config.Cloud.Shared = false
		allNotFound(t)
	})

	t.Run("a shared server with no list", func(t *testing.T) {
		f.app.Config.Clinic.AllowedOrgIDs = nil
		f.app.Config.Cloud.Shared = true
		allNotFound(t)
	})

	t.Run("listed organisation", func(t *testing.T) {
		f.app.Config.Clinic.AllowedOrgIDs = []string{f.org.ID.String()}
		f.app.Config.Cloud.Shared = true
		out := calls(t)
		assert.Equal(t, fasthttp.StatusOK, out["panel"])
		assert.Equal(t, fasthttp.StatusOK, out["search staff"])
		assert.Equal(t, fasthttp.StatusOK, out["list links"])
		assert.Equal(t, fasthttp.StatusOK, out["link user"])
		assert.Equal(t, fasthttp.StatusNotFound, out["save file"], "the message doesn't exist")
		assert.NotEmpty(t, f.app.contactPhotoURL(f.org.ID, contact.ID, models.JSONB{}))
	})

	t.Run("one-company server with no list keeps the panel", func(t *testing.T) {
		f.app.Config.Clinic.AllowedOrgIDs = nil
		f.app.Config.Cloud.Shared = false
		out := calls(t)
		assert.Equal(t, fasthttp.StatusOK, out["panel"])
		assert.Equal(t, fasthttp.StatusOK, out["list links"])
	})
}
