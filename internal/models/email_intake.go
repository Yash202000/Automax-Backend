package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// EmailIntakeLink ties a Cintrix email to its draft and incident.
type EmailIntakeLink struct {
	ID uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`

	ConversationID int64  `gorm:"not null;uniqueIndex:idx_email_intake_conversation" json:"conversation_id"`
	EmRef          string `gorm:"size:50" json:"em_ref"`

	// No FK: publishing deletes the draft but keeps the link.
	DraftID     uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_email_intake_draft" json:"draft_id"`
	DraftNumber string    `gorm:"size:20;not null" json:"draft_number"`

	IncidentID     *uuid.UUID `gorm:"type:uuid;index" json:"incident_id"`
	IncidentNumber string     `gorm:"size:50" json:"incident_number"`

	CreatedBy uuid.UUID `gorm:"type:uuid;not null" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (l *EmailIntakeLink) BeforeCreate(tx *gorm.DB) error {
	if l.ID == uuid.Nil {
		l.ID = uuid.New()
	}
	return nil
}

type EmailIntakeLinkInfo struct {
	DraftID        *uuid.UUID `json:"draft_id"` // null once published
	DraftNumber    string     `json:"draft_number"`
	IncidentID     *uuid.UUID `json:"incident_id"`
	IncidentNumber string     `json:"incident_number"`
	CanOpenDraft   bool       `json:"can_open_draft"`
}

type EmailIntakeCloseRequest struct {
	Outcome    string `json:"outcome" validate:"required,oneof=converted rejected not_relevant"`
	ReasonCode string `json:"reason_code" validate:"required_if=Outcome rejected,omitempty,max=100"`
	RelatedTo  *int64 `json:"related_to" validate:"omitempty,min=1"`
}
