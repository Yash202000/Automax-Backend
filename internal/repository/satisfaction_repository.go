package repository

import (
	"context"
	"errors"
	"time"

	"github.com/automax/backend/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type SatisfactionRepository interface {
	Create(ctx context.Context, attempt *models.IncidentSatisfactionAttempt) error
	// FindOpen returns the incident's pending or pending_send attempt, or nil.
	FindOpen(ctx context.Context, incidentID uuid.UUID) (*models.IncidentSatisfactionAttempt, error)
	// UpdateFrom updates the attempt only while it still has status from. It reports whether
	// it did, so that of two competing callers (reply and timeout) only one wins.
	UpdateFrom(ctx context.Context, id uuid.UUID, from string, updates map[string]interface{}) (bool, error)
	// CountSent returns how many messages the chatbot has accepted for the incident.
	CountSent(ctx context.Context, incidentID uuid.UUID) (int, error)
	ListExpired(ctx context.Context, now time.Time) ([]models.IncidentSatisfactionAttempt, error)
	ListDueRetries(ctx context.Context, now time.Time) ([]models.IncidentSatisfactionAttempt, error)
	// ClaimRetry pushes next_retry_at forward, reporting false if someone else already did.
	ClaimRetry(ctx context.Context, id uuid.UUID, now, next time.Time) (bool, error)
	// FindTrigger includes deleted triggers: open attempts keep the rules they started with.
	FindTrigger(ctx context.Context, id uuid.UUID) (*models.WorkflowTransitionTrigger, error)
	SetFlag(ctx context.Context, incidentID uuid.UUID, flag string) error
	// FindTransition returns the first active transition between two states.
	FindTransition(ctx context.Context, fromStateID, toStateID uuid.UUID) (*models.WorkflowTransition, error)
}

type satisfactionRepository struct {
	db *gorm.DB
}

func NewSatisfactionRepository(db *gorm.DB) SatisfactionRepository {
	return &satisfactionRepository{db: db}
}

func (r *satisfactionRepository) Create(ctx context.Context, attempt *models.IncidentSatisfactionAttempt) error {
	return r.db.WithContext(ctx).Create(attempt).Error
}

func (r *satisfactionRepository) FindOpen(ctx context.Context, incidentID uuid.UUID) (*models.IncidentSatisfactionAttempt, error) {
	var attempt models.IncidentSatisfactionAttempt
	err := r.db.WithContext(ctx).
		Where("incident_id = ? AND status IN ?", incidentID, []string{models.AttemptPending, models.AttemptPendingSend}).
		First(&attempt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &attempt, nil
}

func (r *satisfactionRepository) UpdateFrom(ctx context.Context, id uuid.UUID, from string, updates map[string]interface{}) (bool, error) {
	res := r.db.WithContext(ctx).Model(&models.IncidentSatisfactionAttempt{}).
		Where("id = ? AND status = ?", id, from).
		Updates(updates)
	return res.RowsAffected == 1, res.Error
}

func (r *satisfactionRepository) CountSent(ctx context.Context, incidentID uuid.UUID) (int, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&models.IncidentSatisfactionAttempt{}).
		Where("incident_id = ? AND sent_at IS NOT NULL", incidentID).
		Count(&count).Error
	return int(count), err
}

func (r *satisfactionRepository) ListExpired(ctx context.Context, now time.Time) ([]models.IncidentSatisfactionAttempt, error) {
	var list []models.IncidentSatisfactionAttempt
	err := r.db.WithContext(ctx).
		Where("status = ? AND expires_at <= ?", models.AttemptPending, now).
		Order("expires_at asc").
		Find(&list).Error
	return list, err
}

func (r *satisfactionRepository) ListDueRetries(ctx context.Context, now time.Time) ([]models.IncidentSatisfactionAttempt, error) {
	var list []models.IncidentSatisfactionAttempt
	err := r.db.WithContext(ctx).
		Where("status = ? AND next_retry_at <= ?", models.AttemptPendingSend, now).
		Order("next_retry_at asc").
		Find(&list).Error
	return list, err
}

func (r *satisfactionRepository) ClaimRetry(ctx context.Context, id uuid.UUID, now, next time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&models.IncidentSatisfactionAttempt{}).
		Where("id = ? AND status = ? AND next_retry_at <= ?", id, models.AttemptPendingSend, now).
		Update("next_retry_at", next)
	return res.RowsAffected == 1, res.Error
}

func (r *satisfactionRepository) FindTrigger(ctx context.Context, id uuid.UUID) (*models.WorkflowTransitionTrigger, error) {
	var trigger models.WorkflowTransitionTrigger
	err := r.db.WithContext(ctx).Unscoped().
		Preload("IntegrationScript").
		Preload("WorkflowTransition").
		First(&trigger, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return &trigger, nil
}

func (r *satisfactionRepository) SetFlag(ctx context.Context, incidentID uuid.UUID, flag string) error {
	return r.db.WithContext(ctx).Model(&models.Incident{}).
		Where("id = ?", incidentID).
		Update("satisfaction_flag", flag).Error
}

func (r *satisfactionRepository) FindTransition(ctx context.Context, fromStateID, toStateID uuid.UUID) (*models.WorkflowTransition, error) {
	var transition models.WorkflowTransition
	err := r.db.WithContext(ctx).
		Where("from_state_id = ? AND to_state_id = ? AND is_active = true", fromStateID, toStateID).
		Order("sort_order asc, created_at asc").
		First(&transition).Error
	if err != nil {
		return nil, err
	}
	return &transition, nil
}
