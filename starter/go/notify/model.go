// Package notify is a copy-and-modify push notification module: FCM device tokens, direct and
// multicast sending, an inbox/outbox table with a dispatcher, a rule scheduler, and the PWA
// install-instructions CMS. It is project-agnostic: the only things it needs from the host app
// are a *gorm.DB, a way to read the signed-in user's id, and (optionally) an admin middleware.
package notify

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Notification statuses.
const (
	StatusPending    = "PENDING"
	StatusProcessing = "PROCESSING"
	StatusSent       = "SENT"
	StatusSkipped    = "SKIPPED" // nobody to deliver to (no device) and no fallback handled it
	StatusFailed     = "FAILED"  // gave up after MaxAttempts
)

// PushToken is one browser or installed PWA (one FCM registration token) of a user.
type PushToken struct {
	ID         uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	UserID     uuid.UUID `gorm:"type:uuid;index;not null" json:"user_id"`
	Token      string    `gorm:"uniqueIndex;not null" json:"-"`
	DeviceType string    `gorm:"not null;default:web" json:"device_type"`
	UserAgent  *string   `json:"user_agent,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (PushToken) TableName() string { return "push_tokens" }

// JSONMap is a jsonb column holding string values (FCM data payloads can only carry strings).
type JSONMap map[string]string

func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func (m *JSONMap) Scan(src any) error {
	var raw []byte
	switch v := src.(type) {
	case nil:
		*m = JSONMap{}
		return nil
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New("notify: unsupported jsonb source")
	}
	return json.Unmarshal(raw, m)
}

// Notification is both the user's in-app inbox entry and the dispatcher's outbox row.
type Notification struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey" json:"id"`
	UserID    uuid.UUID  `gorm:"type:uuid;index;not null" json:"user_id"`
	Category  string     `json:"category"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	URL       string     `gorm:"column:url" json:"url"`
	Tag       string     `json:"tag"`
	Data      JSONMap    `gorm:"type:jsonb" json:"data"`
	DedupeKey *string    `json:"-"`
	Status    string     `json:"status"`
	SendAfter time.Time  `json:"send_after"`
	Attempts  int        `json:"-"`
	LastError *string    `json:"-"`
	LockedAt  *time.Time `json:"-"`
	SentAt    *time.Time `json:"sent_at,omitempty"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (Notification) TableName() string { return "notifications" }

// PwaInstruction is one step of the "how to install this app" guide for a platform.
type PwaInstruction struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	Platform    string    `json:"platform"`
	StepNumber  int       `json:"step_number"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	ImageURL    *string   `json:"image_url"`
	IsActive    bool      `json:"is_active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (PwaInstruction) TableName() string { return "pwa_instructions" }

// Message is what the service worker shows. URL is opened when it is tapped; a later message with the
// same Tag replaces the earlier one on the device instead of stacking.
type Message struct {
	Title string
	Body  string
	URL   string
	Tag   string
	Icon  string // optional absolute or site-relative URL
	Badge string // optional (Android status-bar glyph)
	// Data is extra string key/values delivered with the push. Keys "title", "body", "url", "tag", "icon"
	// are overwritten by the fields above; FCM reserves "from", "message_type" and keys starting with
	// "google" or "gcm".
	Data map[string]string
	// TTLSeconds is how long FCM keeps the message for an offline device. 0 uses Config.DefaultTTLSeconds.
	TTLSeconds int
}

// Outcome is what happened to one device in a send.
type Outcome struct {
	Token     string // full token: for internal use only, never log or return it
	MessageID string // FCM message id when it was accepted
	Err       string // empty when accepted
	Pruned    bool   // FCM said the token is dead and it was deleted
}

// SendResult says how a batch went.
type SendResult struct {
	Success  int
	Failure  int
	Pruned   int // tokens FCM reported as no longer registered, deleted from push_tokens
	Outcomes []Outcome
}

// NotificationPref is a user's choice for one category. A missing row means push is enabled.
type NotificationPref struct {
	UserID      uuid.UUID `gorm:"type:uuid;primaryKey" json:"-"`
	Category    string    `gorm:"primaryKey" json:"category"`
	PushEnabled bool      `json:"push_enabled"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (NotificationPref) TableName() string { return "notification_prefs" }

// Delivery is one device attempt for one notification (a debugging log).
type Delivery struct {
	ID             uuid.UUID `gorm:"type:uuid;primaryKey"`
	NotificationID uuid.UUID `gorm:"type:uuid"`
	TokenPrefix    string
	Status         string
	MessageID      *string
	Error          *string
	CreatedAt      time.Time
}

func (Delivery) TableName() string { return "notification_deliveries" }
