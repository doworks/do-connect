package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/mailer"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Public self sign-up: a new company with its first admin, confirmed by a
// 6-digit code sent by email.

const (
	signupCodeTTL         = 15 * time.Minute
	signupMaxAttempts     = 5
	signupResendInterval  = 60 * time.Second
	signupMinPasswordLen  = 12 // the same minimum the sign-in form accepts
	signupMailTimeout     = 20 * time.Second
	signupPendingErrType  = "SignupPending"
	signupPendingLoginMsg = "Please confirm your email address first. We sent you a code."
)

// The App struct lives in a file shared with other work, so the mailer used
// by sign-up is kept here, per App. Tests set a fake with SetMailer.
var signupMailers sync.Map // *App -> mailer.Mailer

// SetMailer sets the mailer used for sign-up emails (tests use mailer.Fake).
func (a *App) SetMailer(m mailer.Mailer) {
	signupMailers.Store(a, m)
}

// signupMailer returns the mailer to use, or nil when email isn't set up.
func (a *App) signupMailer() mailer.Mailer {
	if m, ok := signupMailers.Load(a); ok {
		return m.(mailer.Mailer)
	}
	if a.Config == nil || !a.Config.Email.Enabled() {
		return nil
	}
	m := mailer.NewSMTP(a.Config.Email, a.Config.App.Name)
	signupMailers.Store(a, m)
	return m
}

func (a *App) productName() string {
	if a.Config != nil && a.Config.App.Name != "" {
		return a.Config.App.Name
	}
	return "Whatomate"
}

// signupPendingBlocksLogin reports whether user signed up on the public page
// and hasn't confirmed their email yet, so must not be signed in. Login,
// mobile login and SSO call it after the password (or provider) check.
func (a *App) signupPendingBlocksLogin(user *models.User) bool {
	return user != nil && user.EmailVerificationPending
}

// sendSignupPendingLogin is the answer Login gives such a user: the sign-in
// page sends them to the code screen.
func (a *App) sendSignupPendingLogin(r *fastglue.Request, user *models.User) error {
	return r.SendErrorEnvelope(fasthttp.StatusForbidden, signupPendingLoginMsg,
		map[string]string{"email": user.Email}, signupPendingErrType)
}

// GetSignupConfig tells the sign-up page whether it is open.
func (a *App) GetSignupConfig(r *fastglue.Request) error {
	return r.SendEnvelope(map[string]any{
		"enabled":    a.Config.Cloud.AllowSignup,
		"trial_days": a.Config.Cloud.TrialDays,
	})
}

// SignupRequest is the public sign-up form.
type SignupRequest struct {
	CompanyName string `json:"company_name"`
	FullName    string `json:"full_name"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	Language    string `json:"language"`
}

// signupAccepted is the answer to every accepted sign-up, whether or not the
// email was already in use, so the form can't be used to find accounts.
func signupAccepted(r *fastglue.Request, email string) error {
	return r.SendEnvelope(map[string]any{
		"status":              "verification_sent",
		"email":               email,
		"resend_after_secs":   int(signupResendInterval.Seconds()),
		"code_valid_for_mins": int(signupCodeTTL.Minutes()),
	})
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// validEmail reports whether s is a plain email address (no display name)
// whose domain has a dot. Used by sign-up, invitations and registration.
func validEmail(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

func signupLanguage(s string) string {
	if s == "ar" {
		return "ar"
	}
	return "en"
}

// Signup creates a company and its first admin, who must confirm their email.
func (a *App) Signup(r *fastglue.Request) error {
	if !a.Config.Cloud.AllowSignup {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Not found", nil, "")
	}

	var req SignupRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	req.CompanyName = strings.TrimSpace(req.CompanyName)
	req.FullName = strings.TrimSpace(req.FullName)
	req.Email = normalizeEmail(req.Email)
	req.Language = signupLanguage(req.Language)

	switch {
	case req.CompanyName == "" || utf8.RuneCountInString(req.CompanyName) > 255:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Enter your company name", nil, "")
	case req.FullName == "" || utf8.RuneCountInString(req.FullName) > 255:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Enter your name", nil, "")
	case !validEmail(req.Email):
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Enter a valid work email", nil, "")
	case utf8.RuneCountInString(req.Password) < signupMinPasswordLen:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
			fmt.Sprintf("Password must be at least %d characters", signupMinPasswordLen), nil, "")
	case len(req.Password) > 72:
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Password must be at most 72 characters", nil, "")
	}

	m := a.signupMailer()
	if m == nil {
		a.Log.Error("Sign-up refused: [email] is not configured (set host and from), so no code can be sent")
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "Sign-up is not available right now. Please try again later.", nil, "")
	}

	var existing models.User
	err := a.DB.Where("LOWER(email) = ?", req.Email).First(&existing).Error
	if err == nil {
		// Same answer as a new sign-up; the address's owner gets told instead.
		// Spend the same time a new sign-up spends hashing the password.
		_, _ = bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if !a.claimResendSlot(existing.Email) {
			return signupAccepted(r, req.Email)
		}
		if existing.EmailVerificationPending {
			// Signed up before and never confirmed: a fresh code is more use
			// than "you already have an account".
			if code, err := a.issueSignupCode(a.DB, existing.ID); err == nil {
				a.sendSignupMail(m, mailer.VerificationCode(req.Language, existing.Email, existing.FullName, code, a.productName(), int(signupCodeTTL.Minutes())))
			} else {
				a.Log.Error("Failed to issue sign-up code", "error", err, "user_id", existing.ID)
			}
			return signupAccepted(r, req.Email)
		}
		a.sendSignupMail(m, mailer.AlreadyRegistered(req.Language, existing.Email, existing.FullName, a.signInURL(), a.productName()))
		return signupAccepted(r, req.Email)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		a.Log.Error("Sign-up: failed to look up email", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create account", nil, "")
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		a.Log.Error("Failed to hash password", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create account", nil, "")
	}

	var user models.User
	var org models.Organization
	var code string
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		org, err = a.createSignupOrganization(tx, req.CompanyName)
		if err != nil {
			return err
		}
		var adminRole models.CustomRole
		if err := tx.Where("organization_id = ? AND name = ? AND is_system = ?", org.ID, "admin", true).First(&adminRole).Error; err != nil {
			return fmt.Errorf("find admin role: %w", err)
		}
		user = models.User{
			OrganizationID:           org.ID,
			Email:                    req.Email,
			PasswordHash:             string(hashed),
			FullName:                 req.FullName,
			RoleID:                   &adminRole.ID,
			Settings:                 models.JSONB{"language": req.Language},
			IsActive:                 true,
			IsSuperAdmin:             false,
			EmailVerificationPending: true,
		}
		if err := tx.Create(&user).Error; err != nil {
			return fmt.Errorf("create user: %w", err)
		}
		if err := tx.Create(&models.UserOrganization{
			UserID: user.ID, OrganizationID: org.ID, RoleID: &adminRole.ID, IsDefault: true,
		}).Error; err != nil {
			return fmt.Errorf("add user to organization: %w", err)
		}
		if err := database.SeedDefaultWidgetsForOrg(tx, org.ID, user.ID); err != nil {
			return fmt.Errorf("seed widgets: %w", err)
		}
		code, err = a.issueSignupCode(tx, user.ID)
		return err
	})
	if err != nil {
		// Two sign-ups racing for one address: the loser gets the same answer.
		var again models.User
		if a.DB.Where("LOWER(email) = ?", req.Email).First(&again).Error == nil {
			return signupAccepted(r, req.Email)
		}
		a.Log.Error("Sign-up failed", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create account", nil, "")
	}

	a.Log.Info("Self sign-up created organization", "org_id", org.ID, "user_id", user.ID)
	a.logAudit(org.ID, user.ID, "organization", org.ID, models.AuditActionCreated, nil,
		map[string]any{"name": org.Name, "slug": org.Slug, "source": "signup"})

	a.claimResendSlot(user.Email)
	a.sendSignupMail(m, mailer.VerificationCode(req.Language, user.Email, user.FullName, code, a.productName(), int(signupCodeTTL.Minutes())))
	return signupAccepted(r, req.Email)
}

// createSignupOrganization creates the company with its system roles and
// chatbot settings. It mirrors CreateOrganization in organization.go (which
// works on the signed-in user instead), plus the trial and setup fields.
func (a *App) createSignupOrganization(tx *gorm.DB, name string) (models.Organization, error) {
	trialEnds := time.Now().Add(time.Duration(a.Config.Cloud.TrialDays) * 24 * time.Hour)
	org := models.Organization{
		Name:           name,
		Slug:           generateSlug(name),
		Settings:       models.JSONB{},
		SelfSignup:     true,
		OnboardingStep: 1,
		TrialEndsAt:    &trialEnds,
	}
	if err := tx.Create(&org).Error; err != nil {
		return org, fmt.Errorf("create organization: %w", err)
	}
	if err := database.SeedSystemRolesForOrg(tx, org.ID); err != nil {
		return org, fmt.Errorf("seed system roles: %w", err)
	}
	if err := tx.Create(&models.ChatbotSettings{
		OrganizationID:     org.ID,
		IsEnabled:          false,
		SessionTimeoutMins: 30,
	}).Error; err != nil {
		return org, fmt.Errorf("create chatbot settings: %w", err)
	}
	return org, nil
}

func (a *App) signInURL() string {
	if a.Config == nil || a.Config.Email.AppURL == "" {
		a.Log.Warn("[email] app_url is not set; sign-in link left out of the email")
		return ""
	}
	return strings.TrimRight(a.Config.Email.AppURL, "/") + strings.TrimRight(a.Config.Server.BasePath, "/") + "/login"
}

func (a *App) sendSignupMail(m mailer.Mailer, msg mailer.Message) {
	ctx, cancel := context.WithTimeout(context.Background(), signupMailTimeout)
	defer cancel()
	if err := m.Send(ctx, msg); err != nil {
		a.Log.Error("Failed to send sign-up email", "error", err)
	}
}

// claimResendSlot allows one sign-up email per address per minute. It is kept
// per address whether or not an account exists, so the timing of answers
// says nothing about which addresses are registered. It returns false while
// the last email is under a minute old.
func (a *App) claimResendSlot(email string) bool {
	if a.Redis == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sum := sha256.Sum256([]byte(normalizeEmail(email)))
	ok, err := a.Redis.SetNX(ctx, "signup:resend:"+hex.EncodeToString(sum[:]), 1, signupResendInterval).Result()
	if err != nil {
		a.Log.Warn("Sign-up resend throttle unavailable", "error", err)
		return true
	}
	return ok
}

// resendWait is how long until the next sign-up email may go to email.
func (a *App) resendWait(email string) time.Duration {
	if a.Redis == nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sum := sha256.Sum256([]byte(normalizeEmail(email)))
	ttl, err := a.Redis.TTL(ctx, "signup:resend:"+hex.EncodeToString(sum[:])).Result()
	if err != nil || ttl < 0 {
		return 0
	}
	return ttl
}

// signupCodeHash keys the code to the user and the server secret, so a copy
// of the database alone can't be used to work out codes.
func (a *App) signupCodeHash(userID uuid.UUID, code string) string {
	mac := hmac.New(sha256.New, []byte(a.Config.JWT.Secret))
	mac.Write([]byte("signup-code:" + userID.String() + ":" + code))
	return hex.EncodeToString(mac.Sum(nil))
}

func newSignupCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// issueSignupCode makes a new code for userID, replacing any earlier one, and
// returns it so it can be emailed.
func (a *App) issueSignupCode(db *gorm.DB, userID uuid.UUID) (string, error) {
	code, err := newSignupCode()
	if err != nil {
		return "", err
	}
	now := time.Now()
	if err := db.Unscoped().Where("user_id = ?", userID).Delete(&models.EmailVerification{}).Error; err != nil {
		return "", fmt.Errorf("clear old code: %w", err)
	}
	if err := db.Create(&models.EmailVerification{
		UserID:     userID,
		CodeHash:   a.signupCodeHash(userID, code),
		ExpiresAt:  now.Add(signupCodeTTL),
		LastSentAt: now,
	}).Error; err != nil {
		return "", fmt.Errorf("save code: %w", err)
	}
	return code, nil
}

// SignupVerifyRequest confirms an email with the emailed code.
type SignupVerifyRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

// SignupVerify checks the code, confirms the email and signs the person in.
func (a *App) SignupVerify(r *fastglue.Request) error {
	if !a.Config.Cloud.AllowSignup {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Not found", nil, "")
	}
	var req SignupVerifyRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	email := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)

	const wrongMsg = "That code isn't right. Check the email and try again."
	var user models.User
	if err := a.DB.Where("LOWER(email) = ? AND email_verification_pending = ?", email, true).First(&user).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, wrongMsg, nil, "WrongCode")
	}
	var v models.EmailVerification
	if err := a.DB.Where("user_id = ?", user.ID).First(&v).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, wrongMsg, nil, "WrongCode")
	}
	if v.Attempts >= signupMaxAttempts {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Too many wrong codes. Ask for a new code.", nil, "TooManyAttempts")
	}
	if time.Now().After(v.ExpiresAt) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "That code has expired. Ask for a new code.", nil, "CodeExpired")
	}
	if len(code) != 6 || !hmac.Equal([]byte(a.signupCodeHash(user.ID, code)), []byte(v.CodeHash)) {
		res := a.DB.Model(&models.EmailVerification{}).
			Where("id = ? AND attempts < ?", v.ID, signupMaxAttempts).
			UpdateColumn("attempts", gorm.Expr("attempts + 1"))
		if res.Error != nil {
			a.Log.Error("Failed to count wrong sign-up code", "error", res.Error)
		}
		left := signupMaxAttempts - v.Attempts - 1
		if left <= 0 {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Too many wrong codes. Ask for a new code.", nil, "TooManyAttempts")
		}
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, wrongMsg, map[string]int{"attempts_left": left}, "WrongCode")
	}

	err := a.DB.Transaction(func(tx *gorm.DB) error {
		// Only one request may use the code.
		res := tx.Unscoped().Where("id = ?", v.ID).Delete(&models.EmailVerification{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("code already used")
		}
		return tx.Model(&models.User{}).Where("id = ?", user.ID).
			Update("email_verification_pending", false).Error
	})
	if err != nil {
		a.Log.Error("Failed to confirm sign-up email", "error", err, "user_id", user.ID)
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, wrongMsg, nil, "WrongCode")
	}
	user.EmailVerificationPending = false
	a.Log.Info("Sign-up email confirmed", "user_id", user.ID, "org_id", user.OrganizationID)

	return a.signInAfterSignup(r, &user)
}

// signInAfterSignup signs the user in the same way Login does: role and
// permissions loaded, the same cookies, the same answer. The permission
// loading mirrors Login in auth.go.
func (a *App) signInAfterSignup(r *fastglue.Request, user *models.User) error {
	if err := a.DB.Preload("Role").Where("id = ?", user.ID).First(user).Error; err != nil {
		a.Log.Error("Failed to reload user", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to sign in", nil, "")
	}
	if user.Role != nil && user.RoleID != nil {
		if cachedPerms, err := a.GetRolePermissionsCached(*user.RoleID); err == nil {
			permissions := make([]models.Permission, 0, len(cachedPerms))
			for _, p := range cachedPerms {
				if i := strings.LastIndexByte(p, ':'); i >= 0 {
					permissions = append(permissions, models.Permission{Resource: p[:i], Action: p[i+1:]})
				}
			}
			user.Role.Permissions = permissions
		}
	}

	accessToken, err := a.generateAccessToken(user)
	if err != nil {
		a.Log.Error("Failed to generate access token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}
	refreshToken, err := a.generateRefreshToken(user)
	if err != nil {
		a.Log.Error("Failed to generate refresh token", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to generate token", nil, "")
	}
	a.setAuthCookies(r, accessToken, refreshToken)

	return r.SendEnvelope(CookieAuthResponse{
		ExpiresIn: a.Config.JWT.AccessExpiryMins * 60,
		User:      *user,
	})
}

// SignupResendRequest asks for another code.
type SignupResendRequest struct {
	Email    string `json:"email"`
	Language string `json:"language"`
}

// SignupResend emails a new code. It answers the same for every address; at
// most one email per address per minute.
func (a *App) SignupResend(r *fastglue.Request) error {
	if !a.Config.Cloud.AllowSignup {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Not found", nil, "")
	}
	var req SignupResendRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Enter a valid work email", nil, "")
	}
	m := a.signupMailer()
	if m == nil {
		a.Log.Error("Sign-up code resend refused: [email] is not configured (set host and from)")
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "Email isn't available right now. Please try again later.", nil, "")
	}

	if !a.claimResendSlot(email) {
		wait := int(a.resendWait(email).Round(time.Second).Seconds())
		if wait < 1 {
			wait = 1
		}
		return r.SendErrorEnvelope(fasthttp.StatusTooManyRequests,
			fmt.Sprintf("Please wait %d seconds before asking for another code.", wait),
			map[string]int{"retry_after_secs": wait}, "ResendTooSoon")
	}

	var user models.User
	if err := a.DB.Where("LOWER(email) = ? AND email_verification_pending = ?", email, true).First(&user).Error; err == nil {
		lang := req.Language
		if lang == "" {
			lang, _ = user.Settings["language"].(string)
		}
		if code, err := a.issueSignupCode(a.DB, user.ID); err == nil {
			a.sendSignupMail(m, mailer.VerificationCode(signupLanguage(lang), user.Email, user.FullName, code, a.productName(), int(signupCodeTTL.Minutes())))
		} else {
			a.Log.Error("Failed to issue sign-up code", "error", err, "user_id", user.ID)
		}
	}
	return r.SendEnvelope(map[string]any{
		"status":            "verification_sent",
		"resend_after_secs": int(signupResendInterval.Seconds()),
	})
}
