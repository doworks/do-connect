package models

import (
	"time"

	"github.com/google/uuid"
)

// ContactPin keeps a chat at the top of one person's chat list. Pins are
// personal: each user pins their own chats.
type ContactPin struct {
	ID             uuid.UUID `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	OrganizationID uuid.UUID `gorm:"type:uuid;index;not null" json:"organization_id"`
	UserID         uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_contact_pins_user_contact" json:"user_id"`
	ContactID      uuid.UUID `gorm:"type:uuid;not null;index;uniqueIndex:idx_contact_pins_user_contact" json:"contact_id"`
	CreatedAt      time.Time `gorm:"autoCreateTime" json:"created_at"`
}

func (ContactPin) TableName() string {
	return "contact_pins"
}
