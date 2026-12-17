package handlers_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/mailer"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const signupPassword = "a-good-long-password"

// newSignupApp is a test App with public sign-up on and a fake mailer.
func newSignupApp(t *testing.T) (*handlers.App, *mailer.Fake) {
	t.Helper()
	app := newTestApp(t)
	require.NoError(t, database.SeedPermissionsAndRoles(app.DB))
	app.Config.Cloud.AllowSignup = true
	app.Config.Cloud.TrialDays = 14
	app.Config.App.Name = "Test Chat"
	fake := &mailer.Fake{}
	app.SetMailer(fake)
	return app, fake
}

func signup(t *testing.T, app *handlers.App, email string) *fastglue.Request {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]string{
		"company_name": "Acme Trading",
		"full_name":    "Sara Ali",
		"email":        email,
		"password":     signupPassword,
		"language":     "en",
	})
	require.NoError(t, app.Signup(req))
	return req
}

var codeRe = regexp.MustCompile(`\b\d{6}\b`)

// lastCode is the code in the last email sent to addr.
func lastCode(t *testing.T, fake *mailer.Fake, addr string) string {
	t.Helper()
	msgs := fake.To(addr)
	require.NotEmpty(t, msgs, "no email sent to %s", addr)
	code := codeRe.FindString(msgs[len(msgs)-1].Text)
	require.NotEmpty(t, code, "no code in email")
	return code
}

// allowResend clears the one-email-a-minute limit, as if a minute passed.
func allowResend(t *testing.T, app *handlers.App, email string) {
	t.Helper()
	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	require.NoError(t, app.Redis.Del(context.Background(), "signup:resend:"+hex.EncodeToString(sum[:])).Err())
}

func verify(t *testing.T, app *handlers.App, email, code string) *fastglue.Request {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]string{"email": email, "code": code})
	require.NoError(t, app.SignupVerify(req))
	return req
}

func errorType(t *testing.T, req *fastglue.Request) string {
	t.Helper()
	var env struct {
		ErrorType string `json:"error_type"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &env))
	return env.ErrorType
}

func TestSignup_DisabledAnswersNotFound(t *testing.T) {
	app, fake := newSignupApp(t)
	app.Config.Cloud.AllowSignup = false

	req := testutil.NewGETRequest(t)
	require.NoError(t, app.GetSignupConfig(req))
	var cfg struct {
		Enabled   bool `json:"enabled"`
		TrialDays int  `json:"trial_days"`
	}
	testutil.ParseEnvelopeResponse(t, req, &cfg)
	assert.False(t, cfg.Enabled)
	assert.Equal(t, 14, cfg.TrialDays)

	email := testutil.UniqueEmail("signup-off")
	r := signup(t, app, email)
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(r))
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(verify(t, app, email, "123456")))
	resend := testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(resend))
	assert.Equal(t, fasthttp.StatusNotFound, testutil.GetResponseStatusCode(resend))

	var n int64
	app.DB.Model(&models.User{}).Where("email = ?", email).Count(&n)
	assert.Zero(t, n)
	assert.Empty(t, fake.Sent())
}

func TestSignup_RefusedWithoutEmail(t *testing.T) {
	app := newTestApp(t)
	app.Config.Cloud.AllowSignup = true
	app.Config.Cloud.TrialDays = 14
	// No mailer and no [email] section.
	email := testutil.UniqueEmail("signup-nomail")
	r := signup(t, app, email)
	assert.Equal(t, fasthttp.StatusServiceUnavailable, testutil.GetResponseStatusCode(r))
	var n int64
	app.DB.Model(&models.User{}).Where("email = ?", email).Count(&n)
	assert.Zero(t, n)
}

func TestSignup_RejectsShortPassword(t *testing.T) {
	app, fake := newSignupApp(t)
	req := testutil.NewJSONRequest(t, map[string]string{
		"company_name": "Acme", "full_name": "Sara", "email": testutil.UniqueEmail("short"), "password": "short-pw",
	})
	require.NoError(t, app.Signup(req))
	testutil.AssertErrorResponse(t, req, fasthttp.StatusBadRequest, "at least 12 characters")
	assert.Empty(t, fake.Sent())
}

func TestSignup_CreatesCompanyAdminAndTrial(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("signup-new")

	r := signup(t, app, strings.ToUpper(email))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(r))

	var user models.User
	require.NoError(t, app.DB.Preload("Role").Where("email = ?", email).First(&user).Error)
	assert.True(t, user.EmailVerificationPending)
	assert.False(t, user.IsSuperAdmin)
	assert.True(t, user.IsActive)
	assert.Equal(t, "Sara Ali", user.FullName)
	require.NotNil(t, user.Role)
	assert.Equal(t, "admin", user.Role.Name)
	assert.True(t, user.Role.IsSystem)

	var org models.Organization
	require.NoError(t, app.DB.Where("id = ?", user.OrganizationID).First(&org).Error)
	assert.Equal(t, "Acme Trading", org.Name)
	assert.True(t, org.SelfSignup)
	assert.Equal(t, 1, org.OnboardingStep)
	assert.Nil(t, org.OnboardingCompletedAt)
	require.NotNil(t, org.TrialEndsAt)
	assert.WithinDuration(t, time.Now().Add(14*24*time.Hour), *org.TrialEndsAt, time.Minute)

	var roles []models.CustomRole
	app.DB.Where("organization_id = ? AND is_system = ?", org.ID, true).Find(&roles)
	assert.Len(t, roles, 3)
	var chatbot int64
	app.DB.Model(&models.ChatbotSettings{}).Where("organization_id = ?", org.ID).Count(&chatbot)
	assert.EqualValues(t, 1, chatbot)
	var membership models.UserOrganization
	require.NoError(t, app.DB.Where("user_id = ? AND organization_id = ?", user.ID, org.ID).First(&membership).Error)
	assert.True(t, membership.IsDefault)
	assert.Equal(t, user.RoleID, membership.RoleID)

	// The email carries the code; the database only a hash of it.
	code := lastCode(t, fake, email)
	var v models.EmailVerification
	require.NoError(t, app.DB.Where("user_id = ?", user.ID).First(&v).Error)
	assert.NotContains(t, v.CodeHash, code)
	assert.Len(t, v.CodeHash, 64)
	assert.WithinDuration(t, time.Now().Add(15*time.Minute), v.ExpiresAt, time.Minute)
	assert.Zero(t, v.Attempts)
	assert.Contains(t, fake.To(email)[0].Subject, "Test Chat")
}

func TestSignup_ExistingEmailSameAnswer(t *testing.T) {
	app, fake := newSignupApp(t)
	app.Config.Email.AppURL = "https://app.example.com"

	org := testutil.CreateTestOrganization(t, app.DB)
	existingEmail := testutil.UniqueEmail("signup-taken")
	testutil.CreateTestUser(t, app.DB, org.ID, testutil.WithEmail(existingEmail), testutil.WithFullName("Existing Person"))

	var orgsBefore int64
	app.DB.Model(&models.Organization{}).Count(&orgsBefore)

	taken := signup(t, app, strings.ToUpper(existingEmail))
	newEmail := testutil.UniqueEmail("signup-fresh")
	fresh := signup(t, app, newEmail)

	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(taken))
	normalise := func(body []byte, email string) string {
		return strings.ReplaceAll(string(body), email, "EMAIL")
	}
	assert.Equal(t,
		normalise(testutil.GetResponseBody(fresh), newEmail),
		normalise(testutil.GetResponseBody(taken), existingEmail),
		"a used email must get the same answer as a new one")

	var orgsAfter int64
	app.DB.Model(&models.Organization{}).Count(&orgsAfter)
	assert.Equal(t, orgsBefore+1, orgsAfter, "only the fresh sign-up makes a company")

	msgs := fake.To(existingEmail)
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0].Subject, "already have")
	assert.Contains(t, msgs[0].Text, "https://app.example.com/login")
	assert.Contains(t, msgs[0].Text, "Existing Person")
	assert.NotContains(t, msgs[0].Text, "Sara Ali", "the name typed on the form is not put in the owner's email")
	assert.False(t, codeRe.MatchString(msgs[0].Text), "no code for an existing account")

	var existing models.User
	require.NoError(t, app.DB.Where("email = ?", existingEmail).First(&existing).Error)
	assert.False(t, existing.EmailVerificationPending)
	assert.Equal(t, org.ID, existing.OrganizationID)
}

func TestSignup_ArabicEmail(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("signup-ar")
	req := testutil.NewJSONRequest(t, map[string]string{
		"company_name": "شركة النور", "full_name": "سارة", "email": email, "password": signupPassword, "language": "ar",
	})
	require.NoError(t, app.Signup(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	msgs := fake.To(email)
	require.Len(t, msgs, 1)
	assert.Contains(t, msgs[0].Subject, "رمز التحقق")
	assert.Contains(t, msgs[0].HTML, `dir="rtl"`)
}

func TestSignupVerify_WrongCodesLockTheCode(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("verify-wrong")
	signup(t, app, email)
	code := lastCode(t, fake, email)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}

	for i := 1; i <= 4; i++ {
		req := verify(t, app, email, wrong)
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
		assert.Equal(t, "WrongCode", errorType(t, req), "try %d", i)
	}
	req := verify(t, app, email, wrong)
	assert.Equal(t, "TooManyAttempts", errorType(t, req))

	// Even the right code is refused now.
	req = verify(t, app, email, code)
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
	assert.Equal(t, "TooManyAttempts", errorType(t, req))
	assert.Empty(t, testutil.GetResponseCookie(req, "whm_access"))

	// A new code works again.
	allowResend(t, app, email)
	resend := testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(resend))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(resend))
	req = verify(t, app, email, lastCode(t, fake, email))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
}

func TestSignupVerify_ExpiredCode(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("verify-expired")
	signup(t, app, email)
	code := lastCode(t, fake, email)

	var user models.User
	require.NoError(t, app.DB.Where("email = ?", email).First(&user).Error)
	require.NoError(t, app.DB.Model(&models.EmailVerification{}).Where("user_id = ?", user.ID).
		Update("expires_at", time.Now().Add(-time.Minute)).Error)

	req := verify(t, app, email, code)
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
	assert.Equal(t, "CodeExpired", errorType(t, req))
}

func TestSignupVerify_UnknownEmailLooksLikeWrongCode(t *testing.T) {
	app, _ := newSignupApp(t)
	req := verify(t, app, testutil.UniqueEmail("verify-nobody"), "123456")
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))
	assert.Equal(t, "WrongCode", errorType(t, req))
}

func TestSignupVerify_RightCodeSignsIn(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("verify-ok")
	signup(t, app, email)
	code := lastCode(t, fake, email)

	req := verify(t, app, strings.ToUpper(email), code)
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	// Same cookies and answer as Login.
	assert.NotEmpty(t, testutil.GetResponseCookie(req, "whm_access"))
	assert.NotEmpty(t, testutil.GetResponseCookie(req, "whm_refresh"))
	assert.NotEmpty(t, testutil.GetResponseCookie(req, "whm_csrf"))
	var resp struct {
		ExpiresIn int `json:"expires_in"`
		User      struct {
			Email string `json:"email"`
			Role  struct {
				Name        string `json:"name"`
				Permissions []struct {
					Resource string `json:"resource"`
					Action   string `json:"action"`
				} `json:"permissions"`
			} `json:"role"`
		} `json:"user"`
	}
	testutil.ParseEnvelopeResponse(t, req, &resp)
	assert.Equal(t, 15*60, resp.ExpiresIn)
	assert.Equal(t, email, resp.User.Email)
	assert.Equal(t, "admin", resp.User.Role.Name)
	assert.NotEmpty(t, resp.User.Role.Permissions)

	var user models.User
	require.NoError(t, app.DB.Where("email = ?", email).First(&user).Error)
	assert.False(t, user.EmailVerificationPending)
	var left int64
	app.DB.Model(&models.EmailVerification{}).Where("user_id = ?", user.ID).Count(&left)
	assert.Zero(t, left, "a used code is removed")

	// The code can't be used twice.
	again := verify(t, app, email, code)
	assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(again))

	// And the person can now sign in normally.
	login := testutil.NewJSONRequest(t, map[string]string{"email": email, "password": signupPassword})
	require.NoError(t, app.Login(login))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(login))
}

func TestSignupResend_OncePerMinute(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("resend")
	signup(t, app, email)
	first := lastCode(t, fake, email)

	// Straight after sign-up: too soon.
	req := testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(req))
	assert.Equal(t, fasthttp.StatusTooManyRequests, testutil.GetResponseStatusCode(req))
	assert.Equal(t, "ResendTooSoon", errorType(t, req))
	assert.Len(t, fake.To(email), 1)

	// A minute later: a new code, and the old one stops working.
	allowResend(t, app, email)
	req = testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	require.Len(t, fake.To(email), 2)
	second := lastCode(t, fake, email)
	if second != first {
		bad := verify(t, app, email, first)
		assert.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(bad))
	}
	ok := verify(t, app, email, second)
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(ok))
}

func TestSignupResend_UnknownEmailSameAnswer(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("resend-nobody")
	req := testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(req))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))
	assert.Empty(t, fake.To(email))

	// The once-a-minute limit applies to every address alike.
	req = testutil.NewJSONRequest(t, map[string]string{"email": email})
	require.NoError(t, app.SignupResend(req))
	assert.Equal(t, fasthttp.StatusTooManyRequests, testutil.GetResponseStatusCode(req))
}

// Signing in with the password before the email is confirmed sends the person
// back to the code screen, on the web and on the phone; after the code it works.
func TestSignup_SignInWaitsForTheCode(t *testing.T) {
	app, fake := newSignupApp(t)
	email := testutil.UniqueEmail("signup-pending")
	signup(t, app, email)

	login := func() *fastglue.Request {
		req := testutil.NewJSONRequest(t, map[string]string{"email": email, "password": signupPassword})
		require.NoError(t, app.Login(req))
		return req
	}
	req := login()
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(req))
	assert.Equal(t, "SignupPending", errorType(t, req))

	mobile := testutil.NewJSONRequest(t, map[string]any{"email": email, "password": signupPassword, "device": map[string]string{"name": "Test phone", "platform": "android"}})
	require.NoError(t, app.MobileLogin(mobile))
	assert.Equal(t, fasthttp.StatusForbidden, testutil.GetResponseStatusCode(mobile))
	assert.Equal(t, "SignupPending", errorType(t, mobile))

	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(verify(t, app, email, lastCode(t, fake, email))))
	assert.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(login()))
}
