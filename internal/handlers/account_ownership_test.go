package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// fakeMetaOwner is a fake Graph API that knows which phone numbers are in which
// WhatsApp Business Account, and which WABAs a sign-up token was granted. Tests
// never call the real Meta API.
type fakeMetaOwner struct {
	mu      sync.Mutex
	phones  map[string][]string // waba -> phone IDs
	granted []string            // WABAs the debug_token answer lists
	server  *httptest.Server
}

func newFakeMetaOwner(t *testing.T) *fakeMetaOwner {
	t.Helper()
	f := &fakeMetaOwner{phones: map[string][]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		last := parts[len(parts)-1]
		switch {
		case strings.Contains(r.URL.Path, "/oauth/access_token"):
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "signup-token"})
		case last == "debug_token":
			scopes := []map[string]any{{"scope": "whatsapp_business_management", "target_ids": f.granted}}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"is_valid": true, "granular_scopes": scopes}})
		case last == "phone_numbers" && len(parts) >= 2:
			waba := parts[len(parts)-2]
			data := []map[string]string{}
			for _, id := range f.phones[waba] {
				data = append(data, map[string]string{"id": id, "display_phone_number": "+1555" + id, "verified_name": "Clinic"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case last == "subscribed_apps" || last == "register":
			_ = json.NewEncoder(w).Encode(map[string]bool{"success": true})
		case f.isPhone(last):
			_ = json.NewEncoder(w).Encode(map[string]any{"verified_name": "Clinic", "display_phone_number": "+1555" + last})
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported get request","type":"GraphMethodException","code":100}}`))
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeMetaOwner) isPhone(id string) bool {
	for _, ids := range f.phones {
		for _, p := range ids {
			if p == id {
				return true
			}
		}
	}
	return false
}

// own records that the phone number is in the WABA, as Meta would answer.
func (f *fakeMetaOwner) own(waba, phone string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.phones[waba] = append(f.phones[waba], phone)
}

func (f *fakeMetaOwner) grant(wabas ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.granted = append(f.granted, wabas...)
}

func (f *fakeMetaOwner) client() *whatsapp.Client {
	return whatsapp.NewWithBaseURL(testutil.NopLogger(), f.server.URL)
}

var metaIDSeq atomic.Int64

// newMetaID returns a numeric ID no other test uses, like Meta's IDs.
func newMetaID() string {
	return fmt.Sprintf("%d%06d", time.Now().UnixNano()%1_000_000_000, metaIDSeq.Add(1))
}

func createAccountRequest(t *testing.T, app *handlers.App, orgID, userID uuid.UUID, name, phoneID, wabaID string) int {
	t.Helper()
	req := testutil.NewJSONRequest(t, map[string]any{
		"name":         name,
		"phone_id":     phoneID,
		"business_id":  wabaID,
		"access_token": "tok",
	})
	testutil.SetAuthContext(req, orgID, userID)
	require.NoError(t, app.CreateAccount(req))
	return testutil.GetResponseStatusCode(req)
}

func TestApp_CreateAccount_MetaMustConfirmTheNumber(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	phone, waba, otherWaba := newMetaID(), newMetaID(), newMetaID()
	meta.own(otherWaba, phone)

	// The number exists, but not in the WABA given.
	assert.Equal(t, fasthttp.StatusBadRequest, createAccountRequest(t, app, org.ID, user.ID, "x-"+phone, phone, waba))
	// A number Meta doesn't know.
	assert.Equal(t, fasthttp.StatusBadRequest, createAccountRequest(t, app, org.ID, user.ID, "y-"+phone, newMetaID(), otherWaba))

	var count int64
	app.DB.Model(&models.WhatsAppAccount{}).Where("organization_id = ?", org.ID).Count(&count)
	assert.Zero(t, count)

	// Confirmed: saved.
	assert.Equal(t, fasthttp.StatusOK, createAccountRequest(t, app, org.ID, user.ID, "z-"+phone, phone, otherWaba))
}

func TestApp_CreateAccount_RefusalMessageReadsAsASentence(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)

	req := testutil.NewJSONRequest(t, map[string]any{
		"name": "refused", "phone_id": newMetaID(), "business_id": newMetaID(), "access_token": "tok",
	})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.CreateAccount(req))
	require.Equal(t, fasthttp.StatusBadRequest, testutil.GetResponseStatusCode(req))

	var resp struct {
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(testutil.GetResponseBody(req), &resp))
	assert.True(t, strings.HasPrefix(resp.Message, "This number could not be confirmed with Meta"), resp.Message)
}

func TestApp_CreateAccount_NumberOfAnotherOrganisationRefused(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	userB := createAdminUser(t, app, orgB.ID)
	phone, waba := newMetaID(), newMetaID()
	meta.own(waba, phone)
	existing := testutil.CreateTestWhatsAppAccountWith(t, app.DB, orgA.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phone, waba
	})

	assert.Equal(t, fasthttp.StatusConflict, createAccountRequest(t, app, orgB.ID, userB.ID, "b-"+phone, phone, waba))

	var inB int64
	app.DB.Model(&models.WhatsAppAccount{}).Where("organization_id = ?", orgB.ID).Count(&inB)
	assert.Zero(t, inB)
	var kept models.WhatsAppAccount
	require.NoError(t, app.DB.First(&kept, "id = ?", existing.ID).Error)
	assert.Equal(t, phone, kept.PhoneID)
}

func TestApp_CreateAccount_DeletedAccountGivesUpTheNumber(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	userB := createAdminUser(t, app, orgB.ID)
	phone, waba := newMetaID(), newMetaID()
	meta.own(waba, phone)
	old := testutil.CreateTestWhatsAppAccountWith(t, app.DB, orgA.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phone, waba
	})
	require.NoError(t, app.DB.Delete(old).Error)

	require.Equal(t, fasthttp.StatusOK, createAccountRequest(t, app, orgB.ID, userB.ID, "b-"+phone, phone, waba))

	var released models.WhatsAppAccount
	require.NoError(t, app.DB.Unscoped().First(&released, "id = ?", old.ID).Error)
	assert.NotEqual(t, phone, released.PhoneID, "the deleted account no longer holds the number")
	assert.True(t, strings.HasPrefix(released.PhoneID, "released:"))
	assert.True(t, released.DeletedAt.Valid, "the deleted account stays deleted")

	var holders int64
	app.DB.Unscoped().Model(&models.WhatsAppAccount{}).Where("phone_id = ?", phone).Count(&holders)
	assert.Equal(t, int64(1), holders)
}

func TestApp_UpdateAccount_NewNumberMustBeConfirmedAndFree(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	userB := createAdminUser(t, app, orgB.ID)
	phoneA, phoneB, waba := newMetaID(), newMetaID(), newMetaID()
	meta.own(waba, phoneA)
	meta.own(waba, phoneB)
	testutil.CreateTestWhatsAppAccountWith(t, app.DB, orgA.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phoneA, waba
	})
	accB := testutil.CreateTestWhatsAppAccountWith(t, app.DB, orgB.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phoneB, waba
	})

	update := func(body map[string]any) int {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, orgB.ID, userB.ID)
		testutil.SetPathParam(req, "id", accB.ID.String())
		require.NoError(t, app.UpdateAccount(req))
		return testutil.GetResponseStatusCode(req)
	}

	// Another organisation's number.
	assert.Equal(t, fasthttp.StatusConflict, update(map[string]any{"phone_id": phoneA}))
	// A number Meta doesn't put in this WABA.
	assert.Equal(t, fasthttp.StatusBadRequest, update(map[string]any{"phone_id": newMetaID()}))
	var kept models.WhatsAppAccount
	require.NoError(t, app.DB.First(&kept, "id = ?", accB.ID).Error)
	assert.Equal(t, phoneB, kept.PhoneID)

	// Renaming needs no Meta check.
	assert.Equal(t, fasthttp.StatusOK, update(map[string]any{"name": "renamed-" + phoneB}))
}

func TestApp_ExchangeToken_IDsComeFromMeta(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	orgA := testutil.CreateTestOrganization(t, app.DB)
	orgB := testutil.CreateTestOrganization(t, app.DB)
	userB := createAdminUser(t, app, orgB.ID)
	grantedWaba, phone := newMetaID(), newMetaID()
	meta.own(grantedWaba, phone)
	meta.grant(grantedWaba)

	exchange := func(body map[string]any) int {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, orgB.ID, userB.ID)
		require.NoError(t, app.ExchangeToken(req))
		return testutil.GetResponseStatusCode(req)
	}

	// A WABA the sign-up didn't grant.
	victimWaba, victimPhone := newMetaID(), newMetaID()
	meta.own(victimWaba, victimPhone)
	assert.Equal(t, fasthttp.StatusBadRequest, exchange(map[string]any{"code": "c", "phone_id": victimPhone, "waba_id": victimWaba}))
	// A number that isn't in the granted WABA.
	assert.Equal(t, fasthttp.StatusBadRequest, exchange(map[string]any{"code": "c", "phone_id": victimPhone, "waba_id": grantedWaba}))
	var inB int64
	app.DB.Model(&models.WhatsAppAccount{}).Where("organization_id = ?", orgB.ID).Count(&inB)
	assert.Zero(t, inB)

	// A granted number that another organisation already has.
	testutil.CreateTestWhatsAppAccountWith(t, app.DB, orgA.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phone, grantedWaba
	})
	assert.Equal(t, fasthttp.StatusConflict, exchange(map[string]any{"code": "c", "phone_id": phone, "waba_id": grantedWaba}))
}

func TestApp_ExchangeToken_ReaddsOwnDeletedNumber(t *testing.T) {
	meta := newFakeMetaOwner(t)
	app := newTestApp(t, withWhatsApp(meta.client()))
	org := testutil.CreateTestOrganization(t, app.DB)
	user := createAdminUser(t, app, org.ID)
	waba, phone := newMetaID(), newMetaID()
	meta.own(waba, phone)
	meta.grant(waba)
	old := testutil.CreateTestWhatsAppAccountWith(t, app.DB, org.ID, func(a *models.WhatsAppAccount) {
		a.PhoneID, a.BusinessID = phone, waba
	})
	require.NoError(t, app.DB.Delete(old).Error)

	req := testutil.NewJSONRequest(t, map[string]any{"code": "c"})
	testutil.SetAuthContext(req, org.ID, user.ID)
	require.NoError(t, app.ExchangeToken(req))
	require.Equal(t, fasthttp.StatusOK, testutil.GetResponseStatusCode(req))

	var live []models.WhatsAppAccount
	require.NoError(t, app.DB.Where("phone_id = ?", phone).Find(&live).Error)
	require.Len(t, live, 1)
	assert.Equal(t, old.ID, live[0].ID, "the deleted account comes back")
}
