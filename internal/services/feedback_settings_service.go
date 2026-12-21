package services

import "encoding/json"

// FeedbackAction is one automated feedback send. Actions with IsFallback=false are sent first,
// all together. Actions with IsFallback=true are sent DelayMinutes after that when the citizen
// has not replied; a nil DelayMinutes means no interval (sent with the first group).
type FeedbackAction struct {
	Channel      string `json:"channel"` // sms | email | whatsapp (whatsapp needs no template: the integration trigger runs)
	TemplateCode string `json:"template_code"`
	DelayMinutes *int   `json:"delay_minutes"`
	IsFallback   bool   `json:"is_fallback"`

	// WhatsApp only: the integration trigger (same model as a workflow transition trigger).
	IntegrationScriptID string   `json:"integration_script_id,omitempty"`
	FieldMappings       string   `json:"field_mappings,omitempty"`     // optional JSON
	ClassificationIDs   []string `json:"classification_ids,omitempty"` // empty = all classifications
	IsAsync             bool     `json:"is_async"`
	IsActive            bool     `json:"is_active"`
}

// FeedbackSettingsView is the feedback configuration read from the configs store.
type FeedbackSettingsView struct {
	RequestsEnabled   bool
	AutoComplaint     bool
	AutomationActions []FeedbackAction
	MaxTriggers       int // 0 = no limit
}

// FeedbackSettingsService reads the settings managed in Admin > Feedback (configs API, module "feedback").
type FeedbackSettingsService struct{ cfg ConfigService }

func NewFeedbackSettingsService(cfg ConfigService) *FeedbackSettingsService {
	return &FeedbackSettingsService{cfg: cfg}
}

func (s *FeedbackSettingsService) Get() FeedbackSettingsView {
	v := FeedbackSettingsView{
		RequestsEnabled: s.cfg.GetBool(configKeyRequestsEnabled, true),
		AutoComplaint:   s.cfg.GetBool(configKeyAutoComplaint, true),
		MaxTriggers:     s.cfg.GetInt(configKeyMaxTriggers, defaultMaxTriggers),
	}
	if raw, ok := s.cfg.GetValue(configKeyAutomationActions); ok {
		_ = json.Unmarshal(raw, &v.AutomationActions)
	}
	return v
}
