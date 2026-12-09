package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func (f heldFixture) call(t *testing.T, handler func(*fastglue.Request) error, userID uuid.UUID, contactID uuid.UUID, body map[string]any, viaKey bool) int {
	t.Helper()
	req := testutil.NewJSONRequest(t, body)
	testutil.SetAuthContext(req, f.org.ID, userID)
	if viaKey {
		req.RequestCtx.SetUserValue(middleware.ContextKeyViaAPIKey, true)
	}
	testutil.SetPathParam(req, "id", contactID.String())
	require.NoError(t, handler(req))
	return testutil.GetResponseStatusCode(req)
}

func (f heldFixture) listOrder(t *testing.T, userID uuid.UUID) ([]string, map[string]bool) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, userID)
	req.RequestCtx.QueryArgs().Set("limit", "50")
	require.NoError(t, f.app.ListContacts(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var data struct {
		Contacts []struct {
			Name   string `json:"name"`
			Pinned *bool  `json:"pinned"`
		} `json:"contacts"`
	}
	testutil.ParseEnvelopeResponse(t, req, &data)
	names := []string{}
	pinned := map[string]bool{}
	for _, c := range data.Contacts {
		names = append(names, c.Name)
		require.NotNil(t, c.Pinned, "every row says whether it is pinned")
		pinned[c.Name] = *c.Pinned
	}
	return names, pinned
}

func TestContactPins(t *testing.T) {
	f := newHeldFixture(t)
	role := testutil.CreateAdminRole(t, f.app.DB, f.org.ID)
	colleague := testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&role.ID), testutil.WithFullName("Huda Saleh"))

	now := time.Now()
	at := func(minutes int) *time.Time { v := now.Add(-time.Duration(minutes) * time.Minute); return &v }
	newest := f.contact(t, func(c *models.Contact) { c.ProfileName = "Newest"; c.LastMessageAt = at(1) })
	middle := f.contact(t, func(c *models.Contact) { c.ProfileName = "Middle"; c.LastMessageAt = at(10) })
	oldest := f.contact(t, func(c *models.Contact) { c.ProfileName = "Oldest"; c.LastMessageAt = at(100) })
	_ = newest

	t.Run("a pinned chat comes first for the person who pinned it", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, f.user.ID, oldest.ID, map[string]any{}, false))
		names, pinned := f.listOrder(t, f.user.ID)
		assert.Equal(t, []string{"Oldest", "Newest", "Middle"}, names)
		assert.True(t, pinned["Oldest"])
		assert.False(t, pinned["Newest"])
	})

	t.Run("pins are personal", func(t *testing.T) {
		names, pinned := f.listOrder(t, colleague.ID)
		assert.Equal(t, []string{"Newest", "Middle", "Oldest"}, names)
		assert.False(t, pinned["Oldest"])
	})

	t.Run("several pins keep newest first among themselves", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, f.user.ID, middle.ID, map[string]any{}, false))
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, f.user.ID, middle.ID, map[string]any{}, false), "pinning twice is fine")
		names, _ := f.listOrder(t, f.user.ID)
		assert.Equal(t, []string{"Middle", "Oldest", "Newest"}, names)
	})

	t.Run("unpinning puts it back in time order", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UnpinContact, f.user.ID, middle.ID, nil, false))
		names, _ := f.listOrder(t, f.user.ID)
		assert.Equal(t, []string{"Oldest", "Newest", "Middle"}, names)
	})

	t.Run("one chat says whether it is pinned", func(t *testing.T) {
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, f.org.ID, f.user.ID)
		testutil.SetPathParam(req, "id", oldest.ID.String())
		require.NoError(t, f.app.GetContact(req))
		var data struct {
			Pinned *bool `json:"pinned"`
		}
		testutil.ParseEnvelopeResponse(t, req, &data)
		require.NotNil(t, data.Pinned)
		assert.True(t, *data.Pinned)
	})

	t.Run("at most ten pins each", func(t *testing.T) {
		for i := 0; i < MaxPinnedContacts-1; i++ {
			c := f.contact(t, func(c *models.Contact) { c.ProfileName = fmt.Sprintf("Extra %d", i) })
			require.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, f.user.ID, c.ID, map[string]any{}, false))
		}
		assert.Equal(t, fasthttp.StatusBadRequest, f.call(t, f.app.PinContact, f.user.ID, newest.ID, map[string]any{}, false))
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, f.user.ID, oldest.ID, map[string]any{}, false), "an already pinned chat still counts as fine")
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.PinContact, colleague.ID, newest.ID, map[string]any{}, false), "the limit is per person")
	})

	t.Run("a chat from another organization can't be pinned", func(t *testing.T) {
		otherOrg := testutil.CreateTestOrganization(t, f.app.DB)
		stranger := models.Contact{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: otherOrg.ID, PhoneNumber: "97300000001"}
		require.NoError(t, f.app.DB.Create(&stranger).Error)
		assert.Equal(t, fasthttp.StatusNotFound, f.call(t, f.app.PinContact, colleague.ID, stranger.ID, map[string]any{}, false))
	})
}

func TestStaffNamesSurviveTheClinicSync(t *testing.T) {
	f := newHeldFixture(t)
	contact := f.contact(t, func(c *models.Contact) { c.ProfileName = "AR · Noor Khalid"; c.NameLocked = true })
	load := func() models.Contact {
		var c models.Contact
		require.NoError(t, f.app.DB.First(&c, contact.ID).Error)
		return c
	}

	t.Run("a person renames the chat", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UpdateContact, f.user.ID, contact.ID, map[string]any{"profile_name": "  Noor (Ahmed's mother) "}, false))
		c := load()
		assert.Equal(t, "Noor (Ahmed's mother)", c.ProfileName)
		assert.True(t, c.NameLocked)
		assert.Equal(t, "AR · Noor Khalid", c.Metadata[clinicNameKey], "the clinic's name is kept for undo")
		assert.Contains(t, c.Metadata, staffNameKey)
	})

	t.Run("the clinic's sync can't overwrite it but its name is remembered", func(t *testing.T) {
		status := f.call(t, f.app.UpdateContact, f.user.ID, contact.ID, map[string]any{
			"profile_name": "AR · Noor Khalid Saleh",
			"tags":         []string{"Patient", "Arabic"},
			"metadata":     map[string]any{"frappe_patients": []string{"PAT-1"}},
		}, true)
		assert.Equal(t, fasthttp.StatusOK, status)
		c := load()
		assert.Equal(t, "Noor (Ahmed's mother)", c.ProfileName)
		assert.Equal(t, models.JSONBArray{"Patient", "Arabic"}, c.Tags, "tags still sync")
		assert.Equal(t, "AR · Noor Khalid Saleh", c.Metadata[clinicNameKey])
		assert.Contains(t, c.Metadata, staffNameKey, "a metadata update doesn't drop the marker")
		assert.Equal(t, []any{"PAT-1"}, c.Metadata["frappe_patients"])
	})

	t.Run("the clinic sending the same name again is not an error", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UpdateContact, f.user.ID, contact.ID, map[string]any{"profile_name": "AR · Noor Khalid Saleh"}, true))
	})

	t.Run("saving the same name from a form changes nothing", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UpdateContact, f.user.ID, contact.ID, map[string]any{"profile_name": "Noor (Ahmed's mother)"}, false))
		assert.Equal(t, "AR · Noor Khalid Saleh", load().Metadata[clinicNameKey])
	})

	t.Run("using the earlier name brings back the clinic's latest", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.ResetContactName, f.user.ID, contact.ID, nil, false))
		c := load()
		assert.Equal(t, "AR · Noor Khalid Saleh", c.ProfileName)
		assert.True(t, c.NameLocked)
		assert.NotContains(t, c.Metadata, staffNameKey)
		assert.NotContains(t, c.Metadata, clinicNameKey)
	})

	t.Run("after that the clinic names it again", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UpdateContact, f.user.ID, contact.ID, map[string]any{"profile_name": "AR · Noor Saleh"}, true))
		assert.Equal(t, "AR · Noor Saleh", load().ProfileName)
	})

	t.Run("a chat that only had a WhatsApp name goes back to it", func(t *testing.T) {
		plain := f.contact(t, func(c *models.Contact) { c.ProfileName = "Abu Omar" })
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.UpdateContact, f.user.ID, plain.ID, map[string]any{"profile_name": "Omar - supplier"}, false))
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.ResetContactName, f.user.ID, plain.ID, nil, false))
		var c models.Contact
		require.NoError(t, f.app.DB.First(&c, plain.ID).Error)
		assert.Equal(t, "Abu Omar", c.ProfileName)
	})

	t.Run("resetting a chat nobody renamed changes nothing", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.ResetContactName, f.user.ID, contact.ID, nil, false))
		assert.Equal(t, "AR · Noor Saleh", load().ProfileName)
	})
}
