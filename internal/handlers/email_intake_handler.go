package handlers

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/automax/backend/internal/middleware"
	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/services"
	"github.com/automax/backend/pkg/constants"
	"github.com/automax/backend/pkg/i18n"
	"github.com/automax/backend/pkg/utils"
	"github.com/automax/backend/pkg/validation"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type EmailIntakeHandler struct {
	service      services.EmailIntakeService
	drafts       *IncidentDraftHandler
	actionLogSvc services.ActionLogService
}

func NewEmailIntakeHandler(service services.EmailIntakeService, drafts *IncidentDraftHandler, actionLogSvc services.ActionLogService) *EmailIntakeHandler {
	return &EmailIntakeHandler{service: service, drafts: drafts, actionLogSvc: actionLogSvc}
}

func emailAgent(c *fiber.Ctx) services.EmailAgent {
	a := services.EmailAgent{}
	a.UserID, _ = c.Locals(constants.ContextKeys.UserID).(uuid.UUID)
	a.Email, _ = c.Locals(constants.ContextKeys.Email).(string)
	if a.Name, _ = c.Locals(constants.ContextKeys.UserName).(string); a.Name == "" {
		a.Name = a.Email
	}
	return a
}

var cintrixMessages = map[string]string{
	"NOT_ALLOWED":            "email_intake_not_allowed",
	"NOT_FOUND":              "email_intake_not_found",
	"NOT_ASSIGNED":           "email_intake_not_assigned",
	"ALREADY_CLOSED":         "email_intake_already_closed",
	"ALREADY_LINKED":         "email_intake_already_linked",
	"REFERENCE_REQUIRED":     "email_intake_reference_required",
	"REASON_REQUIRED":        "email_intake_reason_required",
	"RELATED_EMAIL_REQUIRED": "email_intake_related_required",
	"CINTRIX_UNREACHABLE":    "email_intake_unreachable",
	"FILE_TOO_LARGE":         "email_intake_file_too_large",
}

func cintrixMessage(c *fiber.Ctx, code string) string {
	key, ok := cintrixMessages[code]
	if !ok {
		key = "email_intake_failed"
	}
	return i18n.T(c.UserContext(), key)
}

func (h *EmailIntakeHandler) respondError(c *fiber.Ctx, status int, code string) error {
	return h.respondMessage(c, status, code, cintrixMessage(c, code))
}

func (h *EmailIntakeHandler) respondMessage(c *fiber.Ctx, status int, code, msg string) error {
	c.Locals(utils.LocalErrorMessage, msg)
	return c.Status(status).JSON(utils.ErrorCodeResponse{Success: false, ErrorCode: code, Error: msg})
}

func (h *EmailIntakeHandler) fail(c *fiber.Ctx, err error) error {
	var ce *services.CintrixError
	var hasDraft *services.EmailHasDraftError
	switch {
	case errors.Is(err, services.ErrCintrixEmailNotConfigured):
		return utils.ErrorResponse(c, fiber.StatusServiceUnavailable, i18n.T(c.UserContext(), "cintrix_integration_not_configured"))
	case errors.Is(err, services.ErrDraftEmpty):
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), err.Error()))
	case errors.Is(err, services.ErrEmailNotAssigned):
		return h.respondError(c, fiber.StatusConflict, "NOT_ASSIGNED")
	case errors.Is(err, services.ErrEmailNotLinked):
		return h.respondError(c, fiber.StatusUnprocessableEntity, "REFERENCE_REQUIRED")
	case errors.Is(err, services.ErrCintrixFileTooLarge):
		return h.respondError(c, fiber.StatusRequestEntityTooLarge, "FILE_TOO_LARGE")
	case errors.Is(err, services.ErrEmailAlreadyLinked):
		return h.respondError(c, fiber.StatusConflict, "ALREADY_LINKED")
	case errors.As(err, &hasDraft):
		return h.respondMessage(c, fiber.StatusConflict, "HAS_DRAFT", i18n.Tf(c.UserContext(), "email_intake_has_draft", hasDraft.EmRef))
	case errors.As(err, &ce):
		c.Locals(utils.LocalErrorCause, ce.Error())
		switch ce.Status {
		case fiber.StatusForbidden, fiber.StatusNotFound, fiber.StatusConflict, fiber.StatusUnprocessableEntity:
			return h.respondError(c, ce.Status, services.CintrixErrorCode(ce))
		}
		// Not 401: it would log the user out.
		return h.respondError(c, fiber.StatusBadGateway, services.CintrixErrorCode(ce))
	}
	return utils.InternalErrorResponse(c, err, i18n.T(c.UserContext(), "internal_server_error"))
}

func (h *EmailIntakeHandler) ok(c *fiber.Ctx, data interface{}) error {
	return utils.SuccessResponse(c, fiber.StatusOK, i18n.T(c.UserContext(), "email_intake_success"), data)
}

func (h *EmailIntakeHandler) read(c *fiber.Ctx, path string) error {
	raw, err := h.service.FetchFromCintrix(c.UserContext(), emailAgent(c), path)
	if err != nil {
		return h.fail(c, err)
	}
	return h.ok(c, raw)
}

func (h *EmailIntakeHandler) log(c *fiber.Ctx, action, resourceID, description string) {
	if h.actionLogSvc == nil {
		return
	}
	middleware.LogAction(c, h.actionLogSvc, &services.LogActionParams{
		Action: action, Module: "email_intake", ResourceID: resourceID, Description: description, Status: "success",
	})
}

func (h *EmailIntakeHandler) withID(c *fiber.Ctx, fn func(id int64) error) error {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id < 1 {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "email_intake_invalid_id"))
	}
	return fn(id)
}

func (h *EmailIntakeHandler) List(c *fiber.Ctx) error {
	scope := c.Query("scope", "mine")
	if scope != "mine" && scope != "team" {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "email_intake_invalid_scope"))
	}
	return h.read(c, "/email/conversations?scope="+scope)
}

func (h *EmailIntakeHandler) Get(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		raw, link, err := h.service.OpenEmail(c.UserContext(), emailAgent(c), id)
		if err != nil {
			return h.fail(c, err)
		}
		return h.ok(c, fiber.Map{"conversation": raw, "link": link})
	})
}

func (h *EmailIntakeHandler) Earlier(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		return h.read(c, fmt.Sprintf("/email/conversations/%d/earlier", id))
	})
}

func (h *EmailIntakeHandler) RejectReasons(c *fiber.Ctx) error {
	return h.read(c, "/email/reject-reasons")
}

func (h *EmailIntakeHandler) DownloadAttachment(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		data, err := h.service.DownloadAttachment(c.UserContext(), emailAgent(c), id)
		if err != nil {
			return h.fail(c, err)
		}
		// Untrusted: the browser must not render it.
		c.Set(fiber.HeaderContentType, fiber.MIMEOctetStream)
		c.Set(fiber.HeaderContentDisposition, "attachment")
		c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Send(data)
	})
}

func (h *EmailIntakeHandler) CreateDraft(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		req, ok, err := h.drafts.parseSaveRequest(c)
		if !ok {
			return err
		}
		ctx := c.UserContext()
		draftID, err := h.service.CreateDraft(ctx, emailAgent(c), id, &req)
		if err != nil {
			return h.fail(c, err)
		}
		draft, err := h.drafts.service.Get(ctx, draftID, draftOwner(c))
		if err != nil {
			return h.fail(c, err)
		}
		h.log(c, "create", draftID.String(), fmt.Sprintf("Created incident draft %s from email %d", draft.DraftNumber, id))
		return utils.SuccessResponse(c, fiber.StatusCreated, i18n.T(ctx, "incident_draft_created"), draft)
	})
}

func (h *EmailIntakeHandler) Close(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		var req models.EmailIntakeCloseRequest
		if err := c.BodyParser(&req); err != nil {
			return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(c.UserContext(), "invalid_request_body"))
		}
		if errs := validation.ValidateStruct(c.UserContext(), &req); len(errs) != 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"success": false, "errors": errs})
		}
		raw, err := h.service.Close(c.UserContext(), emailAgent(c), id, &req)
		if err != nil {
			return h.fail(c, err)
		}
		h.log(c, "close", strconv.FormatInt(id, 10), fmt.Sprintf("Closed email %d as %s", id, req.Outcome))
		return h.ok(c, raw)
	})
}

func (h *EmailIntakeHandler) Release(c *fiber.Ctx) error {
	return h.withID(c, func(id int64) error {
		raw, err := h.service.Release(c.UserContext(), emailAgent(c), id)
		if err != nil {
			return h.fail(c, err)
		}
		h.log(c, "release", strconv.FormatInt(id, 10), fmt.Sprintf("Released email %d to the queue", id))
		return h.ok(c, raw)
	})
}

func (h *EmailIntakeHandler) ReturnAll(c *fiber.Ctx) error {
	raw, err := h.service.ReturnAll(c.UserContext(), emailAgent(c))
	if err != nil {
		return h.fail(c, err)
	}
	h.log(c, "return_all", "", "Returned all own emails to the queue")
	return h.ok(c, raw)
}
