package services

import (
	"encoding/json"
	"strings"

	"github.com/automax/backend/internal/models"
	"gorm.io/datatypes"
)

// Configs-store keys ("module.name") of the feedback settings, managed in Admin > Feedback.
const (
	ConfigModuleFeedback = "feedback"

	// Automatic complaint creation on Not Satisfied (bool, default true).
	configKeyAutoComplaint = "feedback.auto_complaint_on_not_satisfied"
	// Ordered feedback automation actions (JSON array of FeedbackAction).
	configKeyAutomationActions = "feedback.automation_actions"
	// Max sends per feedback request (int 1..10; 0 = no limit; default 3).
	configKeyMaxTriggers = "feedback.max_triggers"
	// Master switch: when false no feedback request is sent (bool, default true).
	configKeyRequestsEnabled = "feedback.requests_enabled"
	// Workflow state codes that allow a complaint; empty = every status. Read by the complaint validation.
	configKeyComplaintStatuses = "feedback.complaint_eligible_statuses"
	// How many times an IVR caller may enter the incident number (int 1..5, default 3).
	configKeyIVRAttempts = "feedback.ivr_incident_attempts"
)

const (
	EvalChannelSMS      = "sms"
	EvalChannelWhatsApp = "whatsapp"
	EvalChannelEmail    = "email"

	defaultMaxTriggers      = 3
	maxFeedbackTriggers     = 10
	maxFeedbackActions      = 10
	maxFeedbackDelayMinutes = 60 * 24 * 30
)

// FeedbackConfigDefaults returns the rows to seed. Existing rows are never overwritten.
func FeedbackConfigDefaults(env string) []models.Config {
	mk := func(name, val, typ, desc string) models.Config {
		return models.Config{Environment: env, Module: ConfigModuleFeedback, Name: name, Value: datatypes.JSON(val),
			ValueType: typ, Description: &desc, Visibility: models.ConfigVisibilityAdmin, Version: 1}
	}
	return []models.Config{
		mk("auto_complaint_on_not_satisfied", "true", "bool",
			"Automatic complaint creation on Not Satisfied. When enabled, a Not Satisfied feedback automatically creates a complaint linked to the incident. When disabled, feedback is recorded but no complaint is created. Applies to the whole project."),
		mk("requests_enabled", "true", "bool", "Master switch for sending feedback requests to citizens."),
		mk("automation_actions", "[]", "json",
			"Ordered feedback actions (channel, template_code, is_fallback, delay_minutes). Fallback actions are sent after their wait when there is no reply."),
		mk("max_triggers", "3", "number", "Maximum number of feedback sends per request (1-10, 0 = no limit)."),
		mk("complaint_eligible_statuses", "[]", "json", "Incident status codes that allow a complaint. Empty = all statuses."),
		mk("ivr_incident_attempts", "3", "number", "How many times an IVR caller may enter the incident number (1-5)."),
	}
}

func validFeedbackChannel(c string) bool {
	return c == EvalChannelSMS || c == EvalChannelEmail || c == EvalChannelWhatsApp
}

// validateFeedbackConfig type-checks a write to a known feedback config (generic configs API).
// Other configs pass. Template and script existence is checked by FeedbackSettingsService.
func validateFeedbackConfig(module, name string, value datatypes.JSON) error {
	if strings.ToLower(module) != ConfigModuleFeedback {
		return nil
	}
	switch strings.ToLower(name) {
	case "auto_complaint_on_not_satisfied", "requests_enabled":
		var v bool
		if json.Unmarshal(value, &v) != nil {
			return models.ErrConfigValueInvalid
		}
	case "max_triggers":
		var v int
		if json.Unmarshal(value, &v) != nil || v < 0 || v > maxFeedbackTriggers {
			return models.ErrConfigValueInvalid
		}
	case "ivr_incident_attempts":
		var v int
		if json.Unmarshal(value, &v) != nil || v < 1 || v > 5 {
			return models.ErrConfigValueInvalid
		}
	case "complaint_eligible_statuses":
		var v []string
		if json.Unmarshal(value, &v) != nil {
			return models.ErrConfigValueInvalid
		}
	case "automation_actions":
		var v []FeedbackAction
		if json.Unmarshal(value, &v) != nil || len(v) > maxFeedbackActions {
			return models.ErrConfigValueInvalid
		}
		for _, a := range v {
			if !validFeedbackChannel(a.Channel) || (a.Channel != EvalChannelWhatsApp && strings.TrimSpace(a.TemplateCode) == "") ||
				(a.Channel == EvalChannelWhatsApp && strings.TrimSpace(a.IntegrationScriptID) == "") ||
				a.DelayMinutes != nil && (*a.DelayMinutes < 0 || *a.DelayMinutes > maxFeedbackDelayMinutes) {
				return models.ErrConfigValueInvalid
			}
		}
	}
	return nil
}
