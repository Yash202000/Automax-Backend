package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/repository"
	"github.com/automax/backend/pkg/constants"
	"github.com/google/uuid"
)

var (
	ErrEmailNotAssigned   = errors.New("email is not assigned to this agent")
	ErrEmailNotLinked     = errors.New("email has no draft or incident")
	ErrEmailAlreadyLinked = errors.New("email already has a draft or incident")
)

type EmailHasDraftError struct{ EmRef string }

func (e *EmailHasDraftError) Error() string { return "agent has a draft for email " + e.EmRef }

type EmailIntakeService interface {
	FetchFromCintrix(ctx context.Context, agent EmailAgent, path string) (json.RawMessage, error)
	// OpenEmail is recorded in the Cintrix audit log.
	OpenEmail(ctx context.Context, agent EmailAgent, id int64) (json.RawMessage, *models.EmailIntakeLinkInfo, error)
	DownloadAttachment(ctx context.Context, agent EmailAgent, attachmentID int64) ([]byte, error)
	// CreateDraft leaves the email open; Close is called after the files are uploaded.
	CreateDraft(ctx context.Context, agent EmailAgent, id int64, form *models.IncidentDraftSaveRequest) (draftID uuid.UUID, err error)
	Close(ctx context.Context, agent EmailAgent, id int64, req *models.EmailIntakeCloseRequest) (json.RawMessage, error)
	Release(ctx context.Context, agent EmailAgent, id int64) (json.RawMessage, error)
	ReturnAll(ctx context.Context, agent EmailAgent) (json.RawMessage, error)
}

type emailIntakeService struct {
	api          *CintrixEmailClient
	repo         repository.EmailIntakeRepository
	maxFileBytes int64
}

func NewEmailIntakeService(api *CintrixEmailClient, repo repository.EmailIntakeRepository, maxFileBytes int64) EmailIntakeService {
	return &emailIntakeService{api: api, repo: repo, maxFileBytes: maxFileBytes}
}

type cintrixEmail struct {
	EmRef  string `json:"em_ref"`
	CanAct bool   `json:"can_act"`
}

func conversationPath(id int64, suffix string) string {
	return fmt.Sprintf("/email/conversations/%d%s", id, suffix)
}

func (s *emailIntakeService) FetchFromCintrix(ctx context.Context, agent EmailAgent, path string) (json.RawMessage, error) {
	return s.api.Call(ctx, agent, http.MethodGet, path, nil)
}

func (s *emailIntakeService) OpenEmail(ctx context.Context, agent EmailAgent, id int64) (json.RawMessage, *models.EmailIntakeLinkInfo, error) {
	raw, err := s.api.Call(ctx, agent, http.MethodGet, conversationPath(id, ""), nil)
	if err != nil {
		return nil, nil, err
	}
	link, err := s.repo.FindLink(ctx, id)
	if err != nil || link == nil {
		return raw, nil, err
	}
	return raw, linkInfo(link, agent), nil
}

func (s *emailIntakeService) DownloadAttachment(ctx context.Context, agent EmailAgent, attachmentID int64) ([]byte, error) {
	return s.api.Download(ctx, agent, attachmentID, s.maxFileBytes)
}

// Only the draft's owner can open it, so they must finish the email.
func (s *emailIntakeService) refuseOwnDraft(ctx context.Context, agent EmailAgent, id int64) error {
	link, err := s.repo.FindLink(ctx, id)
	if err != nil {
		return err
	}
	if link != nil && linkInfo(link, agent).CanOpenDraft {
		return &EmailHasDraftError{EmRef: link.EmRef}
	}
	return nil
}

func (s *emailIntakeService) Release(ctx context.Context, agent EmailAgent, id int64) (json.RawMessage, error) {
	if err := s.refuseOwnDraft(ctx, agent, id); err != nil {
		return nil, err
	}
	return s.api.Call(ctx, agent, http.MethodPost, conversationPath(id, "/release"), map[string]string{"request_id": uuid.NewString()})
}

func (s *emailIntakeService) ReturnAll(ctx context.Context, agent EmailAgent) (json.RawMessage, error) {
	raw, err := s.api.Call(ctx, agent, http.MethodGet, "/email/conversations?scope=mine", nil)
	if err != nil {
		return nil, err
	}
	var mine struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &mine); err != nil {
		return nil, fmt.Errorf("read own emails: %w", err)
	}
	for _, email := range mine.Items {
		if err := s.refuseOwnDraft(ctx, agent, email.ID); err != nil {
			return nil, err
		}
	}
	agentID, err := s.api.AgentID(ctx, agent)
	if err != nil {
		return nil, err
	}
	return s.api.Call(ctx, agent, http.MethodPost, fmt.Sprintf("/email/agents/%d/return-all", agentID), map[string]string{"request_id": uuid.NewString()})
}

func (s *emailIntakeService) Close(ctx context.Context, agent EmailAgent, id int64, req *models.EmailIntakeCloseRequest) (json.RawMessage, error) {
	link, err := s.repo.FindLink(ctx, id)
	if err != nil {
		return nil, err
	}
	if link != nil && req.Outcome != "converted" {
		return nil, ErrEmailAlreadyLinked
	}
	body := map[string]interface{}{"outcome": req.Outcome, "request_id": uuid.NewString()}
	switch req.Outcome {
	case "converted":
		if link == nil {
			return nil, ErrEmailNotLinked
		}
		body["reference"] = link.DraftNumber
		if link.IncidentID != nil {
			body["reference"] = link.IncidentNumber
		}
	case "rejected":
		body["reason_code"] = req.ReasonCode
		if req.RelatedTo != nil {
			body["related_to"] = *req.RelatedTo
		}
	}
	return s.api.Call(ctx, agent, http.MethodPost, conversationPath(id, "/close"), body)
}

func (s *emailIntakeService) CreateDraft(ctx context.Context, agent EmailAgent, id int64, form *models.IncidentDraftSaveRequest) (uuid.UUID, error) {
	if IsDraftDataEmpty(&form.Data) {
		return uuid.Nil, ErrDraftEmpty
	}
	link, err := s.repo.FindLink(ctx, id)
	if err != nil {
		return uuid.Nil, err
	}
	if link != nil {
		return uuid.Nil, ErrEmailAlreadyLinked
	}
	raw, err := s.api.Call(ctx, agent, http.MethodGet, conversationPath(id, ""), nil)
	if err != nil {
		return uuid.Nil, err
	}
	var email cintrixEmail
	if err := json.Unmarshal(raw, &email); err != nil {
		return uuid.Nil, fmt.Errorf("read email %d: %w", id, err)
	}
	if !email.CanAct {
		return uuid.Nil, ErrEmailNotAssigned
	}

	form.Data.Source = constants.INCIDENT_SOURCE.EMAIL
	draft, err := buildDraft(form)
	if err != nil {
		return uuid.Nil, err
	}
	draft.CreatedBy = agent.UserID
	link = &models.EmailIntakeLink{
		ConversationID: id,
		EmRef:          clipRunes(email.EmRef, 50),
		CreatedBy:      agent.UserID,
	}
	if err := s.repo.CreateDraftWithLink(ctx, draft, link); err != nil {
		if IsUniqueViolation(err) {
			return uuid.Nil, ErrEmailAlreadyLinked
		}
		return uuid.Nil, err
	}
	return draft.ID, nil
}

func linkInfo(link *models.EmailIntakeLink, agent EmailAgent) *models.EmailIntakeLinkInfo {
	info := &models.EmailIntakeLinkInfo{DraftNumber: link.DraftNumber, IncidentID: link.IncidentID, IncidentNumber: link.IncidentNumber}
	if link.IncidentID == nil {
		info.DraftID = &link.DraftID
		info.CanOpenDraft = link.CreatedBy == agent.UserID
	}
	return info
}

func CintrixErrorCode(e *CintrixError) string {
	switch {
	case e.Status == 0:
		return "CINTRIX_UNREACHABLE"
	case e.Status == http.StatusUnauthorized:
		return "CINTRIX_UNAUTHORIZED"
	case e.Code != "":
		return e.Code
	}
	return "CINTRIX_ERROR"
}
