package inventoryhttp

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type BatchHandler struct {
	service *app.BatchService
	log     *slog.Logger
}

func RegisterBatches(group *gin.RouterGroup, service *app.BatchService, log *slog.Logger) {
	h := &BatchHandler{service: service, log: log}
	inventory := group.Group("/inventory")
	inventory.GET("/batches", authmw.RequirePermission("inventory.batch.read"), h.listBatches)
	inventory.GET("/serials", authmw.RequirePermission("inventory.batch.read"), h.listSerials)
	inventory.GET("/traceability", authmw.RequirePermission("inventory.batch.read"), h.traceability)
}

type batchBalanceResponse struct {
	BatchID        string    `json:"batch_id"`
	TenantID       string    `json:"tenant_id"`
	MaterialID     string    `json:"material_id"`
	MaterialCode   string    `json:"material_code"`
	MaterialName   string    `json:"material_name"`
	BatchNo        string    `json:"batch_no"`
	ProductionDate *string   `json:"production_date"`
	ExpiryDate     *string   `json:"expiry_date"`
	Status         string    `json:"status"`
	WarehouseID    string    `json:"warehouse_id"`
	WarehouseName  string    `json:"warehouse_name"`
	OnHand         string    `json:"on_hand"`
	Expired        bool      `json:"expired"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type serialRecordResponse struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	MaterialID    string    `json:"material_id"`
	MaterialCode  string    `json:"material_code"`
	MaterialName  string    `json:"material_name"`
	BatchID       *string   `json:"batch_id"`
	BatchNo       *string   `json:"batch_no"`
	SerialNo      string    `json:"serial_no"`
	Status        string    `json:"status"`
	WarehouseID   *string   `json:"warehouse_id"`
	WarehouseName string    `json:"warehouse_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type traceBatchResponse struct {
	BatchID        string    `json:"batch_id"`
	MaterialID     string    `json:"material_id"`
	MaterialCode   string    `json:"material_code"`
	MaterialName   string    `json:"material_name"`
	BatchNo        string    `json:"batch_no"`
	ProductionDate *string   `json:"production_date"`
	ExpiryDate     *string   `json:"expiry_date"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

type traceSerialResponse struct {
	ID            string    `json:"id"`
	MaterialID    string    `json:"material_id"`
	MaterialCode  string    `json:"material_code"`
	MaterialName  string    `json:"material_name"`
	BatchID       *string   `json:"batch_id"`
	BatchNo       *string   `json:"batch_no"`
	SerialNo      string    `json:"serial_no"`
	Status        string    `json:"status"`
	WarehouseID   *string   `json:"warehouse_id"`
	WarehouseName string    `json:"warehouse_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type traceMovementResponse struct {
	Source         string    `json:"source"`
	EventType      string    `json:"event_type"`
	Direction      string    `json:"direction"`
	WarehouseID    string    `json:"warehouse_id"`
	WarehouseName  string    `json:"warehouse_name"`
	Quantity       string    `json:"quantity"`
	BatchID        *string   `json:"batch_id"`
	BatchNo        *string   `json:"batch_no"`
	ExpiryDate     *string   `json:"expiry_date"`
	SerialNo       string    `json:"serial_no"`
	BizID          string    `json:"biz_id"`
	BizCode        string    `json:"biz_code"`
	BizDate        string    `json:"biz_date"`
	LineID         string    `json:"line_id"`
	OriginalLineID string    `json:"original_line_id"`
	OccurredAt     time.Time `json:"occurred_at"`
}

type traceabilityResponse struct {
	Batch     *traceBatchResponse     `json:"batch"`
	Serial    *traceSerialResponse    `json:"serial"`
	Movements []traceMovementResponse `json:"movements"`
}

func (h *BatchHandler) listBatches(c *gin.Context) {
	page, pageSize := parsePage(c)
	var expired *bool
	if raw := strings.TrimSpace(c.Query("expired")); raw != "" {
		switch raw {
		case "true":
			value := true
			expired = &value
		case "false":
			value := false
			expired = &value
		default:
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid expired filter")
			return
		}
	}
	var expiryBefore *time.Time
	if raw := strings.TrimSpace(c.Query("expiry_before")); raw != "" {
		parsed, err := time.Parse("2006-01-02", raw)
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid expiry_before")
			return
		}
		expiryBefore = &parsed
	}
	items, total, err := h.service.ListBatches(
		c.Request.Context(),
		c.Query("material_id"),
		c.Query("warehouse_id"),
		c.Query("keyword"),
		expired,
		expiryBefore,
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]batchBalanceResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toBatchBalanceResponse(item))
	}
	httpx.OK(c, pagedResponse[batchBalanceResponse]{Items: responses, Total: total})
}

func (h *BatchHandler) listSerials(c *gin.Context) {
	page, pageSize := parsePage(c)
	items, total, err := h.service.ListSerials(
		c.Request.Context(),
		c.Query("material_id"),
		c.Query("warehouse_id"),
		c.Query("batch_id"),
		c.Query("status"),
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]serialRecordResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toSerialRecordResponse(item))
	}
	httpx.OK(c, pagedResponse[serialRecordResponse]{Items: responses, Total: total})
}

func (h *BatchHandler) traceability(c *gin.Context) {
	trace, err := h.service.Traceability(
		c.Request.Context(),
		c.Query("batch_id"),
		c.Query("serial_no"),
		c.Query("material_id"),
	)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := traceabilityResponse{
		Movements: make([]traceMovementResponse, 0, len(trace.Movements)),
	}
	if trace.Batch != nil {
		response.Batch = &traceBatchResponse{
			BatchID:        trace.Batch.BatchID,
			MaterialID:     trace.Batch.MaterialID,
			MaterialCode:   trace.Batch.MaterialCode,
			MaterialName:   trace.Batch.MaterialName,
			BatchNo:        trace.Batch.BatchNo,
			ProductionDate: formatBatchDate(trace.Batch.ProductionDate),
			ExpiryDate:     formatBatchDate(trace.Batch.ExpiryDate),
			Status:         trace.Batch.Status,
			CreatedAt:      trace.Batch.CreatedAt,
		}
	}
	if trace.Serial != nil {
		response.Serial = &traceSerialResponse{
			ID:            trace.Serial.ID,
			MaterialID:    trace.Serial.MaterialID,
			MaterialCode:  trace.Serial.MaterialCode,
			MaterialName:  trace.Serial.MaterialName,
			BatchID:       trace.Serial.BatchID,
			BatchNo:       trace.Serial.BatchNo,
			SerialNo:      trace.Serial.SerialNo,
			Status:        trace.Serial.Status,
			WarehouseID:   trace.Serial.WarehouseID,
			WarehouseName: trace.Serial.WarehouseName,
			CreatedAt:     trace.Serial.CreatedAt,
			UpdatedAt:     trace.Serial.UpdatedAt,
		}
	}
	for _, movement := range trace.Movements {
		response.Movements = append(response.Movements, traceMovementResponse{
			Source:         movement.Source,
			EventType:      movement.EventType,
			Direction:      movement.Direction,
			WarehouseID:    movement.WarehouseID,
			WarehouseName:  movement.WarehouseName,
			Quantity:       movement.Quantity.StringFixed(6),
			BatchID:        movement.BatchID,
			BatchNo:        movement.BatchNo,
			ExpiryDate:     formatBatchDate(movement.ExpiryDate),
			SerialNo:       movement.SerialNo,
			BizID:          movement.BizID,
			BizCode:        movement.BizCode,
			BizDate:        movement.BizDate.Format("2006-01-02"),
			LineID:         movement.LineID,
			OriginalLineID: movement.OriginalLineID,
			OccurredAt:     movement.OccurredAt,
		})
	}
	httpx.OK(c, response)
}

func (h *BatchHandler) handleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	default:
		h.log.Error("inventory batch request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func formatBatchDate(value *time.Time) *string {
	if value == nil || value.IsZero() {
		return nil
	}
	formatted := value.Format("2006-01-02")
	return &formatted
}

func toBatchBalanceResponse(item *domain.BatchBalance) batchBalanceResponse {
	return batchBalanceResponse{
		BatchID:        item.BatchID,
		TenantID:       item.TenantID,
		MaterialID:     item.MaterialID,
		MaterialCode:   item.MaterialCode,
		MaterialName:   item.MaterialName,
		BatchNo:        item.BatchNo,
		ProductionDate: formatBatchDate(item.ProductionDate),
		ExpiryDate:     formatBatchDate(item.ExpiryDate),
		Status:         item.Status,
		WarehouseID:    item.WarehouseID,
		WarehouseName:  item.WarehouseName,
		OnHand:         item.OnHand.StringFixed(6),
		Expired:        item.Expired,
		CreatedAt:      item.CreatedAt,
		UpdatedAt:      item.UpdatedAt,
	}
}

func toSerialRecordResponse(item *domain.SerialRecord) serialRecordResponse {
	return serialRecordResponse{
		ID:            item.ID,
		TenantID:      item.TenantID,
		MaterialID:    item.MaterialID,
		MaterialCode:  item.MaterialCode,
		MaterialName:  item.MaterialName,
		BatchID:       item.BatchID,
		BatchNo:       item.BatchNo,
		SerialNo:      item.SerialNo,
		Status:        item.Status,
		WarehouseID:   item.WarehouseID,
		WarehouseName: item.WarehouseName,
		CreatedAt:     item.CreatedAt,
		UpdatedAt:     item.UpdatedAt,
	}
}
