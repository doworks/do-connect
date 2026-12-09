package handlers

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm/clause"
)

// MaxPinnedContacts is how many chats one person can keep at the top of their list.
const MaxPinnedContacts = 10

// Metadata keys for a name a person typed. While staffNameKey is set, an
// integration (API key) can't overwrite the name: what it sends is kept in
// clinicNameKey so "Use the earlier name" can bring it back.
const (
	staffNameKey  = "staff_name"
	clinicNameKey = "clinic_name"
)

// pinnedFirst orders a chat list with the user's pinned chats on top, newest first within each group.
func pinnedFirst(userID uuid.UUID) clause.OrderBy {
	return clause.OrderBy{Expression: clause.Expr{
		SQL:                "EXISTS (SELECT 1 FROM contact_pins cp WHERE cp.contact_id = contacts.id AND cp.user_id = ?) DESC, last_message_at DESC NULLS LAST, created_at DESC",
		Vars:               []any{userID},
		WithoutParentheses: true,
	}}
}

// pinnedSet returns which of the given chats the user has pinned.
func (a *App) pinnedSet(userID uuid.UUID, contactIDs []uuid.UUID) map[uuid.UUID]bool {
	pinned := map[uuid.UUID]bool{}
	if len(contactIDs) == 0 {
		return pinned
	}
	var ids []uuid.UUID
	a.DB.Model(&models.ContactPin{}).
		Where("user_id = ? AND contact_id IN ?", userID, contactIDs).
		Pluck("contact_id", &ids)
	for _, id := range ids {
		pinned[id] = true
	}
	return pinned
}

func (a *App) isPinned(userID, contactID uuid.UUID) *bool {
	pinned := a.pinnedSet(userID, []uuid.UUID{contactID})[contactID]
	return &pinned
}

// visibleContact loads a chat the user may open (same rule as GetContact).
func (a *App) visibleContact(r *fastglue.Request, orgID, userID uuid.UUID) (*models.Contact, bool) {
	contactID, err := parsePathUUID(r, "id", "contact")
	if err != nil {
		return nil, false
	}
	var contact models.Contact
	query := a.scopeAssignedContact(a.DB.Where("id = ? AND organization_id = ?", contactID, orgID), userID, orgID)
	if err := query.First(&contact).Error; err != nil {
		_ = r.SendErrorEnvelope(fasthttp.StatusNotFound, "Contact not found", nil, "")
		return nil, false
	}
	return &contact, true
}

// PinContact keeps a chat at the top of the current user's chat list.
func (a *App) PinContact(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	contact, ok := a.visibleContact(r, orgID, userID)
	if !ok {
		return nil
	}

	var count int64
	a.DB.Model(&models.ContactPin{}).Where("user_id = ? AND contact_id <> ?", userID, contact.ID).Count(&count)
	if count >= MaxPinnedContacts {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "You can pin up to 10 chats. Unpin one first.", nil, "")
	}

	pin := models.ContactPin{OrganizationID: orgID, UserID: userID, ContactID: contact.ID}
	if err := a.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&pin).Error; err != nil {
		a.Log.Error("Failed to pin contact", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to pin chat", nil, "")
	}
	return r.SendEnvelope(map[string]any{"contact_id": contact.ID, "pinned": true})
}

// UnpinContact takes a chat off the top of the current user's chat list.
func (a *App) UnpinContact(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	contactID, err := parsePathUUID(r, "id", "contact")
	if err != nil {
		return nil
	}
	if err := a.DB.Where("user_id = ? AND contact_id = ? AND organization_id = ?", userID, contactID, orgID).
		Delete(&models.ContactPin{}).Error; err != nil {
		a.Log.Error("Failed to unpin contact", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to unpin chat", nil, "")
	}
	return r.SendEnvelope(map[string]any{"contact_id": contactID, "pinned": false})
}

// ResetContactName undoes a name a person typed: the chat goes back to the
// name the clinic (or WhatsApp) gave it before.
func (a *App) ResetContactName(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	if !a.HasPermission(userID, models.ResourceContacts, models.ActionWrite, orgID) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You do not have permission to update contacts", nil, "")
	}
	contact, ok := a.visibleContact(r, orgID, userID)
	if !ok {
		return nil
	}
	oldContact := *contact

	meta := copyMetadata(contact.Metadata)
	if _, named := meta[staffNameKey]; named {
		earlier, _ := meta[clinicNameKey].(string)
		delete(meta, staffNameKey)
		delete(meta, clinicNameKey)
		if err := a.DB.Model(contact).Updates(map[string]any{
			"profile_name": earlier,
			"name_locked":  earlier != "",
			"metadata":     meta,
		}).Error; err != nil {
			a.Log.Error("Failed to reset contact name", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update contact", nil, "")
		}
		a.DB.First(contact, contact.ID)
		a.logAudit(orgID, userID, "contact", contact.ID, models.AuditActionUpdated, &oldContact, contact)
		a.broadcastContactUpdate(orgID, contact)
	}

	response := a.buildContactResponse(contact, orgID)
	response.Pinned = a.isPinned(userID, contact.ID)
	return r.SendEnvelope(response)
}

func copyMetadata(m models.JSONB) models.JSONB {
	out := models.JSONB{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// applyNameChange decides what a new name does to a chat.
//
// A person renaming a chat wins: the name is marked as theirs, and the name it
// replaces is kept so it can be brought back. An integration (API key), such
// as the clinic's patient-name sync, can't overwrite a person's name; what it
// sends is kept instead, so "Use the earlier name" stays current.
func applyNameChange(current *models.Contact, name string, viaKey bool, userID uuid.UUID, meta models.JSONB, updates map[string]any) {
	_, staffNamed := meta[staffNameKey]
	if viaKey {
		if staffNamed {
			meta[clinicNameKey] = name
			return
		}
		updates["profile_name"] = name
		updates["name_locked"] = name != ""
		return
	}
	if name == current.ProfileName {
		return
	}
	updates["profile_name"] = name
	updates["name_locked"] = name != ""
	if name == "" {
		delete(meta, staffNameKey)
		delete(meta, clinicNameKey)
		return
	}
	if !staffNamed && current.ProfileName != "" {
		meta[clinicNameKey] = current.ProfileName
	}
	meta[staffNameKey] = map[string]any{"by": userID.String(), "at": time.Now().UTC().Format(time.RFC3339)}
}

// keepNameMetadata stops a metadata update from dropping a person's name marker.
func keepNameMetadata(current, incoming models.JSONB) models.JSONB {
	out := copyMetadata(incoming)
	for _, key := range []string{staffNameKey, clinicNameKey} {
		if v, ok := current[key]; ok {
			if _, sent := out[key]; !sent {
				out[key] = v
			}
		}
	}
	return out
}

// sameJSON reports whether two metadata values serialise the same.
func sameJSON(a, b models.JSONB) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}
