package models

import (
	"time"

	"github.com/google/uuid"
)

// EmailVerification holds the code emailed to someone who signed up on the
// public page. Only a keyed hash of the code is stored.
type EmailVerification struct {
	BaseModel
	UserID     uuid.UUID `gorm:"type:uuid;uniqueIndex;not null" json:"user_id"`
	CodeHash   string    `gorm:"size:128;not null" json:"-"`
	ExpiresAt  time.Time `gorm:"not null" json:"expires_at"`
	Attempts   int       `gorm:"default:0" json:"attempts"`
	LastSentAt time.Time `gorm:"not null" json:"last_sent_at"`
}

func (EmailVerification) TableName() string {
	return "email_verifications"
}
