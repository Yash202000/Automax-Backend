package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/automax/backend/internal/models"
	"github.com/google/uuid"
)

// satisfactionEntry is one evaluation event shown in the incident's revision history.
type satisfactionEntry struct {
	en, ar string
	// oldFlag and newFlag are listed as a change when they differ.
	oldFlag, newFlag string
}

// record writes the entry to the incident history. The history must never stop an
// evaluation, so a failure is only logged. It must not be called while a transition holds
// the incident's row lock: the insert would wait for that transaction.
func (s *satisfactionService) record(ctx context.Context, incidentID, userID uuid.UUID, entry satisfactionEntry) {
	ctx = context.WithoutCancel(ctx)
	number, err := s.incidentRepo.GetNextRevisionNumber(ctx, incidentID)
	if err == nil {
		revision := &models.IncidentRevision{
			IncidentID:          incidentID,
			RevisionNumber:      number,
			ActionType:          models.RevisionActionSatisfaction,
			ActionDescription:   entry.en,
			ActionDescriptionAr: entry.ar,
			PerformedByID:       userID,
			CreatedAt:           time.Now(),
		}
		if entry.oldFlag != entry.newFlag {
			changes, _ := json.Marshal([]models.IncidentFieldChange{{
				FieldName:  "satisfaction_flag",
				FieldLabel: "Satisfaction",
				OldValue:   &entry.oldFlag,
				NewValue:   &entry.newFlag,
			}})
			revision.Changes = string(changes)
		}
		err = s.incidentRepo.CreateRevision(ctx, revision)
	}
	if err != nil {
		log.Printf("[satisfaction] failed to record history of incident %s: %v", incidentID, err)
	}
}

func (s *satisfactionService) RecordSent(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, previousFlag string) {
	s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, satisfactionEntry{
		en:      fmt.Sprintf("Evaluation sent to the citizen (attempt %d)", attempt.AttemptNo),
		ar:      fmt.Sprintf("تم إرسال التقييم إلى المواطن (المحاولة %d)", attempt.AttemptNo),
		oldFlag: previousFlag,
		newFlag: models.SatisfactionPending,
	})
}

func (s *satisfactionService) RecordRefused(ctx context.Context, incidentID, userID uuid.UUID) {
	s.record(ctx, incidentID, userID, satisfactionEntry{
		en: "Evaluation message not accepted, status was not changed",
		ar: "لم تُقبل رسالة التقييم، ولم تتغير الحالة",
	})
}

// replyEntry describes what ended the wait: the citizen's reply or the timer.
func replyEntry(event models.SatisfactionEvent, attemptNo int, reason string) satisfactionEntry {
	switch event {
	case models.EventSatisfied:
		return satisfactionEntry{en: "Citizen replied: Satisfied", ar: "رد المواطن: راضٍ"}
	case models.EventNotSatisfied:
		return satisfactionEntry{en: "Citizen replied: Not Satisfied. Reason: " + reason, ar: "رد المواطن: غير راضٍ. السبب: " + reason}
	default:
		return satisfactionEntry{
			en: fmt.Sprintf("Automatic: no reply in time (attempt %d)", attemptNo),
			ar: fmt.Sprintf("تلقائي: لم يصل رد في المهلة (المحاولة %d)", attemptNo),
		}
	}
}

func cancelledEntry(reason string) satisfactionEntry {
	return satisfactionEntry{en: "Evaluation cancelled: " + reason, ar: "تم إلغاء التقييم: " + reason}
}
