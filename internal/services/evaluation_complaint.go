package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/automax/backend/internal/models"
	"github.com/google/uuid"
)

// CreateEvaluationComplaint opens a complaint for an incident whose citizen is not satisfied.
// While the incident already has an open complaint, that one's number is returned and
// created is false.
func (s *incidentService) CreateEvaluationComplaint(ctx context.Context, incidentID, actorID uuid.UUID) (number string, created bool, err error) {
	var open models.Incident
	err = s.db.WithContext(ctx).
		Joins("JOIN workflow_states ws ON ws.id = incidents.current_state_id").
		Where("incidents.source_incident_id = ? AND incidents.record_type = ? AND ws.state_type <> ?", incidentID, "complaint", "terminal").
		Limit(1).Find(&open).Error
	if err != nil {
		return "", false, fmt.Errorf("look for an open complaint: %w", err)
	}
	if open.IncidentNumber != "" {
		return open.IncidentNumber, false, nil
	}

	incident, err := s.incidentRepo.FindByID(ctx, incidentID)
	if err != nil {
		return "", false, fmt.Errorf("load incident: %w", err)
	}
	if incident.ClassificationID == nil {
		return "", false, errors.New("the incident has no classification")
	}
	workflows, err := s.workflowRepo.ListByRecordType(ctx, "complaint", true)
	if err != nil {
		return "", false, fmt.Errorf("list complaint workflows: %w", err)
	}
	workflow := complaintWorkflow(workflows, *incident.ClassificationID)
	if workflow == nil {
		return "", false, errors.New("there is no active complaint workflow")
	}

	source := incident.ID.String()
	req := &models.CreateComplaintRequest{
		Title:            fmt.Sprintf("Citizen not satisfied with %s", incident.IncidentNumber),
		Description:      fmt.Sprintf("Created automatically: the citizen was not satisfied with the outcome of %s.", incident.IncidentNumber),
		ClassificationID: incident.ClassificationID.String(),
		WorkflowID:       workflow.ID.String(),
		SourceIncidentID: &source,
		Channel:          incident.Channel,
		ReporterName:     incident.ReporterName,
		ReporterEmail:    incident.ReporterEmail,
		ReporterPhone:    incident.ReporterPhone,
		ReporterID:       optionalID(incident.ReporterID),
		DepartmentID:     optionalID(incident.DepartmentID),
		LocationID:       optionalID(incident.LocationID),
	}
	complaint, err := s.CreateComplaint(ctx, req, actorID)
	if err != nil {
		return "", false, err
	}
	return complaint.IncidentNumber, true, nil
}

// complaintWorkflow prefers a complaint workflow set up for the classification, and
// otherwise takes the first complaint workflow.
func complaintWorkflow(workflows []models.Workflow, classificationID uuid.UUID) *models.Workflow {
	var fallback *models.Workflow
	for i := range workflows {
		w := &workflows[i]
		// The repository also returns "both", which means incident and request.
		if w.RecordType != "complaint" && w.RecordType != "all" {
			continue
		}
		for _, c := range w.Classifications {
			if c.ID == classificationID {
				return w
			}
		}
		if fallback == nil {
			fallback = w
		}
	}
	return fallback
}

func optionalID(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}
