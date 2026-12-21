package repository

import (
	"context"
	"time"

	"github.com/automax/backend/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type FeedbackDispatchRepository interface {
	CreateBatch(ctx context.Context, rows []models.FeedbackDispatch) error
	// FindDue returns pending rows whose scheduled time has passed.
	FindDue(ctx context.Context) ([]models.FeedbackDispatch, error)
	Update(ctx context.Context, row *models.FeedbackDispatch) error
	// CountAttempts returns how many sends (sent or failed) this feedback request already had.
	CountAttempts(ctx context.Context, feedbackID uuid.UUID) (int64, error)
}

type feedbackDispatchRepository struct{ db *gorm.DB }

func NewFeedbackDispatchRepository(db *gorm.DB) FeedbackDispatchRepository {
	return &feedbackDispatchRepository{db: db}
}

func (r *feedbackDispatchRepository) CreateBatch(ctx context.Context, rows []models.FeedbackDispatch) error {
	if len(rows) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&rows).Error
}

func (r *feedbackDispatchRepository) FindDue(ctx context.Context) ([]models.FeedbackDispatch, error) {
	var rows []models.FeedbackDispatch
	err := r.db.WithContext(ctx).
		Where("status = ? AND scheduled_at <= ?", models.FeedbackDispatchPending, time.Now()).
		Order("scheduled_at").Find(&rows).Error
	return rows, err
}

func (r *feedbackDispatchRepository) Update(ctx context.Context, row *models.FeedbackDispatch) error {
	return r.db.WithContext(ctx).Save(row).Error
}

func (r *feedbackDispatchRepository) CountAttempts(ctx context.Context, feedbackID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&models.FeedbackDispatch{}).
		Where("feedback_id = ? AND status IN ?", feedbackID, []string{models.FeedbackDispatchSent, models.FeedbackDispatchFailed}).
		Count(&n).Error
	return n, err
}
