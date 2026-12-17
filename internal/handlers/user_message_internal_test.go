package handlers

import (
	"errors"
	"testing"
)

func TestUserMessage(t *testing.T) {
	cases := map[string]string{
		"failed to download header media from URL": "Failed to download header media from URL",
		"WhatsApp is not configured":               "WhatsApp is not configured",
		"élan":                                     "Élan",
		"":                                         "",
	}
	for in, want := range cases {
		if got := userMessage(errors.New(in)); got != want {
			t.Errorf("userMessage(%q) = %q, want %q", in, got, want)
		}
	}
}
