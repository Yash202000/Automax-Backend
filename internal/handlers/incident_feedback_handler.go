package handlers

import (
	"errors"
	"log"
	"strings"
	"time"

	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/repository"
	"github.com/automax/backend/internal/services"
	"github.com/automax/backend/pkg/constants"
	"github.com/automax/backend/pkg/i18n"
	"github.com/automax/backend/pkg/utils"
	"github.com/automax/backend/pkg/validation"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type IncidentFeedbackHandler struct {
	incidentRepo       repository.IncidentRepository
	publicFeedbackRepo repository.IncidentPublicFeedbackRepository
	satisfaction       services.SatisfactionService
}

func (h *IncidentFeedbackHandler) SetSatisfactionService(svc services.SatisfactionService) {
	h.satisfaction = svc
}

func NewIncidentFeedbackHandler(incidentRepo repository.IncidentRepository, publicFeedbackRepo repository.IncidentPublicFeedbackRepository) *IncidentFeedbackHandler {
	return &IncidentFeedbackHandler{incidentRepo: incidentRepo, publicFeedbackRepo: publicFeedbackRepo}
}

// CreateFeedback creates a feedback entry for an incident.
// POST /api/v1/incidents/:id/feedback
func (h *IncidentFeedbackHandler) CreateFeedback(c *fiber.Ctx) error {
	incidentID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "invalid_incident_id"))
	}

	var req models.IncidentFeedbackRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "invalid_request_body"))
	}

	if validationErrors := validation.ValidateStruct(c.UserContext(), &req); len(validationErrors) != 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"success": false,
			"errors":  validationErrors,
		})
	}

	userID, ok := c.Locals(constants.ContextKeys.UserID).(uuid.UUID)
	if !ok {
		return utils.ErrorResponse(c, fiber.StatusUnauthorized, i18n.T(c.UserContext(), "user_not_authenticated"))
	}

	incident, err := h.incidentRepo.FindByID(c.UserContext(), incidentID)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusNotFound, i18n.T(c.UserContext(), "incident_not_found"))
	}

	// Allow feedback from the reporter OR any user with incidents:transition permission (e.g., chatbot service account)
	isReporter := incident.ReporterID != nil && *incident.ReporterID == userID
	if !isReporter {
		if user, ok := c.Locals(constants.ContextKeys.User).(*models.User); ok && user != nil {
			hasPermission := false
			for _, role := range user.Roles {
				for _, perm := range role.Permissions {
					if perm.Code == "incidents:transition" {
						hasPermission = true
						break
					}
				}
				if hasPermission {
					break
				}
			}
			if !hasPermission {
				return utils.ErrorResponse(c, fiber.StatusForbidden, i18n.T(c.UserContext(), "only_reporter_can_submit"))
			}
		} else {
			return utils.ErrorResponse(c, fiber.StatusForbidden, i18n.T(c.UserContext(), "only_reporter_can_submit"))
		}
	}

	// A reply to an evaluation message. An incident can be evaluated several times, so the
	// one-submission checks below do not apply: the open attempt is the guard.
	if req.Satisfied != nil {
		return h.handleEvaluationReply(c, incidentID, userID, &req)
	}

	// Block duplicate WhatsApp chatbot submissions (transition_history_id IS NULL).
	// A regular agent feedback always has transition_history_id set, so this only
	// fires when the chatbot tries to submit a second time for the same incident.
	alreadySubmitted, err := h.incidentRepo.HasWhatsAppFeedback(c.UserContext(), incidentID)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_validate_feedback"))
	}
	if alreadySubmitted {
		return utils.ErrorResponse(c, fiber.StatusConflict, i18n.T(c.UserContext(), "feedback_already_submitted_whatsapp"))
	}

	// Block if public SMS feedback has already been submitted for this incident.
	if h.publicFeedbackRepo != nil {
		publicSubmitted, err := h.publicFeedbackRepo.HasSubmittedFeedback(c.UserContext(), incidentID)
		if err != nil {
			return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_validate_feedback"))
		}
		if publicSubmitted {
			return utils.ErrorResponse(c, fiber.StatusConflict, i18n.T(c.UserContext(), "feedback_already_submitted_incident"))
		}
	}

	feedback := &models.IncidentFeedback{
		IncidentID:  incidentID,
		Rating:      req.Rating,
		Comment:     req.Comment,
		CreatedByID: userID,
	}

	if err := h.incidentRepo.CreateFeedback(c.UserContext(), feedback); err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_create_feedback"))
	}

	// Re-fetch with CreatedBy preloaded
	created, err := h.incidentRepo.FindFeedbackByID(c.UserContext(), feedback.ID)
	if err != nil {
		return utils.SuccessResponse(c, fiber.StatusCreated, i18n.T(c.UserContext(), "feedback_created"), models.ToIncidentFeedbackResponse(feedback))
	}

	return utils.SuccessResponse(c, fiber.StatusCreated, i18n.T(c.UserContext(), "feedback_created"), models.ToIncidentFeedbackResponse(created))
}

func (h *IncidentFeedbackHandler) handleEvaluationReply(c *fiber.Ctx, incidentID, userID uuid.UUID, req *models.IncidentFeedbackRequest) error {
	satisfied := *req.Satisfied
	comment := strings.TrimSpace(req.Comment)
	if !satisfied && comment == "" {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "evaluation_reason_required"))
	}
	if h.satisfaction == nil {
		return utils.ErrorResponse(c, fiber.StatusConflict, i18n.T(c.UserContext(), "no_open_evaluation"))
	}

	now := time.Now()
	feedback := &models.IncidentFeedback{
		IncidentID:  incidentID,
		Rating:      req.Rating,
		Comment:     comment,
		CreatedByID: userID,
		Data:        &models.IncidentFeedbackData{Satisfied: &satisfied, SubmittedAt: &now},
	}
	if err := h.satisfaction.HandleReply(c.UserContext(), incidentID, satisfied, feedback); err != nil {
		if errors.Is(err, services.ErrNoOpenEvaluation) {
			return utils.ErrorResponse(c, fiber.StatusConflict, i18n.T(c.UserContext(), "no_open_evaluation"))
		}
		log.Printf("[satisfaction] failed to handle reply for incident %s: %v", incidentID, err)
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_create_feedback"))
	}
	resp := models.EvaluationReplyResponse{
		IncidentFeedbackResponse: models.ToIncidentFeedbackResponse(feedback),
		Satisfied:                satisfied,
	}
	// The reply is already saved, so a failed reload only leaves out the incident fields.
	if incident, err := h.incidentRepo.FindByIDWithRelations(c.UserContext(), incidentID); err != nil {
		log.Printf("[satisfaction] failed to reload incident %s after its reply: %v", incidentID, err)
	} else {
		resp.SatisfactionFlag = incident.SatisfactionFlag
		if state := incident.CurrentState; state != nil {
			resp.CurrentState = &models.EvaluationReplyState{ID: state.ID, Name: state.Name, NameAr: state.NameAr}
		}
	}
	return utils.SuccessResponse(c, fiber.StatusCreated, i18n.T(c.UserContext(), "feedback_created"), resp)
}

// ListAllFeedback returns all feedback entries across all incidents.
// GET /api/v1/incidents/feedback
func (h *IncidentFeedbackHandler) ListAllFeedback(c *fiber.Ctx) error {
	log.Println("hello feedback")
	feedbackList, err := h.incidentRepo.ListAllFeedback(c.UserContext())
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_fetch_feedback"))
	}

	responses := make([]models.IncidentFeedbackResponse, len(feedbackList))
	for i, f := range feedbackList {
		responses[i] = models.ToIncidentFeedbackResponse(&f)
	}

	return utils.SuccessResponse(c, fiber.StatusOK, i18n.T(c.UserContext(), "feedback_retrieved"), responses)
}

// ListFeedback returns all feedback entries for an incident.
// GET /api/v1/incidents/:id/feedback
func (h *IncidentFeedbackHandler) ListFeedback(c *fiber.Ctx) error {
	incidentID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "invalid_incident_id"))
	}

	feedbackList, err := h.incidentRepo.ListFeedback(c.UserContext(), incidentID)
	if err != nil {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, i18n.T(c.UserContext(), "failed_to_fetch_feedback"))
	}

	responses := make([]models.IncidentFeedbackResponse, len(feedbackList))
	for i, f := range feedbackList {
		responses[i] = models.ToIncidentFeedbackResponse(&f)
	}

	return utils.SuccessResponse(c, fiber.StatusOK, i18n.T(c.UserContext(), "feedback_retrieved"), responses)
}
