package repository

import (
	"context"
	"encoding/json"

	"github.com/automax/backend/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type IncidentPublicFeedbackRepository interface {
	Create(ctx context.Context, f *models.IncidentPublicFeedback) error
	FindByID(ctx context.Context, id uuid.UUID) (*models.IncidentPublicFeedback, error)
	FindByIncidentID(ctx context.Context, incidentID uuid.UUID) ([]models.IncidentPublicFeedback, error)
	// FindLatestPendingByIncidentID returns the most-recently created feedback record
	// for the incident that has not yet been submitted (submitted_at IS NULL).
	FindLatestPendingByIncidentID(ctx context.Context, incidentID uuid.UUID) (*models.IncidentPublicFeedback, error)
	// FindLatestByIncidentID returns the most-recently created feedback record
	// regardless of submitted status.
	FindLatestByIncidentID(ctx context.Context, incidentID uuid.UUID) (*models.IncidentPublicFeedback, error)
	// HasSubmittedFeedback returns true if a public (SMS/WhatsApp) feedback record
	// has already been submitted (submitted_at IS NOT NULL) for this incident.
	HasSubmittedFeedback(ctx context.Context, incidentID uuid.UUID) (bool, error)
	// HasSubmittedFeedbackExcluding returns true if any submitted public feedback exists
	// for this incident OTHER than the given feedback ID (used inside Submit to detect
	// a concurrent or duplicate submission on a different record).
	HasSubmittedFeedbackExcluding(ctx context.Context, incidentID uuid.UUID, excludeID uuid.UUID) (bool, error)
	List(ctx context.Context) ([]models.IncidentPublicFeedback, error)
	Update(ctx context.Context, f *models.IncidentPublicFeedback) error
}

type incidentPublicFeedbackRepository struct {
	db *gorm.DB
}

func NewIncidentPublicFeedbackRepository(db *gorm.DB) IncidentPublicFeedbackRepository {
	return &incidentPublicFeedbackRepository{db: db}
}

// publicRows scopes a query to public-feedback rows of incident_feedbacks.
func (r *incidentPublicFeedbackRepository) publicRows(ctx context.Context) *gorm.DB {
	return r.db.WithContext(ctx).
		Model(&models.IncidentFeedback{}).
		Where("record_type = ?", models.FeedbackRecordPublic)
}

const (
	publicSubmittedExpr = "data->>'submitted_at' IS NOT NULL"
	publicPendingExpr   = "data->>'submitted_at' IS NULL"
)

func (r *incidentPublicFeedbackRepository) findOne(q *gorm.DB) (*models.IncidentPublicFeedback, error) {
	var row models.IncidentFeedback
	if err := q.First(&row).Error; err != nil {
		return nil, err
	}
	return models.IncidentPublicFeedbackFromRow(&row), nil
}

func (r *incidentPublicFeedbackRepository) findMany(q *gorm.DB) ([]models.IncidentPublicFeedback, error) {
	var rows []models.IncidentFeedback
	if err := q.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]models.IncidentPublicFeedback, len(rows))
	for i := range rows {
		items[i] = *models.IncidentPublicFeedbackFromRow(&rows[i])
	}
	return items, nil
}

func (r *incidentPublicFeedbackRepository) Create(ctx context.Context, f *models.IncidentPublicFeedback) error {
	row := f.ToFeedbackRow()
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		return err
	}
	// Propagate generated ID and timestamps back to the caller.
	f.ID = row.ID
	f.CreatedAt = row.CreatedAt
	f.UpdatedAt = row.CreatedAt
	return nil
}

func (r *incidentPublicFeedbackRepository) FindByID(ctx context.Context, id uuid.UUID) (*models.IncidentPublicFeedback, error) {
	return r.findOne(r.publicRows(ctx).Where("id = ?", id))
}

func (r *incidentPublicFeedbackRepository) FindByIncidentID(ctx context.Context, incidentID uuid.UUID) ([]models.IncidentPublicFeedback, error) {
	return r.findMany(r.publicRows(ctx).Where("incident_id = ?", incidentID))
}

func (r *incidentPublicFeedbackRepository) FindLatestPendingByIncidentID(ctx context.Context, incidentID uuid.UUID) (*models.IncidentPublicFeedback, error) {
	return r.findOne(r.publicRows(ctx).
		Where("incident_id = ?", incidentID).
		Where(publicPendingExpr).
		Order("created_at DESC"))
}

func (r *incidentPublicFeedbackRepository) FindLatestByIncidentID(ctx context.Context, incidentID uuid.UUID) (*models.IncidentPublicFeedback, error) {
	return r.findOne(r.publicRows(ctx).
		Where("incident_id = ?", incidentID).
		Order("created_at DESC"))
}

func (r *incidentPublicFeedbackRepository) List(ctx context.Context) ([]models.IncidentPublicFeedback, error) {
	return r.findMany(r.publicRows(ctx))
}

func (r *incidentPublicFeedbackRepository) HasSubmittedFeedback(ctx context.Context, incidentID uuid.UUID) (bool, error) {
	var count int64
	err := r.publicRows(ctx).
		Where("incident_id = ?", incidentID).
		Where(publicSubmittedExpr).
		Count(&count).Error
	return count > 0, err
}

func (r *incidentPublicFeedbackRepository) HasSubmittedFeedbackExcluding(ctx context.Context, incidentID uuid.UUID, excludeID uuid.UUID) (bool, error) {
	var count int64
	err := r.publicRows(ctx).
		Where("incident_id = ? AND id != ?", incidentID, excludeID).
		Where(publicSubmittedExpr).
		Count(&count).Error
	return count > 0, err
}

func (r *incidentPublicFeedbackRepository) Update(ctx context.Context, f *models.IncidentPublicFeedback) error {
	row := f.ToFeedbackRow()
	data, err := json.Marshal(row.Data)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Model(&models.IncidentFeedback{}).
		Where("id = ? AND record_type = ?", f.ID, models.FeedbackRecordPublic).
		Updates(map[string]interface{}{
			"comment": row.Comment,
			"data":    string(data),
		}).Error
}
