package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseSSOUserInfo_EmailTrust(t *testing.T) {
	g := parseSSOUserInfo("google", map[string]any{"id": "1", "email": "a@x.com", "verified_email": true})
	assert.True(t, g.EmailVerified)
	assert.False(t, g.EmailUnverified)

	g = parseSSOUserInfo("google", map[string]any{"id": "1", "email": "a@x.com", "verified_email": false})
	assert.False(t, g.EmailVerified)
	assert.True(t, g.EmailUnverified, "google must vouch for the email")

	g = parseSSOUserInfo("google", map[string]any{"id": "1", "email": "a@x.com"})
	assert.True(t, g.EmailUnverified, "no claim from google is not a verified email")

	// Microsoft: the directory-set mail field is ignored, the sign-in name is used.
	m := parseSSOUserInfo("microsoft", map[string]any{"id": "2", "mail": "victim@corp.com", "userPrincipalName": "someone@other.com"})
	assert.Equal(t, "someone@other.com", m.Email)
	assert.False(t, m.EmailVerified, "microsoft never creates accounts")

	m = parseSSOUserInfo("microsoft", map[string]any{"id": "2", "mail": "victim@corp.com", "userPrincipalName": "victim_corp.com#EXT#@tenant.onmicrosoft.com"})
	assert.Empty(t, m.Email, "guest accounts carry no usable email")

	f := parseSSOUserInfo("facebook", map[string]any{"id": "3", "email": "a@x.com"})
	assert.False(t, f.EmailVerified)
	assert.False(t, f.EmailUnverified)

	c := parseSSOUserInfo("custom", map[string]any{"sub": "4", "email": "a@x.com", "email_verified": "false"})
	assert.True(t, c.EmailUnverified)
	c = parseSSOUserInfo("custom", map[string]any{"sub": "4", "email": "a@x.com"})
	assert.True(t, c.EmailVerified)
}
