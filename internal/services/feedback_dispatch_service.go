package services

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/repository"
	pkgutils "github.com/automax/backend/pkg/utils"
	"github.com/google/uuid"
)

// GetFeedbackTokenDuration returns the feedback link TTL from SMS_FEEDBACK_TOKEN_EXPIRY_MINUTES,
// defaulting to 1440 minutes (24 hours) if unset or invalid.
func GetFeedbackTokenDuration() time.Duration {
	minutes := 1440
	if v := os.Getenv("SMS_FEEDBACK_TOKEN_EXPIRY_MINUTES"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			minutes = parsed
		}
	}
	return time.Duration(minutes) * time.Minute
}

// FeedbackDispatcher is what the incident service calls when an incident is final-closed.
type FeedbackDispatcher interface {
	Schedule(ctx context.Context, incident *models.Incident, feedbackID uuid.UUID)
}

// FeedbackDispatchService sends feedback requests exactly as configured in Admin > Feedback.
//
//	Schedule:   one row per configured action (capped by max attempts). Actions without a wait go
//	            out now; fallback actions go out after their wait in minutes.
//	ProcessDue: sends every due row, unless the citizen has already replied. Run on each SLA tick.
type FeedbackDispatchService struct {
	settings     *FeedbackSettingsService
	repo         repository.FeedbackDispatchRepository
	incidents    repository.IncidentRepository
	feedbacks    repository.IncidentPublicFeedbackRepository
	scripts      repository.IntegrationRepository
	executor     IntegrationExecutor
	notification *NotificationService
}

func NewFeedbackDispatchService(
	settings *FeedbackSettingsService,
	repo repository.FeedbackDispatchRepository,
	incidents repository.IncidentRepository,
	feedbacks repository.IncidentPublicFeedbackRepository,
	scripts repository.IntegrationRepository,
	executor IntegrationExecutor,
	notification *NotificationService,
) *FeedbackDispatchService {
	return &FeedbackDispatchService{settings, repo, incidents, feedbacks, scripts, executor, notification}
}

func (s *FeedbackDispatchService) Schedule(ctx context.Context, incident *models.Incident, feedbackID uuid.UUID) {
	cfg := s.settings.Get()
	if !cfg.RequestsEnabled {
		return
	}
	now := time.Now()
	var rows []models.FeedbackDispatch
	for _, a := range cfg.AutomationActions {
		if cfg.MaxTriggers > 0 && len(rows) >= cfg.MaxTriggers {
			break
		}
		if a.Channel == EvalChannelWhatsApp && !classificationAllowed(incident, a.ClassificationIDs) {
			continue
		}
		due := now
		if a.IsFallback && a.DelayMinutes != nil {
			due = now.Add(time.Duration(*a.DelayMinutes) * time.Minute)
		}
		rows = append(rows, models.FeedbackDispatch{
			IncidentID: incident.ID, FeedbackID: feedbackID, Channel: a.Channel,
			TemplateCode: a.TemplateCode, IntegrationScriptID: a.IntegrationScriptID,
			FieldMappings: a.FieldMappings, IsFallback: a.IsFallback, ScheduledAt: due,
		})
	}
	if err := s.repo.CreateBatch(ctx, rows); err != nil {
		log.Printf("[FeedbackDispatch] incident=%s — failed to schedule: %v", incident.IncidentNumber, err)
		return
	}
	log.Printf("[FeedbackDispatch] incident=%s — %d send(s) scheduled", incident.IncidentNumber, len(rows))
	go func() { _ = s.ProcessDue(context.Background()) }() // send the immediate ones now
}

func (s *FeedbackDispatchService) ProcessDue(ctx context.Context) error {
	rows, err := s.repo.FindDue(ctx)
	if err != nil {
		return fmt.Errorf("[FeedbackDispatch] load due rows: %w", err)
	}
	for i := range rows {
		s.process(ctx, &rows[i])
	}
	return nil
}

func (s *FeedbackDispatchService) process(ctx context.Context, d *models.FeedbackDispatch) {
	status, msg := s.send(ctx, d)
	now := time.Now()
	d.Status, d.Log, d.ProcessedAt = status, msg, &now
	log.Printf("[FeedbackDispatch] incident=%s channel=%s — %s: %s", d.IncidentID, d.Channel, status, msg)
	if err := s.repo.Update(ctx, d); err != nil {
		log.Printf("[FeedbackDispatch] failed to save row %s: %v", d.ID, err)
	}
}

func (s *FeedbackDispatchService) send(ctx context.Context, d *models.FeedbackDispatch) (status, msg string) {
	// Stop as soon as the citizen has replied on any channel.
	if fb, err := s.feedbacks.FindByID(ctx, d.FeedbackID); err == nil && fb.SubmittedAt != nil {
		return models.FeedbackDispatchSkipped, "citizen already replied"
	}
	if done, _ := s.incidents.HasWhatsAppFeedback(ctx, d.IncidentID); done {
		return models.FeedbackDispatchSkipped, "citizen already replied on WhatsApp"
	}
	incident, err := s.incidents.FindByIDWithRelations(ctx, d.IncidentID)
	if err != nil {
		return models.FeedbackDispatchFailed, fmt.Sprintf("load incident: %v", err)
	}
	// Complaint creation is read live from the configs store; recorded so the send is traceable.
	complaint := "disabled"
	if s.settings.Get().AutoComplaint {
		complaint = "enabled"
	}

	if d.Channel == EvalChannelWhatsApp {
		id, err := uuid.Parse(d.IntegrationScriptID)
		if err != nil {
			return models.FeedbackDispatchFailed, "no integration script configured"
		}
		script, err := s.scripts.FindScriptByID(ctx, id)
		if err != nil || !script.IsActive {
			return models.FeedbackDispatchSkipped, "integration script missing or inactive"
		}
		if res := s.executor.RunScriptForTest(ctx, script, incident, d.FieldMappings); res == nil || res.Status != "success" {
			return models.FeedbackDispatchFailed, "integration script did not succeed"
		}
		return models.FeedbackDispatchSent, "WhatsApp trigger sent (complaint creation " + complaint + ")"
	}

	to := incident.ReporterPhone
	if d.Channel == EvalChannelEmail {
		to = incident.ReporterEmail
	}
	if to == "" && incident.Reporter != nil {
		to = incident.Reporter.Phone
		if d.Channel == EvalChannelEmail {
			to = incident.Reporter.Email
		}
	}
	if to == "" {
		return models.FeedbackDispatchSkipped, "no " + d.Channel + " contact on record"
	}
	vars := BuildIncidentVariables(incident, nil, nil)
	if base := strings.TrimRight(os.Getenv("SMS_PORTAL_URL"), "/"); base != "" || os.Getenv("FRONTEND_URL") != "" {
		if base == "" {
			base = strings.TrimRight(os.Getenv("FRONTEND_URL"), "/")
		}
		token := pkgutils.GenerateFeedbackToken(d.FeedbackID.String(), d.IncidentID.String(), GetFeedbackTokenDuration())
		vars["feedback_url"] = fmt.Sprintf("%s/feedback/%s?signed_token=%s", base, d.IncidentID, url.QueryEscape(token))
		vars["feedback_link"] = fmt.Sprintf(`<a href="%s">تقييم الخدمة</a>`, vars["feedback_url"])
	}
	code := d.TemplateCode
	res, err := s.notification.SendNotification(ctx, d.Channel, &code, "ar", []string{to}, nil, nil, "", "", vars, nil, nil, nil)
	if res != nil && res.SentLog != nil {
		_ = s.notification.SetIncidentIDOnLogs(ctx, []uuid.UUID{res.SentLog.ID}, incident.ID)
	}
	if err != nil {
		return models.FeedbackDispatchFailed, fmt.Sprintf("send failed: %v", err)
	}
	return models.FeedbackDispatchSent, d.Channel + " sent to " + pkgutils.MaskContact(to) + " (complaint creation " + complaint + ")"
}

// classificationAllowed: an empty filter allows all; otherwise the incident's classification (or
// one of its parents, via the materialized path) must be in the list.
func classificationAllowed(incident *models.Incident, ids []string) bool {
	if len(ids) == 0 {
		return true
	}
	if incident.ClassificationID == nil {
		return false
	}
	path := ""
	if incident.Classification != nil {
		path = incident.Classification.Path
	}
	for _, id := range ids {
		if id == incident.ClassificationID.String() || (path != "" && strings.Contains(path, id)) {
			return true
		}
	}
	return false
}
