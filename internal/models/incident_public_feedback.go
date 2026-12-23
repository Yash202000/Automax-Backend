package models

import (
	"time"

	"github.com/google/uuid"
)

// IncidentPublicFeedback is the in-memory view of a two-phase public feedback record:
// created by staff (Phase 1), submitted by the public via a signed URL (Phase 2).
// It is NOT a table: rows live in incident_feedbacks with record_type = "public"
// (see ToFeedbackRow / IncidentPublicFeedbackFromRow).
type IncidentPublicFeedback struct {
	ID         uuid.UUID
	IncidentID uuid.UUID

	MobileNo  string
	Satisfied *bool   // nil until Phase 2
	Comment   *string // nil until Phase 2

	Source string // sms, email, web
	Meta   string // optional JSON blob

	ReporterID *uuid.UUID
	CreatedBy  uuid.UUID

	// Set when a "not satisfied" submission auto-creates a complaint.
	ComplaintID *uuid.UUID

	CreatedAt   time.Time
	SubmittedAt *time.Time // nil until Phase 2
	UpdatedAt   time.Time
}

// ToFeedbackRow converts the public view into its incident_feedbacks row.
func (f *IncidentPublicFeedback) ToFeedbackRow() *IncidentFeedback {
	comment := ""
	if f.Comment != nil {
		comment = *f.Comment
	}
	return &IncidentFeedback{
		ID:          f.ID,
		IncidentID:  f.IncidentID,
		Comment:     comment,
		CreatedByID: f.CreatedBy,
		RecordType:  FeedbackRecordPublic,
		Data: &IncidentFeedbackData{
			MobileNo:    f.MobileNo,
			Source:      f.Source,
			Satisfied:   f.Satisfied,
			SubmittedAt: f.SubmittedAt,
			Meta:        f.Meta,
			ReporterID:  f.ReporterID,
			ComplaintID: f.ComplaintID,
		},
		CreatedAt: f.CreatedAt,
	}
}

// IncidentPublicFeedbackFromRow converts an incident_feedbacks row into the public view.
func IncidentPublicFeedbackFromRow(r *IncidentFeedback) *IncidentPublicFeedback {
	d := r.Data
	if d == nil {
		d = &IncidentFeedbackData{}
	}
	f := &IncidentPublicFeedback{
		ID:          r.ID,
		IncidentID:  r.IncidentID,
		MobileNo:    d.MobileNo,
		Satisfied:   d.Satisfied,
		Source:      d.Source,
		Meta:        d.Meta,
		ReporterID:  d.ReporterID,
		CreatedBy:   r.CreatedByID,
		ComplaintID: d.ComplaintID,
		CreatedAt:   r.CreatedAt,
		SubmittedAt: d.SubmittedAt,
		UpdatedAt:   r.CreatedAt,
	}
	if d.SubmittedAt != nil {
		f.UpdatedAt = *d.SubmittedAt
		if r.Comment != "" {
			c := r.Comment
			f.Comment = &c
		}
	}
	return f
}

// ── DTOs ─────────────────────────────────────────────────────────────────────

type IncidentPublicFeedbackCreateRequest struct {
	MobileNo   string     `json:"mobile_no"   validate:"required,max=50"`
	Source     string     `json:"source"      validate:"required,oneof=sms email web"`
	Meta       string     `json:"meta"`
	ReporterID *uuid.UUID `json:"reporter_id"`
	// Message is the SMS body to send. If empty a default message with the feedback link is used.
	Message string `json:"message"`
}

type IncidentPublicFeedbackSubmitRequest struct {
	Satisfied bool   `json:"satisfied"`
	Comment   string `json:"comment"`
}

type IncidentPublicFeedbackResponse struct {
	ID          uuid.UUID  `json:"id"`
	IncidentID  uuid.UUID  `json:"incident_id"`
	MobileNo    string     `json:"mobile_no"`
	Satisfied   *bool      `json:"satisfied"`
	Comment     *string    `json:"comment"`
	Source      string     `json:"source"`
	Meta        string     `json:"meta"`
	ReporterID  *uuid.UUID `json:"reporter_id"`
	CreatedBy   uuid.UUID  `json:"created_by"`
	ComplaintID *uuid.UUID `json:"complaint_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	SubmittedAt *time.Time `json:"submitted_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	// SignedToken is only populated in the Phase 1 create response.
	SignedToken string `json:"signed_token,omitempty"`
	// ComplaintNumber is populated in the Submit response when satisfied=false.
	ComplaintNumber string `json:"complaint_number,omitempty"`
	// ComplaintError is populated when complaint creation failed (non-fatal).
	ComplaintError string `json:"complaint_error,omitempty"`
}

// IncidentPublicFeedbackInitResponse is returned by the Init endpoint.
// The frontend uses SignedToken to call the Submit endpoint.
type IncidentPublicFeedbackInitResponse struct {
	FeedbackID  uuid.UUID `json:"feedback_id"`
	SignedToken string    `json:"signed_token"`
}

func ToIncidentPublicFeedbackResponse(f *IncidentPublicFeedback) IncidentPublicFeedbackResponse {
	return IncidentPublicFeedbackResponse{
		ID:          f.ID,
		IncidentID:  f.IncidentID,
		MobileNo:    f.MobileNo,
		Satisfied:   f.Satisfied,
		Comment:     f.Comment,
		Source:      f.Source,
		Meta:        f.Meta,
		ReporterID:  f.ReporterID,
		CreatedBy:   f.CreatedBy,
		ComplaintID: f.ComplaintID,
		CreatedAt:   f.CreatedAt,
		SubmittedAt: f.SubmittedAt,
		UpdatedAt:   f.UpdatedAt,
	}
}

func ToIncidentPublicFeedbackResponseList(items []IncidentPublicFeedback) []IncidentPublicFeedbackResponse {
	result := make([]IncidentPublicFeedbackResponse, len(items))
	for i := range items {
		result[i] = ToIncidentPublicFeedbackResponse(&items[i])
	}
	return result
}
