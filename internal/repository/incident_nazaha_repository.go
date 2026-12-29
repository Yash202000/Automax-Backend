package repository

import (
	"context"
	"strings"

	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/pkg/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Queries used only by Nazaha.

// ListByCallerNumber returns a caller's earlier incidents, newest first.
func (r *incidentRepository) ListByCallerNumber(ctx context.Context, callerNumber string) ([]models.CallerPreviousReport, error) {
	var reports []models.CallerPreviousReport
	err := r.db.WithContext(ctx).
		Table("incidents AS i").
		Select(`i.id, i.incident_number, i.created_at,
			COALESCE(cl.name, '') AS classification_name, COALESCE(cl.name_ar, '') AS classification_name_ar,
			COALESCE(ws.name, '') AS status_name, COALESCE(ws.name_ar, '') AS status_name_ar`).
		Joins("LEFT JOIN classifications cl ON cl.id = i.classification_id").
		Joins("LEFT JOIN workflow_states ws ON ws.id = i.current_state_id").
		// Match every way the number may have been saved (+966…, 966…, 05…).
		Where("i.caller_number IN ? AND i.deleted_at IS NULL", utils.MobileMatchVariants(callerNumber)).
		Order("i.created_at DESC").
		Scan(&reports).Error
	return reports, err
}

// CreatePreviousReportLinks links an incident to its previous reports.
func (r *incidentRepository) CreatePreviousReportLinks(ctx context.Context, incidentID uuid.UUID, previousIDs []uuid.UUID) error {
	if len(previousIDs) == 0 {
		return nil
	}
	links := make([]models.IncidentPreviousReport, 0, len(previousIDs))
	for _, id := range previousIDs {
		links = append(links, models.IncidentPreviousReport{IncidentID: incidentID, PreviousIncidentID: id})
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&links).Error
}

// LoadNazahaRelations loads the authority, linked incident and reporter nationality.
func (r *incidentRepository) LoadNazahaRelations(ctx context.Context, incident *models.Incident) error {
	db := r.db.WithContext(ctx)

	if incident.ConcernedAuthorityID != nil {
		authority, err := findLookupValue(db, *incident.ConcernedAuthorityID)
		if err != nil {
			return err
		}
		incident.ConcernedAuthority = authority
	}

	if incident.Reporter != nil && incident.Reporter.NationalityID != nil {
		nationality, err := findLookupValue(db, *incident.Reporter.NationalityID)
		if err != nil {
			return err
		}
		incident.Reporter.Nationality = nationality
	}

	if incident.LinkedIncidentID != nil {
		var linked models.Incident
		if err := db.Select("id", "incident_number").First(&linked, "id = ?", *incident.LinkedIncidentID).Error; err == nil {
			incident.LinkedIncident = &linked
		} else if err != gorm.ErrRecordNotFound {
			return err
		}
	}
	return nil
}

// ListPreviousReports returns the previous reports linked to an incident.
func (r *incidentRepository) ListPreviousReports(ctx context.Context, incidentID uuid.UUID) ([]models.IncidentRef, error) {
	var refs []models.IncidentRef
	err := r.db.WithContext(ctx).
		Table("incident_previous_reports AS p").
		Select("i.id, i.incident_number").
		Joins("JOIN incidents i ON i.id = p.previous_incident_id AND i.deleted_at IS NULL").
		Where("p.incident_id = ?", incidentID).
		Order("i.created_at DESC").
		Scan(&refs).Error
	return refs, err
}

// ReplacePreviousReportLinks replaces the previous reports linked to an incident.
func (r *incidentRepository) ReplacePreviousReportLinks(ctx context.Context, incidentID uuid.UUID, previousIDs []uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("incident_id = ?", incidentID).Delete(&models.IncidentPreviousReport{}).Error; err != nil {
			return err
		}
		if len(previousIDs) == 0 {
			return nil
		}
		links := make([]models.IncidentPreviousReport, 0, len(previousIDs))
		for _, id := range previousIDs {
			links = append(links, models.IncidentPreviousReport{IncidentID: incidentID, PreviousIncidentID: id})
		}
		return tx.Create(&links).Error
	})
}

// findLookupValue loads a lookup value, including deleted ones; nil when missing.
func findLookupValue(db *gorm.DB, id uuid.UUID) (*models.LookupValue, error) {
	var value models.LookupValue
	err := db.Unscoped().First(&value, "id = ?", id).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// maxNameSearchWords is the most search words matched on the name; longer
// searches don't match by name.
const maxNameSearchWords = 10

// reporterFullName is the contact's full name with أ, إ and آ written as ا.
const reporterFullName = "translate(concat_ws(' ', u.first_name, u.middle_name, u.last_name), 'أإآ', 'ااا')"

// alefReplacer writes أ, إ and آ as ا, so all alef forms match each other.
var alefReplacer = strings.NewReplacer("أ", "ا", "إ", "ا", "آ", "ا")

// reporterNameCondition matches incidents whose reporter name has every search
// word. Uncooperative reporters never match.
func reporterNameCondition(search string) clause.Expr {
	words := strings.Fields(alefReplacer.Replace(search))
	if len(words) == 0 || len(words) > maxNameSearchWords {
		return clause.Expr{SQL: "FALSE"}
	}
	args := []interface{}{models.CooperationStatusUncooperative}
	likes := make([]string, len(words))
	for i, w := range words {
		likes[i] = reporterFullName + " ILIKE ?"
		args = append(args, "%"+escapeLike(w)+"%")
	}
	cond := "incidents.cooperation_status <> ? AND incidents.reporter_id IS NOT NULL" +
		" AND (incidents.created_by_id IS NULL OR incidents.created_by_id <> incidents.reporter_id)" +
		" AND EXISTS (SELECT 1 FROM users u WHERE u.id = incidents.reporter_id AND " + strings.Join(likes, " AND ") + ")"
	return clause.Expr{SQL: cond, Vars: args}
}

// MatchReporterName returns the incidents whose reporter name matches the search.
func (r *incidentRepository) MatchReporterName(ctx context.Context, ids []uuid.UUID, search string) (map[uuid.UUID]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var matched []uuid.UUID
	if err := r.db.WithContext(ctx).Model(&models.Incident{}).
		Where("incidents.id IN ?", ids).
		Where(reporterNameCondition(search)).
		Pluck("incidents.id", &matched).Error; err != nil {
		return nil, err
	}
	result := make(map[uuid.UUID]bool, len(matched))
	for _, id := range matched {
		result[id] = true
	}
	return result, nil
}

// nazahaMilestoneJoin joins, as alias, the latest transition whose code is in the
// list bound to the named parameter param. Codes are trimmed (some hold a leading
// tab) and lowercased.
func nazahaMilestoneJoin(alias, param string) string {
	return `LEFT JOIN LATERAL (
    SELECT TRIM(CONCAT_WS(' ', pu.first_name, pu.last_name)) AS by_name, h.transitioned_at AS at
    FROM incident_transition_histories h
    JOIN workflow_transitions wt ON wt.id = h.transition_id
        AND LOWER(BTRIM(wt.code, E' \t\r\n')) IN @` + param + `
    LEFT JOIN users pu ON pu.id = h.performed_by_id
    WHERE h.incident_id = i.id
    ORDER BY h.transitioned_at DESC LIMIT 1
) ` + alias + ` ON true
`
}

// GetNazahaReportData returns the incident data of the Nazaha incident report.
func (r *incidentRepository) GetNazahaReportData(ctx context.Context, incidentID uuid.UUID) (*models.NazahaReportData, error) {
	var result models.NazahaReportData
	sql := `
SELECT
    i.id, i.incident_number, COALESCE(i.title, '') AS title,
    COALESCE(i.source, '') AS source, COALESCE(i.record_type, '') AS record_type,
    i.created_at, i.sla_breached,
    i.classification_id, i.location_id, i.latitude, i.longitude,
    COALESCE(i.caller_number, '')      AS caller_number,
    COALESCE(i.content, '')            AS content,
    COALESCE(i.notes, '')              AS notes,
    COALESCE(i.cooperation_status, '') AS cooperation_status,
    COALESCE(i.street, '')             AS street,
    i.additional_location_details, i.report_region, i.report_city, i.report_address,
    COALESCE(pr.label, '')             AS priority_label,
    COALESCE(pr.label_ar, '')          AS priority_label_ar,
    COALESCE(pr.name, '')              AS priority_name,
    COALESCE(pr.name_ar, '')           AS priority_name_ar,
    COALESCE(pr.color, '')             AS priority_color,
    i.reporter_id, i.created_by_id,
    COALESCE(li.incident_number, '')   AS linked_incident_number,
    COALESCE(auth.name, '')            AS authority_name,
    COALESCE(auth.name_ar, '')         AS authority_name_ar,
    COALESCE(ws.name, '')              AS status_name,
    COALESCE(ws.name_ar, '')           AS status_name_ar,
    COALESCE(ws.color, '')             AS status_color,
    COALESCE(NULLIF(TRIM(CONCAT_WS(' ', cb.first_name, cb.last_name)), ''), i.created_by_name, '') AS created_by_name,
    COALESCE(NULLIF((
        -- chr(31) separator, as names can contain commas; primary assignee first.
        SELECT string_agg(n.name, chr(31) ORDER BY n.is_primary DESC, n.name)
        FROM (
            SELECT NULLIF(TRIM(CONCAT_WS(' ', u2.first_name, u2.last_name)), '') AS name,
                   (u2.id = i.assignee_id) IS TRUE AS is_primary
            FROM incident_assignees ia2
            JOIN users u2 ON u2.id = ia2.user_id
            WHERE ia2.incident_id = i.id
        ) n
    ), ''), TRIM(CONCAT_WS(' ', asn.first_name, asn.last_name)), '') AS assignees_name,
    COALESCE(reg.by_name, '') AS registered_by_name, reg.at AS registered_at,
    COALESCE(rev.by_name, '') AS assigned_by_name, rev.at AS assigned_at,
    COALESCE(sub.by_name, '') AS submitted_by_name, sub.at AS submitted_at
FROM incidents i
` + nazahaMilestoneJoin("reg", "register") + nazahaMilestoneJoin("rev", "assign") + nazahaMilestoneJoin("sub", "submit") + `LEFT JOIN LATERAL (
    SELECT lc.name AS label, lc.name_ar AS label_ar, lv.name, lv.name_ar, lv.color
    FROM incident_lookup_values ilv
    JOIN lookup_values lv     ON lv.id = ilv.lookup_value_id
    JOIN lookup_categories lc ON lc.id = lv.category_id AND lc.code = 'PRIORITY'
    WHERE ilv.incident_id = i.id
    LIMIT 1
) pr ON true
LEFT JOIN incidents li        ON li.id = i.linked_incident_id AND li.deleted_at IS NULL
LEFT JOIN lookup_values auth  ON auth.id = i.concerned_authority_id
LEFT JOIN workflow_states ws  ON ws.id = i.current_state_id
LEFT JOIN users cb            ON cb.id = i.created_by_id
LEFT JOIN users asn           ON asn.id = i.assignee_id
WHERE i.id = @id AND i.deleted_at IS NULL`
	if err := r.db.WithContext(ctx).Raw(sql, map[string]any{
		"register": models.NazahaRegisterTransitionCodes,
		"assign":   models.NazahaAssignForReviewTransitionCodes,
		"submit":   models.NazahaSubmitTo980TransitionCodes,
		"id":       incidentID,
	}).Scan(&result).Error; err != nil {
		return nil, err
	}
	if result.ID == uuid.Nil {
		return nil, gorm.ErrRecordNotFound
	}
	return &result, nil
}
