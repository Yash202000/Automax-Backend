package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/automax/backend/internal/config"
	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/repository"
	"github.com/automax/backend/pkg/i18n"
	"github.com/google/uuid"
)

var (
	ErrChatbotNotAccepted = errors.New("chatbot did not accept the evaluation message")
	ErrNoOpenEvaluation   = errors.New("no evaluation is awaiting a reply")
)

// SystemTransitioner does on the incident what the evaluation decides, with no user involved.
type SystemTransitioner interface {
	ExecuteSystemTransition(ctx context.Context, incidentID, transitionID, actorID uuid.UUID, comment string) error
	CreateEvaluationComplaint(ctx context.Context, incidentID, actorID uuid.UUID) (number string, created bool, err error)
}

// SatisfactionService runs the evaluation cycle: send the message, wait for the reply or the
// timer, set the incident's satisfaction flag and move it.
type SatisfactionService interface {
	// SendForTransition sends the evaluation if the transition has a satisfaction trigger.
	// It returns (nil, nil) when it has none, and ErrChatbotNotAccepted when the message was
	// refused. It does not write to the incident, which the caller has locked.
	SendForTransition(ctx context.Context, incidentID uuid.UUID, transition *models.WorkflowTransition, destState *models.WorkflowState, userID uuid.UUID) (*models.IncidentSatisfactionAttempt, error)
	// HandleReply records the citizen's reply, saving feedback once the attempt is claimed.
	HandleReply(ctx context.Context, incidentID uuid.UUID, satisfied bool, feedback *models.IncidentFeedback) error
	// CancelOpen ends the open attempt because the incident was moved by someone else,
	// clearing a pending flag. A nil actorID lists it under whoever sent the evaluation.
	// movedTo is the state a user moved the incident to, or uuid.Nil.
	CancelOpen(ctx context.Context, incidentID uuid.UUID, reason string, actorID, movedTo uuid.UUID) error
	// RecordSent and RecordRefused add the outcome of SendForTransition to the history,
	// once the transition has been committed or rolled back.
	RecordSent(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, previousFlag string)
	RecordRefused(ctx context.Context, incidentID, userID uuid.UUID)
	// HasSent reports whether the incident ever received an evaluation message.
	HasSent(ctx context.Context, incidentID uuid.UUID) (bool, error)
	// ProcessDue handles expired timers and pending resends.
	ProcessDue(ctx context.Context) error
}

type satisfactionService struct {
	repo         repository.SatisfactionRepository
	incidentRepo repository.IncidentRepository
	executor     IntegrationExecutor
	transitioner SystemTransitioner
	configs      satisfactionConfigReader
	defaults     config.SatisfactionConfig
	// async runs a resend without making the citizen's reply wait for the chatbot.
	async func(func())
}

func NewSatisfactionService(repo repository.SatisfactionRepository, incidentRepo repository.IncidentRepository, executor IntegrationExecutor, transitioner SystemTransitioner, configs satisfactionConfigReader, defaults config.SatisfactionConfig) SatisfactionService {
	return &satisfactionService{
		repo:         repo,
		incidentRepo: incidentRepo,
		executor:     executor,
		transitioner: transitioner,
		configs:      configs,
		defaults:     defaults,
		async:        func(f func()) { go f() },
	}
}

func (s *satisfactionService) SendForTransition(ctx context.Context, incidentID uuid.UUID, transition *models.WorkflowTransition, destState *models.WorkflowState, userID uuid.UUID) (*models.IncidentSatisfactionAttempt, error) {
	incident, err := s.incidentRepo.FindByIDWithRelations(ctx, incidentID)
	if err != nil {
		return nil, err
	}
	trigger, err := s.executor.SatisfactionTrigger(ctx, incident, transition.ID)
	if err != nil || trigger == nil {
		return nil, err
	}
	if _, err := s.cancel(ctx, incidentID, "replaced by a new evaluation"); err != nil {
		return nil, err
	}
	attempt, err := s.newAttempt(ctx, incidentID, trigger.ID, destState.ID, userID)
	if err != nil {
		return nil, err
	}

	// The transition is not committed yet, so show the script where the incident is going.
	incident.CurrentStateID = destState.ID
	incident.CurrentState = destState

	entry, accepted := s.executor.SendEvaluation(ctx, incident, trigger, transition.Name, s.limits().sendTimeout)
	if !accepted {
		s.update(ctx, attempt, models.AttemptPendingSend, map[string]interface{}{
			"status": models.AttemptNotSent, "reason": entry.ErrorMessage,
			"execution_log_id": entry.ID, "next_retry_at": nil,
		})
		return nil, ErrChatbotNotAccepted
	}
	s.markSent(ctx, attempt, trigger, entry)
	return attempt, nil
}

func (s *satisfactionService) newAttempt(ctx context.Context, incidentID, triggerID, stateID, userID uuid.UUID) (*models.IncidentSatisfactionAttempt, error) {
	sent, err := s.repo.CountSent(ctx, incidentID)
	if err != nil {
		return nil, err
	}
	next := time.Now().Add(s.limits().retryDelay)
	attempt := &models.IncidentSatisfactionAttempt{
		IncidentID:    incidentID,
		TriggerID:     triggerID,
		StateID:       stateID,
		AttemptNo:     sent + 1,
		Status:        models.AttemptPendingSend,
		NextRetryAt:   &next,
		InitiatedByID: userID,
	}
	if err := s.repo.Create(ctx, attempt); err != nil {
		return nil, fmt.Errorf("failed to create satisfaction attempt: %w", err)
	}
	return attempt, nil
}

func (s *satisfactionService) markSent(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, trigger *models.WorkflowTransitionTrigger, entry *models.IntegrationExecutionLog) bool {
	now := time.Now()
	return s.update(ctx, attempt, models.AttemptPendingSend, map[string]interface{}{
		"status": models.AttemptPending, "sent_at": now, "expires_at": now.Add(trigger.SatisfactionTimer()),
		"execution_log_id": entry.ID, "next_retry_at": nil,
	})
}

func (s *satisfactionService) update(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, from string, updates map[string]interface{}) bool {
	ok, err := s.repo.UpdateFrom(context.WithoutCancel(ctx), attempt.ID, from, updates)
	if err != nil {
		log.Printf("[satisfaction] failed to update attempt %s of incident %s: %v", attempt.ID, attempt.IncidentID, err)
	}
	return ok
}

// stillWaiting reports whether the incident is in a state where the attempt applies.
func stillWaiting(incident *models.Incident, attempt *models.IncidentSatisfactionAttempt, trigger *models.WorkflowTransitionTrigger) bool {
	if incident.CurrentStateID == attempt.StateID {
		return true
	}
	return trigger.NotSatisfiedStateID != nil && incident.CurrentStateID == *trigger.NotSatisfiedStateID
}

func (s *satisfactionService) HandleReply(ctx context.Context, incidentID uuid.UUID, satisfied bool, feedback *models.IncidentFeedback) error {
	attempt, err := s.repo.FindOpen(ctx, incidentID)
	if err != nil {
		return err
	}
	if attempt == nil || attempt.Status != models.AttemptPending {
		return ErrNoOpenEvaluation
	}
	trigger, err := s.repo.FindTrigger(ctx, attempt.TriggerID)
	if err != nil {
		return err
	}
	incident, err := s.incidentRepo.FindByID(ctx, incidentID)
	if err != nil {
		return err
	}
	if !stillWaiting(incident, attempt, trigger) {
		if err := s.CancelOpen(ctx, incidentID, "incident left the evaluation state", uuid.Nil, uuid.Nil); err != nil {
			return err
		}
		return ErrNoOpenEvaluation
	}

	status, event := models.AttemptSatisfied, models.EventSatisfied
	if !satisfied {
		status, event = models.AttemptNotSatisfied, models.EventNotSatisfied
	}
	claimed, err := s.repo.UpdateFrom(ctx, attempt.ID, models.AttemptPending, map[string]interface{}{
		"status": status, "reason": feedback.Comment, "responded_at": time.Now(),
	})
	if err != nil {
		return err
	}
	if !claimed {
		return ErrNoOpenEvaluation
	}

	if err := s.incidentRepo.CreateFeedback(ctx, feedback); err != nil {
		// Reopen the attempt so the chatbot can send the reply again.
		s.update(ctx, attempt, status, map[string]interface{}{"status": models.AttemptPending, "responded_at": nil, "reason": ""})
		return err
	}
	s.update(ctx, attempt, status, map[string]interface{}{"feedback_id": feedback.ID})

	// The reply is recorded; finish the cycle even if the caller disconnects.
	s.apply(context.WithoutCancel(ctx), attempt, trigger, event, feedback.Comment)
	return nil
}

// apply sets the flag, moves the incident and sends the next message, as the trigger rules say.
func (s *satisfactionService) apply(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, trigger *models.WorkflowTransitionTrigger, event models.SatisfactionEvent, reason string) {
	outcome := trigger.SatisfactionOutcomeFor(event, attempt.AttemptNo)
	incident, err := s.incidentRepo.FindByID(ctx, attempt.IncidentID)
	if err != nil {
		log.Printf("[satisfaction] failed to load incident %s: %v", attempt.IncidentID, err)
		return
	}
	entry := replyEntry(event, attempt.AttemptNo, reason)
	entry.oldFlag, entry.newFlag = incident.SatisfactionFlag, outcome.Flag
	if err := s.repo.SetFlag(ctx, attempt.IncidentID, outcome.Flag); err != nil {
		log.Printf("[satisfaction] failed to set flag %s on incident %s: %v", outcome.Flag, attempt.IncidentID, err)
		entry.newFlag = entry.oldFlag
	}
	// Before the move, so the history reads in the order things happened.
	s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, entry)

	stateID := incident.CurrentStateID
	if event == models.EventNotSatisfied && s.autoComplaintEnabled() &&
		s.openComplaint(ctx, attempt, trigger, stateID) {
		// The complaint takes over: close the incident and ask the citizen nothing more.
		outcome.TargetStateID, outcome.Resend = trigger.FinalStateID, false
	}
	if target := outcome.TargetStateID; target != nil && *target != stateID {
		if err := s.move(ctx, attempt, stateID, *target, event); err != nil {
			log.Printf("[satisfaction] incident %s: failed to move from state %s to %s: %v", attempt.IncidentID, stateID, *target, err)
		} else {
			stateID = *target
		}
	}

	if outcome.Resend {
		next, err := s.newAttempt(ctx, attempt.IncidentID, trigger.ID, stateID, attempt.InitiatedByID)
		if err != nil {
			log.Printf("[satisfaction] incident %s: %v", attempt.IncidentID, err)
			return
		}
		s.async(func() { s.send(context.Background(), next, trigger) })
	}
}

// openComplaint reports whether a complaint now covers the incident, so it may be closed.
// The transition to the final state is checked first, so that no complaint is created for
// an incident that could not then be closed.
func (s *satisfactionService) openComplaint(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, trigger *models.WorkflowTransitionTrigger, stateID uuid.UUID) bool {
	var number string
	var created bool
	err := errors.New("no final state is configured")
	if final := trigger.FinalStateID; final != nil {
		if _, err = s.repo.FindTransition(ctx, stateID, *final); err != nil {
			err = fmt.Errorf("there is no active transition to the final state: %w", err)
		} else {
			number, created, err = s.transitioner.CreateEvaluationComplaint(ctx, attempt.IncidentID, attempt.InitiatedByID)
		}
	}
	if err != nil {
		log.Printf("[satisfaction] incident %s: complaint not created: %v", attempt.IncidentID, err)
		s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, satisfactionEntry{
			en: "Complaint not created: " + err.Error(),
			ar: "لم يتم إنشاء الشكوى: " + err.Error(),
		})
		return false
	}

	entry := satisfactionEntry{
		en: fmt.Sprintf("Complaint %s created: the citizen is not satisfied", number),
		ar: fmt.Sprintf("تم إنشاء الشكوى %s: المواطن غير راضٍ", number),
	}
	if !created {
		entry = satisfactionEntry{
			en: fmt.Sprintf("Complaint %s is already open, no new one created", number),
			ar: fmt.Sprintf("الشكوى %s مفتوحة بالفعل، لم يتم إنشاء شكوى جديدة", number),
		}
	}
	log.Printf("[satisfaction] incident %s: %s", attempt.IncidentID, entry.en)
	s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, entry)
	return true
}

func (s *satisfactionService) move(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, from, to uuid.UUID, event models.SatisfactionEvent) error {
	transition, err := s.repo.FindTransition(ctx, from, to)
	if err != nil {
		return fmt.Errorf("no active transition: %w", err)
	}
	comment := map[models.SatisfactionEvent]string{
		models.EventSatisfied:    "Automatic: citizen is satisfied",
		models.EventNotSatisfied: "Automatic: citizen is not satisfied",
		models.EventTimeout:      "Automatic: citizen did not reply in time",
	}[event]
	return s.transitioner.ExecuteSystemTransition(ctx, attempt.IncidentID, transition.ID, attempt.InitiatedByID, comment)
}

// send delivers a resend. A refusal is retried later and does not use up an attempt.
func (s *satisfactionService) send(ctx context.Context, attempt *models.IncidentSatisfactionAttempt, trigger *models.WorkflowTransitionTrigger) {
	incident, err := s.incidentRepo.FindByIDWithRelations(ctx, attempt.IncidentID)
	if err != nil {
		log.Printf("[satisfaction] failed to load incident %s: %v", attempt.IncidentID, err)
		return
	}
	if !stillWaiting(incident, attempt, trigger) {
		if s.update(ctx, attempt, models.AttemptPendingSend, map[string]interface{}{
			"status": models.AttemptCancelled, "reason": "incident left the evaluation state", "next_retry_at": nil,
		}) {
			s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, cancelledEntry("incident left the evaluation state"))
		}
		return
	}
	if trigger.IntegrationScript == nil || !trigger.IntegrationScript.IsActive {
		if s.update(ctx, attempt, models.AttemptPendingSend, map[string]interface{}{
			"status": models.AttemptNotSent, "reason": "integration script is deleted or inactive", "next_retry_at": nil,
		}) {
			s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, satisfactionEntry{
				en: "Sending the evaluation stopped: integration script is deleted or inactive",
				ar: "توقف إرسال التقييم: برنامج التكامل محذوف أو غير مفعّل",
			})
		}
		return
	}

	name := ""
	if trigger.WorkflowTransition != nil {
		name = trigger.WorkflowTransition.Name
	}
	limits := s.limits()
	entry, accepted := s.executor.SendEvaluation(ctx, incident, trigger, name, limits.sendTimeout)
	if accepted {
		if s.markSent(ctx, attempt, trigger, entry) {
			s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, satisfactionEntry{
				en: fmt.Sprintf("Evaluation resent to the citizen (attempt %d)", attempt.AttemptNo),
				ar: fmt.Sprintf("أُعيد إرسال التقييم إلى المواطن (المحاولة %d)", attempt.AttemptNo),
			})
		}
		return
	}
	updates := map[string]interface{}{
		"retry_count": attempt.RetryCount + 1, "reason": entry.ErrorMessage, "execution_log_id": entry.ID,
		"next_retry_at": time.Now().Add(limits.retryDelay),
	}
	history := satisfactionEntry{
		en: fmt.Sprintf("Sending the evaluation failed (try %d of %d), it will be retried", attempt.RetryCount+1, limits.maxSendFailures),
		ar: fmt.Sprintf("فشل إرسال التقييم (المحاولة %d من %d)، ستتم إعادة المحاولة", attempt.RetryCount+1, limits.maxSendFailures),
	}
	if attempt.RetryCount+1 >= limits.maxSendFailures {
		updates["status"] = models.AttemptNotSent
		updates["next_retry_at"] = nil
		history = satisfactionEntry{
			en: fmt.Sprintf("Sending the evaluation failed %d times, no more retries", attempt.RetryCount+1),
			ar: fmt.Sprintf("فشل إرسال التقييم %d مرات، لن تتم إعادة المحاولة", attempt.RetryCount+1),
		}
	}
	if s.update(ctx, attempt, models.AttemptPendingSend, updates) {
		s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, history)
	}
}

// cancel ends the open attempt and returns it, or nil when there was none to end.
func (s *satisfactionService) cancel(ctx context.Context, incidentID uuid.UUID, reason string) (*models.IncidentSatisfactionAttempt, error) {
	attempt, err := s.repo.FindOpen(ctx, incidentID)
	if err != nil || attempt == nil {
		return nil, err
	}
	ok, err := s.repo.UpdateFrom(ctx, attempt.ID, attempt.Status, map[string]interface{}{
		"status": models.AttemptCancelled, "reason": reason, "next_retry_at": nil,
	})
	if err != nil || !ok {
		return nil, err
	}
	return attempt, nil
}

func (s *satisfactionService) CancelOpen(ctx context.Context, incidentID uuid.UUID, reason string, actorID, movedTo uuid.UUID) error {
	attempt, err := s.cancel(ctx, incidentID, reason)
	if err != nil || attempt == nil {
		return err
	}
	if actorID == uuid.Nil {
		actorID = attempt.InitiatedByID
	}
	incident, err := s.incidentRepo.FindByID(ctx, incidentID)
	if err != nil {
		return err
	}
	entry := cancelledEntry(reason)
	if incident.SatisfactionFlag == models.SatisfactionPending {
		flag := s.manualMoveFlag(ctx, attempt.TriggerID, movedTo)
		if err := s.repo.SetFlag(ctx, incidentID, flag); err != nil {
			return err
		}
		entry.oldFlag, entry.newFlag = models.SatisfactionPending, flag
	}
	s.record(ctx, incidentID, actorID, entry)
	return nil
}

// manualMoveFlag is the result a user's own move stands for: the trigger's closing state
// means satisfied, its not-satisfied state means not satisfied, anywhere else no result.
func (s *satisfactionService) manualMoveFlag(ctx context.Context, triggerID, movedTo uuid.UUID) string {
	if movedTo == uuid.Nil {
		return ""
	}
	trigger, err := s.repo.FindTrigger(ctx, triggerID)
	if err != nil {
		log.Printf("[satisfaction] failed to load trigger %s: %v", triggerID, err)
		return ""
	}
	switch {
	case trigger.FinalStateID != nil && *trigger.FinalStateID == movedTo:
		return models.SatisfactionSatisfied
	case trigger.NotSatisfiedStateID != nil && *trigger.NotSatisfiedStateID == movedTo:
		return models.SatisfactionNotSatisfied
	}
	return ""
}

func (s *satisfactionService) HasSent(ctx context.Context, incidentID uuid.UUID) (bool, error) {
	sent, err := s.repo.CountSent(ctx, incidentID)
	return sent > 0, err
}

func (s *satisfactionService) ProcessDue(ctx context.Context) error {
	expired, err := s.repo.ListExpired(ctx, time.Now())
	if err != nil {
		return fmt.Errorf("list expired satisfaction attempts: %w", err)
	}
	for i := range expired {
		s.expire(ctx, &expired[i])
	}

	due, err := s.repo.ListDueRetries(ctx, time.Now())
	if err != nil {
		return fmt.Errorf("list due satisfaction resends: %w", err)
	}
	for i := range due {
		attempt := &due[i]
		now := time.Now()
		claimed, err := s.repo.ClaimRetry(ctx, attempt.ID, now, now.Add(s.limits().retryDelay))
		if err != nil || !claimed {
			continue
		}
		trigger, err := s.repo.FindTrigger(ctx, attempt.TriggerID)
		if err != nil {
			log.Printf("[satisfaction] failed to load trigger %s: %v", attempt.TriggerID, err)
			continue
		}
		s.send(ctx, attempt, trigger)
	}
	return nil
}

func (s *satisfactionService) expire(ctx context.Context, attempt *models.IncidentSatisfactionAttempt) {
	trigger, err := s.repo.FindTrigger(ctx, attempt.TriggerID)
	if err != nil {
		log.Printf("[satisfaction] failed to load trigger %s: %v", attempt.TriggerID, err)
		return
	}
	incident, err := s.incidentRepo.FindByID(ctx, attempt.IncidentID)
	if err != nil {
		log.Printf("[satisfaction] failed to load incident %s: %v", attempt.IncidentID, err)
		return
	}
	if !stillWaiting(incident, attempt, trigger) {
		if s.update(ctx, attempt, models.AttemptPending, map[string]interface{}{
			"status": models.AttemptCancelled, "reason": "incident left the evaluation state",
		}) {
			s.record(ctx, attempt.IncidentID, attempt.InitiatedByID, cancelledEntry("incident left the evaluation state"))
		}
		return
	}
	if s.update(ctx, attempt, models.AttemptPending, map[string]interface{}{"status": models.AttemptTimedOut}) {
		s.apply(ctx, attempt, trigger, models.EventTimeout, "")
	}
}

// refusedError shows the user a translated message and still matches ErrChatbotNotAccepted.
type refusedError struct{ message string }

func (e refusedError) Error() string { return e.message }

func (e refusedError) Unwrap() error { return ErrChatbotNotAccepted }

// chatbotNotAcceptedError is the message shown to the user whose transition was refused.
func chatbotNotAcceptedError(ctx context.Context) error {
	return refusedError{message: i18n.T(ctx, "chatbot_not_accepted")}
}
