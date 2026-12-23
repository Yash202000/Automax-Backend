package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Values of Incident.SatisfactionFlag.
const (
	SatisfactionPending       = "pending"
	SatisfactionSatisfied     = "satisfied"
	SatisfactionNotSatisfied  = "not_satisfied"
	SatisfactionAutoSatisfied = "auto_satisfied"
)

// Values of IncidentSatisfactionAttempt.Status.
const (
	AttemptPendingSend  = "pending_send" // waiting for the chatbot to accept the message
	AttemptNotSent      = "not_sent"
	AttemptPending      = "pending" // sent, waiting for the citizen's reply
	AttemptSatisfied    = "satisfied"
	AttemptNotSatisfied = "not_satisfied"
	AttemptTimedOut     = "timed_out"
	AttemptCancelled    = "cancelled"
)

// Defaults for a satisfaction-enabled transition trigger.
const (
	DefaultSatisfactionTimerValue  = 24
	DefaultSatisfactionTimerUnit   = "hours"
	DefaultSatisfactionMaxAttempts = 4
)

// IncidentSatisfactionAttempt is one evaluation message sent to the citizen.
type IncidentSatisfactionAttempt struct {
	ID         uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`
	IncidentID uuid.UUID `gorm:"type:uuid;not null;index;uniqueIndex:idx_satisfaction_open_attempt,where:status = 'pending' OR status = 'pending_send'" json:"incident_id"`
	// TriggerID is the WorkflowTransitionTrigger holding the script and the rules.
	TriggerID uuid.UUID `gorm:"type:uuid;not null" json:"trigger_id"`
	// StateID is the state the incident waits in for this attempt.
	StateID   uuid.UUID `gorm:"type:uuid;not null" json:"state_id"`
	AttemptNo int       `gorm:"not null" json:"attempt_no"`
	Status    string    `gorm:"size:20;not null;index" json:"status"`
	Reason    string    `gorm:"type:text" json:"reason"`

	SentAt      *time.Time `json:"sent_at"`
	ExpiresAt   *time.Time `gorm:"index" json:"expires_at"`
	RespondedAt *time.Time `json:"responded_at"`
	RetryCount  int        `gorm:"default:0" json:"retry_count"`
	NextRetryAt *time.Time `json:"next_retry_at"`

	ExecutionLogID *uuid.UUID `gorm:"type:uuid" json:"execution_log_id"`
	FeedbackID     *uuid.UUID `gorm:"type:uuid" json:"feedback_id"`
	// InitiatedByID is the user who started the cycle; automatic moves are recorded against them.
	InitiatedByID uuid.UUID `gorm:"type:uuid;not null" json:"initiated_by_id"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (a *IncidentSatisfactionAttempt) BeforeCreate(tx *gorm.DB) error {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return nil
}

// EvaluationReplyResponse is the saved reply and what it did to the incident.
type EvaluationReplyResponse struct {
	IncidentFeedbackResponse
	Satisfied        bool                  `json:"satisfied"`
	SatisfactionFlag string                `json:"satisfaction_flag,omitempty"`
	CurrentState     *EvaluationReplyState `json:"current_state,omitempty"`
}

type EvaluationReplyState struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	NameAr string    `json:"name_ar"`
}

// SatisfactionTimer converts the trigger's timer into a duration.
func (t *WorkflowTransitionTrigger) SatisfactionTimer() time.Duration {
	value := t.TimerValue
	if value <= 0 {
		value = DefaultSatisfactionTimerValue
	}
	switch t.TimerUnit {
	case "minutes":
		return time.Duration(value) * time.Minute
	case "days":
		return time.Duration(value) * 24 * time.Hour
	default:
		return time.Duration(value) * time.Hour
	}
}

// SatisfactionEvent is what ended an attempt.
type SatisfactionEvent int

const (
	EventSatisfied SatisfactionEvent = iota
	EventNotSatisfied
	EventTimeout
)

// SatisfactionOutcome is what must happen to the incident after an attempt ends.
type SatisfactionOutcome struct {
	Flag          string
	TargetStateID *uuid.UUID // nil: leave the state unchanged
	Resend        bool
}

// SatisfactionOutcomeFor applies the trigger's rules to the event that ended attempt attemptNo.
func (t *WorkflowTransitionTrigger) SatisfactionOutcomeFor(event SatisfactionEvent, attemptNo int) SatisfactionOutcome {
	switch event {
	case EventSatisfied:
		return SatisfactionOutcome{Flag: SatisfactionSatisfied, TargetStateID: t.FinalStateID}
	case EventNotSatisfied:
		maxAttempts := t.MaxAttempts
		if maxAttempts <= 0 {
			maxAttempts = DefaultSatisfactionMaxAttempts
		}
		if attemptNo >= maxAttempts {
			return SatisfactionOutcome{Flag: SatisfactionNotSatisfied, TargetStateID: t.FinalStateID}
		}
		return SatisfactionOutcome{Flag: SatisfactionNotSatisfied, TargetStateID: t.NotSatisfiedStateID, Resend: true}
	default:
		out := SatisfactionOutcome{Flag: t.DefaultFlag}
		if out.Flag == "" {
			out.Flag = SatisfactionAutoSatisfied
		}
		if t.AutoComplete {
			out.TargetStateID = t.FinalStateID
		}
		return out
	}
}
