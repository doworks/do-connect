package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// LoginRequest represents login credentials
type LoginRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required,min=12"`
}

// RegisterRequest represents registration data. The organization and role
// come from the invitation, never from the request.
type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	FullName string `json:"full_name"`
	Invite   string `json:"invite"`
}

// CookieAuthResponse represents authentication response when tokens are in cookies.
// No tokens in the body — only the expiry hint and user object.
type CookieAuthResponse struct {
	ExpiresIn int         `json:"expires_in"`
	User      models.User `json:"user"`
}

// RefreshRequest represents token refresh request
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Login authenticates a user and returns tokens
func (a *App) Login(r *fastglue.Request) error {
	var req LoginRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if a.emailRateLimited(r, "login", req.Email, a.Config.RateLimit.LoginMaxAttempts) {
		return nil
	}

	// Find user by email with role preloaded
	var user models.User
	if err := a.DB.Preload("Role").Where("email = ?", req.Email).First(&user).Error; err != nil {
		// Run dummy bcrypt to prevent timing-based account enumeration
		_ = bcrypt.CompareHashAndPassword([]byte("$2a$10$xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"), []byte(req.Password))
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid credentials", nil, "")
	}

	// Check if user is active
	if !user.IsActive {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Account is disabled", nil, "")
	}

	// Verify password
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid credentials", nil, "")
	}
	// Someone who signed up but hasn't confirmed their email yet goes back to the code screen.
	if a.signupPendingBlocksLogin(&user) {
		return a.sendSignupPendingLogin(r, &user)
	}

	// Sign in to an organization the person still belongs to.
	if !a.useMemberOrg(&user) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You are not a member of any organization", nil, "")
	}
	if user.Role == nil && user.RoleID != nil {
		var role models.CustomRole
		if err := a.DB.Where("id = ?", *user.RoleID).First(&role).Error; err == nil {
			user.Role = &role
		}
	}

	// Load permissions from cache
	if user.Role != nil && user.RoleID != nil {
		a.fillSignInPermissions(user.Role, *user.RoleID)
	}

	// Generate tokens
	accessToken, err := a.generateAccessToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate access token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	refreshToken, err := a.generateRefreshToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate refresh token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	a.setAuthCookies(r, accessToken, refreshToken)

	return r.SendEnvelope(CookieAuthResponse{
		ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
		User:      user,
	})
}

// minPasswordLength is the shortest password accepted at sign-up.
const minPasswordLength = 8

// registerInvitationInvalid is the answer when an invitation link can't be used.
const registerInvitationInvalid = "This invitation link is no longer valid. Ask your administrator for a new one."

// Register signs someone up through an invitation link: a new account joins
// the invitation's organization with its role, and an existing account joins
// it after giving its correct password. The link works once.
func (a *App) Register(r *fastglue.Request) error {
	var req RegisterRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	req.Email = strings.TrimSpace(req.Email)
	req.FullName = strings.TrimSpace(req.FullName)

	if req.Invite == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "An invitation link is required to sign up", nil, "")
	}
	if req.Email == "" || req.Password == "" || req.FullName == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Email, password, and full_name are required", nil, "")
	}
	if !validEmail(req.Email) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid email format", nil, "")
	}
	if len(req.Password) < minPasswordLength {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, fmt.Sprintf("Password must be at least %d characters", minPasswordLength), nil, "")
	}
	if len(req.Password) > 72 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Password must be at most 72 characters", nil, "")
	}
	if a.emailRateLimited(r, "register", req.Email, a.Config.RateLimit.RegisterMaxAttempts) {
		return nil
	}

	inv, org, status := a.lookupInvitation(req.Invite)
	if status != "pending" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, registerInvitationInvalid, nil, "")
	}
	if inv.Email != "" && !strings.EqualFold(inv.Email, req.Email) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "This invitation is for a different email address", nil, "")
	}

	var role models.CustomRole
	if err := a.DB.Where("id = ? AND organization_id = ?", inv.RoleID, org.ID).First(&role).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, registerInvitationInvalid, nil, "")
	}

	// Check if email already exists
	var existingUser models.User
	if err := a.DB.Where("email = ?", req.Email).First(&existingUser).Error; err == nil {
		// User exists — verify password and add to this org
		if err := bcrypt.CompareHashAndPassword([]byte(existingUser.PasswordHash), []byte(req.Password)); err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusConflict, "An account with this email already exists. Enter its password to join, or sign in and ask your organization admin to add you.", nil, "")
		}

		// Check if user account is disabled
		if !existingUser.IsActive {
			return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Account is disabled", nil, "")
		}
		if a.signupPendingBlocksLogin(&existingUser) {
			return a.sendSignupPendingLogin(r, &existingUser)
		}

		// Look up the membership including removed ones: the unique index
		// covers them too, so a removed member's row is brought back.
		var existing models.UserOrganization
		revive := false
		if err := a.DB.Unscoped().
			Where("user_id = ? AND organization_id = ?", existingUser.ID, org.ID).
			First(&existing).Error; err == nil {
			if !existing.DeletedAt.Valid {
				return r.SendErrorEnvelope(fasthttp.StatusConflict, "You are already a member of this organization", nil, "")
			}
			revive = true
		}

		if err := a.DB.Transaction(func(tx *gorm.DB) error {
			if err := useInvitation(tx, inv.ID, existingUser.ID); err != nil {
				return err
			}
			if revive {
				return tx.Unscoped().Model(&existing).Updates(map[string]any{
					"deleted_at": nil,
					"role_id":    role.ID,
				}).Error
			}
			return tx.Create(&models.UserOrganization{
				UserID:         existingUser.ID,
				OrganizationID: org.ID,
				RoleID:         &role.ID,
				IsDefault:      false,
			}).Error
		}); err != nil {
			if errors.Is(err, errInvitationGone) {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, registerInvitationInvalid, nil, "")
			}
			a.Log.Error("Failed to add existing user to organization", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to join organization", nil, "")
		}
		a.InvalidateUserPermissionsCache(existingUser.ID)

		a.Log.Info("Existing user joined organization", "user_id", existingUser.ID, "org_id", org.ID)

		// Set org context to the new org for token generation
		existingUser.OrganizationID = org.ID
		existingUser.Role = &role
		existingUser.RoleID = &role.ID

		accessToken, err := a.generateAccessToken(&existingUser)
		if err != nil {
			a.Log.Error("Failed to generate access token", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
		}
		refreshToken, err := a.generateRefreshToken(&existingUser)
		if err != nil {
			a.Log.Error("Failed to generate refresh token", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
		}

		a.setAuthCookies(r, accessToken, refreshToken)

		return r.SendEnvelope(CookieAuthResponse{
			ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
			User:      existingUser,
		})
	}

	// A deleted account keeps its email; it can't be signed up for again here.
	var deletedCount int64
	a.DB.Unscoped().Model(&models.User{}).Where("email = ? AND deleted_at IS NOT NULL", req.Email).Count(&deletedCount)
	if deletedCount > 0 {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "An account with this email already exists. Enter its password to join, or sign in and ask your organization admin to add you.", nil, "")
	}

	// Create account
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		a.Log.Error("Failed to hash password", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create account", nil, "")
	}

	user := models.User{
		OrganizationID: org.ID,
		Email:          req.Email,
		PasswordHash:   string(hashedPassword),
		FullName:       req.FullName,
		RoleID:         &role.ID,
		IsActive:       true,
	}

	if err := a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		if err := tx.Create(&models.UserOrganization{
			UserID:         user.ID,
			OrganizationID: org.ID,
			RoleID:         &role.ID,
			IsDefault:      true,
		}).Error; err != nil {
			return err
		}
		return useInvitation(tx, inv.ID, user.ID)
	}); err != nil {
		if errors.Is(err, errInvitationGone) {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, registerInvitationInvalid, nil, "")
		}
		a.Log.Error("Failed to create user", "error", err, "org_id", org.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create account", nil, "")
	}

	a.Log.Info("Registration completed", "user_id", user.ID, "org_id", org.ID)

	user.Role = &role
	// The app decides where to open from the role's permissions, as after Login.
	a.fillSignInPermissions(user.Role, role.ID)

	accessToken, err := a.generateAccessToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate access token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}
	refreshToken, err := a.generateRefreshToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate refresh token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	a.setAuthCookies(r, accessToken, refreshToken)

	return r.SendEnvelope(CookieAuthResponse{
		ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
		User:      user,
	})
}

// RefreshToken refreshes access token using refresh token with rotation.
// The old refresh token is invalidated (single-use) and a new one is issued.
func (a *App) RefreshToken(r *fastglue.Request) error {
	// Read refresh token from cookie first, fall back to JSON body.
	refreshTokenStr := string(r.RequestCtx.Request.Header.Cookie(cookieRefreshName))
	if refreshTokenStr == "" {
		var req RefreshRequest
		_ = r.Decode(&req, "json")
		refreshTokenStr = req.RefreshToken
	}
	if refreshTokenStr == "" {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Missing refresh token", nil, "")
	}

	// Parse and validate refresh token
	token, err := jwt.ParseWithClaims(refreshTokenStr, &middleware.JWTClaims{}, func(token *jwt.Token) (any, error) {
		return []byte(a.Config.JWT.Secret), nil
	})

	if err != nil || !token.Valid {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid refresh token", nil, "")
	}

	claims, ok := token.Claims.(*middleware.JWTClaims)
	if !ok {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid token claims", nil, "")
	}

	// A phone's access token must not become a browser session that outlives
	// the phone being signed out.
	if claims.DeviceID != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid refresh token", nil, "")
	}

	// Only refresh tokens carry a JTI. Access and WebSocket tokens are signed
	// with the same secret, so without this check they could be exchanged for
	// a fresh refresh token.
	if claims.ID == "" {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Invalid refresh token", nil, "")
	}

	// Validate JTI in Redis (single-use: delete on consumption)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	deleted, err := a.Redis.Del(ctx, refreshTokenKey(claims.ID)).Result()
	if err != nil || deleted == 0 {
		// Token was already used or revoked
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Refresh token has been revoked", nil, "")
	}

	// Get user
	var user models.User
	if err := a.DB.Where("id = ?", claims.UserID).First(&user).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "User not found", nil, "")
	}

	if !user.IsActive {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Account is disabled", nil, "")
	}

	// users.organization_id is only the home org, so carry forward the org this
	// session was switched into — otherwise the first refresh silently reverts a
	// switched session. Re-validate it: a member removed since the last refresh
	// must drop back to their home org.
	if claims.OrganizationID != uuid.Nil && claims.OrganizationID != user.OrganizationID {
		if user.IsSuperAdmin {
			var count int64
			if err := a.DB.Table("organizations").Where("id = ?", claims.OrganizationID).Count(&count).Error; err == nil && count > 0 {
				user.OrganizationID = claims.OrganizationID
			}
		} else {
			var userOrg models.UserOrganization
			if err := a.DB.Where("user_id = ? AND organization_id = ?", user.ID, claims.OrganizationID).First(&userOrg).Error; err == nil {
				user.OrganizationID = claims.OrganizationID
				user.RoleID = userOrg.RoleID
			}
		}
	}
	// Someone removed from their home organization keeps no session there.
	if !user.IsSuperAdmin && !a.isMemberOf(user.ID, user.OrganizationID) {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "You are no longer a member of this organization", nil, "")
	}

	// Generate new tokens (rotation: new refresh token with new JTI)
	accessToken, err := a.generateAccessToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate access token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}
	newRefreshToken, err := a.generateRefreshToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate refresh token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	a.setAuthCookies(r, accessToken, newRefreshToken)

	return r.SendEnvelope(CookieAuthResponse{
		ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
		User:      user,
	})
}

// emailRateLimited counts a sign-in or sign-up attempt for one email address,
// on top of the per-address limits, so spreading guesses over many addresses
// doesn't help. It applies when rate limiting is on, and always on a shared
// server. When the limit is reached it sends 429 and returns true.
func (a *App) emailRateLimited(r *fastglue.Request, kind, email string, maxAttempts int) bool {
	if !a.Config.RateLimit.Enabled && !a.Config.Cloud.Shared {
		return false
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	window := time.Duration(a.Config.RateLimit.WindowSeconds) * time.Second
	if window <= 0 {
		window = time.Minute
	}
	sum := sha256.Sum256([]byte(email))
	key := "ratelimit:" + kind + "_email:" + hex.EncodeToString(sum[:])
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok, retry := middleware.Allow(ctx, a.Redis, key, maxAttempts, window)
	if ok {
		return false
	}
	r.RequestCtx.Response.Header.Set("Retry-After", strconv.Itoa(max(int(retry.Seconds()), 1)))
	_ = r.SendErrorEnvelope(fasthttp.StatusTooManyRequests, "Too many requests. Please try again later.", nil, "")
	return true
}

// isMemberOf reports whether the user holds a live membership in the org.
func (a *App) isMemberOf(userID, orgID uuid.UUID) bool {
	var count int64
	if err := a.DB.Model(&models.UserOrganization{}).
		Where("user_id = ? AND organization_id = ?", userID, orgID).
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

// useMemberOrg points user at an organization they still belong to: their
// home organization when they are a member there, otherwise their default
// (or oldest) other membership. Super admins may use any organization. It
// returns false when the person belongs to no organization at all.
func (a *App) useMemberOrg(user *models.User) bool {
	if user.IsSuperAdmin || a.isMemberOf(user.ID, user.OrganizationID) {
		return true
	}
	var userOrg models.UserOrganization
	if err := a.DB.Where("user_id = ?", user.ID).
		Order("is_default DESC, created_at ASC").
		First(&userOrg).Error; err != nil {
		return false
	}
	user.OrganizationID = userOrg.OrganizationID
	user.RoleID = userOrg.RoleID
	user.Role = nil
	return true
}

func (a *App) generateAccessToken(user *models.User) (string, error) {
	return a.signAccessToken(user, nil)
}

// signAccessToken issues a short-lived access token. deviceID ties it to a
// signed-in phone, which the auth middleware checks on every request.
func (a *App) signAccessToken(user *models.User, deviceID *uuid.UUID) (string, error) {
	claims := middleware.JWTClaims{
		UserID:         user.ID,
		OrganizationID: user.OrganizationID,
		Email:          user.Email,
		RoleID:         user.RoleID,
		IsSuperAdmin:   user.IsSuperAdmin,
		DeviceID:       deviceID,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(a.Config.JWT.AccessExpiryMins) * time.Minute)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "whatomate",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(a.Config.JWT.Secret))
}

func (a *App) generateRefreshToken(user *models.User) (string, error) {
	jti := uuid.New().String()
	expiry := time.Duration(a.Config.JWT.RefreshExpiryDays) * 24 * time.Hour

	claims := middleware.JWTClaims{
		UserID:         user.ID,
		OrganizationID: user.OrganizationID,
		Email:          user.Email,
		RoleID:         user.RoleID,
		IsSuperAdmin:   user.IsSuperAdmin,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        jti,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "whatomate",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(a.Config.JWT.Secret))
	if err != nil {
		return "", err
	}

	// Store JTI in Redis so it can be revoked
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Redis.Set(ctx, refreshTokenKey(jti), user.ID.String(), expiry).Err(); err != nil {
		a.Log.Error("Failed to store refresh token in Redis", "error", err)
	}

	return signed, nil
}

// refreshTokenKey returns the Redis key for a refresh token JTI.
func refreshTokenKey(jti string) string {
	return fmt.Sprintf("refresh:%s", jti)
}

// SwitchOrgRequest represents the request body for switching organization
type SwitchOrgRequest struct {
	OrganizationID uuid.UUID `json:"organization_id"`
}

// SwitchOrg generates new tokens for a different organization the user belongs to
func (a *App) SwitchOrg(r *fastglue.Request) error {
	userID, ok := r.RequestCtx.UserValue("user_id").(uuid.UUID)
	if !ok {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	// Switching issues browser cookies with their own refresh token, which
	// would outlive the phone being signed out.
	if _, onPhone := middleware.GetDeviceID(r); onPhone {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "Switching organization is not available on a phone session", nil, "")
	}

	var req SwitchOrgRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	if req.OrganizationID == uuid.Nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "organization_id is required", nil, "")
	}

	// Verify the organization exists
	var org models.Organization
	if err := a.DB.Where("id = ?", req.OrganizationID).First(&org).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Organization not found", nil, "")
	}

	// Get the user
	var user models.User
	if err := a.DB.Where("id = ?", userID).First(&user).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "User not found", nil, "")
	}

	// Super admins can switch to any org; others need membership
	if !user.IsSuperAdmin {
		var userOrg models.UserOrganization
		if err := a.DB.Where("user_id = ? AND organization_id = ?", userID, req.OrganizationID).First(&userOrg).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You are not a member of this organization", nil, "")
		}
		// The target org's membership row is the only source of the role there;
		// keeping the home-org role would carry its permissions across tenants.
		user.RoleID = userOrg.RoleID
	}

	// Set the target org on the user for token generation
	user.OrganizationID = req.OrganizationID

	// Preload role with permissions for the response
	if user.RoleID != nil {
		var role models.CustomRole
		if err := a.DB.Where("id = ?", *user.RoleID).First(&role).Error; err == nil {
			user.Role = &role
			a.fillSignInPermissions(user.Role, *user.RoleID)
		}
	}

	// Generate new tokens with the target org
	accessToken, err := a.generateAccessToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate access token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	refreshToken, err := a.generateRefreshToken(&user)
	if err != nil {
		a.Log.Error("Failed to generate refresh token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	a.setAuthCookies(r, accessToken, refreshToken)

	return r.SendEnvelope(CookieAuthResponse{
		ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
		User:      user,
	})
}

// LogoutRequest represents logout request body
type LogoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Logout invalidates the user's refresh token
func (a *App) Logout(r *fastglue.Request) error {
	// Read refresh token from cookie first, fall back to body.
	refreshTokenStr := string(r.RequestCtx.Request.Header.Cookie(cookieRefreshName))
	if refreshTokenStr == "" {
		var req LogoutRequest
		_ = r.Decode(&req, "json")
		refreshTokenStr = req.RefreshToken
	}

	if refreshTokenStr != "" {
		// Parse the token to extract JTI (don't need to fully validate — just extract claims)
		token, _ := jwt.ParseWithClaims(refreshTokenStr, &middleware.JWTClaims{}, func(token *jwt.Token) (any, error) {
			return []byte(a.Config.JWT.Secret), nil
		})
		if token != nil {
			if claims, ok := token.Claims.(*middleware.JWTClaims); ok && claims.ID != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				a.Redis.Del(ctx, refreshTokenKey(claims.ID))
			}
		}
	}

	a.clearAuthCookies(r)

	return r.SendEnvelope(map[string]string{"status": "logged_out"})
}

func generateSlug(name string) string {
	// Simple slug generation - in production, use a proper slugify library
	slug := ""
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			slug += string(c)
		} else if c >= 'A' && c <= 'Z' {
			slug += string(c + 32)
		} else if c == ' ' || c == '-' {
			slug += "-"
		}
	}
	return slug + "-" + uuid.New().String()[:8]
}

// GetWSToken returns a short-lived single-use JWT for WebSocket authentication.
// This is needed because httpOnly cookies cannot be read by JavaScript to pass
// as a query parameter to the WebSocket connection URL.
func (a *App) GetWSToken(r *fastglue.Request) error {
	userID, ok := r.RequestCtx.UserValue("user_id").(uuid.UUID)
	if !ok {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	// The hub registers the client under this org and BroadcastToOrg fans out by
	// it, so resolve the active org rather than trusting the JWT's default.
	orgID, err := a.getOrgID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	// Live updates are only for current members of the organization.
	if !a.IsSuperAdmin(userID) && !a.isMemberOf(userID, orgID) {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	claims := middleware.JWTClaims{
		UserID:         userID,
		OrganizationID: orgID,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(30 * time.Second)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "whatomate",
			Subject:   "ws",
		},
	}
	// A phone's socket stops being accepted once the phone is removed.
	if deviceID, onPhone := middleware.GetDeviceID(r); onPhone {
		claims.DeviceID = &deviceID
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(a.Config.JWT.Secret))
	if err != nil {
		a.Log.Error("Failed to generate WS token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}

	return r.SendEnvelope(map[string]string{"token": signed})
}

// fillSignInPermissions fills role.Permissions from the permission cache, so the
// sign-in answer carries what the person may do (the web app uses it to pick
// the first page). On a cache error the list is left as it was.
func (a *App) fillSignInPermissions(role *models.CustomRole, roleID uuid.UUID) {
	cachedPerms, err := a.GetRolePermissionsCached(roleID)
	if err != nil {
		return
	}
	permissions := make([]models.Permission, 0, len(cachedPerms))
	for _, p := range cachedPerms {
		parts := splitPermission(p)
		if len(parts) == 2 {
			permissions = append(permissions, models.Permission{Resource: parts[0], Action: parts[1]})
		}
	}
	role.Permissions = permissions
}
