package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/automax/backend/internal/middleware"
	"github.com/automax/backend/internal/models"
	"github.com/automax/backend/internal/services"
	"github.com/automax/backend/pkg/i18n"
	"github.com/automax/backend/pkg/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// Nazaha incident report, kept separate from the shared report (incident_report.go).

// nazahaReportBundle holds the data of one incident report.
type nazahaReportBundle struct {
	Data            *models.NazahaReportData
	Classification  string
	Location        string
	PreviousReports []string
	ReporterHidden  bool
	Reporter        models.ReporterDetailsResponse
	Attachments     []models.IncidentReportAttachment
	Revisions       []models.IncidentReportRevision
}

// biLabel is a label printed in English and Arabic side by side.
type biLabel struct{ En, Ar string }

var nzl = struct {
	Title, ReportData, CallerDetails, Processing, Cooperation, ReporterData,
	ReportDetails, ReporterLocation, ReportLocation, Attachments, StatusWorkflow, Revisions,
	AttCreation, AttClosure, AttOther,
	ReportNumber, ReportDate, PreviousReports, LinkedReport, ReportTitle, Source, RecordType,
	CallerNumber,
	Classification, ProcessingBranch, Priority, Authority, AttachmentsField,
	CooperationField,
	ReporterName, Nationality, NationalID, Mobile, HomePhone, ReporterAddress, WorkAddress, Email, Gender,
	Content, Notes,
	Region, AdditionalLocation, Longitude, Latitude,
	ReportRegion, ReportCity, ReportAddress,
	Status, SLABreached, CreatedBy, AssignedTo,
	RegisteredBy, RegisteredAt, AssignedBy, AssignedAt, SubmittedBy, SubmittedAt,
	ColNo, ColFileName, ColType, ColSize, ColUploadedBy,
	ColDate, ColName, ColAction, ColOldValue, ColNewValue biLabel
}{
	Title:            biLabel{"Report", "بلاغ"},
	ReportData:       biLabel{"1. Report Data", "بيانات البلاغ"},
	CallerDetails:    biLabel{"Caller Details", "بيانات المتصل"},
	Processing:       biLabel{"2. Processing", "معالجة"},
	Cooperation:      biLabel{"3. Reporter Cooperation", "تعاون المبلغ"},
	ReporterData:     biLabel{"4. Reporter Data", "بيانات المبلغ"},
	ReportDetails:    biLabel{"5. Report Details", "تفاصيل البلاغ"},
	ReporterLocation: biLabel{"6. Reporter Location", "موقع المبلغ"},
	ReportLocation:   biLabel{"7. Report Location", "موقع البلاغ"},
	Attachments:      biLabel{"Attachments", "المرفقات"},
	StatusWorkflow:   biLabel{"Status & Workflow", "الحالة وسير العمل"},
	Revisions:        biLabel{"Revision History", "سجل التعديلات"},
	AttCreation:      biLabel{"Creation Attachments", "مرفقات الإنشاء"},
	AttClosure:       biLabel{"Closure Attachments", "مرفقات الإغلاق"},
	AttOther:         biLabel{"Other Attachments", "مرفقات أخرى"},

	ReportNumber:    biLabel{"Report Number", "رقم البلاغ"},
	ReportDate:      biLabel{"Report Date & Time", "تاريخ ووقت البلاغ"},
	PreviousReports: biLabel{"Previous Reports", "البلاغات السابقة"},
	LinkedReport:    biLabel{"Link to Previous Report", "الربط ببلاغ سابق"},
	ReportTitle:     biLabel{"Title", "العنوان"},
	Source:          biLabel{"Source", "المصدر"},
	RecordType:      biLabel{"Record Type", "نوع السجل"},

	CallerNumber: biLabel{"Caller Number", "رقم المتصل"},

	Classification:   biLabel{"Classification", "التصنيف"},
	ProcessingBranch: biLabel{"Report Processing Branch", "فرع معالجة البلاغ"},
	Priority:         biLabel{"Priority", "الأولوية"},
	Authority:        biLabel{"Concerned Authority", "الجهة المعنية بالبلاغ"},
	AttachmentsField: biLabel{"Attachments", "مرفقات"},

	CooperationField: biLabel{"Cooperation", "التعاون"},

	ReporterName:    biLabel{"Reporter Name", "اسم المبلغ"},
	Nationality:     biLabel{"Nationality", "الجنسية"},
	NationalID:      biLabel{"ID Number", "رقم الهوية"},
	Mobile:          biLabel{"Mobile Number", "رقم الجوال"},
	HomePhone:       biLabel{"Home Phone Number", "رقم هاتف المنزل"},
	ReporterAddress: biLabel{"Reporter Address", "عنوان المبلغ"},
	WorkAddress:     biLabel{"Work Address", "عنوان العمل"},
	Email:           biLabel{"Email", "البريد الإلكتروني"},
	Gender:          biLabel{"Gender", "الجنس"},

	Content: biLabel{"Content", "المضمون"},
	Notes:   biLabel{"Notes", "الملاحظات"},

	Region:             biLabel{"Region", "المنطقة"},
	AdditionalLocation: biLabel{"Additional Location Details", "تفاصيل إضافية عن الموقع"},
	Longitude:          biLabel{"Longitude", "خط الطول"},
	Latitude:           biLabel{"Latitude", "خط العرض"},

	ReportRegion:  biLabel{"Region", "المنطقة"},
	ReportCity:    biLabel{"City", "المدينة"},
	ReportAddress: biLabel{"Address", "العنوان"},

	Status:       biLabel{"Status", "الحالة"},
	SLABreached:  biLabel{"SLA Breached", "تجاوز مدة الخدمة"},
	CreatedBy:    biLabel{"Created By", "أنشئ بواسطة"},
	AssignedTo:   biLabel{"Assigned To", "مسند إلى"},
	RegisteredBy: biLabel{"Registered By", "سُجّل بواسطة"},
	RegisteredAt: biLabel{"Registered At", "تاريخ التسجيل"},
	AssignedBy:   biLabel{"Assigned for Review By", "أُحيل للمراجعة بواسطة"},
	AssignedAt:   biLabel{"Assigned for Review At", "تاريخ الإحالة للمراجعة"},
	SubmittedBy:  biLabel{"Submitted to 980 Inbox By", "أُرسل إلى صندوق بلاغات 980 بواسطة"},
	SubmittedAt:  biLabel{"Submitted to 980 Inbox At", "تاريخ الإرسال إلى صندوق بلاغات 980"},

	ColNo:         biLabel{"#", ""},
	ColFileName:   biLabel{"File name", "اسم الملف"},
	ColType:       biLabel{"Type", "النوع"},
	ColSize:       biLabel{"Size", "الحجم"},
	ColUploadedBy: biLabel{"Uploaded by", "رفع بواسطة"},

	ColDate:     biLabel{"Date", "التاريخ"},
	ColName:     biLabel{"Name", "الاسم"},
	ColAction:   biLabel{"Action", "الإجراء"},
	ColOldValue: biLabel{"Old Value", "القيمة القديمة"},
	ColNewValue: biLabel{"New Value", "القيمة الجديدة"},
}

// nazahaRecordTypesAr translates record types (Nazaha also uses "report").
var nazahaRecordTypesAr = map[string]string{
	"report": "بلاغ", "incident": "بلاغ", "request": "طلب", "complaint": "شكوى", "query": "استفسار",
}

// nazahaReportLang is the language of the report values; labels are always bilingual.
func nazahaReportLang(c *fiber.Ctx) bool {
	return c.Query("lang", "ar") != "en"
}

// generateNazahaReport serves GET /incidents/:id/report for Nazaha (pdf, html or json).
func (h *IncidentHandler) generateNazahaReport(c *fiber.Ctx, id uuid.UUID, format string) error {
	ctx := c.UserContext()
	if format != "pdf" && format != "html" && format != "json" {
		return utils.ErrorResponse(c, fiber.StatusBadRequest, i18n.T(ctx, "use_format_pdf_html_json"))
	}
	isArabic := nazahaReportLang(c)
	bundle, lerr := h.loadNazahaReportBundle(ctx, id, isArabic)
	if lerr != nil {
		return utils.ErrorResponse(c, lerr.Status, i18n.T(ctx, lerr.Key))
	}
	now := time.Now().In(appTimezone(h.cfg.Report.AppRegion))
	if format == "json" {
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="incident_%s_%s.json"`,
			bundle.Data.IncidentNumber, now.Format("20060102")))
		return c.JSON(fiber.Map{
			"generated_at": now.Format(time.RFC3339),
			"incident":     h.nazahaReportJSON(bundle, isArabic),
		})
	}
	htmlBytes := h.buildNazahaReportHTML(ctx, []*nazahaReportBundle{bundle}, isArabic)
	if format == "html" {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.Send(htmlBytes)
	}
	pdfData, msg := h.renderNazahaPDF(ctx, htmlBytes)
	if msg != "" {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, msg)
	}
	c.Set("Content-Type", "application/pdf")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="incident_%s_%s.pdf"`,
		bundle.Data.IncidentNumber, now.Format("20060102")))
	return c.Send(pdfData)
}

// generateNazahaCombinedReport serves POST /incidents/report for Nazaha, one incident per page.
func (h *IncidentHandler) generateNazahaCombinedReport(c *fiber.Ctx, ids []uuid.UUID, format string) error {
	ctx := c.UserContext()
	isArabic := nazahaReportLang(c)
	bundles := make([]*nazahaReportBundle, 0, len(ids))
	for _, id := range ids {
		bundle, lerr := h.loadNazahaReportBundle(ctx, id, isArabic)
		if lerr != nil {
			return utils.ErrorResponse(c, lerr.Status, i18n.T(ctx, lerr.Key))
		}
		bundles = append(bundles, bundle)
	}

	type reportedIncident struct {
		ID             uuid.UUID `json:"id"`
		IncidentNumber string    `json:"incident_number"`
	}
	reported := make([]reportedIncident, len(bundles))
	numbers := make([]string, len(bundles))
	for i, bd := range bundles {
		reported[i] = reportedIncident{ID: ids[i], IncidentNumber: bd.Data.IncidentNumber}
		numbers[i] = bd.Data.IncidentNumber
	}
	desc := fmt.Sprintf("Combined incident report (%s) generated for %d incidents: %s", format, len(bundles), strings.Join(numbers, ", "))
	if len(desc) > 500 { // action_logs.description is varchar(500); the full list is in new_value
		desc = desc[:497] + "..."
	}
	if h.actionLogSvc != nil {
		middleware.LogAction(c, h.actionLogSvc, &services.LogActionParams{
			Action:      "generate_combined_report",
			Module:      "incidents",
			Description: desc,
			NewValue:    map[string]any{"count": len(reported), "incidents": reported},
		})
	}

	htmlBytes := h.buildNazahaReportHTML(ctx, bundles, isArabic)
	if format == "html" {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.Send(htmlBytes)
	}
	pdfData, msg := h.renderNazahaPDF(ctx, htmlBytes)
	if msg != "" {
		return utils.ErrorResponse(c, fiber.StatusInternalServerError, msg)
	}
	c.Set("Content-Type", "application/pdf")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="incidents_%d_%s.pdf"`,
		len(bundles), time.Now().In(appTimezone(h.cfg.Report.AppRegion)).Format("20060102")))
	return c.Send(pdfData)
}

// loadNazahaReportBundle collects the data of one Nazaha incident report.
func (h *IncidentHandler) loadNazahaReportBundle(ctx context.Context, id uuid.UUID, isArabic bool) (*nazahaReportBundle, *reportLoadError) {
	data, err := h.incidentRepo.GetNazahaReportData(ctx, id)
	if err != nil {
		return nil, &reportLoadError{fiber.StatusNotFound, "incident_not_found"}
	}
	bd := &nazahaReportBundle{Data: data}

	if data.ClassificationID != nil {
		bd.Classification, _ = h.classificationRepo.FetchClassificationFullPathByID(ctx, *data.ClassificationID)
		if isArabic {
			if p, perr := h.incidentRepo.GetReportHierarchyPathAr(ctx, "classifications", *data.ClassificationID); perr == nil && p != "" {
				bd.Classification = p
			}
		}
	}
	if data.LocationID != nil {
		bd.Location, _ = h.locationRepo.FetchLocationFullPathByID(ctx, *data.LocationID)
		if isArabic {
			if p, perr := h.incidentRepo.GetReportHierarchyPathAr(ctx, "locations", *data.LocationID); perr == nil && p != "" {
				bd.Location = p
			}
		}
	}

	if refs, perr := h.incidentRepo.ListPreviousReports(ctx, id); perr == nil {
		for _, ref := range refs {
			bd.PreviousReports = append(bd.PreviousReports, ref.IncidentNumber)
		}
	}

	// An uncooperative reporter is never printed, whatever the user's permissions.
	bd.ReporterHidden = models.IsReporterHidden(data.CooperationStatus)
	if !bd.ReporterHidden {
		bd.Reporter = h.nazahaReportReporter(ctx, data)
	}

	if bd.Attachments, err = h.incidentRepo.GetReportAttachments(ctx, id); err != nil {
		return nil, &reportLoadError{fiber.StatusInternalServerError, "failed_to_fetch_attachments"}
	}
	if revisions, rerr := h.incidentRepo.GetReportRevisions(ctx, id); rerr == nil {
		bd.Revisions = revisions
	}
	if isArabic && len(bd.Revisions) > 0 {
		nameMap, _ := h.incidentRepo.GetReportStateNameMap(ctx)
		localizeReportLogsAr(nameMap, bd.Revisions, nil)
	}
	return bd, nil
}

// nazahaReportReporter returns the linked contact's details, or nothing when the
// operator is linked instead (older reports).
func (h *IncidentHandler) nazahaReportReporter(ctx context.Context, data *models.NazahaReportData) models.ReporterDetailsResponse {
	if !models.HasReporterContact(&models.Incident{ReporterID: data.ReporterID, CreatedByID: data.CreatedByID}) {
		return models.ReporterDetailsResponse{}
	}
	reporter, err := h.userRepo.FindByID(ctx, *data.ReporterID)
	if err != nil {
		return models.ReporterDetailsResponse{}
	}
	if reporter.NationalityID != nil && h.lookupRepo != nil {
		if nationality, lerr := h.lookupRepo.FindValueByID(ctx, *reporter.NationalityID); lerr == nil {
			reporter.Nationality = nationality
		}
	}
	return models.ToReporterDetailsResponse(&models.Incident{Reporter: reporter})
}

// nazahaReportCSS follows the Nazaha identity: #236B4A to #E6E636 shades, black text and greys.
const nazahaReportCSS = `
@page{size:A4;margin:12mm 10mm 14mm 10mm;
  @bottom-center{content:counter(page) " / " counter(pages);font-size:7pt;color:#808080}}
*{box-sizing:border-box;margin:0;padding:0}
body{font-family:'DejaVu Sans','Noto Sans','Noto Sans Arabic','Segoe UI',Tahoma,Arial,sans-serif;font-size:9pt;color:#000;background:#fff}
.incident + .incident{break-before:page}
.logo-bar{display:flex;justify-content:space-between;align-items:center;padding:0 0 8px 0}
.logo-bar img{height:56px;width:auto;object-fit:contain}
.main-header{background:#236B4A;color:#fff;border-bottom:3px solid #E6E636;text-align:center;padding:8px;border-radius:3px 3px 0 0;margin-bottom:8px}
.main-header .en{font-size:15pt;font-weight:bold}
.main-header .ar{font-size:10pt}
.section{border:1px solid #c9dbbf;margin-bottom:8px}
.sec-head{display:flex;justify-content:space-between;align-items:center;background:#3E7C47;color:#fff;border-left:4px solid #A5BE39;padding:4px 10px;font-size:11pt;font-weight:bold;break-after:avoid}
.sub-head{display:flex;justify-content:space-between;background:#e8f0e1;color:#236B4A;padding:4px 10px;font-weight:bold;font-size:9.5pt;border-top:1px solid #c9dbbf;break-after:avoid}
table{width:100%;border-collapse:collapse}
.fields td{width:50%;vertical-align:top;padding:5px 10px;border-top:1px solid #dde8d6}
.fields tr:first-child td{border-top:0}
.fields td + td{border-left:1px solid #dde8d6}
.fields tr{break-inside:avoid}
.fields tr.long{break-inside:auto}
.lbl{display:flex;justify-content:space-between;gap:8px;color:#666;font-size:7.5pt;margin-bottom:2px}
.val{color:#000;font-weight:bold;font-size:10pt;white-space:pre-wrap;overflow-wrap:anywhere;word-break:break-word;text-align:start}
.badge{display:inline-block;color:#fff;padding:1px 8px;border-radius:3px;font-size:8.5pt;font-weight:bold}
.badge-pill{border-radius:999px;padding:1px 10px}
.badge-ok{background:#236B4A}
.badge-breached{background:#c0392b}
.hidden-note{margin:6px;padding:8px;border:1px dashed #999;background:#f2f2f2;color:#555;font-style:italic;text-align:center;line-height:1.5}
.tbl thead tr{background:#236B4A;color:#fff}
.tbl th{padding:4px 8px;font-size:8.5pt;text-align:left;vertical-align:top}
.tbl th .ar{display:block;font-weight:normal;font-size:7.5pt}
.tbl td{padding:4px 8px;font-size:8.5pt;border-bottom:1px solid #dde8d6;vertical-align:top;white-space:pre-wrap;overflow-wrap:break-word;text-align:start}
.tbl tbody tr:nth-child(odd) td{background:#f3f7ef}
.tbl tr{break-inside:avoid}
.deleted{color:#c0392b;font-style:italic}
.empty{padding:6px 10px;color:#555}
.thumbs{display:flex;flex-wrap:wrap;gap:10px;padding:8px 10px}
.thumb{width:48%;break-inside:avoid}
.thumb img{display:block;width:100%;max-height:240px;object-fit:contain;border:1px solid #c9dbbf;background:#f8fbf5}
.thumb .cap{font-size:8pt;color:#666;margin-top:2px}
.footer{display:flex;justify-content:space-between;font-size:8pt;color:#808080;margin-top:4px}
`

// buildNazahaReportHTML renders the report: bilingual labels, values in the requested language.
func (h *IncidentHandler) buildNazahaReportHTML(ctx context.Context, bundles []*nazahaReportBundle, isArabic bool) []byte {
	var b bytes.Buffer
	tz := appTimezone(h.cfg.Report.AppRegion)
	esc := html.EscapeString
	pick := func(en, ar string) string {
		if isArabic && ar != "" {
			return ar
		}
		return en
	}
	na := pick("N/A", "غير متوفر")
	ts := func(t time.Time) string {
		out := t.In(tz).Format("02/01/2006 03:04 PM")
		if isArabic {
			out = strings.NewReplacer(" AM", " ص", " PM", " م").Replace(out)
		}
		return out
	}
	// v escapes a value, or prints N/A when it is empty.
	v := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return esc(na)
		}
		return esc(s)
	}
	vt := func(t *time.Time) string {
		if t == nil {
			return esc(na)
		}
		return esc(ts(*t))
	}
	both := func(en, ar string) string { return esc(en) + ` &nbsp;|&nbsp; <span dir="rtl">` + esc(ar) + `</span>` }

	lblHTML := func(l biLabel) string {
		return fmt.Sprintf(`<div class="lbl"><span>%s</span><span dir="rtl">%s</span></div>`, esc(l.En), esc(l.Ar))
	}
	cell := func(l biLabel, valHTML string) string {
		return fmt.Sprintf(`<td>%s<div class="val" dir="auto">%s</div></td>`, lblHTML(l), valHTML)
	}
	row2 := func(l1 biLabel, v1 string, l2 biLabel, v2 string) {
		fmt.Fprintf(&b, `<tr>%s%s</tr>`, cell(l1, v1), cell(l2, v2))
	}
	row1 := func(l biLabel, val string, long bool) {
		cls := ""
		if long {
			cls = ` class="long"`
		}
		fmt.Fprintf(&b, `<tr%s><td colspan="2">%s<div class="val" dir="auto">%s</div></td></tr>`, cls, lblHTML(l), val)
	}
	secOpen := func(l biLabel) {
		fmt.Fprintf(&b, `<div class="section"><div class="sec-head"><span>%s</span><span dir="rtl">%s</span></div>`, esc(l.En), esc(l.Ar))
	}
	subHead := func(l biLabel) {
		fmt.Fprintf(&b, `<div class="sub-head"><span>%s</span><span dir="rtl">%s</span></div>`, esc(l.En), esc(l.Ar))
	}
	thHTML := func(l biLabel, width string) string {
		style := ""
		if width != "" {
			style = fmt.Sprintf(` style="width:%s"`, width)
		}
		ar := ""
		if l.Ar != "" {
			ar = fmt.Sprintf(`<span class="ar" dir="rtl">%s</span>`, esc(l.Ar))
		}
		return fmt.Sprintf(`<th%s>%s%s</th>`, style, esc(l.En), ar)
	}

	leftLogo := h.reportLogo(ctx, "inc_logo_left")
	rightLogo := h.reportLogo(ctx, "inc_logo_right")
	lang := "en"
	if isArabic {
		lang = "ar"
	}

	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="%s" dir="ltr"><head><meta charset="UTF-8"><title>%s</title><style>%s</style></head><body>`,
		lang, esc(nzl.Title.En), nazahaReportCSS)

	for _, bd := range bundles {
		d := bd.Data
		b.WriteString(`<div class="incident">`)

		// Logos and title
		b.WriteString(`<div class="logo-bar">`)
		for _, logo := range []string{leftLogo, rightLogo} {
			if logo != "" {
				fmt.Fprintf(&b, `<img src="data:image/png;base64,%s" alt="">`, logo)
			} else {
				b.WriteString(`<span></span>`)
			}
		}
		b.WriteString(`</div>`)
		fmt.Fprintf(&b, `<div class="main-header"><div class="en">%s</div><div class="ar" dir="rtl">%s</div></div>`,
			esc(nzl.Title.En), esc(nzl.Title.Ar))

		// 1. Report Data
		secOpen(nzl.ReportData)
		b.WriteString(`<table class="fields">`)
		row2(nzl.ReportNumber, v(d.IncidentNumber), nzl.ReportDate, esc(ts(d.CreatedAt)))
		row2(nzl.PreviousReports, v(nazahaJoinList(bd.PreviousReports, isArabic)), nzl.LinkedReport, v(d.LinkedIncidentNumber))
		row1(nzl.ReportTitle, v(d.Title), true)
		row2(nzl.Source, v(localizeEnum(isArabic, sourceLabelsAr, d.Source)),
			nzl.RecordType, v(localizeEnum(isArabic, nazahaRecordTypesAr, d.RecordType)))
		b.WriteString(`</table></div>`)

		// Caller Details: Nazaha captures only the caller number.
		secOpen(nzl.CallerDetails)
		b.WriteString(`<table class="fields">`)
		row1(nzl.CallerNumber, v(d.CallerNumber), false)
		b.WriteString(`</table></div>`)

		// 2. Processing
		activeAtts := 0
		for _, att := range bd.Attachments {
			if att.DeletedAt == nil {
				activeAtts++
			}
		}
		attSummary := pick("No attachments", "لا توجد مرفقات")
		if activeAtts > 0 {
			attSummary = pick(fmt.Sprintf("%d file(s) (see Attachments section)", activeAtts),
				fmt.Sprintf("%d ملف (انظر قسم المرفقات)", activeAtts))
		}
		secOpen(nzl.Processing)
		b.WriteString(`<table class="fields">`)
		// The Priority label is the PRIORITY lookup category's name, as on the create screen.
		priorityLbl := nzl.Priority
		if d.PriorityLabel != "" {
			priorityLbl.En = d.PriorityLabel
		}
		if d.PriorityLabelAr != "" {
			priorityLbl.Ar = d.PriorityLabelAr
		}
		row2(nzl.Classification, v(bd.Classification), nzl.ProcessingBranch, v(bd.Location))
		priority := esc(na)
		if name := strings.TrimSpace(pick(d.PriorityName, d.PriorityNameAr)); name != "" {
			priority = nazahaColorBadge(name, d.PriorityColor)
		}
		row2(priorityLbl, priority, nzl.Authority, v(pick(d.AuthorityName, d.AuthorityNameAr)))
		row1(nzl.AttachmentsField, esc(attSummary), false)
		b.WriteString(`</table></div>`)

		// 3. Reporter Cooperation
		coop := esc(na)
		switch d.CooperationStatus {
		case models.CooperationStatusCooperative:
			coop = both("Cooperative", "متعاون")
		case models.CooperationStatusUncooperative:
			coop = both("Non-cooperative", "غير متعاون")
		}
		secOpen(nzl.Cooperation)
		b.WriteString(`<table class="fields">`)
		row1(nzl.CooperationField, coop, false)
		b.WriteString(`</table></div>`)

		// 4. Reporter Data (hidden for an uncooperative reporter)
		secOpen(nzl.ReporterData)
		if bd.ReporterHidden {
			b.WriteString(`<div class="hidden-note">Reporter data is hidden for non-cooperative reports.<br>` +
				`Authorised users with the reveal permission can view it in the system.` +
				`<div dir="rtl">بيانات المبلغ مخفية في البلاغات غير المتعاونة، ويمكن للمستخدمين المصرح لهم بصلاحية الإظهار الاطلاع عليها من خلال النظام.</div></div>`)
		} else {
			r := bd.Reporter
			nationality := ""
			if r.ReporterNationality != nil {
				nationality = pick(r.ReporterNationality.Name, r.ReporterNationality.NameAr)
			}
			gender := esc(na)
			switch r.ReporterGender {
			case models.GenderMale:
				gender = both("Male", "ذكر")
			case models.GenderFemale:
				gender = both("Female", "أنثى")
			}
			b.WriteString(`<table class="fields">`)
			row2(nzl.ReporterName, v(r.ReporterName), nzl.Nationality, v(nationality))
			row2(nzl.NationalID, v(r.ReporterNationalID), nzl.Gender, gender)
			row2(nzl.Mobile, v(r.ReporterPhone), nzl.HomePhone, v(r.ReporterHomePhone))
			row1(nzl.Email, v(r.ReporterEmail), false)
			row1(nzl.ReporterAddress, v(r.ReporterAddress), true)
			row1(nzl.WorkAddress, v(r.ReporterWorkAddress), true)
			b.WriteString(`</table>`)
		}
		b.WriteString(`</div>`)

		// 5. Report Details, printed in full
		secOpen(nzl.ReportDetails)
		b.WriteString(`<table class="fields">`)
		row1(nzl.Content, v(d.Content), true)
		row1(nzl.Notes, v(d.Notes), true)
		b.WriteString(`</table></div>`)

		// 6. Reporter Location: Region is the street column; the map is deferred.
		coord := func(f *float64) string {
			if f == nil {
				return ""
			}
			return strconv.FormatFloat(*f, 'f', -1, 64)
		}
		secOpen(nzl.ReporterLocation)
		b.WriteString(`<table class="fields">`)
		row1(nzl.Region, v(d.Street), false)
		row1(nzl.AdditionalLocation, v(d.AdditionalLocationDetails), true)
		row2(nzl.Longitude, v(coord(d.Longitude)), nzl.Latitude, v(coord(d.Latitude)))
		b.WriteString(`</table></div>`)

		// 7. Report Location
		secOpen(nzl.ReportLocation)
		b.WriteString(`<table class="fields">`)
		row2(nzl.ReportRegion, v(d.ReportRegion), nzl.ReportCity, v(d.ReportCity))
		row1(nzl.ReportAddress, v(d.ReportAddress), true)
		b.WriteString(`</table></div>`)

		// Attachments
		h.writeNazahaAttachments(ctx, &b, bd.Attachments, isArabic, subHead, thHTML)

		// Status & Workflow
		slaBadge := `<span class="badge badge-ok">` + esc(pick("No", "لا")) + `</span>`
		if d.SLABreached {
			slaBadge = `<span class="badge badge-breached">` + esc(pick("Yes", "نعم")) + `</span>`
		}
		status := esc(na)
		if name := strings.TrimSpace(pick(d.StatusName, d.StatusNameAr)); name != "" {
			status = nazahaColorBadge(name, d.StatusColor)
		}
		secOpen(nzl.StatusWorkflow)
		b.WriteString(`<table class="fields">`)
		row2(nzl.Status, status, nzl.SLABreached, slaBadge)
		row2(nzl.CreatedBy, v(d.CreatedByName), nzl.AssignedTo, v(nazahaAssignees(d.AssigneesName, isArabic)))
		// Workflow milestones (transition codes in models/nazaha.go)
		row2(nzl.RegisteredBy, v(d.RegisteredByName), nzl.RegisteredAt, vt(d.RegisteredAt))
		row2(nzl.AssignedBy, v(d.AssignedByName), nzl.AssignedAt, vt(d.AssignedAt))
		row2(nzl.SubmittedBy, v(d.SubmittedByName), nzl.SubmittedAt, vt(d.SubmittedAt))
		b.WriteString(`</table></div>`)

		// Revision History
		secOpen(nzl.Revisions)
		if len(bd.Revisions) == 0 {
			fmt.Fprintf(&b, `<div class="empty">%s</div>`, esc(pick("No revisions", "لا توجد تعديلات")))
		} else {
			b.WriteString(`<table class="tbl"><thead><tr>`)
			b.WriteString(thHTML(nzl.ColDate, "16%") + thHTML(nzl.ColName, "13%") + thHTML(nzl.ColAction, "17%") +
				thHTML(nzl.ColOldValue, "27%") + thHTML(nzl.ColNewValue, "27%"))
			b.WriteString(`</tr></thead><tbody>`)
			for _, rev := range bd.Revisions {
				by := strings.TrimSpace(rev.PerformedByFirstName + " " + rev.PerformedByLastName)
				changes := nazahaRevisionChanges(rev)
				if len(changes) == 0 {
					fmt.Fprintf(&b, `<tr><td>%s</td><td dir="auto">%s</td><td dir="auto">%s</td><td>—</td><td dir="auto">%s</td></tr>`,
						esc(ts(rev.CreatedAt)), esc(by), esc(strings.ReplaceAll(rev.ActionType, "_", " ")), esc(rev.ActionDescription))
					continue
				}
				for i, ch := range changes {
					oldVal, newVal := "—", "—"
					if ch.OldValue != nil && *ch.OldValue != "" {
						oldVal = *ch.OldValue
					}
					if ch.NewValue != nil && *ch.NewValue != "" {
						newVal = *ch.NewValue
					}
					date, name := "", ""
					if i == 0 {
						date, name = ts(rev.CreatedAt), by
					}
					fmt.Fprintf(&b, `<tr><td>%s</td><td dir="auto">%s</td><td dir="auto">%s</td><td dir="auto">%s</td><td dir="auto">%s</td></tr>`,
						esc(date), esc(name), esc(ch.FieldLabel), esc(oldVal), esc(newVal))
				}
			}
			b.WriteString(`</tbody></table>`)
		}
		b.WriteString(`</div>`)

		fmt.Fprintf(&b, `<div class="footer"><span>%s</span><span>%s: %s</span></div>`,
			esc(d.IncidentNumber), esc(pick("Print Date", "تاريخ الطباعة")), esc(ts(time.Now())))
		b.WriteString(`</div>`)
	}

	b.WriteString(`</body></html>`)
	return b.Bytes()
}

// writeNazahaAttachments writes a table per attachment group, with image thumbnails.
func (h *IncidentHandler) writeNazahaAttachments(
	ctx context.Context,
	b *bytes.Buffer,
	atts []models.IncidentReportAttachment,
	isArabic bool,
	subHead func(biLabel),
	thHTML func(biLabel, string) string,
) {
	esc := html.EscapeString
	pick := func(en, ar string) string {
		if isArabic {
			return ar
		}
		return en
	}

	var creation, closure, other []models.IncidentReportAttachment
	for _, att := range atts {
		switch nazahaAttachmentGroup(att) {
		case "creation":
			creation = append(creation, att)
		case "closure":
			closure = append(closure, att)
		default:
			other = append(other, att)
		}
	}

	fmt.Fprintf(b, `<div class="section"><div class="sec-head"><span>%s</span><span dir="rtl">%s</span></div>`,
		esc(nzl.Attachments.En), esc(nzl.Attachments.Ar))

	group := func(l biLabel, list []models.IncidentReportAttachment, always bool) {
		if len(list) == 0 && !always {
			return
		}
		subHead(l)
		if len(list) == 0 {
			fmt.Fprintf(b, `<div class="empty">%s</div>`, esc(pick("No attachments", "لا توجد مرفقات")))
			return
		}
		b.WriteString(`<table class="tbl"><thead><tr>`)
		b.WriteString(thHTML(nzl.ColNo, "6%") + thHTML(nzl.ColFileName, "40%") + thHTML(nzl.ColType, "14%") +
			thHTML(nzl.ColSize, "14%") + thHTML(nzl.ColUploadedBy, "26%"))
		b.WriteString(`</tr></thead><tbody>`)
		type thumb struct {
			n    int
			name string
			src  string
		}
		var thumbs []thumb
		for i, att := range list {
			name := esc(att.FileName)
			if att.DeletedAt != nil {
				name += ` <span class="deleted">(` + esc(pick("Deleted", "محذوف")) + `)</span>`
			}
			uploadedBy := strings.TrimSpace(att.UploadedByFirstName + " " + att.UploadedByLastName)
			fmt.Fprintf(b, `<tr><td>%d</td><td dir="auto">%s</td><td>%s</td><td>%s</td><td dir="auto">%s</td></tr>`,
				i+1, name, esc(nazahaAttachmentType(att, isArabic)), esc(nazahaFileSize(att.FileSize)), esc(uploadedBy))

			_, isImage := nazahaThumbnailMime(att.MimeType)
			if att.DeletedAt == nil && isImage && att.FilePath != "" && h.storage != nil {
				if fr, ferr := h.storage.GetFile(ctx, att.FilePath); ferr == nil {
					if data, rerr := io.ReadAll(fr); rerr == nil {
						if mime, ok := nazahaSniffImage(data); ok {
							thumbs = append(thumbs, thumb{i + 1, att.FileName,
								"data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)})
						}
					}
					fr.Close()
				}
			}
		}
		b.WriteString(`</tbody></table>`)
		if len(thumbs) > 0 {
			b.WriteString(`<div class="thumbs">`)
			for _, t := range thumbs {
				fmt.Fprintf(b, `<div class="thumb"><img src="%s" alt=""><div class="cap" dir="auto">%d. %s</div></div>`,
					esc(t.src), t.n, esc(t.name))
			}
			b.WriteString(`</div>`)
		}
	}
	group(nzl.AttCreation, creation, true)
	group(nzl.AttClosure, closure, true)
	group(nzl.AttOther, other, false)
	b.WriteString(`</div>`)
}

// nazahaAttachmentType is the short file type shown in the attachments table.
func nazahaAttachmentType(att models.IncidentReportAttachment, isArabic bool) string {
	switch {
	case strings.HasPrefix(att.MimeType, "image/"):
		if isArabic {
			return "صورة"
		}
		return "Image"
	case att.MimeType == "application/pdf":
		return "PDF"
	}
	if ext := strings.TrimPrefix(filepath.Ext(att.FileName), "."); ext != "" {
		return strings.ToUpper(ext)
	}
	return att.MimeType
}

// nazahaJoinList joins the non-blank items in full, with the Arabic comma for Arabic.
func nazahaJoinList(items []string, isArabic bool) string {
	sep := ", "
	if isArabic {
		sep = "، "
	}
	return strings.Join(nazahaNonBlank(items), sep)
}

// nazahaNonBlank returns the trimmed, non-blank items.
func nazahaNonBlank(items []string) []string {
	kept := []string{}
	for _, it := range items {
		if it = strings.TrimSpace(it); it != "" {
			kept = append(kept, it)
		}
	}
	return kept
}

// nazahaAttachmentGroup is the report group of an attachment: creation, closure or other.
func nazahaAttachmentGroup(att models.IncidentReportAttachment) string {
	switch {
	case att.TransitionHistoryID == nil:
		return "creation"
	case att.IsClosure:
		return "closure"
	}
	return "other"
}

// nazahaRevisionChanges parses a revision's field changes; empty when it has none.
func nazahaRevisionChanges(rev models.IncidentReportRevision) []models.IncidentRevisionChange {
	var changes []models.IncidentRevisionChange
	if rev.Changes != "" {
		_ = json.Unmarshal([]byte(rev.Changes), &changes)
	}
	return changes
}

// nazahaAssignees formats the chr(31)-separated assignee list.
func nazahaAssignees(raw string, isArabic bool) string {
	return nazahaJoinList(strings.Split(raw, "\x1f"), isArabic)
}

// nazahaFileSize formats a file size as B, KB or MB.
func nazahaFileSize(size int64) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%d B", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.0f KB", float64(size)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
	}
}

// renderNazahaPDF prints the report with headless Chrome; margins and page
// numbers come from the CSS @page rule.
func (h *IncidentHandler) renderNazahaPDF(ctx context.Context, htmlBytes []byte) ([]byte, string) {
	dir, err := os.MkdirTemp("", "nazaha-report-*")
	if err != nil {
		return nil, i18n.T(ctx, "failed_to_create_temp")
	}
	defer os.RemoveAll(dir)
	htmlPath := filepath.Join(dir, "report.html")
	pdfPath := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(htmlPath, htmlBytes, 0o600); err != nil {
		return nil, i18n.T(ctx, "failed_to_write_html")
	}

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx,
		h.cfg.Report.ChromeBin,
		"--headless", "--disable-gpu", "--no-sandbox", "--disable-dev-shm-usage",
		"--no-pdf-header-footer", "--print-to-pdf-no-header",
		"--print-to-pdf="+pdfPath,
		"file://"+htmlPath,
	)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		log.Printf("nazaha report pdf render err: %v stderr=%s", err, stderr.String())
		return nil, i18n.T(ctx, "failed_to_read_pdf")
	}
	pdfData, err := os.ReadFile(pdfPath)
	if err != nil || len(pdfData) == 0 {
		log.Printf("nazaha report pdf read err: %v (bytes read: %d)", err, len(pdfData))
		return nil, i18n.T(ctx, "failed_to_read_pdf")
	}
	return pdfData, ""
}

// nazahaHexColor matches the #rgb / #rrggbb colours stored on workflow states and lookup values.
var nazahaHexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// nazahaColorBadge draws a pill like the details page: coloured text on a light
// tint of the colour, grey when the colour is missing or invalid.
func nazahaColorBadge(name, color string) string {
	color = strings.TrimSpace(color)
	if !nazahaHexColor.MatchString(color) {
		color = "#6b7280"
	}
	if len(color) == 4 { // #rgb -> #rrggbb so the alpha suffix below is valid
		color = string([]byte{'#', color[1], color[1], color[2], color[2], color[3], color[3]})
	}
	return fmt.Sprintf(`<span class="badge badge-pill" style="color:%s;background:%s20">%s</span>`,
		color, color, html.EscapeString(name))
}

// nazahaThumbnailImageTypes are the image types embedded as thumbnails.
var nazahaThumbnailImageTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
}

// nazahaThumbnailMime normalises a mime type and reports whether it may be
// embedded. The type comes from the uploader, so only known image types pass.
func nazahaThumbnailMime(mimeType string) (string, bool) {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	if m == "image/jpg" {
		m = "image/jpeg"
	}
	return m, nazahaThumbnailImageTypes[m]
}

// nazahaSniffImage returns the image type detected from the file's content, and
// whether it is one that may be embedded.
func nazahaSniffImage(data []byte) (string, bool) {
	mime := http.DetectContentType(data)
	return mime, nazahaThumbnailImageTypes[mime]
}

// nazahaReportJSON maps a report bundle to its JSON form.
func (h *IncidentHandler) nazahaReportJSON(bd *nazahaReportBundle, isArabic bool) models.NazahaReportResponse {
	d := bd.Data
	tz := appTimezone(h.cfg.Report.AppRegion)
	pick := func(en, ar string) string {
		if isArabic && ar != "" {
			return ar
		}
		return en
	}
	at := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		local := t.In(tz)
		return &local
	}
	priorityLabel := pick(nzl.Priority.En, nzl.Priority.Ar)
	if l := pick(d.PriorityLabel, d.PriorityLabelAr); l != "" {
		priorityLabel = l
	}
	out := models.NazahaReportResponse{
		ID:                 d.ID,
		IncidentNumber:     d.IncidentNumber,
		ReportDate:         d.CreatedAt.In(tz),
		PreviousReports:    nazahaNonBlank(bd.PreviousReports),
		LinkedReport:       d.LinkedIncidentNumber,
		Title:              d.Title,
		Source:             localizeEnum(isArabic, sourceLabelsAr, d.Source),
		RecordType:         localizeEnum(isArabic, nazahaRecordTypesAr, d.RecordType),
		CallerNumber:       d.CallerNumber,
		Classification:     bd.Classification,
		ProcessingBranch:   bd.Location,
		PriorityLabel:      priorityLabel,
		Priority:           strings.TrimSpace(pick(d.PriorityName, d.PriorityNameAr)),
		PriorityColor:      d.PriorityColor,
		ConcernedAuthority: pick(d.AuthorityName, d.AuthorityNameAr),
		CooperationStatus:  d.CooperationStatus,
		ReporterHidden:     bd.ReporterHidden,
		Content:            d.Content,
		Notes:              d.Notes,
		ReporterLocation: models.NazahaReporterLocationResponse{
			Region:                    d.Street,
			AdditionalLocationDetails: d.AdditionalLocationDetails,
			Longitude:                 d.Longitude,
			Latitude:                  d.Latitude,
		},
		ReportLocation: models.NazahaReportLocationResponse{
			Region: d.ReportRegion, City: d.ReportCity, Address: d.ReportAddress,
		},
		Status:              strings.TrimSpace(pick(d.StatusName, d.StatusNameAr)),
		StatusColor:         d.StatusColor,
		SLABreached:         d.SLABreached,
		CreatedBy:           d.CreatedByName,
		AssignedTo:          nazahaNonBlank(strings.Split(d.AssigneesName, "\x1f")),
		RegisteredBy:        d.RegisteredByName,
		RegisteredAt:        at(d.RegisteredAt),
		AssignedForReviewBy: d.AssignedByName,
		AssignedForReviewAt: at(d.AssignedAt),
		SubmittedTo980By:    d.SubmittedByName,
		SubmittedTo980At:    at(d.SubmittedAt),
		Attachments:         []models.NazahaReportAttachmentResponse{},
		Revisions:           []models.NazahaReportRevisionResponse{},
	}
	if !bd.ReporterHidden {
		reporter := bd.Reporter
		out.Reporter = &reporter
	}
	for _, att := range bd.Attachments {
		out.Attachments = append(out.Attachments, models.NazahaReportAttachmentResponse{
			Group:      nazahaAttachmentGroup(att),
			FileName:   att.FileName,
			MimeType:   att.MimeType,
			FileSize:   att.FileSize,
			UploadedBy: strings.TrimSpace(att.UploadedByFirstName + " " + att.UploadedByLastName),
			UploadedAt: att.CreatedAt.In(tz),
			Deleted:    att.DeletedAt != nil,
		})
	}
	for _, rev := range bd.Revisions {
		r := models.NazahaReportRevisionResponse{
			Date:        rev.CreatedAt.In(tz),
			PerformedBy: strings.TrimSpace(rev.PerformedByFirstName + " " + rev.PerformedByLastName),
			Action:      rev.ActionType,
			Description: rev.ActionDescription,
			Changes:     []models.NazahaReportRevisionChangeResponse{},
		}
		for _, ch := range nazahaRevisionChanges(rev) {
			r.Changes = append(r.Changes, models.NazahaReportRevisionChangeResponse{Field: ch.FieldLabel, OldValue: ch.OldValue, NewValue: ch.NewValue})
		}
		out.Revisions = append(out.Revisions, r)
	}
	return out
}
