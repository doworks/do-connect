package handlers

import (
	"testing"

	"github.com/shridarpatil/whatomate/internal/models"
)

func TestSignupPendingBlocksLogin(t *testing.T) {
	a := &App{}
	if !a.signupPendingBlocksLogin(&models.User{EmailVerificationPending: true}) {
		t.Fatal("a user who hasn't confirmed their email must not sign in")
	}
	if a.signupPendingBlocksLogin(&models.User{}) {
		t.Fatal("an ordinary user must not be blocked")
	}
	if a.signupPendingBlocksLogin(nil) {
		t.Fatal("nil user is not blocked by this check")
	}
}
