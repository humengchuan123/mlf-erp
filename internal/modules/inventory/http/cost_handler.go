package inventoryhttp

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	gldomain "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type CostHandler struct {
	costs *app.CostService
	audit *systemapp.AuditService
	log   *slog.Logger
}

func RegisterCost(
	group *gin.RouterGroup,
	costs *app.CostService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	h := &CostHandler{costs: costs, audit: audit, log: log}
	inventory := group.Group("/inventory")
	inventory.GET("/cost-adjustments", authmw.RequirePermission("inventory.cost.read"), h.listAdjustments)
	inventory.POST("/cost-adjustments", authmw.RequirePermission("inventory.cost.write"), h.createAdjustment)
	inventory.GET("/cost-adjustments/:id", authmw.RequirePermission("inventory.cost.read"), h.getAdjustment)
	inventory.GET("/valuation", authmw.RequirePermission("inventory.cost.read"), h.valuation)
	inventory.GET("/cogs", authmw.RequirePermission("inventory.cost.read"), h.cogs)
	inventory.GET("/reconciliation", authmw.RequirePermission("inventory.cost.read"), h.reconciliation)
}

type createCostAdjustmentLineRequest struct {
	WarehouseID string `json:"warehouse_id"`
	MaterialID  string `json:"material_id"`
	NewAvgCost  string `json:"new_avg_cost"`
	Remark      string `json:"remark"`
}

type createCostAdjustmentRequest struct {
	AdjustmentDate string                            `json:"adjustment_date"`
	Reason         string                            `json:"reason"`
	Lines          []createCostAdjustmentLineRequest `json:"lines"`
}

type costAdjustmentLineResponse struct {
	ID            string    `json:"id"`
	LineNo        int       `json:"line_no"`
	WarehouseID   string    `json:"warehouse_id"`
	WarehouseName string    `json:"warehouse_name"`
	MaterialID    string    `json:"material_id"`
	MaterialCode  string    `json:"material_code"`
	MaterialName  string    `json:"material_name"`
	OnHand        string    `json:"on_hand"`
	OldAvgCost    string    `json:"old_avg_cost"`
	NewAvgCost    string    `json:"new_avg_cost"`
	OldValue      string    `json:"old_value"`
	NewValue      string    `json:"new_value"`
	Amount        string    `json:"amount"`
	Remark        string    `json:"remark"`
	CreatedAt     time.Time `json:"created_at"`
}

type costAdjustmentResponse struct {
	ID             string                       `json:"id"`
	TenantID       string                       `json:"tenant_id"`
	OrgID          string                       `json:"org_id"`
	Code           string                       `json:"code"`
	AdjustmentDate string                       `json:"adjustment_date"`
	Reason         string                       `json:"reason"`
	TotalAmount    string                       `json:"total_amount"`
	VoucherCode    string                       `json:"voucher_code"`
	CreatedBy      string                       `json:"created_by"`
	CreatedAt      time.Time                    `json:"created_at"`
	LineCount      int                          `json:"line_count"`
	Lines          []costAdjustmentLineResponse `json:"lines,omitempty"`
}

type valuationResponse struct {
	WarehouseID   string    `json:"warehouse_id"`
	WarehouseName string    `json:"warehouse_name"`
	MaterialID    string    `json:"material_id"`
	MaterialCode  string    `json:"material_code"`
	MaterialName  string    `json:"material_name"`
	OnHand        string    `json:"on_hand"`
	AvgCost       string    `json:"avg_cost"`
	Value         string    `json:"value"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type valuationListResponse struct {
	Items      []valuationResponse `json:"items"`
	Total      int                 `json:"total"`
	TotalValue string              `json:"total_value"`
}

type cogsResponse struct {
	ShipmentID    string `json:"shipment_id"`
	ShipmentCode  string `json:"shipment_code"`
	ShipmentDate  string `json:"shipment_date"`
	WarehouseID   string `json:"warehouse_id"`
	WarehouseName string `json:"warehouse_name"`
	MaterialID    string `json:"material_id"`
	MaterialCode  string `json:"material_code"`
	MaterialName  string `json:"material_name"`
	Quantity      string `json:"quantity"`
	UnitCost      string `json:"unit_cost"`
	CostAmount    string `json:"cost_amount"`
	OrderID       string `json:"order_id"`
	OrderCode     string `json:"order_code"`
}

type cogsListResponse struct {
	Items     []cogsResponse `json:"items"`
	Total     int            `json:"total"`
	TotalCost string         `json:"total_cost"`
}

type organizationReconciliationResponse struct {
	OrgID          string `json:"org_id"`
	OrgName        string `json:"org_name"`
	InventoryValue string `json:"inventory_value"`
	GLBalance      string `json:"gl_balance"`
	Difference     string `json:"difference"`
	Balanced       bool   `json:"balanced"`
}

type reconciliationResponse struct {
	AsOf             string                               `json:"as_of"`
	InventoryValue   string                               `json:"inventory_value"`
	GLBalance        string                               `json:"gl_balance"`
	Difference       string                               `json:"difference"`
	Tolerance        string                               `json:"tolerance"`
	Balanced         bool                                 `json:"balanced"`
	NegativeBalances int                                  `json:"negative_balances"`
	Scope            string                               `json:"scope"`
	Items            []organizationReconciliationResponse `json:"items"`
}

func (h *CostHandler) listAdjustments(c *gin.Context) {
	dateFrom, err := parseOptionalDate(c.Query("date_from"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid date_from")
		return
	}
	dateTo, err := parseOptionalDate(c.Query("date_to"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid date_to")
		return
	}
	page, pageSize := parsePage(c)
	items, total, err := h.costs.List(c.Request.Context(), dateFrom, dateTo, c.Query("keyword"), page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]costAdjustmentResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toCostAdjustmentResponse(item, false))
	}
	httpx.OK(c, pagedResponse[costAdjustmentResponse]{Items: responses, Total: total})
}

func (h *CostHandler) createAdjustment(c *gin.Context) {
	input, err := decodeCreateCostAdjustment(c)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	adjustment, err := h.costs.Create(c.Request.Context(), input)
	if err != nil {
		h.handleError(c, err)
		return
	}

	response := toCostAdjustmentResponse(adjustment, true)
	if err := recordAudit(c, h.audit, "inventory.cost_adjustment.create", "inventory_cost_adjustment", adjustment.ID, nil, response); err != nil {
		h.log.Error("inventory cost audit failed", "adjustment_id", adjustment.ID, "error", err)
	}
	httpx.Created(c, response)
}

func (h *CostHandler) getAdjustment(c *gin.Context) {
	id, err := parseUUID(c.Param("id"))
	if err != nil || id == "" {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	adjustment, err := h.costs.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toCostAdjustmentResponse(adjustment, true))
}

func (h *CostHandler) valuation(c *gin.Context) {
	warehouseID, err := parseUUID(c.Query("warehouse_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid warehouse_id")
		return
	}
	materialID, err := parseUUID(c.Query("material_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid material_id")
		return
	}
	page, pageSize := parsePage(c)
	items, total, totalValue, err := h.costs.Valuation(
		c.Request.Context(),
		warehouseID,
		materialID,
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]valuationResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, valuationResponse{
			WarehouseID:   item.WarehouseID,
			WarehouseName: item.WarehouseName,
			MaterialID:    item.MaterialID,
			MaterialCode:  item.MaterialCode,
			MaterialName:  item.MaterialName,
			OnHand:        item.OnHand.StringFixed(6),
			AvgCost:       item.AvgCost.StringFixed(6),
			Value:         item.Value.StringFixed(4),
			UpdatedAt:     item.UpdatedAt,
		})
	}
	httpx.OK(c, valuationListResponse{Items: responses, Total: total, TotalValue: totalValue.StringFixed(4)})
}

func (h *CostHandler) cogs(c *gin.Context) {
	dateFrom, err := parseOptionalDate(c.Query("date_from"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid date_from")
		return
	}
	dateTo, err := parseOptionalDate(c.Query("date_to"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid date_to")
		return
	}
	warehouseID, err := parseUUID(c.Query("warehouse_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid warehouse_id")
		return
	}
	materialID, err := parseUUID(c.Query("material_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid material_id")
		return
	}
	page, pageSize := parsePage(c)
	items, total, totalCost, err := h.costs.COGS(
		c.Request.Context(),
		dateFrom,
		dateTo,
		warehouseID,
		materialID,
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]cogsResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, cogsResponse{
			ShipmentID:    item.ShipmentID,
			ShipmentCode:  item.ShipmentCode,
			ShipmentDate:  item.ShipmentDate.Format("2006-01-02"),
			WarehouseID:   item.WarehouseID,
			WarehouseName: item.WarehouseName,
			MaterialID:    item.MaterialID,
			MaterialCode:  item.MaterialCode,
			MaterialName:  item.MaterialName,
			Quantity:      item.Quantity.StringFixed(6),
			UnitCost:      item.UnitCost.StringFixed(6),
			CostAmount:    item.CostAmount.StringFixed(4),
			OrderID:       item.OrderID,
			OrderCode:     item.OrderCode,
		})
	}
	httpx.OK(c, cogsListResponse{Items: responses, Total: total, TotalCost: totalCost.StringFixed(4)})
}

func (h *CostHandler) reconciliation(c *gin.Context) {
	result, err := h.costs.Reconciliation(c.Request.Context())
	if err != nil {
		h.handleError(c, err)
		return
	}

	items := make([]organizationReconciliationResponse, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, organizationReconciliationResponse{
			OrgID:          item.OrgID,
			OrgName:        item.OrgName,
			InventoryValue: item.InventoryValue.StringFixed(4),
			GLBalance:      item.GLBalance.StringFixed(4),
			Difference:     item.Difference.StringFixed(4),
			Balanced:       item.Balanced,
		})
	}
	httpx.OK(c, reconciliationResponse{
		AsOf:             result.AsOf.Format("2006-01-02"),
		InventoryValue:   result.InventoryValue.StringFixed(4),
		GLBalance:        result.GLBalance.StringFixed(4),
		Difference:       result.Difference.StringFixed(4),
		Tolerance:        result.Tolerance.StringFixed(4),
		Balanced:         result.Balanced,
		NegativeBalances: result.NegativeBalances,
		Scope:            result.Scope,
		Items:            items,
	})
}

func (h *CostHandler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, gldomain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrReasonRequired):
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "adjustment reason is required")
	case errors.Is(err, domain.ErrDuplicateLine),
		errors.Is(err, domain.ErrLineInvalid),
		errors.Is(err, domain.ErrNoChange),
		errors.Is(err, domain.ErrAdjustmentInvalid):
		httpx.Error(c, http.StatusBadRequest, "ADJUSTMENT_INVALID", "invalid cost adjustment")
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", "cost adjustment is in conflict")
	case errors.Is(err, stockfreeze.ErrFrozen):
		httpx.Error(c, http.StatusConflict, "WAREHOUSE_FROZEN", "warehouse is frozen for stocktake")
	case errors.Is(err, costperiod.ErrClosed):
		httpx.Error(c, http.StatusConflict, "COST_PERIOD_CLOSED", "inventory cost period is closed")
	case errors.Is(err, gldomain.ErrPeriodClosed):
		httpx.Error(c, http.StatusConflict, "PERIOD_CLOSED", "accounting period is closed")
	case errors.Is(err, gldomain.ErrConflict), errors.Is(err, gldomain.ErrDuplicateSource):
		httpx.Error(c, http.StatusConflict, "GL_CONFLICT", "general ledger posting is in conflict")
	case errors.Is(err, gldomain.ErrUnbalanced):
		httpx.Error(c, http.StatusBadRequest, "UNBALANCED", "automatic voucher is not balanced")
	case errors.Is(err, gldomain.ErrAccountNotLeaf):
		httpx.Error(c, http.StatusBadRequest, "ACCOUNT_NOT_LEAF", "account must be a leaf")
	case errors.Is(err, gldomain.ErrAccountDisabled):
		httpx.Error(c, http.StatusBadRequest, "ACCOUNT_DISABLED", "account is disabled")
	case errors.Is(err, gldomain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "general ledger posting is invalid")
	default:
		h.log.Error("inventory cost request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func decodeCreateCostAdjustment(c *gin.Context) (domain.CostAdjustmentInput, error) {
	var request createCostAdjustmentRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		return domain.CostAdjustmentInput{}, domain.ErrInvalidInput
	}

	adjustmentDate, err := time.Parse("2006-01-02", strings.TrimSpace(request.AdjustmentDate))
	if err != nil {
		return domain.CostAdjustmentInput{}, domain.ErrInvalidInput
	}

	lines := make([]domain.CostAdjustmentLineInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		newAvgCost, err := decimal.NewFromString(strings.TrimSpace(line.NewAvgCost))
		if err != nil {
			return domain.CostAdjustmentInput{}, domain.ErrInvalidInput
		}
		lines = append(lines, domain.CostAdjustmentLineInput{
			WarehouseID: strings.TrimSpace(line.WarehouseID),
			MaterialID:  strings.TrimSpace(line.MaterialID),
			NewAvgCost:  newAvgCost,
			Remark:      line.Remark,
		})
	}

	return domain.CostAdjustmentInput{
		AdjustmentDate: adjustmentDate,
		Reason:         request.Reason,
		Lines:          lines,
	}, nil
}

func parseOptionalDate(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}

func parseUUID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parsed, err := uuid.Parse(value)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

func toCostAdjustmentResponse(item *domain.CostAdjustment, withLines bool) costAdjustmentResponse {
	response := costAdjustmentResponse{
		ID:             item.ID,
		TenantID:       item.TenantID,
		OrgID:          item.OrgID,
		Code:           item.Code,
		AdjustmentDate: item.AdjustmentDate.Format("2006-01-02"),
		Reason:         item.Reason,
		TotalAmount:    item.TotalAmount.StringFixed(4),
		VoucherCode:    item.VoucherCode,
		CreatedBy:      item.CreatedBy,
		CreatedAt:      item.CreatedAt,
		LineCount:      item.LineCount,
	}
	if !withLines {
		return response
	}
	lines := make([]costAdjustmentLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, costAdjustmentLineResponse{
			ID:            line.ID,
			LineNo:        line.LineNo,
			WarehouseID:   line.WarehouseID,
			WarehouseName: line.WarehouseName,
			MaterialID:    line.MaterialID,
			MaterialCode:  line.MaterialCode,
			MaterialName:  line.MaterialName,
			OnHand:        line.OnHand.StringFixed(6),
			OldAvgCost:    line.OldAvgCost.StringFixed(6),
			NewAvgCost:    line.NewAvgCost.StringFixed(6),
			OldValue:      line.OldValue.StringFixed(4),
			NewValue:      line.NewValue.StringFixed(4),
			Amount:        line.Amount.StringFixed(4),
			Remark:        line.Remark,
			CreatedAt:     line.CreatedAt,
		})
	}
	response.Lines = lines
	return response
}

func recordAudit(c *gin.Context, audit *systemapp.AuditService, action, resourceType, resourceID string, before, after any) error {
	if audit == nil {
		return nil
	}
	return audit.Record(c.Request.Context(), systemapp.AuditInput{
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		RequestID:    c.GetString(httpmw.RequestIDKey),
		IP:           c.ClientIP(),
		UserAgent:    c.Request.UserAgent(),
		Before:       before,
		After:        after,
	})
}
