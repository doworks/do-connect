// Package demo keeps a demo server's sample contacts from being messaged for real.
package demo

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// cacheFor is how long an answer for a number is reused before asking the database again.
const cacheFor = 15 * time.Second

type answer struct {
	simulated bool
	at        time.Time
}

// Recipient returns the check for simulated sends, or nil when there is
// none: no tag set, or a shared server ([cloud] shared), where one company's
// tag must not decide whether another company's messages are sent.
func Recipient(db *gorm.DB, tag string, shared bool) func(phone string) bool {
	if tag == "" || shared {
		return nil
	}
	return TaggedNumbers(db, tag)
}

// TaggedNumbers reports whether a phone number belongs to a contact carrying tag.
// When the database can't be asked, it answers false and the message is sent
// as usual, so a database hiccup never makes real messages look sent.
func TaggedNumbers(db *gorm.DB, tag string) func(phone string) bool {
	tagJSON, _ := json.Marshal([]string{tag})
	var mu sync.Mutex
	cache := map[string]answer{}
	return func(phone string) bool {
		digits := onlyDigits(phone)
		if digits == "" {
			return false
		}
		mu.Lock()
		cached, ok := cache[digits]
		mu.Unlock()
		if ok && time.Since(cached.at) < cacheFor {
			return cached.simulated
		}
		var simulated bool
		err := db.Raw(
			`SELECT EXISTS (SELECT 1 FROM contacts WHERE deleted_at IS NULL AND tags @> ?::jsonb
			 AND regexp_replace(phone_number, '[^0-9]', '', 'g') = ?)`,
			string(tagJSON), digits,
		).Scan(&simulated).Error
		if err != nil {
			return false
		}
		mu.Lock()
		cache[digits] = answer{simulated: simulated, at: time.Now()}
		mu.Unlock()
		return simulated
	}
}

func onlyDigits(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
