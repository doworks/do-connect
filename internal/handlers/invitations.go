package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/mailer"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
)

const invitationTokenPrefix = "inv_"

// CreateInvitationRequest is what an admin fills in to invite someone.
type CreateInvitationRequest struct {
	RoleID *uuid.UUID `json:"role_id"`
	// Email, when set, is the only address that can use the link. When email
	// is set up on the server, the link is also emailed there.
	Email string `json:"email"`
	// Language of that email: "ar" for Arabic, anything else English.
	Language string `json:"language"`
}

// InvitationResponse describes an invitation on the Users page. Token is only
// present in the answer to creating it.
type InvitationResponse struct {
	ID        uuid.UUID  `json:"id"`
	RoleID    uuid.UUID  `json:"role_id"`
	RoleName  string     `json:"role_name"`
	Email     string     `json:"email,omitempty"`
	Status    string     `json:"status"` // pending, used, revoked, expired
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedBy uuid.UUID  `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	Token     string     `json:"token,omitempty"`
	// Emailed is true when the link was also emailed to Email.
	Emailed bool `json:"emailed,omitempty"`
}

func newInvitationToken() (token, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token = invitationTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	return token, hashInvitationToken(token), nil
}

func hashInvitationToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func invitationStatus(inv *models.Invitation, now time.Time) string {
	switch {
	case inv.RevokedAt != nil:
		return "revoked"
	case inv.UsedAt != nil:
		return "used"
	case !now.Before(inv.ExpiresAt):
		return "expired"
	default:
		return "pending"
	}
}

func invitationToResponse(inv *models.Invitation) InvitationResponse {
	resp := InvitationResponse{
		ID:        inv.ID,
		RoleID:    inv.RoleID,
		Email:     inv.Email,
		Status:    invitationStatus(inv, time.Now()),
		ExpiresAt: inv.ExpiresAt,
		UsedAt:    inv.UsedAt,
		RevokedAt: inv.RevokedAt,
		CreatedBy: inv.CreatedBy,
		CreatedAt: inv.CreatedAt,
	}
	if inv.Role != nil {
		resp.RoleName = inv.Role.Name
	}
	return resp
}

// CreateInvitation makes a single-use link for one person to join this
// organization. The token is returned once and only its hash is kept.
func (a *App) CreateInvitation(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceUsers, models.ActionWrite)
	if err != nil {
		return nil
	}

	var req CreateInvitationRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	req.Email = strings.TrimSpace(req.Email)
	if req.Email != "" && !validEmail(req.Email) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid email format", nil, "")
	}

	var role models.CustomRole
	if req.RoleID != nil {
		if err := a.DB.Where("id = ? AND organization_id = ?", *req.RoleID, orgID).First(&role).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid role", nil, "")
		}
	} else if err := a.DB.Where("organization_id = ? AND is_default = ?", orgID, true).First(&role).Error; err != nil {
		if err := a.DB.Where("organization_id = ? AND name = ? AND is_system = ?", orgID, "agent", true).First(&role).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose a role for the invitation", nil, "")
		}
	}

	token, hash, err := newInvitationToken()
	if err != nil {
		a.Log.Error("Failed to generate invitation token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create invitation", nil, "")
	}

	inv := models.Invitation{
		OrganizationID: orgID,
		RoleID:         role.ID,
		Email:          req.Email,
		TokenHash:      hash,
		ExpiresAt:      time.Now().Add(models.InvitationValidity),
		CreatedBy:      userID,
	}
	if err := a.DB.Create(&inv).Error; err != nil {
		a.Log.Error("Failed to create invitation", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create invitation", nil, "")
	}
	inv.Role = &role

	a.logAudit(orgID, userID, "invitation", inv.ID, models.AuditActionCreated, nil,
		map[string]any{"role": role.Name, "email": inv.Email, "expires_at": inv.ExpiresAt})

	resp := invitationToResponse(&inv)
	resp.Token = token
	resp.Emailed = a.emailInvitation(&inv, token, userID, req.Language)
	return r.SendEnvelope(resp)
}

// emailInvitation sends the link to the invitation's email address when email
// is set up on this server. It reports whether the email went out; when it
// didn't, the admin still has the link to share by hand.
func (a *App) emailInvitation(inv *models.Invitation, token string, inviterID uuid.UUID, lang string) bool {
	if inv.Email == "" || a.Config == nil || a.Config.Email.AppURL == "" {
		return false
	}
	m := a.signupMailer()
	if m == nil {
		return false
	}
	var inviter models.User
	var org models.Organization
	if err := a.DB.Select("full_name").Where("id = ?", inviterID).First(&inviter).Error; err != nil {
		return false
	}
	if err := a.DB.Select("name").Where("id = ?", inv.OrganizationID).First(&org).Error; err != nil {
		return false
	}
	link := strings.TrimRight(a.Config.Email.AppURL, "/") + strings.TrimRight(a.Config.Server.BasePath, "/") +
		"/register?invite=" + url.QueryEscape(token)
	days := int(models.InvitationValidity.Hours() / 24)
	msg := mailer.Invitation(signupLanguage(lang), inv.Email, inviter.FullName, org.Name, link, a.productName(), days)
	ctx, cancel := context.WithTimeout(context.Background(), signupMailTimeout)
	defer cancel()
	if err := m.Send(ctx, msg); err != nil {
		a.Log.Error("Failed to email invitation", "error", err, "invitation_id", inv.ID)
		return false
	}
	return true
}

// ListInvitations returns this organization's invitations, newest first.
func (a *App) ListInvitations(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceUsers, models.ActionWrite)
	if err != nil {
		return nil
	}

	var invs []models.Invitation
	if err := a.DB.Preload("Role").Where("organization_id = ?", orgID).
		Order("created_at DESC").Limit(200).Find(&invs).Error; err != nil {
		a.Log.Error("Failed to list invitations", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list invitations", nil, "")
	}

	resp := make([]InvitationResponse, len(invs))
	for i := range invs {
		resp[i] = invitationToResponse(&invs[i])
	}
	return r.SendEnvelope(map[string]any{"invitations": resp})
}

// RevokeInvitation stops an unused invitation link from working.
func (a *App) RevokeInvitation(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceUsers, models.ActionWrite)
	if err != nil {
		return nil
	}
	id, err := parsePathUUID(r, "id", "invitation")
	if err != nil {
		return nil
	}

	now := time.Now()
	result := a.DB.Model(&models.Invitation{}).
		Where("id = ? AND organization_id = ? AND revoked_at IS NULL AND used_at IS NULL", id, orgID).
		Update("revoked_at", now)
	if result.Error != nil {
		a.Log.Error("Failed to revoke invitation", "error", result.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to revoke invitation", nil, "")
	}
	if result.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Invitation not found or already used", nil, "")
	}

	a.logAudit(orgID, userID, "invitation", id, models.AuditActionDeleted, map[string]any{"status": "pending"}, nil)
	return r.SendEnvelope(map[string]string{"message": "Invitation revoked"})
}

// CheckInvitationRequest carries the token from an invitation link.
type CheckInvitationRequest struct {
	Token string `json:"token"`
}

// CheckInvitation tells the sign-up page (no sign-in) whether an invitation
// link still works and which organization it is for, so the form can say so
// before anyone types.
func (a *App) CheckInvitation(r *fastglue.Request) error {
	var req CheckInvitationRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	inv, org, status := a.lookupInvitation(req.Token)
	if status != "pending" {
		return r.SendEnvelope(map[string]any{"status": status})
	}
	return r.SendEnvelope(map[string]any{
		"status":            status,
		"organization_name": org.Name,
		"email":             inv.Email,
		"expires_at":        inv.ExpiresAt,
	})
}

// lookupInvitation finds the invitation for a token and its organization.
// status is "pending" when it can be used, otherwise "invalid", "used",
// "revoked" or "expired".
func (a *App) lookupInvitation(token string) (*models.Invitation, *models.Organization, string) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, invitationTokenPrefix) || len(token) > 128 {
		return nil, nil, "invalid"
	}
	var inv models.Invitation
	if err := a.DB.Where("token_hash = ?", hashInvitationToken(token)).First(&inv).Error; err != nil {
		return nil, nil, "invalid"
	}
	if status := invitationStatus(&inv, time.Now()); status != "pending" {
		return &inv, nil, status
	}
	var org models.Organization
	if err := a.DB.Where("id = ?", inv.OrganizationID).First(&org).Error; err != nil {
		return &inv, nil, "invalid"
	}
	return &inv, &org, "pending"
}

// useInvitation marks an invitation used inside tx. It fails when the
// invitation was used, revoked or expired in the meantime, so a link can only
// ever let one person in.
func useInvitation(tx *gorm.DB, invID, userID uuid.UUID) error {
	now := time.Now()
	result := tx.Model(&models.Invitation{}).
		Where("id = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?", invID, now).
		Updates(map[string]any{"used_at": now, "used_by": userID})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errInvitationGone
	}
	return nil
}

type invitationError string

func (e invitationError) Error() string { return string(e) }

const errInvitationGone = invitationError("invitation no longer valid")
