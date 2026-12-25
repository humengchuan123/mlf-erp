package inventoryhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type CostPeriodHandler struct {
	periods    *app.CostPeriodService
	approvals  *approvalapp.RequestService
	intents    *approvalapp.IntentService
	operations *app.OperationApprovalService
	audit      *systemapp.AuditService
	log        *slog.Logger
}

func RegisterCostPeriod(
	group *gin.RouterGroup,
	periods *app.CostPeriodService,
	approvals *approvalapp.RequestService,
	intents *approvalapp.IntentService,
	operations *app.OperationApprovalService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	h := &CostPeriodHandler{
		periods: periods, approvals: approvals, intents: intents,
		operations: operations, audit: audit, log: log,
	}
	inventory := group.Group("/inventory")
	inventory.GET("/cost-periods", authmw.RequirePermission("inventory.cost.read"), h.list)
	inventory.GET("/cost-periods/:id", authmw.RequirePermission("inventory.cost.read"), h.get)
	inventory.POST("/cost-periods/close", authmw.RequirePermission("inventory.cost.close"), h.close)
	inventory.POST("/cost-periods/:id/reopen", authmw.RequirePermission("inventory.cost.close"), h.reopen)
}

type closeCostPeriodRequest struct {
	Year  int `json:"year"`
	Month int `json:"month"`
}

type reopenCostPeriodRequest struct {
	Reason string `json:"reason"`
}

type costPeriodReopenPayload struct {
	PeriodID string `json:"period_id"`
	Reason   string `json:"reason"`
}

type approvalPendingResponse struct {
	Status          string `json:"status"`
	DocumentType    string `json:"document_type"`
	DocumentCode    string `json:"document_code"`
	SourceID        string `json:"source_id"`
	RequestID       string `json:"request_id"`
	Amount          string `json:"amount"`
	BaseAmount      string `json:"base_amount"`
	Currency        string `json:"currency"`
	ApprovalPending bool   `json:"approval_pending"`
}

type costPeriodLineResponse struct {
	ID              string `json:"id"`
	WarehouseID     string `json:"warehouse_id"`
	WarehouseName   string `json:"warehouse_name"`
	MaterialID      string `json:"material_id"`
	MaterialCode    string `json:"material_code"`
	MaterialName    string `json:"material_name"`
	OpeningQty      string `json:"opening_qty"`
	OpeningValue    string `json:"opening_value"`
	InboundQty      string `json:"inbound_qty"`
	InboundValue    string `json:"inbound_value"`
	OutboundQty     string `json:"outbound_qty"`
	OutboundValue   string `json:"outbound_value"`
	AdjustmentValue string `json:"adjustment_value"`
	ClosingQty      string `json:"closing_qty"`
	ClosingValue    string `json:"closing_value"`
	COGSAmount      string `json:"cogs_amount"`
}

type costPeriodResponse struct {
	ID                  string                   `json:"id"`
	TenantID            string                   `json:"tenant_id"`
	Year                int                      `json:"year"`
	Month               int                      `json:"month"`
	PeriodStart         string                   `json:"period_start"`
	PeriodEnd           string                   `json:"period_end"`
	Status              string                   `json:"status"`
	OpeningValue        string                   `json:"opening_value"`
	InboundValue        string                   `json:"inbound_value"`
	OutboundValue       string                   `json:"outbound_value"`
	AdjustmentValue     string                   `json:"adjustment_value"`
	ClosingValue        string                   `json:"closing_value"`
	COGSAmount          string                   `json:"cogs_amount"`
	GLInventoryValue    string                   `json:"gl_inventory_value"`
	GLCogsAmount        string                   `json:"gl_cogs_amount"`
	InventoryDifference string                   `json:"inventory_difference"`
	COGSDifference      string                   `json:"cogs_difference"`
	VarianceAmount      string                   `json:"variance_amount"`
	VarianceVoucherCode string                   `json:"variance_voucher_code"`
	ReversalVoucherCode string                   `json:"reversal_voucher_code"`
	ClosedAt            *time.Time               `json:"closed_at"`
	ClosedBy            string                   `json:"closed_by"`
	ReopenedAt          *time.Time               `json:"reopened_at"`
	ReopenedBy          string                   `json:"reopened_by"`
	ReopenReason        string                   `json:"reopen_reason"`
	CreatedAt           time.Time                `json:"created_at"`
	UpdatedAt           time.Time                `json:"updated_at"`
	Lines               []costPeriodLineResponse `json:"lines"`
}

type costPeriodListResponse struct {
	Items []costPeriodResponse `json:"items"`
	Total int                  `json:"total"`
}

func (h *CostPeriodHandler) list(c *gin.Context) {
	year := 0
	if raw := strings.TrimSpace(c.Query("year")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid year")
			return
		}
		year = parsed
	}

	items, total, err := h.periods.List(c.Request.Context(), year, c.Query("status"))
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]costPeriodResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toCostPeriodResponse(item, false))
	}
	httpx.OK(c, costPeriodListResponse{Items: responses, Total: total})
}

func (h *CostPeriodHandler) get(c *gin.Context) {
	id, err := parseUUID(c.Param("id"))
	if err != nil || id == "" {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	item, err := h.periods.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toCostPeriodResponse(item, true))
}

func (h *CostPeriodHandler) close(c *gin.Context) {
	var request closeCostPeriodRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	item, err := h.periods.Close(c.Request.Context(), request.Year, request.Month)
	if err != nil {
		h.handleError(c, err)
		return
	}

	response := toCostPeriodResponse(item, true)
	if err := recordAudit(c, h.audit, "inventory.cost_period.close", "inventory_cost_period", item.ID, nil, response); err != nil {
		h.log.Error("inventory cost period close audit failed", "period_id", item.ID, "error", err)
	}
	httpx.OK(c, response)
}

func (h *CostPeriodHandler) reopen(c *gin.Context) {
	id, err := parseUUID(c.Param("id"))
	if err != nil || id == "" {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	var request reopenCostPeriodRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	ctx := c.Request.Context()
	period, err := h.periods.PrepareReopen(ctx, id, request.Reason)
	if err != nil {
		h.handleError(c, err)
		return
	}

	actor, _ := auth.ActorFrom(ctx)
	orgID := actor.OrgID
	if orgID == "" {
		if info, ok := tenant.From(ctx); ok {
			orgID = info.OrgID
		}
	}
	matched, err := h.approvals.MatchFlow(ctx, orgID, approvaldomain.DocumentCostPeriodReopen, decimal.Zero)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if !matched {
		item, err := h.periods.Reopen(ctx, period.ID, request.Reason)
		if err != nil {
			h.handleError(c, err)
			return
		}
		h.respondReopenSuccess(c, item)
		return
	}

	reason := strings.TrimSpace(request.Reason)
	payload, err := json.Marshal(costPeriodReopenPayload{PeriodID: period.ID, Reason: reason})
	if err != nil {
		h.handleError(c, err)
		return
	}
	documentCode := fmt.Sprintf("%04d-%02d", period.Year, period.Month)
	intent, err := h.intents.Create(ctx, approvalapp.CreateIntentInput{
		TenantID:            actor.TenantID,
		RequestedBy:         actor.UserID,
		OrgID:               orgID,
		DocumentType:        approvaldomain.DocumentCostPeriodReopen,
		SourceID:            period.ID,
		DocumentCode:        documentCode,
		Currency:            "CNY",
		RequestedAmount:     decimal.Zero,
		RequestedBaseAmount: decimal.Zero,
		Reason:              reason,
		Payload:             payload,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        orgID,
		DocumentType: approvaldomain.DocumentCostPeriodReopen,
		DocumentID:   intent.ID,
		DocumentCode: intent.DocumentCode,
		RequestedBy:  actor.UserID,
		Amount:       decimal.Zero,
		BaseAmount:   decimal.Zero,
		Currency:     "CNY",
	})
	if err != nil {
		_ = h.intents.Cancel(ctx, intent.ID)
		h.handleError(c, err)
		return
	}
	if !started {
		if err := h.operations.ExecuteReopen(ctx, intent.ID); err != nil {
			_ = h.intents.Cancel(ctx, intent.ID)
			h.handleError(c, err)
			return
		}
		detail, err := h.periods.Get(ctx, period.ID)
		if err != nil {
			h.handleError(c, err)
			return
		}
		h.respondReopenSuccess(c, detail)
		return
	}

	response := approvalPendingResponse{
		Status:          approvaldomain.OperationIntentStatusPendingApproval,
		DocumentType:    string(approvaldomain.DocumentCostPeriodReopen),
		DocumentCode:    intent.DocumentCode,
		SourceID:        period.ID,
		RequestID:       intent.ID,
		Amount:          intent.RequestedAmount.StringFixed(4),
		BaseAmount:      intent.RequestedBaseAmount.StringFixed(4),
		Currency:        intent.Currency,
		ApprovalPending: true,
	}
	if err := recordAudit(c, h.audit, "inventory.cost_period.reopen_request", "inventory_cost_period", period.ID, nil, response); err != nil {
		h.log.Error("inventory cost period reopen request audit failed", "period_id", period.ID, "error", err)
	}
	httpx.Accepted(c, response)
}

func (h *CostPeriodHandler) respondReopenSuccess(c *gin.Context, item *domain.CostPeriod) {
	response := toCostPeriodResponse(item, true)
	if err := recordAudit(c, h.audit, "inventory.cost_period.reopen", "inventory_cost_period", item.ID, nil, response); err != nil {
		h.log.Error("inventory cost period reopen audit failed", "period_id", item.ID, "error", err)
	}
	httpx.OK(c, response)
}

func (h *CostPeriodHandler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrReasonRequired):
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "reopen reason is required")
	case errors.Is(err, domain.ErrPeriodClosed):
		httpx.Error(c, http.StatusConflict, "PERIOD_CLOSED", "accounting period is closed")
	case errors.Is(err, domain.ErrCostPeriodApprovalPending),
		errors.Is(err, approvaldomain.ErrOperationPending):
		httpx.Error(c, http.StatusConflict, "COST_PERIOD_REOPEN_APPROVAL_PENDING", "cost period reopen already has a pending approval request")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", "cost period is in conflict")
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, approvaldomain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, approvaldomain.ErrInvalidFlow):
		httpx.Error(c, http.StatusBadRequest, "INVALID_APPROVAL_FLOW", "invalid approval flow")
	case errors.Is(err, approvaldomain.ErrFlowInUse):
		httpx.Error(c, http.StatusConflict, "FLOW_IN_USE", "approval flow has approval requests")
	case errors.Is(err, approvaldomain.ErrPendingExists):
		httpx.Error(c, http.StatusConflict, "PENDING_APPROVAL_EXISTS", "pending approval already exists")
	case errors.Is(err, approvaldomain.ErrNoPending):
		httpx.Error(c, http.StatusConflict, "NO_PENDING_APPROVAL", "no pending approval")
	case errors.Is(err, approvaldomain.ErrNotApprover):
		httpx.Error(c, http.StatusForbidden, "NOT_APPROVER", "not the current approver")
	case errors.Is(err, approvaldomain.ErrSelfApproval):
		httpx.Error(c, http.StatusForbidden, "SELF_APPROVAL", "cannot approve own request")
	case errors.Is(err, approvaldomain.ErrAlreadyActed):
		httpx.Error(c, http.StatusConflict, "ALREADY_ACTED", "approval step already acted")
	case errors.Is(err, approvaldomain.ErrNoApprover):
		httpx.Error(c, http.StatusConflict, "APPROVAL_NO_APPROVER", "no eligible approver")
	case errors.Is(err, approvaldomain.ErrInvalidStatus),
		errors.Is(err, approvaldomain.ErrOperationNotPending):
		httpx.Error(c, http.StatusConflict, "INVALID_STATUS", "approval status does not allow this operation")
	default:
		h.log.Error("inventory cost period request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func toCostPeriodResponse(item *domain.CostPeriod, withLines bool) costPeriodResponse {
	response := costPeriodResponse{
		ID:                  item.ID,
		TenantID:            item.TenantID,
		Year:                item.Year,
		Month:               item.Month,
		PeriodStart:         item.PeriodStart.Format("2006-01-02"),
		PeriodEnd:           item.PeriodEnd.Format("2006-01-02"),
		Status:              item.Status,
		OpeningValue:        item.OpeningValue.StringFixed(4),
		InboundValue:        item.InboundValue.StringFixed(4),
		OutboundValue:       item.OutboundValue.StringFixed(4),
		AdjustmentValue:     item.AdjustmentValue.StringFixed(4),
		ClosingValue:        item.ClosingValue.StringFixed(4),
		COGSAmount:          item.COGSAmount.StringFixed(4),
		GLInventoryValue:    item.GLInventoryValue.StringFixed(4),
		GLCogsAmount:        item.GLCogsAmount.StringFixed(4),
		InventoryDifference: item.InventoryDifference.StringFixed(4),
		COGSDifference:      item.COGSDifference.StringFixed(4),
		VarianceAmount:      item.VarianceAmount.StringFixed(4),
		VarianceVoucherCode: item.VarianceVoucherCode,
		ReversalVoucherCode: item.ReversalVoucherCode,
		ClosedAt:            item.ClosedAt,
		ClosedBy:            item.ClosedBy,
		ReopenedAt:          item.ReopenedAt,
		ReopenedBy:          item.ReopenedBy,
		ReopenReason:        item.ReopenReason,
		CreatedAt:           item.CreatedAt,
		UpdatedAt:           item.UpdatedAt,
		Lines:               make([]costPeriodLineResponse, 0),
	}
	if !withLines {
		return response
	}
	lines := make([]costPeriodLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, costPeriodLineResponse{
			ID:              line.ID,
			WarehouseID:     line.WarehouseID,
			WarehouseName:   line.WarehouseName,
			MaterialID:      line.MaterialID,
			MaterialCode:    line.MaterialCode,
			MaterialName:    line.MaterialName,
			OpeningQty:      line.OpeningQty.StringFixed(6),
			OpeningValue:    line.OpeningValue.StringFixed(4),
			InboundQty:      line.InboundQty.StringFixed(6),
			InboundValue:    line.InboundValue.StringFixed(4),
			OutboundQty:     line.OutboundQty.StringFixed(6),
			OutboundValue:   line.OutboundValue.StringFixed(4),
			AdjustmentValue: line.AdjustmentValue.StringFixed(4),
			ClosingQty:      line.ClosingQty.StringFixed(6),
			ClosingValue:    line.ClosingValue.StringFixed(4),
			COGSAmount:      line.COGSAmount.StringFixed(4),
		})
	}
	response.Lines = lines
	return response
}
