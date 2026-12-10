package handlers

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The furthest ahead a reminder can be set.
const maxRemindAhead = 366 * 24 * time.Hour

// reopenUpdates are the contact fields that take a chat out of "done": the
// patient wrote or called again, so it is back on everyone's list.
func reopenUpdates() map[string]any {
	return map[string]any{"done_at": nil, "done_by": "", "remind_at": nil}
}

// MarkContactDone takes a chat off the to-do lists until the patient writes
// again. With remind_at it also comes back, as unread, at that time.
func (a *App) MarkContactDone(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	contact, ok := a.visibleContact(r, orgID, userID)
	if !ok {
		return nil
	}

	var req struct {
		RemindAt *time.Time `json:"remind_at"`
	}
	if body := r.RequestCtx.PostBody(); len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid request body", nil, "")
		}
	}
	now := time.Now()
	if req.RemindAt != nil {
		if !req.RemindAt.After(now) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose a reminder time in the future.", nil, "")
		}
		if req.RemindAt.After(now.Add(maxRemindAhead)) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose a reminder time within a year.", nil, "")
		}
		utc := req.RemindAt.UTC()
		req.RemindAt = &utc
	}

	// Done means handled: whatever the patient wrote has been seen and needs no answer.
	a.markMessagesAsRead(orgID, contact.ID, contact)
	updates := map[string]any{
		"done_at":       now,
		"done_by":       a.userFullName(userID),
		"remind_at":     req.RemindAt,
		"reminded_at":   nil,
		"waiting_since": nil,
		"marked_unread": false,
	}
	if err := a.DB.Model(contact).Updates(updates).Error; err != nil {
		a.Log.Error("Failed to mark contact done", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to mark the chat done", nil, "")
	}
	a.DB.First(contact, "id = ?", contact.ID)
	a.broadcastReadState(orgID, contact.ID)
	return r.SendEnvelope(a.buildContactResponse(contact, orgID))
}

// ReopenContact puts a chat marked done back on the lists, and drops its reminder.
func (a *App) ReopenContact(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	contact, ok := a.visibleContact(r, orgID, userID)
	if !ok {
		return nil
	}
	if err := a.DB.Model(contact).Updates(reopenUpdates()).Error; err != nil {
		a.Log.Error("Failed to reopen contact", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to reopen the chat", nil, "")
	}
	a.DB.First(contact, "id = ?", contact.ID)
	a.broadcastReadState(orgID, contact.ID)
	return r.SendEnvelope(a.buildContactResponse(contact, orgID))
}

func (a *App) userFullName(userID uuid.UUID) string {
	var user models.User
	a.DB.Unscoped().Select("id", "full_name").Where("id = ?", userID).First(&user)
	return user.FullName
}

// wakeDueReminders brings back the chats whose reminder time has come: off
// "done", unread, and marked as a reminder until someone reads them.
func (a *App) wakeDueReminders(ctx context.Context) {
	var woken []models.Contact
	now := time.Now()
	err := a.DB.WithContext(ctx).Raw(`UPDATE contacts
		SET done_at = NULL, done_by = '', remind_at = NULL, reminded_at = ?, marked_unread = true, is_read = false
		WHERE remind_at IS NOT NULL AND remind_at <= ? AND deleted_at IS NULL
		RETURNING id, organization_id`, now, now).Scan(&woken).Error
	if err != nil {
		a.Log.Error("Failed to bring back reminded chats", "error", err)
		return
	}
	for i := range woken {
		a.broadcastReadState(woken[i].OrganizationID, woken[i].ID)
	}
}

// MessageSearchResult is one message found by SearchMessages.
type MessageSearchResult struct {
	MessageID   uuid.UUID `json:"message_id"`
	ContactID   uuid.UUID `json:"contact_id"`
	ContactName string    `json:"contact_name"`
	PhoneNumber string    `json:"phone_number"`
	Direction   string    `json:"direction"`
	MessageType string    `json:"message_type"`
	Snippet     string    `json:"snippet"`
	CreatedAt   time.Time `json:"created_at"`
}

// Letters people type interchangeably are searched as one form: any case, and
// the Arabic alef, teh marbuta and alef maqsura variants. Each rune maps to
// exactly one rune, so positions in the folded text match the original. The
// SQL side folds with translate(lower(...)) over the same letters.
const (
	sqlFoldFrom = "أإآٱةى"
	sqlFoldTo   = "ااااهي"
)

// foldRune is the Go twin of the SQL fold.
func foldRune(r rune) rune {
	switch r {
	case 'أ', 'إ', 'آ', 'ٱ':
		return 'ا'
	case 'ة':
		return 'ه'
	case 'ى':
		return 'ي'
	}
	return unicode.ToLower(r)
}

func foldForSearch(s string) []rune {
	runes := []rune(s)
	for i, r := range runes {
		runes[i] = foldRune(r)
	}
	return runes
}

// searchSnippet is the part of a message around the first match, so the
// result shows why it was found.
func searchSnippet(content, query string) string {
	const before, total = 40, 140
	text := []rune(strings.Join(strings.Fields(content), " "))
	folded := foldForSearch(string(text))
	needle := foldForSearch(query)
	at := indexRunes(folded, needle)
	if at < 0 || len(text) <= total {
		if len(text) > total {
			return string(text[:total]) + "…"
		}
		return string(text)
	}
	start := max(at-before, 0)
	end := min(start+total, len(text))
	snippet := string(text[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(text) {
		snippet += "…"
	}
	return snippet
}

func indexRunes(haystack, needle []rune) int {
	if len(needle) == 0 {
		return -1
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// SearchMessages finds messages containing some text, newest first, in the
// chats the user may open.
func (a *App) SearchMessages(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	query := strings.TrimSpace(string(r.RequestCtx.QueryArgs().Peek("q")))
	if len([]rune(query)) < 2 {
		return r.SendEnvelope(map[string]any{"results": []MessageSearchResult{}, "has_more": false})
	}
	if len(query) > 200 {
		query = query[:200]
	}
	limit, _ := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("limit")))
	if limit < 1 || limit > 50 {
		limit = 30
	}

	visible := a.scopeAssignedContact(
		a.DB.Model(&models.Contact{}).Select("id").Where("organization_id = ?", orgID), userID, orgID)
	pattern := "%" + escapeLike(string(foldForSearch(query))) + "%"
	messages := a.DB.Model(&models.Message{}).
		Where("organization_id = ? AND contact_id IN (?)", orgID, visible).
		Where("content <> ''").
		Where("translate(lower(content), ?, ?) LIKE ?", sqlFoldFrom, sqlFoldTo, pattern)

	// Someone who may only see the current conversation finds nothing older.
	if !a.HasPermission(userID, models.ResourceContacts, models.ActionRead, orgID) {
		if settings, err := a.getChatbotSettingsCached(orgID, ""); err == nil && settings.AgentAssignment.CurrentConversationOnly {
			messages = messages.Where(`created_at >= COALESCE((SELECT MAX(s.started_at) FROM chatbot_sessions s
				WHERE s.contact_id = messages.contact_id AND s.organization_id = ?), 'epoch')`, orgID)
		}
	}

	var found []models.Message
	if err := messages.Select("id", "contact_id", "direction", "message_type", "content", "created_at").
		Order("created_at DESC").Limit(limit + 1).Find(&found).Error; err != nil {
		a.Log.Error("Failed to search messages", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to search messages", nil, "")
	}
	hasMore := len(found) > limit
	if hasMore {
		found = found[:limit]
	}

	contactIDs := make([]uuid.UUID, 0, len(found))
	for i := range found {
		contactIDs = append(contactIDs, found[i].ContactID)
	}
	var contacts []models.Contact
	if len(contactIDs) > 0 {
		a.DB.Select("id", "profile_name", "phone_number").Where("id IN ?", contactIDs).Find(&contacts)
	}
	byID := make(map[uuid.UUID]*models.Contact, len(contacts))
	for i := range contacts {
		byID[contacts[i].ID] = &contacts[i]
	}

	results := make([]MessageSearchResult, 0, len(found))
	for i := range found {
		m := &found[i]
		result := MessageSearchResult{
			MessageID:   m.ID,
			ContactID:   m.ContactID,
			Direction:   string(m.Direction),
			MessageType: string(m.MessageType),
			Snippet:     searchSnippet(m.Content, query),
			CreatedAt:   m.CreatedAt,
		}
		if c := byID[m.ContactID]; c != nil {
			result.ContactName, result.PhoneNumber = a.MaskContactFields(orgID, c.ProfileName, c.PhoneNumber)
		}
		results = append(results, result)
	}
	return r.SendEnvelope(map[string]any{"results": results, "has_more": hasMore})
}
