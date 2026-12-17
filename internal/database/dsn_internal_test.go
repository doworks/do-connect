package database

import (
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shridarpatil/whatomate/internal/config"
)

// The connection string must keep each setting in its own place, including an
// empty password or one with spaces or quotes, and must not change working values.
func TestPostgresDSN(t *testing.T) {
	cases := []struct {
		password string
		dsnPart  string
	}{
		{"", "password=''"},
		{"plainSecret123", "password=plainSecret123"},
		{"has space", "password='has space'"},
		{"it's", `password='it\'s'`},
	}
	for _, c := range cases {
		cfg := &config.DatabaseConfig{Host: "localhost", Port: 5432, User: "app", Password: c.password, Name: "chatdb", SSLMode: "disable"}
		dsn := postgresDSN(cfg)
		parsed, err := pgconn.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("password %q: %v", c.password, err)
		}
		if parsed.Database != "chatdb" {
			t.Errorf("password %q: database = %q, want chatdb", c.password, parsed.Database)
		}
		if parsed.Password != c.password {
			t.Errorf("password %q: parsed password = %q", c.password, parsed.Password)
		}
		if !contains(dsn, c.dsnPart) {
			t.Errorf("password %q: dsn %q lacks %q", c.password, dsn, c.dsnPart)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
