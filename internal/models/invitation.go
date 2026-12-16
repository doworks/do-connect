package models

import (
	"time"

	"github.com/google/uuid"
)

// InvitationValidity is how long an invitation link works unless it is used
// or revoked first.
const InvitationValidity = 7 * 24 * time.Hour

// Invitation is a single-use link that lets one person join an organization
// with a given role. Only a SHA-256 hash of the token is stored; the link is
// shown once to the admin who creates it.
type Invitation struct {
	ID             uuid.UUID `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time `gorm:"autoCreateTime" json:"created_at"`
	OrganizationID uuid.UUID `gorm:"type:uuid;index;not null" json:"organization_id"`
	RoleID         uuid.UUID `gorm:"type:uuid;not null" json:"role_id"`
	// Email, when set, is the only address that can use the link.
	Email     string     `gorm:"size:255" json:"email,omitempty"`
	TokenHash string     `gorm:"size:64;uniqueIndex;not null" json:"-"`
	ExpiresAt time.Time  `gorm:"not null" json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	UsedBy    *uuid.UUID `gorm:"type:uuid" json:"used_by,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedBy uuid.UUID  `gorm:"type:uuid;not null" json:"created_by"`

	Role *CustomRole `gorm:"foreignKey:RoleID" json:"role,omitempty"`
}

func (Invitation) TableName() string {
	return "invitations"
}
