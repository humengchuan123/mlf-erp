package reportinghttp

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

type OpsHandler struct {
	views     *app.ViewService
	schedules *app.ScheduleService
	dashboard *app.DashboardService
	store     storage.Store
	audit     *systemapp.AuditService
	log       *slog.Logger
}

// RegisterOperations registers the saved view, export schedule/run and
// dashboard endpoints on the protected API group. All routes sit behind the
// authentication, field-access (X-Permission-Version + access context) and
// idempotency middleware already attached to group.
func RegisterOperations(
	group *gin.RouterGroup,
	views *app.ViewService,
	schedules *app.ScheduleService,
	dashboard *app.DashboardService,
	store storage.Store,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	if log == nil {
		log = slog.Default()
	}
	h := &OpsHandler{
		views:     views,
		schedules: schedules,
		dashboard: dashboard,
		store:     store,
		audit:     audit,
		log:       log,
	}
	read := authmw.RequirePermission("report.read")
	export := authmw.RequirePermission("report.export")

	group.GET("/report-views", read, h.listViews)
	group.POST("/report-views", read, h.createView)
	group.PUT("/report-views/:id", read, h.updateView)
	group.DELETE("/report-views/:id", read, h.deleteView)

	group.GET("/report-schedules", read, h.listSchedules)
	group.POST("/report-schedules", read, export, h.createSchedule)
	group.GET("/report-schedules/:id", read, h.getSchedule)
	group.PUT("/report-schedules/:id", read, export, h.updateSchedule)
	group.DELETE("/report-schedules/:id", read, export, h.deleteSchedule)
	group.POST("/report-schedules/:id/run-now", read, export, h.runSchedule)
	group.GET("/report-schedules/:id/runs", read, h.listRuns)
	group.GET("/report-runs/:id/download", read, export, h.downloadRun)

	// Dashboard sections are permission-filtered inside DashboardService; the
	// route itself only requires authentication (protected group).
	group.GET("/dashboard/summary", h.dashboardSummary)
}

type viewRequest struct {
	Name      string            `json:"name"`
	ReportKey string            `json:"report_key"`
	Params    map[string]string `json:"params"`
	IsShared  bool              `json:"is_shared"`
}

func (r viewRequest) input() app.ViewInput {
	return app.ViewInput{
		Name:      r.Name,
		ReportKey: r.ReportKey,
		Params:    r.Params,
		IsShared:  r.IsShared,
	}
}

type scheduleRequest struct {
	Name       string            `json:"name"`
	ReportKey  string            `json:"report_key"`
	Params     map[string]string `json:"params"`
	Format     string            `json:"format"`
	Frequency  string            `json:"frequency"`
	Hour       *int              `json:"hour"`
	Minute     *int              `json:"minute"`
	DayOfWeek  *int              `json:"day_of_week"`
	DayOfMonth *int              `json:"day_of_month"`
	Enabled    *bool             `json:"enabled"`
}

func (r scheduleRequest) input() app.ScheduleInput {
	return app.ScheduleInput{
		Name:       r.Name,
		ReportKey:  r.ReportKey,
		Params:     r.Params,
		Format:     r.Format,
		Frequency:  r.Frequency,
		Hour:       r.Hour,
		Minute:     r.Minute,
		DayOfWeek:  r.DayOfWeek,
		DayOfMonth: r.DayOfMonth,
		Enabled:    r.Enabled,
	}
}

func decodeJSONBody(c *gin.Context, dst any) error {
	if c.Request == nil || c.Request.Body == nil {
		return errors.New("missing request body")
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func parsePathID(c *gin.Context) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return "", false
	}
	return parsed.String(), true
}

func parsePagination(c *gin.Context) (int, int, error) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		return 0, 0, errors.New("invalid page")
	}
	pageSize, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || pageSize < 1 || pageSize > 200 {
		return 0, 0, errors.New("invalid page_size")
	}
	return page, pageSize, nil
}

func (h *OpsHandler) logger() *slog.Logger {
	if h.log != nil {
		return h.log
	}
	return slog.Default()
}

func (h *OpsHandler) handleError(c *gin.Context, err error) {
	handleReportingError(c, h.logger(), err)
}

func (h *OpsHandler) recordAudit(c *gin.Context, action, resourceType, resourceID string, after any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(c.Request.Context(), systemapp.AuditInput{
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		RequestID:    c.GetString(httpmw.RequestIDKey),
		IP:           c.ClientIP(),
		UserAgent:    c.Request.UserAgent(),
		After:        after,
	}); err != nil {
		h.logger().Error("record reporting audit failed",
			"action", action,
			"resource_type", resourceType,
			"resource_id", resourceID,
			"error", err,
		)
	}
}

func viewAuditData(view *domain.ReportView) map[string]any {
	params := view.Params
	if params == nil {
		params = map[string]string{}
	}
	return map[string]any{
		"id":         view.ID,
		"name":       view.Name,
		"report_key": view.ReportKey,
		"params":     params,
		"is_shared":  view.IsShared,
	}
}

func scheduleAuditData(schedule *domain.ReportSchedule) map[string]any {
	params := schedule.Params
	if params == nil {
		params = map[string]string{}
	}
	return map[string]any{
		"id":           schedule.ID,
		"name":         schedule.Name,
		"report_key":   schedule.ReportKey,
		"params":       params,
		"format":       schedule.Format,
		"frequency":    string(schedule.Frequency),
		"hour":         schedule.Hour,
		"minute":       schedule.Minute,
		"day_of_week":  schedule.DayOfWeek,
		"day_of_month": schedule.DayOfMonth,
		"enabled":      schedule.Enabled,
		"next_run_at":  schedule.NextRunAt,
	}
}

func (h *OpsHandler) listViews(c *gin.Context) {
	views, err := h.views.List(c.Request.Context(), c.Query("report_key"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	if views == nil {
		views = make([]*domain.ReportView, 0)
	}
	httpx.OK(c, gin.H{"items": views})
}

func (h *OpsHandler) createView(c *gin.Context) {
	var req viewRequest
	if err := decodeJSONBody(c, &req); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	view, err := h.views.Create(c.Request.Context(), req.input())
	if err != nil {
		h.handleError(c, err)
		return
	}
	if view == nil {
		h.handleError(c, errors.New("view service returned nil view"))
		return
	}
	h.recordAudit(c, "report.view.create", "report_view", view.ID, viewAuditData(view))
	httpx.Created(c, view)
}

func (h *OpsHandler) updateView(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	var req viewRequest
	if err := decodeJSONBody(c, &req); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	view, err := h.views.Update(c.Request.Context(), id, req.input())
	if err != nil {
		h.handleError(c, err)
		return
	}
	if view == nil {
		h.handleError(c, errors.New("view service returned nil view"))
		return
	}
	resourceID := view.ID
	if resourceID == "" {
		resourceID = id
	}
	h.recordAudit(c, "report.view.update", "report_view", resourceID, viewAuditData(view))
	httpx.OK(c, view)
}

func (h *OpsHandler) deleteView(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	if err := h.views.Delete(c.Request.Context(), id); err != nil {
		h.handleError(c, err)
		return
	}
	h.recordAudit(c, "report.view.delete", "report_view", id, map[string]any{"id": id})
	httpx.OK(c, gin.H{"id": id})
}

func (h *OpsHandler) listSchedules(c *gin.Context) {
	schedules, err := h.schedules.List(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	if schedules == nil {
		schedules = make([]*domain.ReportSchedule, 0)
	}
	httpx.OK(c, gin.H{"items": schedules})
}

func (h *OpsHandler) getSchedule(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	schedule, err := h.schedules.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, schedule)
}

func (h *OpsHandler) createSchedule(c *gin.Context) {
	var req scheduleRequest
	if err := decodeJSONBody(c, &req); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	schedule, err := h.schedules.Create(c.Request.Context(), req.input())
	if err != nil {
		h.handleError(c, err)
		return
	}
	if schedule == nil {
		h.handleError(c, errors.New("schedule service returned nil schedule"))
		return
	}
	h.recordAudit(c, "report.schedule.create", "report_schedule", schedule.ID, scheduleAuditData(schedule))
	httpx.Created(c, schedule)
}

func (h *OpsHandler) updateSchedule(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	var req scheduleRequest
	if err := decodeJSONBody(c, &req); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	schedule, err := h.schedules.Update(c.Request.Context(), id, req.input())
	if err != nil {
		h.handleError(c, err)
		return
	}
	if schedule == nil {
		h.handleError(c, errors.New("schedule service returned nil schedule"))
		return
	}
	resourceID := schedule.ID
	if resourceID == "" {
		resourceID = id
	}
	h.recordAudit(c, "report.schedule.update", "report_schedule", resourceID, scheduleAuditData(schedule))
	httpx.OK(c, schedule)
}

func (h *OpsHandler) deleteSchedule(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	if err := h.schedules.Delete(c.Request.Context(), id); err != nil {
		h.handleError(c, err)
		return
	}
	h.recordAudit(c, "report.schedule.delete", "report_schedule", id, map[string]any{"id": id})
	httpx.OK(c, gin.H{"id": id})
}

func (h *OpsHandler) runSchedule(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	run, err := h.schedules.RunNow(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if run == nil {
		h.handleError(c, errors.New("schedule service returned nil run"))
		return
	}
	scheduleID := run.ScheduleID
	if scheduleID == "" {
		scheduleID = id
	}
	h.recordAudit(c, "report.schedule.run", "report_schedule", scheduleID, map[string]any{
		"run_id":      run.ID,
		"schedule_id": scheduleID,
		"trigger":     string(run.Trigger),
	})
	httpx.Accepted(c, run)
}

func (h *OpsHandler) listRuns(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	page, pageSize, err := parsePagination(c)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
		return
	}
	runs, total, err := h.schedules.Runs(c.Request.Context(), id, page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if runs == nil {
		runs = make([]*domain.ReportScheduleRun, 0)
	}
	httpx.OK(c, gin.H{
		"items":     runs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *OpsHandler) downloadRun(c *gin.Context) {
	id, ok := parsePathID(c)
	if !ok {
		return
	}
	run, err := h.schedules.RunForDownload(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if h.store == nil {
		h.logger().Error("report download storage is not configured", "run_id", run.ID)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
		return
	}
	reader, err := h.store.Get(c.Request.Context(), run.StorageKey)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "report file not available")
			return
		}
		h.logger().Error("open report export file failed",
			"error", err,
			"run_id", run.ID,
			"request_id", c.GetString(httpmw.RequestIDKey),
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
		return
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			h.logger().Warn("close report export file failed", "run_id", run.ID, "error", closeErr)
		}
	}()

	c.Header("Content-Type", downloadContentType(run))
	c.Header("Content-Disposition", `attachment; filename="`+downloadFilename(run)+`"`)
	if run.SizeBytes != nil && *run.SizeBytes > 0 {
		c.Header("Content-Length", strconv.FormatInt(*run.SizeBytes, 10))
	}
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	if _, copyErr := io.Copy(c.Writer, reader); copyErr != nil {
		h.logger().Error("stream report export file failed",
			"error", copyErr,
			"run_id", run.ID,
			"request_id", c.GetString(httpmw.RequestIDKey),
		)
	}
}

func downloadContentType(run *domain.ReportScheduleRun) string {
	if run.ContentType != nil {
		if value := strings.TrimSpace(*run.ContentType); value != "" {
			return value
		}
	}
	return "application/octet-stream"
}

func downloadFilename(run *domain.ReportScheduleRun) string {
	if run.Filename != nil {
		name := strings.TrimSpace(*run.Filename)
		name = strings.NewReplacer("\r", "", "\n", "", `"`, "").Replace(name)
		if name != "" {
			return name
		}
	}
	if format := strings.TrimSpace(run.Format); format != "" {
		return "report." + format
	}
	return "download"
}

func (h *OpsHandler) dashboardSummary(c *gin.Context) {
	summary, err := h.dashboard.Summary(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, summary)
}
