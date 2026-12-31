package reportinghttp

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type Handler struct {
	service *app.ReportService
	audit   *systemapp.AuditService
	log     *slog.Logger
}

func Register(
	group *gin.RouterGroup,
	service *app.ReportService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	h := &Handler{service: service, audit: audit, log: log}
	read := authmw.RequirePermission("report.read")
	group.GET("/report-options", read, h.options)
	group.GET("/reports", read, h.catalog)
	reports := group.Group("/reports")
	reports.GET("/:key", read, h.metadata)
	reports.GET("/:key/data", read, h.data)
	reports.GET("/:key/export", read, authmw.RequirePermission("report.export"), h.export)
}

func (h *Handler) catalog(c *gin.Context) {
	httpx.OK(c, gin.H{"items": h.service.Catalog()})
}

func (h *Handler) metadata(c *gin.Context) {
	meta, err := h.service.Metadata(c.Request.Context(), c.Param("key"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, meta)
}

func (h *Handler) data(c *gin.Context) {
	result, err := h.service.Data(c.Request.Context(), c.Param("key"), requestParams(c))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) options(c *gin.Context) {
	result, err := h.service.Options(c.Request.Context(), c.Query("keyword"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) export(c *gin.Context) {
	key := c.Param("key")
	file, err := h.service.Export(c.Request.Context(), key, c.Query("format"), requestParams(c))
	if err != nil {
		h.handleError(c, err)
		return
	}
	if h.audit != nil {
		if auditErr := h.audit.Record(c.Request.Context(), systemapp.AuditInput{
			Action:       "report.export",
			ResourceType: "report",
			ResourceID:   key,
			RequestID:    c.GetString(httpmw.RequestIDKey),
			IP:           c.ClientIP(),
			UserAgent:    c.Request.UserAgent(),
			After: map[string]any{
				"report_key": key,
				"format":     file.Format,
				"params":     file.Params,
				"row_count":  file.RowCount,
			},
		}); auditErr != nil {
			h.log.Error("record report export audit failed", "error", auditErr, "report_key", key)
		}
	}
	c.Header("Content-Disposition", `attachment; filename="`+file.Filename+`"`)
	c.Header("Content-Length", strconv.Itoa(len(file.Body)))
	c.Data(http.StatusOK, file.ContentType, file.Body)
}

func requestParams(c *gin.Context) map[string]string {
	query := c.Request.URL.Query()
	params := make(map[string]string, len(query))
	for key, values := range query {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}
	return params
}

func (h *Handler) handleError(c *gin.Context, err error) {
	handleReportingError(c, h.log, err)
}

func handleReportingError(c *gin.Context, log *slog.Logger, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
	case errors.Is(err, domain.ErrReportNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "report not found")
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrForbidden):
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "forbidden")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, domain.ErrExportTooLarge):
		httpx.Error(c, http.StatusBadRequest, "REPORT_EXPORT_TOO_LARGE", "report export exceeds 50000 rows")
	default:
		if log != nil {
			log.Error("reporting request failed",
				"error", err,
				"request_id", c.GetString(httpmw.RequestIDKey),
				"path", c.Request.URL.Path,
			)
		}
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}
