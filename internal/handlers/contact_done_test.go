package handlers

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func (f heldFixture) listNames(t *testing.T, userID uuid.UUID, filter, search string) ([]string, map[string]int64) {
	t.Helper()
	req := testutil.NewGETRequest(t)
	testutil.SetAuthContext(req, f.org.ID, userID)
	req.RequestCtx.QueryArgs().Set("limit", "50")
	if filter != "" {
		req.RequestCtx.QueryArgs().Set("filter", filter)
	}
	if search != "" {
		req.RequestCtx.QueryArgs().Set("search", search)
	}
	require.NoError(t, f.app.ListContacts(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	var data struct {
		Contacts []struct {
			Name string `json:"name"`
		} `json:"contacts"`
		FilterCounts map[string]int64 `json:"filter_counts"`
	}
	testutil.ParseEnvelopeResponse(t, req, &data)
	names := []string{}
	for _, c := range data.Contacts {
		names = append(names, c.Name)
	}
	return names, data.FilterCounts
}

func TestContactDone(t *testing.T) {
	reload := func(t *testing.T, f heldFixture, contact *models.Contact) models.Contact {
		t.Helper()
		var c models.Contact
		require.NoError(t, f.app.DB.First(&c, contact.ID).Error)
		return c
	}
	arrives := func(f heldFixture, contact *models.Contact, text string, sentAt time.Time) {
		own := *contact
		f.app.saveIncomingMessageAt(f.account, &own, "wamid."+uuid.NewString(), "text", text, nil, "", sentAt)
		f.app.WaitForBackgroundTasks()
	}
	f := newHeldFixture(t)
	now := time.Now()
	at := func(minutes int) *time.Time { v := now.Add(-time.Duration(minutes) * time.Minute); return &v }
	waiting := f.contact(t, func(c *models.Contact) {
		c.ProfileName = "Waiting Patient"
		c.LastMessageAt = at(1)
		c.WaitingSince = at(1)
		c.AssignedUserID = &f.user.ID
	})
	other := f.contact(t, func(c *models.Contact) { c.ProfileName = "Other Patient"; c.LastMessageAt = at(5) })
	f.received(t, waiting, models.MessageTypeText, "Thank you doctor", "")

	t.Run("done takes a chat off every list but Done", func(t *testing.T) {
		assert.Equal(t, fasthttp.StatusOK, f.call(t, f.app.MarkContactDone, f.user.ID, waiting.ID, map[string]any{}, false))
		saved := reload(t, f, waiting)
		require.NotNil(t, saved.DoneAt)
		assert.Equal(t, "Noor Ali", saved.DoneBy)
		assert.Nil(t, saved.WaitingSince, "nobody is waiting on a chat that is done")
		assert.Nil(t, saved.RemindAt)

		open, counts := f.listNames(t, f.user.ID, "open", "")
		assert.Equal(t, []string{"Other Patient"}, open)
		for _, tab := range []string{"unread", "waiting", "mine"} {
			names, _ := f.listNames(t, f.user.ID, tab, "")
			assert.NotContains(t, names, "Waiting Patient", tab)
		}
		assert.Zero(t, counts["waiting"])
		assert.Zero(t, counts["unread"], "what the patient wrote counts as seen")
		done, _ := f.listNames(t, f.user.ID, "done", "")
		assert.Equal(t, []string{"Waiting Patient"}, done)
		all, _ := f.listNames(t, f.user.ID, "", "")
		assert.Len(t, all, 2, "no filter (integrations, older apps) still lists everything")
	})

	t.Run("searching the open list still finds it", func(t *testing.T) {
		names, _ := f.listNames(t, f.user.ID, "open", "Waiting")
		assert.Equal(t, []string{"Waiting Patient"}, names)
	})

	t.Run("the patient writing again brings it back", func(t *testing.T) {
		arrives(f, waiting, "One more question", time.Now())
		saved := reload(t, f, waiting)
		assert.Nil(t, saved.DoneAt)
		assert.Empty(t, saved.DoneBy)
		assert.NotNil(t, saved.WaitingSince)
		open, _ := f.listNames(t, f.user.ID, "open", "")
		assert.Contains(t, open, "Waiting Patient")
	})

	t.Run("reopen by hand", func(t *testing.T) {
		require.Equal(t, fasthttp.StatusOK, f.call(t, f.app.MarkContactDone, f.user.ID, other.ID, map[string]any{}, false))
		require.Equal(t, fasthttp.StatusOK, f.call(t, f.app.ReopenContact, f.user.ID, other.ID, nil, false))
		assert.Nil(t, reload(t, f, other).DoneAt)
	})

	t.Run("a reminder must be ahead, and not too far", func(t *testing.T) {
		past := time.Now().Add(-time.Minute).Format(time.RFC3339)
		assert.Equal(t, fasthttp.StatusBadRequest, f.call(t, f.app.MarkContactDone, f.user.ID, other.ID, map[string]any{"remind_at": past}, false))
		far := time.Now().Add(400 * 24 * time.Hour).Format(time.RFC3339)
		assert.Equal(t, fasthttp.StatusBadRequest, f.call(t, f.app.MarkContactDone, f.user.ID, other.ID, map[string]any{"remind_at": far}, false))
		assert.Nil(t, reload(t, f, other).DoneAt, "a refused reminder doesn't mark it done either")
	})

	t.Run("a due reminder brings the chat back unread", func(t *testing.T) {
		soon := time.Now().Add(time.Hour)
		require.Equal(t, fasthttp.StatusOK, f.call(t, f.app.MarkContactDone, f.user.ID, other.ID, map[string]any{"remind_at": soon.Format(time.RFC3339)}, false))
		saved := reload(t, f, other)
		require.NotNil(t, saved.RemindAt)
		assert.WithinDuration(t, soon, *saved.RemindAt, time.Second)

		f.app.wakeDueReminders(t.Context())
		assert.NotNil(t, reload(t, f, other).DoneAt, "not yet")

		require.NoError(t, f.app.DB.Model(&models.Contact{}).Where("id = ?", other.ID).Update("remind_at", time.Now().Add(-time.Second)).Error)
		f.app.wakeDueReminders(t.Context())
		saved = reload(t, f, other)
		assert.Nil(t, saved.DoneAt)
		assert.Nil(t, saved.RemindAt)
		assert.True(t, saved.MarkedUnread)
		require.NotNil(t, saved.RemindedAt)

		unread, _ := f.listNames(t, f.user.ID, "unread", "")
		assert.Contains(t, unread, "Other Patient")

		f.app.markMessagesAsRead(f.org.ID, other.ID, &saved)
		assert.Nil(t, reload(t, f, other).RemindedAt, "reading it ends the reminder mark")
	})
}

func TestSearchMessages(t *testing.T) {
	f := newHeldFixture(t)
	sara := f.contact(t, func(c *models.Contact) { c.ProfileName = "Sara Ahmed" })
	noor := f.contact(t, func(c *models.Contact) { c.ProfileName = "Noor Khalid" })
	older := time.Now().Add(-time.Hour)
	f.received(t, sara, models.MessageTypeText, "Can I send my X-Ray here?", "", func(m *models.Message) { m.CreatedAt = older })
	f.received(t, noor, models.MessageTypeText, "أريد موعد مع الدكتورة غداً", "")
	f.received(t, noor, models.MessageTypeText, "100% sure, thanks", "")
	long := "Hello. I wanted to ask about many things before the visit, like the parking and the forms, and then finally about the xray results from last week which I never received at all."
	f.received(t, sara, models.MessageTypeText, long, "")

	search := func(t *testing.T, q string, user *models.User) []MessageSearchResult {
		t.Helper()
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, f.org.ID, user.ID)
		req.RequestCtx.QueryArgs().Set("q", q)
		require.NoError(t, f.app.SearchMessages(req))
		require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
		var data struct {
			Results []MessageSearchResult `json:"results"`
		}
		testutil.ParseEnvelopeResponse(t, req, &data)
		return data.Results
	}

	t.Run("any case, newest first, with the chat's name", func(t *testing.T) {
		results := search(t, "xray", f.user)
		require.Len(t, results, 1)
		assert.Equal(t, sara.ID, results[0].ContactID)
		assert.Equal(t, "Sara Ahmed", results[0].ContactName)

		results = search(t, "X-RAY", f.user)
		require.Len(t, results, 1)
		assert.Equal(t, "Can I send my X-Ray here?", results[0].Snippet)
	})

	t.Run("a long message shows the part around the match", func(t *testing.T) {
		results := search(t, "xray results", f.user)
		require.Len(t, results, 1)
		assert.Contains(t, results[0].Snippet, "xray results")
		assert.True(t, len([]rune(results[0].Snippet)) <= 142)
		assert.Equal(t, "…", string([]rune(results[0].Snippet)[0:1]))
	})

	t.Run("Arabic letter forms match each other", func(t *testing.T) {
		results := search(t, "اريد موعد", f.user)
		require.Len(t, results, 1)
		assert.Equal(t, noor.ID, results[0].ContactID)
		results = search(t, "الدكتوره", f.user)
		require.Len(t, results, 1)
	})

	t.Run("% and _ are plain text", func(t *testing.T) {
		assert.Len(t, search(t, "100%", f.user), 1)
		assert.Empty(t, search(t, "_ sure", f.user))
	})

	t.Run("too short finds nothing", func(t *testing.T) {
		assert.Empty(t, search(t, "a", f.user))
	})

	t.Run("only chats the person may open", func(t *testing.T) {
		agentRole := testutil.CreateTestRole(t, f.app.DB, f.org.ID, "Agent "+uuid.NewString()[:6], nil)
		agent := testutil.CreateTestUser(t, f.app.DB, f.org.ID, testutil.WithRoleID(&agentRole.ID))
		assert.Empty(t, search(t, "xray", agent))
		require.NoError(t, f.app.DB.Model(sara).Update("assigned_user_id", agent.ID).Error)
		assert.Len(t, search(t, "xray", agent), 1)
	})
}
