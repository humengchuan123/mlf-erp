package inventoryhttp

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	gldomain "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type OperationsHandler struct {
	transfers    *app.TransferService
	stocktakes   *app.StocktakeService
	reservations *app.ReservationService
	alerts       *app.AlertService
	audit        *systemapp.AuditService
	log          *slog.Logger
}

func RegisterOperations(
	group *gin.RouterGroup,
	transfers *app.TransferService,
	stocktakes *app.StocktakeService,
	reservations *app.ReservationService,
	alerts *app.AlertService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	h := &OperationsHandler{
		transfers: transfers, stocktakes: stocktakes, reservations: reservations,
		alerts: alerts, audit: audit, log: log,
	}
	inventory := group.Group("/inventory")

	inventory.GET("/transfers", authmw.RequirePermission("inventory.transfer.read"), h.listTransfers)
	inventory.POST("/transfers", authmw.RequirePermission("inventory.transfer.write"), h.createTransfer)
	inventory.GET("/transfers/:id", authmw.RequirePermission("inventory.transfer.read"), h.getTransfer)

	inventory.GET("/stocktakes", authmw.RequirePermission("inventory.stocktake.read"), h.listStocktakes)
	inventory.POST("/stocktakes", authmw.RequirePermission("inventory.stocktake.write"), h.createStocktake)
	inventory.GET("/stocktakes/:id", authmw.RequirePermission("inventory.stocktake.read"), h.getStocktake)
	inventory.POST("/stocktakes/:id/post", authmw.RequirePermission("inventory.stocktake.write"), h.postStocktake)
	inventory.POST("/stocktakes/:id/cancel", authmw.RequirePermission("inventory.stocktake.write"), h.cancelStocktake)

	inventory.GET("/reservations", authmw.RequirePermission("inventory.reservation.read"), h.listReservations)
	inventory.POST("/reservations", authmw.RequirePermission("inventory.reservation.write"), h.createReservation)
	inventory.GET("/reservations/:id", authmw.RequirePermission("inventory.reservation.read"), h.getReservation)
	inventory.POST("/reservations/:id/release", authmw.RequirePermission("inventory.reservation.write"), h.releaseReservation)

	inventory.POST("/alert-rules", authmw.RequirePermission("inventory.alert.write"), h.saveAlertRule)
	inventory.GET("/alert-rules", authmw.RequirePermission("inventory.alert.read"), h.listAlertRules)
	inventory.GET("/alerts", authmw.RequirePermission("inventory.alert.read"), h.listAlerts)
}

// ---------- Transfers ----------

type transferLineRequest struct {
	MaterialID string `json:"material_id"`
	Quantity   string `json:"quantity"`
	Remark     string `json:"remark"`
}

type createTransferRequest struct {
	TransferDate    string                `json:"transfer_date"`
	FromWarehouseID string                `json:"from_warehouse_id"`
	ToWarehouseID   string                `json:"to_warehouse_id"`
	Reason          string                `json:"reason"`
	Remark          string                `json:"remark"`
	Lines           []transferLineRequest `json:"lines"`
}

type transferLineResponse struct {
	ID           string `json:"id"`
	LineNo       int    `json:"line_no"`
	MaterialID   string `json:"material_id"`
	MaterialCode string `json:"material_code"`
	MaterialName string `json:"material_name"`
	Quantity     string `json:"quantity"`
	UnitCost     string `json:"unit_cost"`
	Amount       string `json:"amount"`
	Remark       string `json:"remark"`
}

type transferResponse struct {
	ID                string                 `json:"id"`
	TenantID          string                 `json:"tenant_id"`
	OrgID             string                 `json:"org_id"`
	Code              string                 `json:"code"`
	TransferDate      string                 `json:"transfer_date"`
	FromWarehouseID   string                 `json:"from_warehouse_id"`
	FromWarehouseName string                 `json:"from_warehouse_name"`
	ToWarehouseID     string                 `json:"to_warehouse_id"`
	ToWarehouseName   string                 `json:"to_warehouse_name"`
	Status            string                 `json:"status"`
	Reason            string                 `json:"reason"`
	Remark            string                 `json:"remark"`
	CreatedBy         string                 `json:"created_by"`
	CreatedAt         time.Time              `json:"created_at"`
	LineCount         int                    `json:"line_count"`
	Lines             []transferLineResponse `json:"lines,omitempty"`
}

func (h *OperationsHandler) createTransfer(c *gin.Context) {
	var request createTransferRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	transferDate, err := time.Parse("2006-01-02", strings.TrimSpace(request.TransferDate))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid transfer_date")
		return
	}
	fromWarehouseID, err := parseUUID(request.FromWarehouseID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid from_warehouse_id")
		return
	}
	toWarehouseID, err := parseUUID(request.ToWarehouseID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid to_warehouse_id")
		return
	}
	lines := make([]domain.TransferLineInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		materialID, err := parseUUID(line.MaterialID)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid material_id")
			return
		}
		quantity, err := parseDecimal(line.Quantity)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid quantity")
			return
		}
		lines = append(lines, domain.TransferLineInput{
			MaterialID: materialID, Quantity: quantity, Remark: line.Remark,
		})
	}
	transfer, err := h.transfers.Create(c.Request.Context(), domain.TransferInput{
		TransferDate:    transferDate,
		FromWarehouseID: fromWarehouseID,
		ToWarehouseID:   toWarehouseID,
		Reason:          request.Reason,
		Remark:          request.Remark,
		Lines:           lines,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toTransferResponse(transfer, true)
	if auditErr := recordAudit(c, h.audit, "inventory.transfer.create", "inventory_transfer", transfer.ID, nil, response); auditErr != nil {
		h.log.Error("inventory transfer audit failed", "transfer_id", transfer.ID, "error", auditErr)
	}
	httpx.Created(c, response)
}

func (h *OperationsHandler) listTransfers(c *gin.Context) {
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
	items, total, err := h.transfers.List(
		c.Request.Context(), warehouseID, materialID, c.Query("keyword"),
		dateFrom, dateTo, page, pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]transferResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toTransferResponse(item, false))
	}
	httpx.OK(c, pagedResponse[transferResponse]{Items: responses, Total: total})
}

func (h *OperationsHandler) getTransfer(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	transfer, err := h.transfers.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toTransferResponse(transfer, true))
}

func toTransferResponse(item *domain.Transfer, withLines bool) transferResponse {
	response := transferResponse{
		ID:                item.ID,
		TenantID:          item.TenantID,
		OrgID:             item.OrgID,
		Code:              item.Code,
		TransferDate:      item.TransferDate.Format("2006-01-02"),
		FromWarehouseID:   item.FromWarehouseID,
		FromWarehouseName: item.FromWarehouseName,
		ToWarehouseID:     item.ToWarehouseID,
		ToWarehouseName:   item.ToWarehouseName,
		Status:            item.Status,
		Reason:            item.Reason,
		Remark:            item.Remark,
		CreatedBy:         item.CreatedBy,
		CreatedAt:         item.CreatedAt,
		LineCount:         item.LineCount,
	}
	if !withLines {
		return response
	}
	lines := make([]transferLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, transferLineResponse{
			ID:           line.ID,
			LineNo:       line.LineNo,
			MaterialID:   line.MaterialID,
			MaterialCode: line.MaterialCode,
			MaterialName: line.MaterialName,
			Quantity:     line.Quantity.StringFixed(6),
			UnitCost:     line.UnitCost.StringFixed(6),
			Amount:       line.Amount.StringFixed(4),
			Remark:       line.Remark,
		})
	}
	response.Lines = lines
	return response
}

// ---------- Stocktakes ----------

type createStocktakeRequest struct {
	WarehouseID   string `json:"warehouse_id"`
	StocktakeDate string `json:"stocktake_date"`
	Remark        string `json:"remark"`
}

type postStocktakeLineRequest struct {
	MaterialID string `json:"material_id"`
	CountedQty string `json:"counted_qty"`
}

type postStocktakeRequest struct {
	Lines []postStocktakeLineRequest `json:"lines"`
}

type stocktakeLineResponse struct {
	ID           string `json:"id"`
	LineNo       int    `json:"line_no"`
	MaterialID   string `json:"material_id"`
	MaterialCode string `json:"material_code"`
	MaterialName string `json:"material_name"`
	SystemQty    string `json:"system_qty"`
	CountedQty   string `json:"counted_qty"`
	DiffQty      string `json:"diff_qty"`
	UnitCost     string `json:"unit_cost"`
	DiffAmount   string `json:"diff_amount"`
}

type stocktakeResponse struct {
	ID            string                  `json:"id"`
	TenantID      string                  `json:"tenant_id"`
	OrgID         string                  `json:"org_id"`
	Code          string                  `json:"code"`
	WarehouseID   string                  `json:"warehouse_id"`
	WarehouseName string                  `json:"warehouse_name"`
	StocktakeDate string                  `json:"stocktake_date"`
	Status        string                  `json:"status"`
	Remark        string                  `json:"remark"`
	GainAmount    string                  `json:"gain_amount"`
	LossAmount    string                  `json:"loss_amount"`
	VoucherCode   string                  `json:"voucher_code"`
	CreatedBy     string                  `json:"created_by"`
	CreatedAt     time.Time               `json:"created_at"`
	PostedAt      *time.Time              `json:"posted_at"`
	PostedBy      string                  `json:"posted_by"`
	CancelledAt   *time.Time              `json:"cancelled_at"`
	CancelledBy   string                  `json:"cancelled_by"`
	LineCount     int                     `json:"line_count"`
	Lines         []stocktakeLineResponse `json:"lines,omitempty"`
}

func (h *OperationsHandler) createStocktake(c *gin.Context) {
	var request createStocktakeRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	warehouseID, err := parseUUID(request.WarehouseID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid warehouse_id")
		return
	}
	stocktakeDate, err := time.Parse("2006-01-02", strings.TrimSpace(request.StocktakeDate))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid stocktake_date")
		return
	}
	stocktake, err := h.stocktakes.Create(c.Request.Context(), domain.StocktakeInput{
		WarehouseID: warehouseID, StocktakeDate: stocktakeDate, Remark: request.Remark,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toStocktakeResponse(stocktake, true)
	if auditErr := recordAudit(c, h.audit, "inventory.stocktake.create", "inventory_stocktake", stocktake.ID, nil, response); auditErr != nil {
		h.log.Error("inventory stocktake audit failed", "stocktake_id", stocktake.ID, "error", auditErr)
	}
	httpx.Created(c, response)
}

func (h *OperationsHandler) listStocktakes(c *gin.Context) {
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
	page, pageSize := parsePage(c)
	items, total, err := h.stocktakes.List(
		c.Request.Context(), warehouseID, c.Query("status"), c.Query("keyword"),
		dateFrom, dateTo, page, pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]stocktakeResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toStocktakeResponse(item, false))
	}
	httpx.OK(c, pagedResponse[stocktakeResponse]{Items: responses, Total: total})
}

func (h *OperationsHandler) getStocktake(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	stocktake, err := h.stocktakes.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toStocktakeResponse(stocktake, true))
}

func (h *OperationsHandler) postStocktake(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	var request postStocktakeRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	lines := make([]domain.StocktakeCountInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		materialID, err := parseUUID(line.MaterialID)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid material_id")
			return
		}
		countedQty, err := parseDecimal(line.CountedQty)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid counted_qty")
			return
		}
		lines = append(lines, domain.StocktakeCountInput{MaterialID: materialID, CountedQty: countedQty})
	}
	stocktake, err := h.stocktakes.Post(c.Request.Context(), id, domain.PostStocktakeInput{Lines: lines})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toStocktakeResponse(stocktake, true)
	if auditErr := recordAudit(c, h.audit, "inventory.stocktake.post", "inventory_stocktake", stocktake.ID, nil, response); auditErr != nil {
		h.log.Error("inventory stocktake audit failed", "stocktake_id", stocktake.ID, "error", auditErr)
	}
	httpx.OK(c, response)
}

func (h *OperationsHandler) cancelStocktake(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	stocktake, err := h.stocktakes.Cancel(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toStocktakeResponse(stocktake, true)
	if auditErr := recordAudit(c, h.audit, "inventory.stocktake.cancel", "inventory_stocktake", stocktake.ID, nil, response); auditErr != nil {
		h.log.Error("inventory stocktake audit failed", "stocktake_id", stocktake.ID, "error", auditErr)
	}
	httpx.OK(c, response)
}

func toStocktakeResponse(item *domain.Stocktake, withLines bool) stocktakeResponse {
	response := stocktakeResponse{
		ID:            item.ID,
		TenantID:      item.TenantID,
		OrgID:         item.OrgID,
		Code:          item.Code,
		WarehouseID:   item.WarehouseID,
		WarehouseName: item.WarehouseName,
		StocktakeDate: item.StocktakeDate.Format("2006-01-02"),
		Status:        item.Status,
		Remark:        item.Remark,
		GainAmount:    item.GainAmount.StringFixed(4),
		LossAmount:    item.LossAmount.StringFixed(4),
		VoucherCode:   item.VoucherCode,
		CreatedBy:     item.CreatedBy,
		CreatedAt:     item.CreatedAt,
		PostedAt:      item.PostedAt,
		PostedBy:      item.PostedBy,
		CancelledAt:   item.CancelledAt,
		CancelledBy:   item.CancelledBy,
		LineCount:     item.LineCount,
	}
	if !withLines {
		return response
	}
	lines := make([]stocktakeLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, stocktakeLineResponse{
			ID:           line.ID,
			LineNo:       line.LineNo,
			MaterialID:   line.MaterialID,
			MaterialCode: line.MaterialCode,
			MaterialName: line.MaterialName,
			SystemQty:    line.SystemQty.StringFixed(6),
			CountedQty:   line.CountedQty.StringFixed(6),
			DiffQty:      line.DiffQty.StringFixed(6),
			UnitCost:     line.UnitCost.StringFixed(6),
			DiffAmount:   line.DiffAmount.StringFixed(4),
		})
	}
	response.Lines = lines
	return response
}

// ---------- Reservations ----------

type createReservationRequest struct {
	OrderID string `json:"order_id"`
}

type reservationLineResponse struct {
	ID           string `json:"id"`
	OrderLineID  string `json:"order_line_id"`
	MaterialID   string `json:"material_id"`
	MaterialCode string `json:"material_code"`
	MaterialName string `json:"material_name"`
	Quantity     string `json:"quantity"`
	RemainingQty string `json:"remaining_qty"`
	ConsumedQty  string `json:"consumed_qty"`
	ReleasedQty  string `json:"released_qty"`
}

type reservationResponse struct {
	ID            string                    `json:"id"`
	TenantID      string                    `json:"tenant_id"`
	OrgID         string                    `json:"org_id"`
	Code          string                    `json:"code"`
	OrderID       string                    `json:"order_id"`
	OrderCode     string                    `json:"order_code"`
	WarehouseID   string                    `json:"warehouse_id"`
	WarehouseName string                    `json:"warehouse_name"`
	Status        string                    `json:"status"`
	CreatedBy     string                    `json:"created_by"`
	CreatedAt     time.Time                 `json:"created_at"`
	ReleasedAt    *time.Time                `json:"released_at"`
	ReleasedBy    string                    `json:"released_by"`
	LineCount     int                       `json:"line_count"`
	Lines         []reservationLineResponse `json:"lines,omitempty"`
}

func (h *OperationsHandler) createReservation(c *gin.Context) {
	var request createReservationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	orderID, err := parseUUID(request.OrderID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid order_id")
		return
	}
	reservation, err := h.reservations.Create(c.Request.Context(), orderID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toReservationResponse(reservation, true)
	if auditErr := recordAudit(c, h.audit, "inventory.reservation.create", "inventory_reservation", reservation.ID, nil, response); auditErr != nil {
		h.log.Error("inventory reservation audit failed", "reservation_id", reservation.ID, "error", auditErr)
	}
	httpx.Created(c, response)
}

func (h *OperationsHandler) listReservations(c *gin.Context) {
	orderID, err := parseUUID(c.Query("order_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid order_id")
		return
	}
	warehouseID, err := parseUUID(c.Query("warehouse_id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid warehouse_id")
		return
	}
	page, pageSize := parsePage(c)
	items, total, err := h.reservations.List(
		c.Request.Context(), orderID, c.Query("status"), warehouseID, c.Query("keyword"), page, pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]reservationResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toReservationResponse(item, false))
	}
	httpx.OK(c, pagedResponse[reservationResponse]{Items: responses, Total: total})
}

func (h *OperationsHandler) getReservation(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	reservation, err := h.reservations.Get(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toReservationResponse(reservation, true))
}

func (h *OperationsHandler) releaseReservation(c *gin.Context) {
	id, err := parseRequiredUUID(c.Param("id"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid id")
		return
	}
	reservation, err := h.reservations.Release(c.Request.Context(), id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toReservationResponse(reservation, true)
	if auditErr := recordAudit(c, h.audit, "inventory.reservation.release", "inventory_reservation", reservation.ID, nil, response); auditErr != nil {
		h.log.Error("inventory reservation audit failed", "reservation_id", reservation.ID, "error", auditErr)
	}
	httpx.OK(c, response)
}

func toReservationResponse(item *domain.Reservation, withLines bool) reservationResponse {
	response := reservationResponse{
		ID:            item.ID,
		TenantID:      item.TenantID,
		OrgID:         item.OrgID,
		Code:          item.Code,
		OrderID:       item.OrderID,
		OrderCode:     item.OrderCode,
		WarehouseID:   item.WarehouseID,
		WarehouseName: item.WarehouseName,
		Status:        item.Status,
		CreatedBy:     item.CreatedBy,
		CreatedAt:     item.CreatedAt,
		ReleasedAt:    item.ReleasedAt,
		ReleasedBy:    item.ReleasedBy,
		LineCount:     item.LineCount,
	}
	if !withLines {
		return response
	}
	lines := make([]reservationLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, reservationLineResponse{
			ID:           line.ID,
			OrderLineID:  line.OrderLineID,
			MaterialID:   line.MaterialID,
			MaterialCode: line.MaterialCode,
			MaterialName: line.MaterialName,
			Quantity:     line.Quantity.StringFixed(6),
			RemainingQty: line.RemainingQty.StringFixed(6),
			ConsumedQty:  line.ConsumedQty.StringFixed(6),
			ReleasedQty:  line.ReleasedQty.StringFixed(6),
		})
	}
	response.Lines = lines
	return response
}

// ---------- Alerts ----------

type saveAlertRuleRequest struct {
	WarehouseID string  `json:"warehouse_id"`
	MaterialID  string  `json:"material_id"`
	MinQty      string  `json:"min_qty"`
	MaxQty      *string `json:"max_qty"`
	Active      *bool   `json:"active"`
}

type alertRuleResponse struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	OrgID         string    `json:"org_id"`
	WarehouseID   string    `json:"warehouse_id"`
	WarehouseName string    `json:"warehouse_name"`
	MaterialID    string    `json:"material_id"`
	MaterialCode  string    `json:"material_code"`
	MaterialName  string    `json:"material_name"`
	MinQty        string    `json:"min_qty"`
	MaxQty        *string   `json:"max_qty"`
	Active        bool      `json:"active"`
	CreatedBy     string    `json:"created_by"`
	UpdatedBy     string    `json:"updated_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type stockAlertResponse struct {
	ID            string     `json:"id"`
	TenantID      string     `json:"tenant_id"`
	RuleID        string     `json:"rule_id"`
	WarehouseID   string     `json:"warehouse_id"`
	WarehouseName string     `json:"warehouse_name"`
	MaterialID    string     `json:"material_id"`
	MaterialCode  string     `json:"material_code"`
	MaterialName  string     `json:"material_name"`
	AlertType     string     `json:"alert_type"`
	Status        string     `json:"status"`
	AvailableQty  string     `json:"available_qty"`
	MinQty        string     `json:"min_qty"`
	MaxQty        *string    `json:"max_qty"`
	TriggeredAt   time.Time  `json:"triggered_at"`
	ResolvedAt    *time.Time `json:"resolved_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (h *OperationsHandler) saveAlertRule(c *gin.Context) {
	var request saveAlertRuleRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	warehouseID, err := parseUUID(request.WarehouseID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid warehouse_id")
		return
	}
	materialID, err := parseUUID(request.MaterialID)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid material_id")
		return
	}
	minQty, err := parseDecimal(request.MinQty)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, "ALERT_RULE_INVALID", "invalid min_qty")
		return
	}
	var maxQty *decimal.Decimal
	if request.MaxQty != nil {
		trimmed := strings.TrimSpace(*request.MaxQty)
		if trimmed != "" {
			parsed, err := decimal.NewFromString(trimmed)
			if err != nil {
				httpx.Error(c, http.StatusBadRequest, "ALERT_RULE_INVALID", "invalid max_qty")
				return
			}
			maxQty = &parsed
		}
	}
	rule, err := h.alerts.SaveRule(c.Request.Context(), domain.AlertRuleInput{
		WarehouseID: warehouseID,
		MaterialID:  materialID,
		MinQty:      minQty,
		MaxQty:      maxQty,
		Active:      request.Active,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toAlertRuleResponse(rule)
	if auditErr := recordAudit(c, h.audit, "inventory.alert_rule.save", "inventory_alert_rule", rule.ID, nil, response); auditErr != nil {
		h.log.Error("inventory alert rule audit failed", "rule_id", rule.ID, "error", auditErr)
	}
	httpx.OK(c, response)
}

func (h *OperationsHandler) listAlertRules(c *gin.Context) {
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
	var active *bool
	if raw := strings.TrimSpace(c.Query("active")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid active")
			return
		}
		active = &parsed
	}
	page, pageSize := parsePage(c)
	items, total, err := h.alerts.ListRules(c.Request.Context(), warehouseID, materialID, active, page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]alertRuleResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toAlertRuleResponse(item))
	}
	httpx.OK(c, pagedResponse[alertRuleResponse]{Items: responses, Total: total})
}

func (h *OperationsHandler) listAlerts(c *gin.Context) {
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
	items, total, err := h.alerts.ListAlerts(
		c.Request.Context(), c.Query("status"), c.Query("alert_type"), warehouseID, materialID, page, pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]stockAlertResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toStockAlertResponse(item))
	}
	httpx.OK(c, pagedResponse[stockAlertResponse]{Items: responses, Total: total})
}

func toAlertRuleResponse(item *domain.AlertRule) alertRuleResponse {
	var maxQty *string
	if item.MaxQty != nil {
		formatted := item.MaxQty.StringFixed(6)
		maxQty = &formatted
	}
	return alertRuleResponse{
		ID:            item.ID,
		TenantID:      item.TenantID,
		OrgID:         item.OrgID,
		WarehouseID:   item.WarehouseID,
		WarehouseName: item.WarehouseName,
		MaterialID:    item.MaterialID,
		MaterialCode:  item.MaterialCode,
		MaterialName:  item.MaterialName,
		MinQty:        item.MinQty.StringFixed(6),
		MaxQty:        maxQty,
		Active:        item.Active,
		CreatedBy:     item.CreatedBy,
		UpdatedBy:     item.UpdatedBy,
		CreatedAt:     item.CreatedAt,
		UpdatedAt:     item.UpdatedAt,
	}
}

func toStockAlertResponse(item *domain.StockAlert) stockAlertResponse {
	var maxQty *string
	if item.MaxQty != nil {
		formatted := item.MaxQty.StringFixed(6)
		maxQty = &formatted
	}
	return stockAlertResponse{
		ID:            item.ID,
		TenantID:      item.TenantID,
		RuleID:        item.RuleID,
		WarehouseID:   item.WarehouseID,
		WarehouseName: item.WarehouseName,
		MaterialID:    item.MaterialID,
		MaterialCode:  item.MaterialCode,
		MaterialName:  item.MaterialName,
		AlertType:     item.AlertType,
		Status:        item.Status,
		AvailableQty:  item.AvailableQty.StringFixed(6),
		MinQty:        item.MinQty.StringFixed(6),
		MaxQty:        maxQty,
		TriggeredAt:   item.TriggeredAt,
		ResolvedAt:    item.ResolvedAt,
		UpdatedAt:     item.UpdatedAt,
	}
}

// ---------- Shared helpers ----------

func (h *OperationsHandler) handleError(c *gin.Context, err error) {
	if status, code, message, ok := lottrack.MapError(err); ok {
		httpx.Error(c, status, code, message)
		return
	}
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, gldomain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrReasonRequired):
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "reason is required")
	case errors.Is(err, domain.ErrCrossOrgTransfer):
		httpx.Error(c, http.StatusBadRequest, "CROSS_ORG_TRANSFER", "cross-organization transfer is not supported")
	case errors.Is(err, domain.ErrTransferInvalid):
		httpx.Error(c, http.StatusBadRequest, "TRANSFER_INVALID", "invalid inventory transfer")
	case errors.Is(err, domain.ErrStocktakeInvalid):
		httpx.Error(c, http.StatusBadRequest, "STOCKTAKE_INVALID", "invalid stocktake")
	case errors.Is(err, domain.ErrReservationInvalid):
		httpx.Error(c, http.StatusBadRequest, "RESERVATION_INVALID", "invalid reservation")
	case errors.Is(err, domain.ErrAlertRuleInvalid):
		httpx.Error(c, http.StatusBadRequest, "ALERT_RULE_INVALID", "invalid alert rule")
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, domain.ErrInsufficientStock):
		httpx.Error(c, http.StatusConflict, "INSUFFICIENT_STOCK", "insufficient inventory")
	case errors.Is(err, stockfreeze.ErrFrozen):
		httpx.Error(c, http.StatusConflict, "WAREHOUSE_FROZEN", "warehouse is frozen for stocktake")
	case errors.Is(err, domain.ErrStocktakeInProgress):
		httpx.Error(c, http.StatusConflict, "STOCKTAKE_IN_PROGRESS", "warehouse already has a counting stocktake")
	case errors.Is(err, domain.ErrStocktakeStale):
		httpx.Error(c, http.StatusConflict, "STOCKTAKE_STALE", "stocktake snapshot no longer matches inventory")
	case errors.Is(err, domain.ErrInvalidStatus):
		httpx.Error(c, http.StatusConflict, "INVALID_STATUS", "status does not allow this operation")
	case errors.Is(err, domain.ErrReservationExists):
		httpx.Error(c, http.StatusConflict, "RESERVATION_EXISTS", "order already has an active reservation")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", "inventory operation is in conflict")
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
		h.log.Error("inventory operation request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func parseRequiredUUID(value string) (string, error) {
	parsed, err := parseUUID(value)
	if err != nil {
		return "", err
	}
	if parsed == "" {
		return "", errors.New("missing id")
	}
	return parsed, nil
}

func parseDecimal(value string) (decimal.Decimal, error) {
	return decimal.NewFromString(strings.TrimSpace(value))
}
