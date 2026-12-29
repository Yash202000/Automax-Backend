package models

import (
	"regexp"
	"strings"
	"time"

	"github.com/automax/backend/pkg/constants"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Nazaha-only models and helpers.

const (
	GenderMale   = "male"
	GenderFemale = "female"

	// AuthorityCategoryCode is the lookup list of concerned authorities.
	AuthorityCategoryCode = "AUTHORITY"

	// NationalityCategoryCode is the lookup list of nationalities.
	NationalityCategoryCode = "NATIONALITY"

	// PermissionRevealReporter lets a user see the details of an uncooperative reporter.
	PermissionRevealReporter = "incidents:reveal-reporter"

	// ActionLogModuleReporterReveal is the action-log module for reveals.
	ActionLogModuleReporterReveal = "reporter_reveal"
)

// Transition codes behind the report's workflow milestones (compared trimmed and
// lowercase). Add a code here when a new transition should count.
var (
	// NazahaRegisterTransitionCodes: "Registered By/At" (Draft -> New).
	NazahaRegisterTransitionCodes = []string{
		"register_incident",
	}
	// NazahaAssignForReviewTransitionCodes: "Assigned for Review By/At".
	NazahaAssignForReviewTransitionCodes = []string{
		"assign_to_group_leader",
		"assign_to_supervising_officer",
	}
	// NazahaSubmitTo980TransitionCodes: "Submitted to 980 Inbox By/At".
	NazahaSubmitTo980TransitionCodes = []string{
		"direct_submission_to_980",
		"group_leader_review_submit",
		"supervising_officer_review_submit",
	}
)

// NazahaWorkflowFields are the workflow fields checked for Nazaha. "reporter_phone"
// is the caller number; the reporter's mobile is "reporter_mobile".
var NazahaWorkflowFields = []string{
	"reporter_phone", "previous_report_ids", "linked_incident_number", "concerned_authority_id",
	"reporter_mobile", "reporter_nationality", "reporter_national_id", "reporter_address",
	"reporter_gender", "content", "notes", "street", "additional_location_details",
	"reporter_work_address", "reporter_home_phone", "report_region", "report_city", "report_address",
}

// NazahaFieldErrorKey returns the request field an error for a workflow field goes on.
func NazahaFieldErrorKey(field string) string {
	switch field {
	case "reporter_phone":
		return "caller_number"
	case "reporter_mobile":
		return "reporter_phone"
	}
	return field
}

// NazahaFieldValue returns the value of a workflow field ("" when empty).
func (r *IncidentCreateRequest) NazahaFieldValue(field string) string {
	switch field {
	case "reporter_phone":
		return r.CallerNumber
	case "reporter_mobile":
		return r.ReporterPhone
	case "previous_report_ids":
		return strings.Join(r.PreviousReportIDs, ",")
	case "linked_incident_number":
		return r.LinkedIncidentNumber
	case "concerned_authority_id":
		return derefString(r.ConcernedAuthorityID)
	case "reporter_nationality":
		return derefString(r.ReporterNationalityID)
	case "reporter_national_id":
		return r.ReporterNationalID
	case "reporter_address":
		return r.ReporterAddress
	case "reporter_work_address":
		return r.ReporterWorkAddress
	case "reporter_home_phone":
		return r.ReporterHomePhone
	case "reporter_gender":
		return r.ReporterGender
	case "content":
		return r.Content
	case "notes":
		return r.Notes
	case "street":
		return r.Street
	case "additional_location_details":
		return r.AdditionalLocationDetails
	case "report_region":
		return r.ReportRegion
	case "report_city":
		return r.ReportCity
	case "report_address":
		return r.ReportAddress
	}
	return ""
}

// TrimNazahaFields trims the Nazaha and reporter text fields.
func (r *IncidentCreateRequest) TrimNazahaFields() {
	for _, f := range []*string{
		&r.CallerNumber, &r.LinkedIncidentNumber, &r.ReporterName, &r.ReporterNationalID,
		&r.ReporterPhone, &r.ReporterAddress, &r.ReporterWorkAddress, &r.ReporterHomePhone, &r.ReporterEmail, &r.ReporterGender,
		&r.Content, &r.Notes, &r.City, &r.Street, &r.AdditionalLocationDetails, &r.Description, &r.Comment,
		&r.ReportRegion, &r.ReportCity, &r.ReportAddress,
	} {
		*f = strings.TrimSpace(*f)
	}
	for _, p := range []**string{&r.ConcernedAuthorityID, &r.ReporterNationalityID} {
		if *p != nil {
			if v := strings.TrimSpace(**p); v != "" {
				*p = &v
			} else {
				*p = nil
			}
		}
	}
	r.ReporterGender = strings.ToLower(r.ReporterGender)
}

// ClearNazahaFields empties the Nazaha fields (used for other clients).
func (r *IncidentCreateRequest) ClearNazahaFields() {
	r.CallerNumber, r.LinkedIncidentNumber, r.Content, r.Notes, r.Street = "", "", "", "", ""
	r.AdditionalLocationDetails = ""
	r.ReportRegion, r.ReportCity, r.ReportAddress = "", "", ""
	r.ConcernedAuthorityID, r.ReporterNationalityID, r.LinkedIncidentID = nil, nil, nil
	r.PreviousReportIDs = nil
	r.ReporterNationalID, r.ReporterGender, r.ReporterAddress = "", "", ""
	r.ReporterWorkAddress, r.ReporterHomePhone = "", ""
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// IncidentPreviousReport links an incident to one of the caller's earlier incidents.
type IncidentPreviousReport struct {
	ID                 uuid.UUID `gorm:"type:uuid;primary_key" json:"id"`
	IncidentID         uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_incident_previous_report" json:"incident_id"`
	PreviousIncidentID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_incident_previous_report;index" json:"previous_incident_id"`
	CreatedAt          time.Time `json:"created_at"`
}

func (p *IncidentPreviousReport) BeforeCreate(tx *gorm.DB) error {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	return nil
}

// IncidentRef is a short reference to another incident.
type IncidentRef struct {
	ID             uuid.UUID `json:"id"`
	IncidentNumber string    `json:"incident_number"`
}

// CallerPreviousReport is one option of the previous reports dropdown.
type CallerPreviousReport struct {
	ID                   uuid.UUID `json:"id"`
	IncidentNumber       string    `json:"incident_number"`
	CreatedAt            time.Time `json:"created_at"`
	ClassificationName   string    `json:"classification_name"`
	ClassificationNameAr string    `json:"classification_name_ar"`
	StatusName           string    `json:"status_name"`
	StatusNameAr         string    `json:"status_name_ar"`
}

// ReporterDetailsResponse is returned by the reveal endpoint.
type ReporterDetailsResponse struct {
	ReporterName        string               `json:"reporter_name"`
	ReporterPhone       string               `json:"reporter_phone"`
	ReporterEmail       string               `json:"reporter_email"`
	ReporterNationalID  string               `json:"reporter_national_id"`
	ReporterNationality *LookupValueResponse `json:"reporter_nationality,omitempty"`
	ReporterGender      string               `json:"reporter_gender"`
	ReporterAddress     string               `json:"reporter_address"`
	ReporterWorkAddress string               `json:"reporter_work_address"`
	ReporterHomePhone   string               `json:"reporter_home_phone"`
}

// ToReporterDetailsResponse returns the reporter details from the contact,
// leaving out generated emails and placeholder national IDs.
func ToReporterDetailsResponse(i *Incident) ReporterDetailsResponse {
	u := i.Reporter
	if u == nil {
		return ReporterDetailsResponse{}
	}
	resp := ReporterDetailsResponse{
		ReporterName:        strings.Join(strings.Fields(u.FirstName+" "+u.MiddleName+" "+u.LastName), " "),
		ReporterPhone:       u.Phone,
		ReporterGender:      u.Gender,
		ReporterAddress:     u.Address,
		ReporterWorkAddress: u.WorkAddress,
		ReporterHomePhone:   u.HomePhone,
	}
	if u.Nationality != nil {
		nationality := ToLookupValueResponse(u.Nationality)
		resp.ReporterNationality = &nationality
	}
	if !strings.HasSuffix(strings.ToLower(u.Email), "@"+constants.APP.DOMAIN) {
		resp.ReporterEmail = u.Email
	}
	if nationalIDPattern.MatchString(u.NationalID) {
		resp.ReporterNationalID = u.NationalID
	}
	return resp
}

// nationalIDPattern matches a real national ID (10 digits, 1 = citizen, 2 = resident).
var nationalIDPattern = regexp.MustCompile(`^[12][0-9]{9}$`)

// hideReporterOfUncooperative is turned on at startup for Nazaha only.
var hideReporterOfUncooperative bool

// SetHideUncooperativeReporter turns hiding of uncooperative reporters on or off.
func SetHideUncooperativeReporter(on bool) {
	hideReporterOfUncooperative = on
}

// IsReporterHidden reports whether reporter details must be hidden for this status.
func IsReporterHidden(cooperationStatus string) bool {
	return hideReporterOfUncooperative && cooperationStatus == CooperationStatusUncooperative
}

// HideReporter removes the reporter details from an incident.
func HideReporter(i *Incident) {
	i.ReporterName = ""
	i.ReporterPhone = ""
	i.ReporterEmail = ""
	i.Reporter = nil
}

func hideUncooperativeReporter(resp *IncidentResponse) {
	if !IsReporterHidden(resp.CooperationStatus) {
		return
	}
	resp.ReporterName = ""
	resp.ReporterPhone = ""
	resp.ReporterEmail = ""
	resp.Reporter = nil
	resp.ReporterID = uuid.Nil
	resp.ReporterHidden = true
}

// HasReporterContact reports whether the reporter is a contact and not the
// operator who created the incident (older reports).
func HasReporterContact(i *Incident) bool {
	return i.ReporterID != nil && (i.CreatedByID == nil || *i.CreatedByID != *i.ReporterID)
}

// NazahaReportData is the incident data printed in the Nazaha incident report.
type NazahaReportData struct {
	ID                        uuid.UUID  `db:"id"`
	IncidentNumber            string     `db:"incident_number"`
	Title                     string     `db:"title"`
	Source                    string     `db:"source"`
	RecordType                string     `db:"record_type"`
	CreatedAt                 time.Time  `db:"created_at"`
	SLABreached               bool       `db:"sla_breached"`
	StatusName                string     `db:"status_name"`
	StatusNameAr              string     `db:"status_name_ar"`
	StatusColor               string     `db:"status_color"`
	ClassificationID          *uuid.UUID `db:"classification_id"`
	LocationID                *uuid.UUID `db:"location_id"`
	Latitude                  *float64   `db:"latitude"`
	Longitude                 *float64   `db:"longitude"`
	CallerNumber              string     `db:"caller_number"`
	Content                   string     `db:"content"`
	Notes                     string     `db:"notes"`
	Street                    string     `db:"street"` // printed as the reporter's Region
	AdditionalLocationDetails string     `db:"additional_location_details"`
	ReportRegion              string     `db:"report_region"`
	ReportCity                string     `db:"report_city"`
	ReportAddress             string     `db:"report_address"`
	PriorityLabel             string     `db:"priority_label"`
	PriorityLabelAr           string     `db:"priority_label_ar"`
	PriorityName              string     `db:"priority_name"`
	PriorityNameAr            string     `db:"priority_name_ar"`
	PriorityColor             string     `db:"priority_color"`
	CooperationStatus         string     `db:"cooperation_status"`
	ReporterID                *uuid.UUID `db:"reporter_id"`
	CreatedByID               *uuid.UUID `db:"created_by_id"`
	LinkedIncidentNumber      string     `db:"linked_incident_number"`
	AuthorityName             string     `db:"authority_name"`
	AuthorityNameAr           string     `db:"authority_name_ar"`
	CreatedByName             string     `db:"created_by_name"`
	AssigneesName             string     `db:"assignees_name"`
	RegisteredByName          string     `db:"registered_by_name"`
	RegisteredAt              *time.Time `db:"registered_at"`
	AssignedByName            string     `db:"assigned_by_name"`
	AssignedAt                *time.Time `db:"assigned_at"`
	SubmittedByName           string     `db:"submitted_by_name"`
	SubmittedAt               *time.Time `db:"submitted_at"`
}

// NazahaReportResponse is the Nazaha incident report as JSON (format=json): the
// data the PDF prints, with values in the requested language.
type NazahaReportResponse struct {
	ID                  uuid.UUID                        `json:"id"`
	IncidentNumber      string                           `json:"incident_number"`
	ReportDate          time.Time                        `json:"report_date"`
	PreviousReports     []string                         `json:"previous_reports"`
	LinkedReport        string                           `json:"linked_report"`
	Title               string                           `json:"title"`
	Source              string                           `json:"source"`
	RecordType          string                           `json:"record_type"`
	CallerNumber        string                           `json:"caller_number"`
	Classification      string                           `json:"classification"`
	ProcessingBranch    string                           `json:"processing_branch"`
	PriorityLabel       string                           `json:"priority_label"`
	Priority            string                           `json:"priority"`
	PriorityColor       string                           `json:"priority_color"`
	ConcernedAuthority  string                           `json:"concerned_authority"`
	CooperationStatus   string                           `json:"cooperation_status"`
	ReporterHidden      bool                             `json:"reporter_hidden"`
	Reporter            *ReporterDetailsResponse         `json:"reporter,omitempty"`
	Content             string                           `json:"content"`
	Notes               string                           `json:"notes"`
	ReporterLocation    NazahaReporterLocationResponse   `json:"reporter_location"`
	ReportLocation      NazahaReportLocationResponse     `json:"report_location"`
	Status              string                           `json:"status"`
	StatusColor         string                           `json:"status_color"`
	SLABreached         bool                             `json:"sla_breached"`
	CreatedBy           string                           `json:"created_by"`
	AssignedTo          []string                         `json:"assigned_to"`
	RegisteredBy        string                           `json:"registered_by"`
	RegisteredAt        *time.Time                       `json:"registered_at"`
	AssignedForReviewBy string                           `json:"assigned_for_review_by"`
	AssignedForReviewAt *time.Time                       `json:"assigned_for_review_at"`
	SubmittedTo980By    string                           `json:"submitted_to_980_by"`
	SubmittedTo980At    *time.Time                       `json:"submitted_to_980_at"`
	Attachments         []NazahaReportAttachmentResponse `json:"attachments"`
	Revisions           []NazahaReportRevisionResponse   `json:"revisions"`
}

// NazahaReporterLocationResponse is the report's Reporter Location section.
type NazahaReporterLocationResponse struct {
	Region                    string   `json:"region"`
	AdditionalLocationDetails string   `json:"additional_location_details"`
	Longitude                 *float64 `json:"longitude"`
	Latitude                  *float64 `json:"latitude"`
}

// NazahaReportLocationResponse is the report's Report Location section.
type NazahaReportLocationResponse struct {
	Region  string `json:"region"`
	City    string `json:"city"`
	Address string `json:"address"`
}

// NazahaReportAttachmentResponse is one attachment of the report.
type NazahaReportAttachmentResponse struct {
	Group      string    `json:"group"` // creation, closure or other
	FileName   string    `json:"file_name"`
	MimeType   string    `json:"mime_type"`
	FileSize   int64     `json:"file_size"`
	UploadedBy string    `json:"uploaded_by"`
	UploadedAt time.Time `json:"uploaded_at"`
	Deleted    bool      `json:"deleted"`
}

// NazahaReportRevisionResponse is one revision of the report's Revision History.
type NazahaReportRevisionResponse struct {
	Date        time.Time                            `json:"date"`
	PerformedBy string                               `json:"performed_by"`
	Action      string                               `json:"action"`
	Description string                               `json:"description"`
	Changes     []NazahaReportRevisionChangeResponse `json:"changes"`
}

// NazahaReportRevisionChangeResponse is one field change of a revision.
type NazahaReportRevisionChangeResponse struct {
	Field    string  `json:"field"`
	OldValue *string `json:"old_value"`
	NewValue *string `json:"new_value"`
}
