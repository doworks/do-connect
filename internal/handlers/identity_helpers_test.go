package handlers_test

import (
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/fastglue"
)

// parseAccessCookie reads the access token a handler set as a cookie.
func parseAccessCookie(t *testing.T, req *fastglue.Request) *middleware.JWTClaims {
	t.Helper()
	raw := testutil.GetResponseCookie(req, "whm_access")
	require.NotEmpty(t, raw, "access cookie must be set")
	claims := &middleware.JWTClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) {
		return []byte(testutil.TestJWTSecret), nil
	})
	require.NoError(t, err)
	return claims
}
