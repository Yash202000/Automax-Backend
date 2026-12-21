package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Feedback dispatch statuses.
const (
	FeedbackDispatchPending = "pending"
	FeedbackDispatchSent    = "sent"
	FeedbackDispatchSkipped = "skipped" // citizen already replied, or the action was inactive
	FeedbackDispatchFailed  = "failed"
)

// FeedbackDispatch is one scheduled send of a feedback request, created from the actions
// configured in Admin > Feedback when an incident is final-closed. A row is a snapshot of one
// action: first-group actions are due immediately, fallback actions after their wait.
type FeedbackDispatch struct {
	ID         uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`
	IncidentID uuid.UUID `gorm:"type:uuid;index;not null" json:"incident_id"`
	FeedbackID uuid.UUID `gorm:"type:uuid;not null" json:"feedback_id"` // IncidentPublicFeedback the link points to

	Channel             string `gorm:"size:20;not null" json:"channel"` // sms | email | whatsapp
	TemplateCode        string `gorm:"size:100" json:"template_code"`
	IntegrationScriptID string `gorm:"size:50" json:"integration_script_id"`
	FieldMappings       string `gorm:"type:text" json:"field_mappings"`
	IsFallback          bool   `json:"is_fallback"`

	ScheduledAt time.Time  `gorm:"not null;index" json:"scheduled_at"`
	Status      string     `gorm:"size:20;not null;default:pending;index" json:"status"`
	Log         string     `gorm:"type:text" json:"log"`
	ProcessedAt *time.Time `json:"processed_at"`

	CreatedAt time.Time      `json:"created_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (d *FeedbackDispatch) BeforeCreate(tx *gorm.DB) error {
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	return nil
}
