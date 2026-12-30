package repository

import (
	"context"

	"github.com/automax/backend/internal/models"
	"gorm.io/gorm"
)

type EmailIntakeRepository interface {
	FindLink(ctx context.Context, conversationID int64) (*models.EmailIntakeLink, error)
	CreateDraftWithLink(ctx context.Context, draft *models.IncidentDraft, link *models.EmailIntakeLink) error
}

type emailIntakeRepository struct {
	db     *gorm.DB
	drafts IncidentDraftRepository
}

func NewEmailIntakeRepository(db *gorm.DB, drafts IncidentDraftRepository) EmailIntakeRepository {
	return &emailIntakeRepository{db: db, drafts: drafts}
}

func (r *emailIntakeRepository) FindLink(ctx context.Context, conversationID int64) (*models.EmailIntakeLink, error) {
	var links []models.EmailIntakeLink
	err := r.db.WithContext(ctx).Where("conversation_id = ?", conversationID).Limit(1).Find(&links).Error
	if err != nil || len(links) == 0 {
		return nil, err
	}
	return &links[0], nil
}

func (r *emailIntakeRepository) CreateDraftWithLink(ctx context.Context, draft *models.IncidentDraft, link *models.EmailIntakeLink) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := r.drafts.WithTx(tx).Create(ctx, draft); err != nil {
			return err
		}
		link.DraftID, link.DraftNumber = draft.ID, draft.DraftNumber
		return tx.Create(link).Error
	})
}
