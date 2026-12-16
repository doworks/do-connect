package handlers

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/audit"
	"github.com/shridarpatil/whatomate/internal/calling"
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/utils"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// generalSettingsSnapshot extracts the fields shown on the General tab into a
// map suitable for audit diffing. Reading from a nil JSONB map returns the
// zero value (nil), which is treated as "unset" by the audit comparator.
func generalSettingsSnapshot(name string, settings models.JSONB) map[string]any {
	hasSecret := false
	if settings != nil {
		if v, ok := settings["meta_app_secret_encrypted"].(string); ok && v != "" {
			hasSecret = true
		}
	}
	return map[string]any{
		"name":                  name,
		"timezone":              settings["timezone"],
		"date_format":           settings["date_format"],
		"mask_phone_numbers":    settings["mask_phone_numbers"],
		"default_country_code":  settings["default_country_code"],
		"unlock_template_en":    settings["unlock_template_en"],
		"unlock_template_ar":    settings["unlock_template_ar"],
		"meta_app_id":           settings["meta_app_id"],
		"meta_config_id":        settings["meta_config_id"],
		"has_meta_app_secret":   hasSecret,
		"message_sound_enabled": settings["message_sound_enabled"],
		"message_sound":         settings["message_sound"],
		"message_sound_volume":  settings["message_sound_volume"],
		"message_sound_when":    settings["message_sound_when"],
	}
}

// callingSettingsSnapshot extracts the fields shown on the Calling tab into a
// map suitable for audit diffing.
func callingSettingsSnapshot(settings models.JSONB) map[string]any {
	return map[string]any{
		"calling_enabled":       settings["calling_enabled"],
		"max_call_duration":     settings["max_call_duration"],
		"transfer_timeout_secs": settings["transfer_timeout_secs"],
		"hold_music_file":       settings["hold_music_file"],
		"ringback_file":         settings["ringback_file"],
		"incoming_call_mode":    settings["incoming_call_mode"],
		"ring_no_answer":        settings["ring_no_answer"],
		"waiting_sound":         settings["waiting_sound"],
		"decline_ends_call":     settings["decline_ends_call"],
	}
}

// OrganizationSettings represents the settings structure
type OrganizationSettings struct {
	MaskPhoneNumbers    bool   `json:"mask_phone_numbers"`
	DefaultCountryCode  string `json:"default_country_code"`
	UnlockTemplateEN    string `json:"unlock_template_en"`
	UnlockTemplateAR    string `json:"unlock_template_ar"`
	Timezone            string `json:"timezone"`
	DateFormat          string `json:"date_format"`
	CallingEnabled      bool   `json:"calling_enabled"`
	MaxCallDuration     int    `json:"max_call_duration"`
	TransferTimeoutSecs int    `json:"transfer_timeout_secs"`
	HoldMusicFile       string `json:"hold_music_file"`
	RingbackFile        string `json:"ringback_file"`
	// IncomingCallMode is "answer" (answer at once, then ring staff while the
	// caller hears WaitingSound) or "ring" (keep the caller's phone ringing
	// until someone picks up; see calling.RingWindow).
	IncomingCallMode string `json:"incoming_call_mode"`
	// RingNoAnswer is what "ring" mode does when nobody picks up in time:
	// "hold" answers and plays WaitingSound while staff keep being rung,
	// "missed" leaves it as a missed call.
	RingNoAnswer string `json:"ring_no_answer"`
	// WaitingSound is what a caller hears while staff are rung: "ringing"
	// (the ringback tone) or "music" (hold music). Empty prefers ringing.
	WaitingSound string `json:"waiting_sound"`
	// DeclineEndsCall: one person declining ends the call for the caller,
	// instead of it ringing on for the others until everyone has declined.
	DeclineEndsCall  bool   `json:"decline_ends_call"`
	MetaAppID        string `json:"meta_app_id"`
	MetaConfigID     string `json:"meta_config_id"`
	HasMetaAppSecret bool   `json:"has_meta_app_secret"`
	MessageSoundSettings
}

// GetOrganizationSettings returns the organization settings
func (a *App) GetOrganizationSettings(r *fastglue.Request) error {
	orgID, err := a.getOrgID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Organization not found", nil, "")
	}

	// Parse settings from JSONB
	settings := OrganizationSettings{
		MaskPhoneNumbers:    false,
		Timezone:            a.defaultTimezoneName(),
		DateFormat:          "YYYY-MM-DD",
		CallingEnabled:      false,
		MaxCallDuration:     callingConfigDefault(a.Config.Calling.MaxCallDuration, 3600),
		TransferTimeoutSecs: callingConfigDefault(a.Config.Calling.TransferTimeoutSecs, 60),
		HoldMusicFile:       a.Config.Calling.HoldMusicFile,
		RingbackFile:        a.Config.Calling.RingbackFile,
		IncomingCallMode:    calling.IncomingAnswer,
		RingNoAnswer:        calling.NoAnswerHold,
	}

	if org.Settings != nil {
		if v, ok := org.Settings["mask_phone_numbers"].(bool); ok {
			settings.MaskPhoneNumbers = v
		}
		if v, ok := org.Settings["default_country_code"].(string); ok {
			settings.DefaultCountryCode = v
		}
		if v, ok := org.Settings["unlock_template_en"].(string); ok {
			settings.UnlockTemplateEN = v
		}
		if v, ok := org.Settings["unlock_template_ar"].(string); ok {
			settings.UnlockTemplateAR = v
		}
		if v, ok := org.Settings["timezone"].(string); ok && v != "" {
			settings.Timezone = v
		}
		if v, ok := org.Settings["date_format"].(string); ok && v != "" {
			settings.DateFormat = v
		}
		if v, ok := org.Settings["calling_enabled"].(bool); ok {
			settings.CallingEnabled = v
		}
		if v, ok := org.Settings["max_call_duration"].(float64); ok && v > 0 {
			settings.MaxCallDuration = int(v)
		}
		if v, ok := org.Settings["transfer_timeout_secs"].(float64); ok && v > 0 {
			settings.TransferTimeoutSecs = int(v)
		}
		if v, ok := org.Settings["hold_music_file"].(string); ok && v != "" {
			settings.HoldMusicFile = v
		}
		if v, ok := org.Settings["ringback_file"].(string); ok && v != "" {
			settings.RingbackFile = v
		}
		if v, ok := org.Settings["incoming_call_mode"].(string); ok && calling.ValidIncomingMode(v) {
			settings.IncomingCallMode = v
		}
		if v, ok := org.Settings["ring_no_answer"].(string); ok && calling.ValidNoAnswer(v) {
			settings.RingNoAnswer = v
		}
		if v, ok := org.Settings["waiting_sound"].(string); ok && calling.ValidWaitingSound(v) {
			settings.WaitingSound = v
		}
		if v, ok := org.Settings["decline_ends_call"].(bool); ok {
			settings.DeclineEndsCall = v
		}
		if v, ok := org.Settings["meta_app_id"].(string); ok && v != "" {
			settings.MetaAppID = v
		}
		if v, ok := org.Settings["meta_config_id"].(string); ok && v != "" {
			settings.MetaConfigID = v
		}
		if v, ok := org.Settings["meta_app_secret_encrypted"].(string); ok && v != "" {
			settings.HasMetaAppSecret = true
		}
	}

	settings.MessageSoundSettings = clinicMessageSound(org.Settings)

	return r.SendEnvelope(map[string]any{
		"settings": settings,
		"name":     org.Name,
	})
}

// UpdateOrganizationSettings updates the organization settings
func (a *App) UpdateOrganizationSettings(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	var req struct {
		MaskPhoneNumbers    *bool   `json:"mask_phone_numbers"`
		DefaultCountryCode  *string `json:"default_country_code"`
		UnlockTemplateEN    *string `json:"unlock_template_en"`
		UnlockTemplateAR    *string `json:"unlock_template_ar"`
		Timezone            *string `json:"timezone"`
		DateFormat          *string `json:"date_format"`
		Name                *string `json:"name"`
		CallingEnabled      *bool   `json:"calling_enabled"`
		MaxCallDuration     *int    `json:"max_call_duration"`
		TransferTimeoutSecs *int    `json:"transfer_timeout_secs"`
		HoldMusicFile       *string `json:"hold_music_file"`
		RingbackFile        *string `json:"ringback_file"`
		IncomingCallMode    *string `json:"incoming_call_mode"`
		RingNoAnswer        *string `json:"ring_no_answer"`
		WaitingSound        *string `json:"waiting_sound"`
		DeclineEndsCall     *bool   `json:"decline_ends_call"`
		MetaAppID           *string `json:"meta_app_id"`
		MetaConfigID        *string `json:"meta_config_id"`
		MetaAppSecret       *string `json:"meta_app_secret"`
	}
	var sound messageSoundUpdate

	// The settings page is for people who may change them; the screen hides
	// its controls from everyone else, and so does the server.
	if err := a.requirePermission(r, userID, models.ResourceSettingsGeneral, models.ActionWrite); err != nil {
		return nil
	}

	body := r.RequestCtx.PostBody()
	if err := json.Unmarshal(body, &req); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid request body", nil, "")
	}
	if err := json.Unmarshal(body, &sound); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid request body", nil, "")
	}
	if problem := sound.problem(); problem != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, problem, nil, "")
	}

	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Organization not found", nil, "")
	}

	// Gating Meta App credentials update on accounts:write permission
	metaAppCredsTouched := req.MetaAppID != nil || req.MetaConfigID != nil || req.MetaAppSecret != nil
	if metaAppCredsTouched {
		if err := a.requirePermission(r, userID, models.ResourceAccounts, models.ActionWrite); err != nil {
			return nil
		}
	}

	// Snapshot before mutation so we can compute per-tab diffs.
	oldGeneral := generalSettingsSnapshot(org.Name, org.Settings)
	oldCalling := callingSettingsSnapshot(org.Settings)

	// Track which tabs received updates so we only audit the relevant ones.
	generalTouched := sound.touched() || req.MaskPhoneNumbers != nil || req.DefaultCountryCode != nil || req.UnlockTemplateEN != nil || req.UnlockTemplateAR != nil || req.Timezone != nil || req.DateFormat != nil || (req.Name != nil && *req.Name != "") || metaAppCredsTouched
	callingTouched := req.CallingEnabled != nil || req.MaxCallDuration != nil || req.TransferTimeoutSecs != nil || req.HoldMusicFile != nil || req.RingbackFile != nil ||
		req.IncomingCallMode != nil || req.RingNoAnswer != nil || req.WaitingSound != nil || req.DeclineEndsCall != nil
	if req.IncomingCallMode != nil && !calling.ValidIncomingMode(*req.IncomingCallMode) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose how incoming calls are answered", nil, "")
	}
	if req.RingNoAnswer != nil && !calling.ValidNoAnswer(*req.RingNoAnswer) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose what happens when nobody answers", nil, "")
	}
	if req.WaitingSound != nil && !calling.ValidWaitingSound(*req.WaitingSound) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose what callers hear while they wait", nil, "")
	}

	// Update settings
	if org.Settings == nil {
		org.Settings = models.JSONB{}
	}

	if req.MaskPhoneNumbers != nil {
		org.Settings["mask_phone_numbers"] = *req.MaskPhoneNumbers
	}
	if req.DefaultCountryCode != nil {
		org.Settings["default_country_code"] = utils.NormalizePhone(*req.DefaultCountryCode, "")
	}
	if req.UnlockTemplateEN != nil {
		org.Settings["unlock_template_en"] = strings.TrimSpace(*req.UnlockTemplateEN)
	}
	if req.UnlockTemplateAR != nil {
		org.Settings["unlock_template_ar"] = strings.TrimSpace(*req.UnlockTemplateAR)
	}
	if req.Timezone != nil {
		org.Settings["timezone"] = *req.Timezone
	}
	if req.DateFormat != nil {
		org.Settings["date_format"] = *req.DateFormat
	}
	if req.CallingEnabled != nil {
		org.Settings["calling_enabled"] = *req.CallingEnabled
	}
	if req.MaxCallDuration != nil && *req.MaxCallDuration > 0 {
		org.Settings["max_call_duration"] = *req.MaxCallDuration
	}
	if req.TransferTimeoutSecs != nil && *req.TransferTimeoutSecs > 0 {
		org.Settings["transfer_timeout_secs"] = *req.TransferTimeoutSecs
	}
	if req.HoldMusicFile != nil {
		if !a.validOrgAudioFile(orgID, org.Settings, "hold_music_file", a.Config.Calling.HoldMusicFile, *req.HoldMusicFile) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Upload the hold music file for this organization", nil, "")
		}
		org.Settings["hold_music_file"] = *req.HoldMusicFile
	}
	if req.RingbackFile != nil {
		if !a.validOrgAudioFile(orgID, org.Settings, "ringback_file", a.Config.Calling.RingbackFile, *req.RingbackFile) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Upload the ringback file for this organization", nil, "")
		}
		org.Settings["ringback_file"] = *req.RingbackFile
	}
	if req.IncomingCallMode != nil {
		org.Settings["incoming_call_mode"] = *req.IncomingCallMode
	}
	if req.RingNoAnswer != nil {
		org.Settings["ring_no_answer"] = *req.RingNoAnswer
	}
	if req.WaitingSound != nil {
		org.Settings["waiting_sound"] = *req.WaitingSound
	}
	if req.DeclineEndsCall != nil {
		org.Settings["decline_ends_call"] = *req.DeclineEndsCall
	}
	if req.MetaAppID != nil {
		org.Settings["meta_app_id"] = *req.MetaAppID
	}
	if req.MetaConfigID != nil {
		org.Settings["meta_config_id"] = *req.MetaConfigID
	}
	if req.MetaAppSecret != nil && *req.MetaAppSecret != "" {
		encSecret, errEnc := crypto.Encrypt(*req.MetaAppSecret, a.Config.App.EncryptionKey)
		if errEnc != nil {
			a.Log.Error("Failed to encrypt meta app secret", "error", errEnc)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update settings", nil, "")
		}
		org.Settings["meta_app_secret_encrypted"] = encSecret
	}
	if req.Name != nil && *req.Name != "" {
		org.Name = *req.Name
	}
	sound.apply(org.Settings)

	if err := a.DB.Save(&org).Error; err != nil {
		a.Log.Error("Failed to update settings", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update settings", nil, "")
	}

	if a.CallManager != nil {
		a.CallManager.InvalidateOrgCallingSettingsCache(orgID)
	}

	// Emit per-tab audit entries. LogAudit is a no-op when there are zero changes.
	userName := audit.GetUserName(a.DB, userID)
	if generalTouched {
		newGeneral := generalSettingsSnapshot(org.Name, org.Settings)
		audit.LogAudit(a.DB, orgID, userID, userName,
			models.ResourceSettingsGeneral, orgID, models.AuditActionUpdated, oldGeneral, newGeneral)
	}
	if callingTouched {
		newCalling := callingSettingsSnapshot(org.Settings)
		audit.LogAudit(a.DB, orgID, userID, userName,
			models.ResourceSettingsCalling, orgID, models.AuditActionUpdated, oldCalling, newCalling)
	}

	return r.SendEnvelope(map[string]any{
		"message": "Settings updated successfully",
	})
}

// validOrgAudioFile reports whether name may be saved as an organization's hold
// music or ringback file: empty, the server default, the value already saved,
// or a bare file name this organization uploaded (UploadOrgAudio names them
// org_<orgID>_...). Paths and other organizations' uploads are refused.
func (a *App) validOrgAudioFile(orgID uuid.UUID, settings models.JSONB, key, serverDefault, name string) bool {
	if name == "" {
		return true
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") || name != filepath.Base(name) {
		return false
	}
	if name == serverDefault || strings.HasPrefix(name, "org_"+orgID.String()+"_") {
		return true
	}
	if strings.HasPrefix(name, "org_") {
		return false // another organization's upload
	}
	current, _ := settings[key].(string)
	return current == name
}

// IsCallingEnabledForOrg checks if calling is enabled for an organization.
// Both the global CallManager and the per-org setting must be active.
func (a *App) IsCallingEnabledForOrg(orgID any) bool {
	if a.CallManager == nil {
		return false
	}
	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return false
	}
	if org.Settings != nil {
		if v, ok := org.Settings["calling_enabled"].(bool); ok {
			return v
		}
	}
	return false
}

// requireCallingEnabled checks if calling is enabled for the org and returns an error
// envelope if not. Returns nil when calling is enabled and the handler can proceed.
func (a *App) requireCallingEnabled(r *fastglue.Request, orgID uuid.UUID) error {
	if !a.IsCallingEnabledForOrg(orgID) {
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "Calling is not enabled for this organization", nil, "")
	}
	return nil
}

// GetOrgCallingConfig returns org-level calling config values, falling back to global defaults.
func (a *App) GetOrgCallingConfig(orgID any) (maxDuration, transferTimeout int) {
	maxDuration = callingConfigDefault(a.Config.Calling.MaxCallDuration, 3600)
	transferTimeout = callingConfigDefault(a.Config.Calling.TransferTimeoutSecs, 60)

	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return
	}
	if org.Settings != nil {
		if v, ok := org.Settings["max_call_duration"].(float64); ok && v > 0 {
			maxDuration = int(v)
		}
		if v, ok := org.Settings["transfer_timeout_secs"].(float64); ok && v > 0 {
			transferTimeout = int(v)
		}
	}
	return
}

// callingConfigDefault returns val if positive, otherwise fallback.
func callingConfigDefault(val, fallback int) int {
	if val > 0 {
		return val
	}
	return fallback
}

// MaskContactFields conditionally masks a profile name and phone number
// if phone masking is enabled for the given organization.
func (a *App) MaskContactFields(orgID any, profileName, phoneNumber string) (string, string) {
	if a.ShouldMaskPhoneNumbers(orgID) {
		return utils.MaskIfPhoneNumber(profileName), utils.MaskPhoneNumber(phoneNumber)
	}
	return profileName, phoneNumber
}

// ShouldMaskPhoneNumbers checks if phone masking is enabled for the organization
func (a *App) ShouldMaskPhoneNumbers(orgID any) bool {
	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return false
	}

	if org.Settings != nil {
		if v, ok := org.Settings["mask_phone_numbers"].(bool); ok {
			return v
		}
	}
	return false
}

// OrganizationResponse represents an organization in API responses
type OrganizationResponse struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug,omitempty"`
	CreatedAt string    `json:"created_at"`
}

// ListOrganizations returns all organizations (super admin or users with organizations:read)
func (a *App) ListOrganizations(r *fastglue.Request) error {
	userID, ok := r.RequestCtx.UserValue("user_id").(uuid.UUID)
	if !ok {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	orgID, err := a.getOrgID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	// Super admins or users with organizations:read permission
	superAdmin := a.IsSuperAdmin(userID)
	if !superAdmin && !a.HasPermission(userID, models.ResourceOrganizations, models.ActionRead, orgID) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "Insufficient permissions", nil, "")
	}

	// Only super admins see every organization on the server; everyone else
	// sees the ones they belong to.
	query := a.DB.Order("name ASC")
	if !superAdmin {
		query = query.Where("id IN (?)", a.DB.Table("user_organizations").
			Select("organization_id").
			Where("user_id = ? AND deleted_at IS NULL", userID))
	}
	var orgs []models.Organization
	if err := query.Find(&orgs).Error; err != nil {
		a.Log.Error("Failed to list organizations", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list organizations", nil, "")
	}

	response := make([]OrganizationResponse, len(orgs))
	for i, org := range orgs {
		response[i] = OrganizationResponse{
			ID:        org.ID,
			Name:      org.Name,
			Slug:      org.Slug,
			CreatedAt: org.CreatedAt.Format("2006-01-02T15:04:05Z"),
		}
	}

	return r.SendEnvelope(map[string]any{
		"organizations": response,
	})
}

// GetCurrentOrganization returns the current user's organization details
func (a *App) GetCurrentOrganization(r *fastglue.Request) error {
	orgID, err := a.getOrgID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Organization not found", nil, "")
	}

	return r.SendEnvelope(OrganizationResponse{
		ID:        org.ID,
		Name:      org.Name,
		Slug:      org.Slug,
		CreatedAt: org.CreatedAt.Format("2006-01-02T15:04:05Z"),
	})
}

// CreateOrganizationRequest represents the request body for creating an organization
type CreateOrganizationRequest struct {
	Name string `json:"name"`
}

// CreateOrganization creates a new organization
func (a *App) CreateOrganization(r *fastglue.Request) error {
	_, userID, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionWrite)
	if err != nil {
		return nil
	}

	var req CreateOrganizationRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	if req.Name == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Organization name is required", nil, "")
	}

	// Start transaction
	tx := a.DB.Begin()
	if tx.Error != nil {
		a.Log.Error("Failed to begin transaction", "error", tx.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	org := models.Organization{
		Name:     req.Name,
		Slug:     generateSlug(req.Name),
		Settings: models.JSONB{},
	}

	if err := tx.Create(&org).Error; err != nil {
		tx.Rollback()
		a.Log.Error("Failed to create organization", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	// Seed system roles for the new organization
	if err := database.SeedSystemRolesForOrg(tx, org.ID); err != nil {
		tx.Rollback()
		a.Log.Error("Failed to seed system roles", "error", err, "org_id", org.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	// Create default chatbot settings
	chatbotSettings := models.ChatbotSettings{
		OrganizationID:     org.ID,
		IsEnabled:          false,
		SessionTimeoutMins: 30,
	}
	if err := tx.Create(&chatbotSettings).Error; err != nil {
		tx.Rollback()
		a.Log.Error("Failed to create chatbot settings", "error", err, "org_id", org.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	// Get admin role for this org and add the creator as admin
	var adminRole models.CustomRole
	if err := tx.Where("organization_id = ? AND name = ? AND is_system = ?", org.ID, "admin", true).First(&adminRole).Error; err != nil {
		tx.Rollback()
		a.Log.Error("Failed to find admin role", "error", err, "org_id", org.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	userOrg := models.UserOrganization{
		UserID:         userID,
		OrganizationID: org.ID,
		RoleID:         &adminRole.ID,
		IsDefault:      false,
	}
	if err := tx.Create(&userOrg).Error; err != nil {
		tx.Rollback()
		a.Log.Error("Failed to add creator to organization", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	// Seed default dashboard widgets for the new organization
	if err := database.SeedDefaultWidgetsForOrg(tx, org.ID, userID); err != nil {
		tx.Rollback()
		a.Log.Error("Failed to seed default widgets", "error", err, "org_id", org.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	if err := tx.Commit().Error; err != nil {
		a.Log.Error("Failed to commit transaction", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create organization", nil, "")
	}

	a.Log.Info("Created organization", "org_id", org.ID, "org_name", org.Name, "created_by", userID)

	a.logAudit(org.ID, userID, "organization", org.ID, models.AuditActionCreated, nil,
		map[string]any{"name": org.Name, "slug": org.Slug})

	return r.SendEnvelope(OrganizationResponse{
		ID:        org.ID,
		Name:      org.Name,
		Slug:      org.Slug,
		CreatedAt: org.CreatedAt.Format("2006-01-02T15:04:05Z"),
	})
}

// MemberResponse represents an organization member in API responses
type MemberResponse struct {
	ID             uuid.UUID  `json:"id"`
	UserID         uuid.UUID  `json:"user_id"`
	OrganizationID uuid.UUID  `json:"organization_id"`
	RoleID         *uuid.UUID `json:"role_id,omitempty"`
	RoleName       string     `json:"role_name,omitempty"`
	IsDefault      bool       `json:"is_default"`
	Email          string     `json:"email"`
	FullName       string     `json:"full_name"`
	IsActive       bool       `json:"is_active"`
	CreatedAt      time.Time  `json:"created_at"`
}

// ListOrganizationMembers returns all members of the current organization
func (a *App) ListOrganizationMembers(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionRead)
	if err != nil {
		return nil
	}

	pg := parsePagination(r)
	search := string(r.RequestCtx.QueryArgs().Peek("search"))

	baseQuery := a.DB.Table("user_organizations").
		Joins("LEFT JOIN users ON users.id = user_organizations.user_id AND users.deleted_at IS NULL").
		Joins("LEFT JOIN custom_roles ON custom_roles.id = user_organizations.role_id AND custom_roles.deleted_at IS NULL").
		Where("user_organizations.organization_id = ? AND user_organizations.deleted_at IS NULL", orgID)

	if search != "" {
		baseQuery = baseQuery.Where("users.full_name ILIKE ? OR users.email ILIKE ?", "%"+search+"%", "%"+search+"%")
	}

	var total int64
	baseQuery.Count(&total)

	var response []MemberResponse
	if err := pg.Apply(baseQuery.
		Select(`user_organizations.id, user_organizations.user_id, user_organizations.organization_id,
			user_organizations.role_id, user_organizations.is_default, user_organizations.created_at,
			users.email, users.full_name, users.is_active,
			custom_roles.name AS role_name`).
		Order("user_organizations.created_at DESC")).
		Scan(&response).Error; err != nil {
		a.Log.Error("Failed to list organization members", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list members", nil, "")
	}

	return r.SendEnvelope(listEnvelope("members", response, total, pg))
}

// AddMemberRequest represents the request body for adding a member to an organization
type AddMemberRequest struct {
	UserID uuid.UUID  `json:"user_id"`
	Email  string     `json:"email"`
	RoleID *uuid.UUID `json:"role_id"`
}

// AddOrganizationMember adds an existing user to the current organization
func (a *App) AddOrganizationMember(r *fastglue.Request) error {
	orgID, actorID, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionAssign)
	if err != nil {
		return nil
	}

	var req AddMemberRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	// On a server shared by many companies people join a company only through
	// an invitation link they accept themselves. The answer is the same
	// whether or not the person has an account here.
	if a.Config.Cloud.Shared {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invite people with an invitation link from the Users page", nil, "")
	}

	// Resolve target user by user_id or email
	var targetUser models.User
	if req.UserID != uuid.Nil {
		if err := a.DB.Where("id = ?", req.UserID).First(&targetUser).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "User not found", nil, "")
		}
	} else if req.Email != "" {
		if err := a.DB.Where("email = ?", req.Email).First(&targetUser).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "No user found with this email", nil, "")
		}
	} else {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "user_id or email is required", nil, "")
	}

	// Look up the membership including soft-deleted rows: idx_user_org carries no
	// deleted_at predicate, so a previously removed member's row blocks Create and
	// has to be revived instead.
	var existing models.UserOrganization
	revive := false
	if err := a.DB.Unscoped().
		Where("user_id = ? AND organization_id = ?", targetUser.ID, orgID).
		First(&existing).Error; err == nil {
		if !existing.DeletedAt.Valid {
			return r.SendErrorEnvelope(fasthttp.StatusConflict, "User is already a member of this organization", nil, "")
		}
		revive = true
	}

	// Determine role. A membership row with a NULL role must never be created:
	// the org-scoped permission lookup finds no role for it, so the member would
	// land in the org with no permissions at all — fail loudly instead.
	var roleID uuid.UUID
	if req.RoleID != nil {
		// Validate role exists and belongs to org
		var role models.CustomRole
		if err := a.DB.Where("id = ? AND organization_id = ?", req.RoleID, orgID).First(&role).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid role", nil, "")
		}
		roleID = role.ID
	} else {
		// Use org's default role
		var defaultRole models.CustomRole
		if err := a.DB.Where("organization_id = ? AND is_default = ?", orgID, true).First(&defaultRole).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "role_id is required: this organization has no default role", nil, "")
		}
		roleID = defaultRole.ID
	}

	if revive {
		if err := a.DB.Unscoped().Model(&existing).Updates(map[string]any{
			"deleted_at": nil,
			"role_id":    roleID,
		}).Error; err != nil {
			a.Log.Error("Failed to restore organization member", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to add member", nil, "")
		}
	} else {
		userOrg := models.UserOrganization{
			UserID:         targetUser.ID,
			OrganizationID: orgID,
			RoleID:         &roleID,
			IsDefault:      false,
		}
		if err := a.DB.Create(&userOrg).Error; err != nil {
			a.Log.Error("Failed to add organization member", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to add member", nil, "")
		}
	}

	// The member may have had a cached (empty or stale) permission set for this org.
	a.InvalidateUserPermissionsCache(targetUser.ID)

	a.logAudit(orgID, actorID, "organization_member", targetUser.ID, models.AuditActionCreated, nil,
		map[string]any{"user_id": targetUser.ID, "email": targetUser.Email, "role_id": roleID})

	return r.SendEnvelope(map[string]string{"message": "Member added successfully"})
}

// RemoveOrganizationMember removes a user from the current organization
func (a *App) RemoveOrganizationMember(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionAssign)
	if err != nil {
		return nil
	}

	targetUserID, err := parsePathUUID(r, "member_id", "member")
	if err != nil {
		return nil
	}

	// Cannot remove self
	if targetUserID == userID {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Cannot remove yourself from the organization", nil, "")
	}

	result := a.DB.Where("user_id = ? AND organization_id = ?", targetUserID, orgID).
		Delete(&models.UserOrganization{})
	if result.Error != nil {
		a.Log.Error("Failed to remove organization member", "error", result.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to remove member", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Member not found in this organization", nil, "")
	}

	a.revokeOrgAccess(targetUserID, orgID, userID)

	a.logAudit(orgID, userID, "organization_member", targetUserID, models.AuditActionDeleted,
		map[string]any{"user_id": targetUserID}, nil)

	return r.SendEnvelope(map[string]string{"message": "Member removed successfully"})
}

// revokeOrgAccess ends a person's access to one organization after they are
// removed from it: their API keys and phones there stop working, cached
// permissions are dropped and live connections are closed (browsers that are
// still allowed elsewhere reconnect on their own).
func (a *App) revokeOrgAccess(userID, orgID, byUserID uuid.UUID) {
	if err := a.DB.Model(&models.APIKey{}).
		Where("user_id = ? AND organization_id = ? AND is_active = ?", userID, orgID, true).
		Update("is_active", false).Error; err != nil {
		a.Log.Error("Failed to deactivate API keys of removed member", "error", err, "user_id", userID, "org_id", orgID)
	}
	a.InvalidateUserPermissionsCache(userID)
	a.revokeMobileDevices(userID, orgID, byUserID)
}

// UpdateMemberRoleRequest represents the request body for updating a member's role
type UpdateMemberRoleRequest struct {
	RoleID uuid.UUID `json:"role_id"`
}

// UpdateOrganizationMemberRole updates a member's role in the current organization
func (a *App) UpdateOrganizationMemberRole(r *fastglue.Request) error {
	orgID, actorID, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionAssign)
	if err != nil {
		return nil
	}

	targetUserID, err := parsePathUUID(r, "member_id", "member")
	if err != nil {
		return nil
	}

	var req UpdateMemberRoleRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	if req.RoleID == uuid.Nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "role_id is required", nil, "")
	}

	// Validate role exists and belongs to org
	var role models.CustomRole
	if err := a.DB.Where("id = ? AND organization_id = ?", req.RoleID, orgID).First(&role).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid role", nil, "")
	}

	var previousRoleID *uuid.UUID
	var currentMembership models.UserOrganization
	if err := a.DB.Where("user_id = ? AND organization_id = ?", targetUserID, orgID).First(&currentMembership).Error; err == nil {
		previousRoleID = currentMembership.RoleID
	}

	// Update the user's role in this org
	result := a.DB.Model(&models.UserOrganization{}).
		Where("user_id = ? AND organization_id = ?", targetUserID, orgID).
		Update("role_id", req.RoleID)
	if result.Error != nil {
		a.Log.Error("Failed to update member role", "error", result.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update member role", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Member not found in this organization", nil, "")
	}

	// Invalidate permission cache and close live connections so they reopen
	// with the new role.
	a.InvalidateUserPermissionsCache(targetUserID)
	if a.WSHub != nil {
		a.WSHub.DisconnectUser(targetUserID)
	}

	a.logAudit(orgID, actorID, "organization_member", targetUserID, models.AuditActionUpdated,
		map[string]any{"role_id": previousRoleID}, map[string]any{"role_id": req.RoleID})

	return r.SendEnvelope(map[string]string{"message": "Member role updated successfully"})
}

// defaultCountryCode is what numbers typed without a country code get.
func (a *App) defaultCountryCode(orgID uuid.UUID) string {
	var org models.Organization
	if err := a.DB.Select("settings").Where("id = ?", orgID).First(&org).Error; err != nil || org.Settings == nil {
		return ""
	}
	code, _ := org.Settings["default_country_code"].(string)
	return code
}
