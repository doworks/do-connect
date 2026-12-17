package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"gorm.io/gorm"
)

// JSONB is a custom type for PostgreSQL JSONB columns
type JSONB map[string]any

func (j JSONB) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

func (j *JSONB) Scan(value any) error {
	if value == nil {
		*j = nil
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(bytes, j)
}

// JSONBArray is a custom type for JSONB arrays
type JSONBArray []any

func (j JSONBArray) Value() (driver.Value, error) {
	if j == nil {
		return nil, nil
	}
	return json.Marshal(j)
}

func (j *JSONBArray) Scan(value any) error {
	if value == nil {
		*j = nil
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(bytes, j)
}

// StringArray is a custom type for PostgreSQL text[] columns
type StringArray []string

func (s StringArray) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	return json.Marshal(s)
}

func (s *StringArray) Scan(value any) error {
	if value == nil {
		*s = nil
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(bytes, s)
}

// BaseModel contains common fields for all models
type BaseModel struct {
	ID        uuid.UUID      `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	CreatedAt time.Time      `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime" json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"deleted_at,omitempty"`
}

// Organization represents a tenant in the multi-tenant system
type Organization struct {
	BaseModel
	Name     string `gorm:"size:255;not null" json:"name"`
	Slug     string `gorm:"size:100;uniqueIndex;not null" json:"slug"`
	Settings JSONB  `gorm:"type:jsonb;default:'{}'" json:"settings"`

	// Self sign-up: SelfSignup marks a company created on the public sign-up
	// page; only those see the setup wizard. OnboardingStep is the wizard step
	// reached (1-4) and OnboardingCompletedAt when it was finished.
	// TrialEndsAt is when the free trial ends (nil: no trial).
	SelfSignup            bool       `gorm:"default:false" json:"self_signup,omitempty"`
	OnboardingStep        int        `gorm:"default:0" json:"-"`
	OnboardingCompletedAt *time.Time `json:"-"`
	TrialEndsAt           *time.Time `json:"trial_ends_at,omitempty"`

	// Relations
	Users             []User             `gorm:"foreignKey:OrganizationID" json:"users,omitempty"`
	UserOrganizations []UserOrganization `gorm:"foreignKey:OrganizationID" json:"user_organizations,omitempty"`
	WhatsAppAccounts  []WhatsAppAccount  `gorm:"foreignKey:OrganizationID" json:"whatsapp_accounts,omitempty"`
}

func (Organization) TableName() string {
	return "organizations"
}

// User represents a user in the system
type User struct {
	BaseModel
	OrganizationID uuid.UUID  `gorm:"type:uuid;index" json:"organization_id"`
	Email          string     `gorm:"size:255;uniqueIndex;not null" json:"email"`
	PasswordHash   string     `gorm:"size:255" json:"-"`
	FullName       string     `gorm:"size:255" json:"full_name"`
	RoleID         *uuid.UUID `gorm:"type:uuid;index" json:"role_id,omitempty"`
	Settings       JSONB      `gorm:"type:jsonb;default:'{}'" json:"settings"`
	IsActive       bool       `gorm:"default:true" json:"is_active"`
	IsAvailable    bool       `gorm:"default:true" json:"is_available"`    // Agent availability status (away/available)
	IsSuperAdmin   bool       `gorm:"default:false" json:"is_super_admin"` // Super admin can access all organizations
	// EmailVerificationPending is set for someone who signed up on the public
	// page and hasn't typed the emailed code yet; they cannot sign in.
	EmailVerificationPending bool `gorm:"default:false" json:"email_verification_pending,omitempty"`
	// ClinicUser is the clinic system login this user acts as in the patient
	// panel, when it differs from Email. Empty means the same email.
	ClinicUser string `gorm:"size:255" json:"clinic_user,omitempty"`

	// SSO fields
	SSOProvider   string `gorm:"size:50" json:"sso_provider,omitempty"`     // google, microsoft, github, facebook, custom
	SSOProviderID string `gorm:"size:255" json:"sso_provider_id,omitempty"` // External user ID from provider

	// Relations
	Organization      *Organization      `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	Role              *CustomRole        `gorm:"foreignKey:RoleID" json:"role,omitempty"`
	UserOrganizations []UserOrganization `gorm:"foreignKey:UserID" json:"user_organizations,omitempty"`
}

func (User) TableName() string {
	return "users"
}

// UserOrganization represents a many-to-many relationship between users and organizations
type UserOrganization struct {
	BaseModel
	UserID         uuid.UUID  `gorm:"type:uuid;uniqueIndex:idx_user_org;not null" json:"user_id"`
	OrganizationID uuid.UUID  `gorm:"type:uuid;uniqueIndex:idx_user_org;not null" json:"organization_id"`
	RoleID         *uuid.UUID `gorm:"type:uuid;index" json:"role_id,omitempty"`
	IsDefault      bool       `gorm:"default:false" json:"is_default"`

	// Relations
	User         *User         `gorm:"foreignKey:UserID" json:"user,omitempty"`
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	Role         *CustomRole   `gorm:"foreignKey:RoleID" json:"role,omitempty"`
}

func (UserOrganization) TableName() string {
	return "user_organizations"
}

// UserAvailabilityLog tracks user availability changes for break time calculation
type UserAvailabilityLog struct {
	ID             uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID         uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"`
	OrganizationID uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	IsAvailable    bool       `gorm:"not null" json:"is_available"`
	StartedAt      time.Time  `gorm:"not null" json:"started_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"` // null means current status

	// Relations
	User *User `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

func (UserAvailabilityLog) TableName() string {
	return "user_availability_logs"
}

// Team represents a group of agents handling specific types of chats
type Team struct {
	BaseModel
	OrganizationID      uuid.UUID          `gorm:"type:uuid;index;not null" json:"organization_id"`
	Name                string             `gorm:"size:100;not null" json:"name"`
	Description         string             `gorm:"size:500" json:"description"`
	AssignmentStrategy  AssignmentStrategy `gorm:"size:50;default:'round_robin'" json:"assignment_strategy"` // round_robin, load_balanced, manual
	PerAgentTimeoutSecs int                `gorm:"default:0" json:"per_agent_timeout_secs"`                  // 0 = use org/global default
	IsActive            bool               `gorm:"default:true" json:"is_active"`
	CreatedByID         *uuid.UUID         `gorm:"type:uuid" json:"created_by_id,omitempty"`
	UpdatedByID         *uuid.UUID         `gorm:"type:uuid" json:"updated_by_id,omitempty"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	Members      []TeamMember  `gorm:"foreignKey:TeamID" json:"members,omitempty"`
	CreatedBy    *User         `gorm:"foreignKey:CreatedByID" json:"created_by,omitempty"`
	UpdatedBy    *User         `gorm:"foreignKey:UpdatedByID" json:"updated_by,omitempty"`
}

func (Team) TableName() string {
	return "teams"
}

// TeamMember represents a user's membership in a team
type TeamMember struct {
	BaseModel
	TeamID         uuid.UUID  `gorm:"type:uuid;index;not null" json:"team_id"`
	UserID         uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"`
	Role           TeamRole   `gorm:"size:50;default:'agent'" json:"role"` // manager, agent
	LastAssignedAt *time.Time `json:"last_assigned_at,omitempty"`          // For round-robin tracking

	// Relations
	Team *Team `gorm:"foreignKey:TeamID" json:"team,omitempty"`
	User *User `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

func (TeamMember) TableName() string {
	return "team_members"
}

// APIKey represents an API key for programmatic access
type APIKey struct {
	BaseModel
	OrganizationID uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	UserID         uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"` // Creator
	Name           string     `gorm:"size:255;not null" json:"name"`
	KeyPrefix      string     `gorm:"size:16;index" json:"key_prefix"` // First 16 chars for identification
	KeyHash        string     `gorm:"size:255;not null" json:"-"`      // bcrypt hash of full key
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"` // null = never expires
	IsActive       bool       `gorm:"default:true" json:"is_active"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	User         *User         `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

func (APIKey) TableName() string {
	return "api_keys"
}

// SSOProvider represents an SSO/OAuth provider configuration for an organization
type SSOProvider struct {
	BaseModel
	OrganizationID  uuid.UUID `gorm:"type:uuid;index;not null" json:"organization_id"`
	Provider        string    `gorm:"size:50;not null" json:"provider"` // google, microsoft, github, facebook, custom
	ClientID        string    `gorm:"size:500;not null" json:"client_id"`
	ClientSecret    string    `gorm:"size:500;not null" json:"-"` // Never exposed in JSON
	IsEnabled       bool      `gorm:"default:false" json:"is_enabled"`
	AllowAutoCreate bool      `gorm:"default:false" json:"allow_auto_create"`      // Auto-create new users on SSO login
	DefaultRoleName string    `gorm:"size:50;default:'agent'" json:"default_role"` // Role name for auto-created users (references CustomRole.Name)
	AllowedDomains  string    `gorm:"type:text" json:"allowed_domains,omitempty"`  // Comma-separated email domains

	// Custom OIDC provider fields (only used when Provider = "custom")
	AuthURL     string `gorm:"size:500" json:"auth_url,omitempty"`
	TokenURL    string `gorm:"size:500" json:"token_url,omitempty"`
	UserInfoURL string `gorm:"size:500" json:"user_info_url,omitempty"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
}

func (SSOProvider) TableName() string {
	return "sso_providers"
}

// Webhook represents an outbound webhook configuration for integrations
type Webhook struct {
	BaseModel
	OrganizationID uuid.UUID   `gorm:"type:uuid;index;not null" json:"organization_id"`
	Name           string      `gorm:"size:255;not null" json:"name"`
	URL            string      `gorm:"type:text;not null" json:"url"`
	Events         StringArray `gorm:"type:jsonb;default:'[]'" json:"events"` // ["message.incoming", "transfer.created"]
	Headers        JSONB       `gorm:"type:jsonb;default:'{}'" json:"headers"`
	Secret         string      `gorm:"size:255" json:"-"` // For HMAC signature
	IsActive       bool        `gorm:"default:true" json:"is_active"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
}

func (Webhook) TableName() string {
	return "webhooks"
}

// WebhookDeliveryStatus is where one delivery attempt stands.
type WebhookDeliveryStatus string

const (
	WebhookDeliveryPending   WebhookDeliveryStatus = "pending"
	WebhookDeliveryDelivered WebhookDeliveryStatus = "delivered"
	WebhookDeliveryFailed    WebhookDeliveryStatus = "failed"
)

// WebhookDelivery is one event on its way to an outbound webhook.
type WebhookDelivery struct {
	BaseModel
	OrganizationID uuid.UUID             `gorm:"type:uuid;index;not null" json:"organization_id"`
	WebhookID      uuid.UUID             `gorm:"type:uuid;index;not null" json:"webhook_id"`
	Event          string                `gorm:"size:50;not null" json:"event"`
	Payload        string                `gorm:"type:text;not null" json:"-"`
	Status         WebhookDeliveryStatus `gorm:"size:20;not null;index" json:"status"`
	Attempts       int                   `gorm:"default:0" json:"attempts"`
	LastError      string                `gorm:"type:text" json:"last_error"`
	LastStatusCode int                   `gorm:"default:0" json:"last_status_code"`
	NextAttemptAt  *time.Time            `gorm:"index" json:"next_attempt_at,omitempty"`
	DeliveredAt    *time.Time            `json:"delivered_at,omitempty"`
}

func (WebhookDelivery) TableName() string {
	return "webhook_deliveries"
}

// IncomingWebhook is a patient's message saved before Meta is told it arrived.
type IncomingWebhook struct {
	BaseModel
	PhoneNumberID     string     `gorm:"size:100;not null" json:"phone_number_id"`
	WhatsAppMessageID string     `gorm:"size:255;index" json:"whatsapp_message_id"`
	ProfileName       string     `gorm:"size:255" json:"profile_name"`
	Body              string     `gorm:"type:text;not null" json:"-"`
	Attempts          int        `gorm:"default:0" json:"attempts"`
	ProcessedAt       *time.Time `gorm:"index" json:"processed_at,omitempty"`
}

func (IncomingWebhook) TableName() string {
	return "incoming_webhooks"
}

// RefusedWebhook is an event from Meta that failed the signature check. It's kept
// so an admin can see it and, if it's genuine, accept it instead of losing it.
type RefusedWebhook struct {
	BaseModel
	OrganizationID uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	AccountID      uuid.UUID  `gorm:"type:uuid;index;not null" json:"account_id"`
	PhoneNumberID  string     `gorm:"size:100;not null" json:"phone_number_id"`
	Reason         string     `gorm:"size:30;not null" json:"reason"` // missing_signature, wrong_signature
	Body           string     `gorm:"type:text;not null" json:"-"`
	MessageCount   int        `gorm:"default:0" json:"message_count"`
	StatusCount    int        `gorm:"default:0" json:"status_count"`
	AcceptedAt     *time.Time `json:"accepted_at,omitempty"`
	AcceptedByID   *uuid.UUID `gorm:"type:uuid" json:"accepted_by_id,omitempty"`
}

func (RefusedWebhook) TableName() string {
	return "refused_webhooks"
}

// CustomAction represents a custom action button for chat integrations
type CustomAction struct {
	BaseModel
	OrganizationID uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	Name           string     `gorm:"size:100;not null" json:"name"`
	Icon           string     `gorm:"size:50" json:"icon"`                   // lucide icon name
	ActionType     ActionType `gorm:"size:20;not null" json:"action_type"`   // webhook, url, javascript
	Config         JSONB      `gorm:"type:jsonb;default:'{}'" json:"config"` // Type-specific configuration
	IsActive       bool       `gorm:"default:true" json:"is_active"`
	DisplayOrder   int        `gorm:"default:0" json:"display_order"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
}

func (CustomAction) TableName() string {
	return "custom_actions"
}

// WhatsAppAccount represents a WhatsApp Business Account
type WhatsAppAccount struct {
	BaseModel
	OrganizationID     uuid.UUID `gorm:"type:uuid;index;uniqueIndex:idx_whatsapp_accounts_org_name,priority:1;not null" json:"organization_id"`
	Name               string    `gorm:"size:100;uniqueIndex:idx_whatsapp_accounts_org_name,priority:2;not null" json:"name"` // Unique per org, used as reference
	AppID              string    `gorm:"size:100" json:"app_id"`                                                              // Meta App ID
	PhoneID            string    `gorm:"size:100;not null" json:"phone_id"`
	BusinessID         string    `gorm:"size:100;not null" json:"business_id"`
	AccessToken        string    `gorm:"type:text;not null" json:"-"` // encrypted
	AppSecret          string    `gorm:"size:255" json:"-"`           // Meta App Secret for webhook signature verification
	WebhookVerifyToken string    `gorm:"size:255" json:"webhook_verify_token"`
	APIVersion         string    `gorm:"size:20;default:'v21.0'" json:"api_version"`
	IsDefaultIncoming  bool      `gorm:"default:false" json:"is_default_incoming"`
	IsDefaultOutgoing  bool      `gorm:"default:false" json:"is_default_outgoing"`
	AutoReadReceipt    bool      `gorm:"default:false" json:"auto_read_receipt"`
	// BusinessCallingEnabled gates outbound voice_call interactive buttons.
	// Set to true only after Meta enrolls this number in the WhatsApp Business
	// Calling API. Used by the canned-response editor to disable the Call
	// button option, and by the send path to refuse voice_call sends.
	BusinessCallingEnabled bool       `gorm:"default:false" json:"business_calling_enabled"`
	IsSMB                  bool       `gorm:"default:false" json:"is_smb"`
	Status                 string     `gorm:"size:20;default:'active'" json:"status"`
	Pin                    string     `gorm:"size:255" json:"-"` // 6-digit 2FA PIN (encrypted)
	CreatedByID            *uuid.UUID `gorm:"type:uuid" json:"created_by_id,omitempty"`
	UpdatedByID            *uuid.UUID `gorm:"type:uuid" json:"updated_by_id,omitempty"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	CreatedBy    *User         `gorm:"foreignKey:CreatedByID" json:"created_by,omitempty"`
	UpdatedBy    *User         `gorm:"foreignKey:UpdatedByID" json:"updated_by,omitempty"`
}

func (WhatsAppAccount) TableName() string {
	return "whatsapp_accounts"
}

// ReleasedPhoneIDSQL renames a deleted account's phone_id so the number is free
// for its owner to add again. phone_id is unique on the whole server, deleted
// rows included; the row itself and its history stay.
const ReleasedPhoneIDSQL = "left('released:' || id::text || ':' || phone_id, 100)"

// ToWAAccount converts the model to the whatsapp client's Account type.
func (a *WhatsAppAccount) ToWAAccount() *whatsapp.Account {
	return &whatsapp.Account{
		PhoneID:     a.PhoneID,
		BusinessID:  a.BusinessID,
		AppID:       a.AppID,
		APIVersion:  a.APIVersion,
		AccessToken: a.AccessToken,
	}
}

// DecryptSecrets decrypts the encrypted access token, app secret, and pin fields.
func (a *WhatsAppAccount) DecryptSecrets(encryptionKey string) {
	crypto.DecryptFields(encryptionKey, &a.AccessToken, &a.AppSecret, &a.Pin)
}

// Contact represents a WhatsApp contact/profile
type Contact struct {
	BaseModel
	OrganizationID     uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	PhoneNumber        string     `gorm:"size:50;not null" json:"phone_number"`
	ProfileName        string     `gorm:"size:255" json:"profile_name"`
	WhatsAppAccount    string     `gorm:"size:100;index" json:"whatsapp_account"` // References WhatsAppAccount.Name
	AssignedUserID     *uuid.UUID `gorm:"type:uuid;index" json:"assigned_user_id,omitempty"`
	LastMessageAt      *time.Time `json:"last_message_at,omitempty"`
	LastMessagePreview string     `gorm:"type:text" json:"last_message_preview"`
	IsRead             bool       `gorm:"default:true" json:"is_read"`
	Tags               JSONBArray `gorm:"type:jsonb;default:'[]'" json:"tags"`
	Metadata           JSONB      `gorm:"type:jsonb;default:'{}'" json:"metadata"`
	LastInboundAt      *time.Time `json:"last_inbound_at,omitempty"` // When customer last sent a message (for 24h window tracking)

	// WhatsAppName is the name the person set in WhatsApp. ProfileName follows it
	// until staff or an integration names the contact, which sets NameLocked.
	WhatsAppName string `gorm:"size:255" json:"whatsapp_name"`
	NameLocked   bool   `gorm:"default:false" json:"name_locked"`

	// Worklist state, kept on the contact so the list stays one query.
	MarkedUnread   bool       `gorm:"default:false" json:"marked_unread"`
	LastDirection  Direction  `gorm:"size:10" json:"last_direction"`
	LastReplyBy    string     `gorm:"size:255" json:"last_reply_by"`
	LastSendFailed bool       `gorm:"default:false" json:"last_send_failed"`
	WaitingSince   *time.Time `gorm:"index" json:"waiting_since,omitempty"` // Patient wrote and no staff member has replied

	// Done: staff finished with the chat, so it leaves the to-do lists until the
	// patient writes again. RemindAt brings it back as unread at that time, and
	// RemindedAt marks a chat a reminder brought back until someone reads it.
	DoneAt     *time.Time `gorm:"index" json:"done_at,omitempty"`
	DoneBy     string     `gorm:"size:255" json:"done_by,omitempty"`
	RemindAt   *time.Time `gorm:"index" json:"remind_at,omitempty"`
	RemindedAt *time.Time `json:"reminded_at,omitempty"`

	// Marketing opt-out (from Meta user_preferences webhook)
	MarketingOptOut bool `gorm:"default:false" json:"marketing_opt_out"`

	// Business-Scoped User ID (from Meta BSUID rollout)
	BSUID string `gorm:"size:150;index" json:"bsuid,omitempty"`

	// Chatbot SLA tracking
	ChatbotLastMessageAt *time.Time `json:"chatbot_last_message_at,omitempty"` // When chatbot last sent a message
	ChatbotReminderSent  bool       `gorm:"default:false" json:"chatbot_reminder_sent"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	AssignedUser *User         `gorm:"foreignKey:AssignedUserID" json:"assigned_user,omitempty"`
	Messages     []Message     `gorm:"foreignKey:ContactID" json:"messages,omitempty"`
}

func (Contact) TableName() string {
	return "contacts"
}

// Message represents a WhatsApp message
type Message struct {
	BaseModel
	OrganizationID    uuid.UUID     `gorm:"type:uuid;index;not null" json:"organization_id"`
	WhatsAppAccount   string        `gorm:"size:100;index;not null" json:"whatsapp_account"` // References WhatsAppAccount.Name
	ContactID         uuid.UUID     `gorm:"type:uuid;index;not null" json:"contact_id"`
	WhatsAppMessageID string        `gorm:"column:whats_app_message_id;size:255;index" json:"whatsapp_message_id"`
	ConversationID    string        `gorm:"size:255;index" json:"conversation_id"`
	Direction         Direction     `gorm:"size:10;not null" json:"direction"`
	MessageType       MessageType   `gorm:"size:20;not null" json:"message_type"`
	Content           string        `gorm:"type:text" json:"content"`
	MediaURL          string        `gorm:"type:text" json:"media_url"`
	MediaMimeType     string        `gorm:"size:100" json:"media_mime_type"`
	MediaFilename     string        `gorm:"size:255" json:"media_filename"`
	TemplateName      string        `gorm:"size:255" json:"template_name"`
	TemplateParams    JSONB         `gorm:"type:jsonb" json:"template_params"`
	InteractiveData   JSONB         `gorm:"type:jsonb" json:"interactive_data"`
	FlowResponse      JSONB         `gorm:"type:jsonb" json:"flow_response"`
	Status            MessageStatus `gorm:"size:20;default:'pending'" json:"status"`
	ErrorMessage      string        `gorm:"type:text" json:"error_message"`
	IsReply           bool          `gorm:"default:false" json:"is_reply"`
	ReplyToMessageID  *uuid.UUID    `gorm:"type:uuid" json:"reply_to_message_id,omitempty"`
	SentByUserID      *uuid.UUID    `gorm:"type:uuid;index" json:"sent_by_user_id,omitempty"` // User who sent outgoing message
	SentByLabel       string        `gorm:"size:100" json:"sent_by_label,omitempty"`          // Shown instead of a user for API sends, such as "Automatic reminder"
	DeliveredAt       *time.Time    `json:"delivered_at,omitempty"`
	ReadAt            *time.Time    `json:"read_at,omitempty"`
	Metadata          JSONB         `gorm:"type:jsonb;default:'{}'" json:"metadata"`

	// Relations
	Organization   *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	Contact        *Contact      `gorm:"foreignKey:ContactID" json:"contact,omitempty"`
	ReplyToMessage *Message      `gorm:"foreignKey:ReplyToMessageID" json:"reply_to_message,omitempty"`
	SentByUser     *User         `gorm:"foreignKey:SentByUserID" json:"sent_by_user,omitempty"`
}

func (Message) TableName() string {
	return "messages"
}

// Template represents a WhatsApp message template
type Template struct {
	BaseModel
	OrganizationID  uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	WhatsAppAccount string     `gorm:"size:100;index;not null" json:"whatsapp_account"` // References WhatsAppAccount.Name
	MetaTemplateID  string     `gorm:"size:100" json:"meta_template_id"`
	Name            string     `gorm:"size:255;not null" json:"name"`
	DisplayName     string     `gorm:"size:255" json:"display_name"`
	Language        string     `gorm:"size:10;not null" json:"language"`
	Category        string     `gorm:"size:50" json:"category"`                 // MARKETING, UTILITY, AUTHENTICATION
	Status          string     `gorm:"size:20;default:'PENDING'" json:"status"` // PENDING, APPROVED, REJECTED
	QualityRating   string     `gorm:"size:50;default:'UNKNOWN'" json:"quality_rating"`
	HeaderType      string     `gorm:"size:20" json:"header_type"` // TEXT, IMAGE, DOCUMENT, VIDEO
	HeaderContent   string     `gorm:"type:text" json:"header_content"`
	BodyContent     string     `gorm:"type:text;not null" json:"body_content"`
	FooterContent   string     `gorm:"type:text" json:"footer_content"`
	Buttons         JSONBArray `gorm:"type:jsonb;default:'[]'" json:"buttons"`
	SampleValues    JSONBArray `gorm:"type:jsonb;default:'[]'" json:"sample_values"`

	// Authentication template fields
	AddSecurityRecommendation bool `gorm:"default:false" json:"add_security_recommendation"`
	CodeExpirationMinutes     int  `gorm:"default:0" json:"code_expiration_minutes"`

	CreatedByID *uuid.UUID `gorm:"type:uuid" json:"created_by_id,omitempty"`
	UpdatedByID *uuid.UUID `gorm:"type:uuid" json:"updated_by_id,omitempty"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	CreatedBy    *User         `gorm:"foreignKey:CreatedByID" json:"created_by,omitempty"`
	UpdatedBy    *User         `gorm:"foreignKey:UpdatedByID" json:"updated_by,omitempty"`
}

func (Template) TableName() string {
	return "templates"
}

// WhatsAppFlow represents a WhatsApp interactive flow
type WhatsAppFlow struct {
	BaseModel
	OrganizationID  uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	WhatsAppAccount string     `gorm:"size:100;index;not null" json:"whatsapp_account"` // References WhatsAppAccount.Name
	MetaFlowID      string     `gorm:"size:100" json:"meta_flow_id"`
	Name            string     `gorm:"size:255;not null" json:"name"`
	Status          string     `gorm:"size:20;default:'DRAFT'" json:"status"` // DRAFT, PUBLISHED, DEPRECATED, BLOCKED
	Category        string     `gorm:"size:50" json:"category"`
	JSONVersion     string     `gorm:"size:10;default:'6.0'" json:"json_version"`
	FlowJSON        JSONB      `gorm:"type:jsonb" json:"flow_json"`
	Screens         JSONBArray `gorm:"type:jsonb;default:'[]'" json:"screens"`
	PreviewURL      string     `gorm:"type:text" json:"preview_url"`
	HasLocalChanges bool       `gorm:"default:true" json:"has_local_changes"` // True when local changes need to be synced to Meta

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
}

func (WhatsAppFlow) TableName() string {
	return "whatsapp_flows"
}

// Widget represents a customizable analytics widget on the dashboard
type Widget struct {
	BaseModel
	OrganizationID uuid.UUID  `gorm:"type:uuid;index;not null" json:"organization_id"`
	UserID         *uuid.UUID `gorm:"type:uuid;index" json:"user_id"` // Creator of the widget (nil for system defaults)
	Name           string     `gorm:"size:255;not null" json:"name"`
	Description    string     `gorm:"type:text" json:"description"`
	DataSource     string     `gorm:"size:50;not null" json:"data_source"` // messages, contacts, campaigns, transfers, sessions
	Metric         string     `gorm:"size:20;not null" json:"metric"`      // count, sum, avg
	Field          string     `gorm:"size:100" json:"field"`               // Field for sum/avg (e.g., resolution_time)
	Filters        JSONBArray `gorm:"type:jsonb;default:'[]'" json:"filters"`
	DisplayType    string     `gorm:"size:20;default:'number'" json:"display_type"` // number, percentage, chart
	ChartType      string     `gorm:"size:20" json:"chart_type"`                    // line, bar, pie (when display_type is chart)
	GroupByField   string     `gorm:"size:100" json:"group_by_field"`               // Field to group by (e.g., status, direction)
	ShowChange     bool       `gorm:"default:true" json:"show_change"`              // Show % change vs previous period
	Color          string     `gorm:"size:20" json:"color"`                         // Widget color theme
	Size           string     `gorm:"size:10;default:'small'" json:"size"`          // small, medium, large
	DisplayOrder   int        `gorm:"default:0" json:"display_order"`
	GridX          int        `gorm:"default:0" json:"grid_x"`
	GridY          int        `gorm:"default:0" json:"grid_y"`
	GridW          int        `gorm:"default:0" json:"grid_w"`
	GridH          int        `gorm:"default:0" json:"grid_h"`
	Config         JSONB      `gorm:"type:jsonb;default:'{}'" json:"config"`
	IsShared       bool       `gorm:"default:false" json:"is_shared"`  // Visible to entire org or just creator
	IsDefault      bool       `gorm:"default:false" json:"is_default"` // System default widget

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
	User         *User         `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

func (Widget) TableName() string {
	return "widgets"
}

// WidgetFilter represents a filter condition for a dashboard widget
type WidgetFilter struct {
	Field    string `json:"field"`    // status, direction, type, etc.
	Operator string `json:"operator"` // equals, not_equals, contains, gt, lt, gte, lte
	Value    string `json:"value"`
}

// AuditLog represents a record-level audit trail entry
type AuditLog struct {
	ID             uuid.UUID   `gorm:"type:uuid;primary_key;default:gen_random_uuid()" json:"id"`
	OrganizationID uuid.UUID   `gorm:"type:uuid;index;not null" json:"organization_id"`
	ResourceType   string      `gorm:"size:50;not null;index:idx_audit_resource" json:"resource_type"`
	ResourceID     uuid.UUID   `gorm:"type:uuid;not null;index:idx_audit_resource" json:"resource_id"`
	UserID         uuid.UUID   `gorm:"type:uuid;not null" json:"user_id"`
	UserName       string      `gorm:"size:255;not null" json:"user_name"`
	Action         AuditAction `gorm:"size:20;not null" json:"action"`
	Changes        JSONBArray  `gorm:"type:jsonb;default:'[]'" json:"changes"`
	CreatedAt      time.Time   `gorm:"autoCreateTime;index:idx_audit_resource" json:"created_at"`
}

func (AuditLog) TableName() string {
	return "audit_logs"
}
