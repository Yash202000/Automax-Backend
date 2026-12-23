package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/automax/backend/internal/config"
	"github.com/automax/backend/internal/models"
	"gorm.io/datatypes"
)

// One config holds every satisfaction setting as a JSON object, editable through the config API.
const (
	satisfactionConfigModule = "workflow"
	satisfactionConfigName   = "satisfaction_config"
)

// satisfactionConfigValue is the JSON stored in that config.
type satisfactionConfigValue struct {
	MaxSendFailures    int `json:"max_send_failures"`
	RetryDelaySeconds  int `json:"retry_delay_seconds"`
	SendTimeoutSeconds int `json:"send_timeout_seconds"`
	// AutoComplaintCreation is a pointer so that a stored false differs from a missing key.
	AutoComplaintCreation *bool `json:"auto_complaint_creation"`
}

const (
	builtinMaxSendFailures = 3
	builtinRetryDelay      = 60 // seconds
	builtinSendTimeout     = 10 // seconds
	// maxSendTimeout is a ceiling because the incident is locked while the message is sent.
	maxSendTimeout = 60 // seconds
	// retryMargin keeps the retry delay longer than the send timeout: a send still in flight
	// after the delay is treated as lost and sent again.
	retryMargin = 30 // seconds
)

type satisfactionConfigReader interface {
	GetValue(key string) (datatypes.JSON, bool)
}

type satisfactionLimits struct {
	maxSendFailures int
	retryDelay      time.Duration
	sendTimeout     time.Duration
}

// positiveOr returns value, or fallback when value is not positive.
func positiveOr(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

// envSatisfactionConfig is the env defaults, with invalid values replaced by the built-in ones.
func envSatisfactionConfig(env config.SatisfactionConfig) satisfactionConfigValue {
	autoComplaint := env.AutoComplaintCreation
	return satisfactionConfigValue{
		AutoComplaintCreation: &autoComplaint,
		MaxSendFailures:       positiveOr(env.MaxSendFailures, builtinMaxSendFailures),
		RetryDelaySeconds:     positiveOr(env.RetryDelaySeconds, builtinRetryDelay),
		SendTimeoutSeconds:    positiveOr(env.SendTimeoutSeconds, builtinSendTimeout),
	}
}

// limits reads the current config value, so an edit applies without a restart. A key that is
// missing or invalid falls back to the env default.
func (s *satisfactionService) limits() satisfactionLimits {
	def := envSatisfactionConfig(s.defaults)
	var stored satisfactionConfigValue
	if raw, ok := s.configs.GetValue(satisfactionConfigModule + "." + satisfactionConfigName); ok {
		// The error is ignored on purpose: a wrongly typed key leaves only that field at zero.
		_ = json.Unmarshal(raw, &stored)
	}

	timeout := min(positiveOr(stored.SendTimeoutSeconds, def.SendTimeoutSeconds), maxSendTimeout)
	delay := positiveOr(stored.RetryDelaySeconds, def.RetryDelaySeconds)
	if delay <= timeout {
		delay = timeout + retryMargin
	}
	return satisfactionLimits{
		maxSendFailures: positiveOr(stored.MaxSendFailures, def.MaxSendFailures),
		retryDelay:      time.Duration(delay) * time.Second,
		sendTimeout:     time.Duration(timeout) * time.Second,
	}
}

// autoComplaintEnabled says whether a Not Satisfied reply opens a complaint and closes the incident.
func (s *satisfactionService) autoComplaintEnabled() bool {
	var stored satisfactionConfigValue
	if raw, ok := s.configs.GetValue(satisfactionConfigModule + "." + satisfactionConfigName); ok {
		// As in limits, a wrongly typed key only leaves that field unset.
		_ = json.Unmarshal(raw, &stored)
	}
	if stored.AutoComplaintCreation != nil {
		return *stored.AutoComplaintCreation
	}
	return s.defaults.AutoComplaintCreation
}

type configCreator interface {
	Create(ctx context.Context, req *models.ConfigCreateRequest) (*models.ConfigResponse, error)
}

// SeedSatisfactionConfig creates the satisfaction config from the env defaults if it is missing.
// An existing config is left as it is.
func SeedSatisfactionConfig(ctx context.Context, configs configCreator, defaults config.SatisfactionConfig) error {
	value, err := json.Marshal(envSatisfactionConfig(defaults))
	if err != nil {
		return err
	}
	description := "Satisfaction evaluation limits: max_send_failures (tries before a refused resend is given up), " +
		"retry_delay_seconds (wait between tries), send_timeout_seconds (wait for the chatbot, at most 60), " +
		"auto_complaint_creation (open a complaint and close the incident on Not Satisfied)"
	_, err = configs.Create(ctx, &models.ConfigCreateRequest{
		Module:      satisfactionConfigModule,
		Name:        satisfactionConfigName,
		Value:       datatypes.JSON(value),
		ValueType:   "json",
		Description: &description,
		Visibility:  models.ConfigVisibilityAdmin,
	})
	if err != nil && !errors.Is(err, models.ErrConfigExists) {
		return fmt.Errorf("seed config %s.%s: %w", satisfactionConfigModule, satisfactionConfigName, err)
	}
	return nil
}
