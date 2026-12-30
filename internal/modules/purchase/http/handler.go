package purchasehttp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	gldomain "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type Handler struct {
	orders     *app.OrderService
	receipts   *app.ReceiptService
	returns    *app.ReturnService
	approvals  *approvalapp.RequestService
	intents    *approvalapp.IntentService
	operations *app.OperationApprovalService
	audit      *systemapp.AuditService
	log        *slog.Logger
}

func Register(
	group *gin.RouterGroup,
	orders *app.OrderService,
	receipts *app.ReceiptService,
	returns *app.ReturnService,
	approvals *approvalapp.RequestService,
	intents *approvalapp.IntentService,
	operations *app.OperationApprovalService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	handler := &Handler{
		orders: orders, receipts: receipts, returns: returns,
		approvals: approvals, intents: intents, operations: operations,
		audit: audit, log: log,
	}
	purchase := group.Group("/purchase")
	purchase.GET("/orders", authmw.RequirePermission("purchase.order.read"), handler.listOrders)
	purchase.POST("/orders", authmw.RequirePermission("purchase.order.write"), handler.createOrder)
	purchase.GET("/orders/:id", authmw.RequirePermission("purchase.order.read"), handler.getOrder)
	purchase.PUT("/orders/:id", authmw.RequirePermission("purchase.order.write"), handler.updateOrder)
	purchase.POST("/orders/:id/submit", authmw.RequirePermission("purchase.order.write"), handler.submitOrder)
	purchase.POST("/orders/:id/approve", authmw.RequirePermission("purchase.order.approve"), handler.approveOrder)
	purchase.POST("/orders/:id/reject", authmw.RequirePermission("purchase.order.approve"), handler.rejectOrder)
	purchase.POST("/orders/:id/cancel", authmw.RequirePermission("purchase.order.write"), handler.cancelOrder)
	purchase.POST("/orders/:id/receive", authmw.RequirePermission("purchase.order.write"), handler.receiveOrder)
	purchase.GET("/receipts", authmw.RequirePermission("purchase.receipt.read"), handler.listReceipts)
	purchase.POST("/receipts/:id/returns", authmw.RequirePermission("purchase.return.write"), handler.createReturn)
	purchase.GET("/returns", authmw.RequirePermission("purchase.return.read"), handler.listReturns)
	purchase.GET("/returns/:id", authmw.RequirePermission("purchase.return.read"), handler.getReturn)
}

type orderLineRequest struct {
	MaterialID string `json:"material_id"`
	Quantity   string `json:"quantity"`
	UnitPrice  string `json:"unit_price"`
	TaxRateID  string `json:"tax_rate_id"`
}

type orderRequest struct {
	SupplierID       string             `json:"supplier_id"`
	WarehouseID      string             `json:"warehouse_id"`
	OrderDate        string             `json:"order_date"`
	Currency         string             `json:"currency"`
	ExchangeRate     string             `json:"exchange_rate"`
	PriceIncludesTax *bool              `json:"price_includes_tax"`
	Remark           string             `json:"remark"`
	Lines            []orderLineRequest `json:"lines"`
}

type receiveLineRequest struct {
	OrderLineID    string   `json:"order_line_id"`
	Quantity       string   `json:"quantity"`
	BatchNo        string   `json:"batch_no"`
	ProductionDate string   `json:"production_date"`
	ExpiryDate     string   `json:"expiry_date"`
	Serials        []string `json:"serials"`
}

type receiveRequest struct {
	ReceiptDate  string               `json:"receipt_date"`
	ExchangeRate string               `json:"exchange_rate"`
	Remark       string               `json:"remark"`
	Lines        []receiveLineRequest `json:"lines"`
}

type returnLineRequest struct {
	ReceiptLineID string   `json:"receipt_line_id"`
	Quantity      string   `json:"quantity"`
	Serials       []string `json:"serials"`
}

type returnRequest struct {
	ReturnDate string              `json:"return_date"`
	Reason     string              `json:"reason"`
	Remark     string              `json:"remark"`
	Lines      []returnLineRequest `json:"lines"`
}

type orderLineResponse struct {
	ID              string `json:"id"`
	LineNo          int    `json:"line_no"`
	MaterialID      string `json:"material_id"`
	MaterialName    string `json:"material_name"`
	Quantity        string `json:"quantity"`
	UnitPrice       string `json:"unit_price"`
	TaxRateID       string `json:"tax_rate_id"`
	TaxRate         string `json:"tax_rate"`
	Amount          string `json:"amount"`
	TaxAmount       string `json:"tax_amount"`
	GrossAmount     string `json:"gross_amount"`
	BaseAmount      string `json:"base_amount"`
	BaseTaxAmount   string `json:"base_tax_amount"`
	BaseGrossAmount string `json:"base_gross_amount"`
	ReceivedQty     string `json:"received_qty"`
	RemainingQty    string `json:"remaining_qty"`
}

type orderResponse struct {
	ID               string              `json:"id"`
	Code             string              `json:"code"`
	SupplierID       string              `json:"supplier_id"`
	SupplierName     string              `json:"supplier_name"`
	WarehouseID      string              `json:"warehouse_id"`
	WarehouseName    string              `json:"warehouse_name"`
	OrderDate        string              `json:"order_date"`
	Currency         string              `json:"currency"`
	ExchangeRate     string              `json:"exchange_rate"`
	Status           string              `json:"status"`
	PriceIncludesTax bool                `json:"price_includes_tax"`
	NetAmount        string              `json:"net_amount"`
	TaxAmount        string              `json:"tax_amount"`
	TotalAmount      string              `json:"total_amount"`
	BaseNetAmount    string              `json:"base_net_amount"`
	BaseTaxAmount    string              `json:"base_tax_amount"`
	BaseTotalAmount  string              `json:"base_total_amount"`
	Remark           string              `json:"remark"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
	Lines            []orderLineResponse `json:"lines"`
}

type receiptLineResponse struct {
	ID              string   `json:"id"`
	OrderLineID     string   `json:"order_line_id"`
	MaterialID      string   `json:"material_id"`
	MaterialName    string   `json:"material_name"`
	Quantity        string   `json:"quantity"`
	UnitPrice       string   `json:"unit_price"`
	TaxRateID       string   `json:"tax_rate_id"`
	TaxRate         string   `json:"tax_rate"`
	Amount          string   `json:"amount"`
	TaxAmount       string   `json:"tax_amount"`
	GrossAmount     string   `json:"gross_amount"`
	BaseAmount      string   `json:"base_amount"`
	BaseTaxAmount   string   `json:"base_tax_amount"`
	BaseGrossAmount string   `json:"base_gross_amount"`
	ReturnedQty     string   `json:"returned_qty"`
	ReturnableQty   string   `json:"returnable_qty"`
	BatchID         string   `json:"batch_id"`
	BatchNo         string   `json:"batch_no"`
	ProductionDate  *string  `json:"production_date"`
	ExpiryDate      *string  `json:"expiry_date"`
	Serials         []string `json:"serials,omitempty"`
}

type receiptResponse struct {
	ID               string                `json:"id"`
	Code             string                `json:"code"`
	OrderID          string                `json:"order_id"`
	OrderCode        string                `json:"order_code"`
	SupplierName     string                `json:"supplier_name"`
	WarehouseID      string                `json:"warehouse_id"`
	WarehouseName    string                `json:"warehouse_name"`
	ReceiptDate      string                `json:"receipt_date"`
	Status           string                `json:"status"`
	PriceIncludesTax bool                  `json:"price_includes_tax"`
	ExchangeRate     string                `json:"exchange_rate"`
	NetAmount        string                `json:"net_amount"`
	TaxAmount        string                `json:"tax_amount"`
	TotalAmount      string                `json:"total_amount"`
	BaseNetAmount    string                `json:"base_net_amount"`
	BaseTaxAmount    string                `json:"base_tax_amount"`
	BaseTotalAmount  string                `json:"base_total_amount"`
	Remark           string                `json:"remark"`
	PayableID        string                `json:"payable_id"`
	PayableCode      string                `json:"payable_code"`
	PayableDueDate   string                `json:"payable_due_date"`
	VoucherCode      string                `json:"voucher_code"`
	CreatedAt        time.Time             `json:"created_at"`
	Lines            []receiptLineResponse `json:"lines"`
}

type purchaseReturnLineResponse struct {
	ID              string   `json:"id"`
	LineNo          int      `json:"line_no"`
	ReceiptLineID   string   `json:"receipt_line_id"`
	OrderLineID     string   `json:"order_line_id"`
	MaterialID      string   `json:"material_id"`
	MaterialName    string   `json:"material_name"`
	Quantity        string   `json:"quantity"`
	UnitPrice       string   `json:"unit_price"`
	TaxRateID       string   `json:"tax_rate_id"`
	TaxRate         string   `json:"tax_rate"`
	Amount          string   `json:"amount"`
	TaxAmount       string   `json:"tax_amount"`
	GrossAmount     string   `json:"gross_amount"`
	BaseAmount      string   `json:"base_amount"`
	BaseTaxAmount   string   `json:"base_tax_amount"`
	BaseGrossAmount string   `json:"base_gross_amount"`
	UnitCost        string   `json:"unit_cost"`
	CostAmount      string   `json:"cost_amount"`
	Serials         []string `json:"serials,omitempty"`
}

type purchaseReturnResponse struct {
	ID                  string                       `json:"id"`
	Code                string                       `json:"code"`
	ReceiptID           string                       `json:"receipt_id"`
	ReceiptCode         string                       `json:"receipt_code"`
	OrderID             string                       `json:"order_id"`
	OrderCode           string                       `json:"order_code"`
	SupplierID          string                       `json:"supplier_id"`
	SupplierName        string                       `json:"supplier_name"`
	WarehouseID         string                       `json:"warehouse_id"`
	WarehouseName       string                       `json:"warehouse_name"`
	ReturnDate          string                       `json:"return_date"`
	Status              string                       `json:"status"`
	Currency            string                       `json:"currency"`
	ExchangeRate        string                       `json:"exchange_rate"`
	PriceIncludesTax    bool                         `json:"price_includes_tax"`
	NetAmount           string                       `json:"net_amount"`
	TaxAmount           string                       `json:"tax_amount"`
	TotalAmount         string                       `json:"total_amount"`
	BaseNetAmount       string                       `json:"base_net_amount"`
	BaseTaxAmount       string                       `json:"base_tax_amount"`
	BaseTotalAmount     string                       `json:"base_total_amount"`
	CostAmount          string                       `json:"cost_amount"`
	InvoiceID           string                       `json:"invoice_id"`
	InvoiceCode         string                       `json:"invoice_code"`
	CreditNoteID        string                       `json:"credit_note_id"`
	CreditNoteCode      string                       `json:"credit_note_code"`
	CreditNoteAmount    string                       `json:"credit_note_amount"`
	CreditNoteApplied   string                       `json:"credit_note_applied_amount"`
	CreditNoteRemaining string                       `json:"credit_note_remaining_amount"`
	CreditNoteStatus    string                       `json:"credit_note_status"`
	VoucherCode         string                       `json:"voucher_code"`
	Reason              string                       `json:"reason"`
	Remark              string                       `json:"remark"`
	CreatedAt           time.Time                    `json:"created_at"`
	Lines               []purchaseReturnLineResponse `json:"lines"`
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

type pagedResponse[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func (h *Handler) listOrders(c *gin.Context) {
	page, pageSize := parsePage(c)
	orders, total, err := h.orders.List(c.Request.Context(), c.Query("status"), c.Query("keyword"), page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}

	items := make([]orderResponse, 0, len(orders))
	for _, order := range orders {
		items = append(items, toOrderResponse(order))
	}
	httpx.OK(c, pagedResponse[orderResponse]{Items: items, Total: total})
}

func (h *Handler) getOrder(c *gin.Context) {
	order, err := h.orders.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toOrderResponse(order))
}

func (h *Handler) createOrder(c *gin.Context) {
	input, err := parseOrderInput(c)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid order payload")
		return
	}
	order, err := h.orders.Create(c.Request.Context(), input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toOrderResponse(order)
	h.recordAudit(c, "purchase.order.create", "purchase_order", order.ID, response)
	httpx.Created(c, response)
}

func (h *Handler) updateOrder(c *gin.Context) {
	input, err := parseOrderInput(c)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid order payload")
		return
	}
	order, err := h.orders.UpdateDraft(c.Request.Context(), c.Param("id"), input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toOrderResponse(order)
	h.recordAudit(c, "purchase.order.update", "purchase_order", order.ID, response)
	httpx.OK(c, response)
}

func (h *Handler) submitOrder(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	if err := h.orders.Submit(ctx, id); err != nil {
		h.handleError(c, err)
		return
	}
	order, err := h.orders.Get(ctx, id)
	if err != nil {
		if reopenErr := h.orders.Reopen(ctx, id); reopenErr != nil {
			h.log.Error("purchase order submit compensation failed", "order_id", id, "error", reopenErr)
		}
		h.handleError(c, err)
		return
	}
	actor, _ := auth.ActorFrom(ctx)
	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        order.OrgID,
		DocumentType: approvaldomain.DocumentPurchaseOrder,
		DocumentID:   order.ID,
		DocumentCode: order.Code,
		RequestedBy:  actor.UserID,
		Amount:       order.TotalAmount,
		BaseAmount:   order.BaseTotalAmount,
		Currency:     order.Currency,
	})
	if err != nil {
		if !errors.Is(err, approvaldomain.ErrPendingExists) {
			if reopenErr := h.orders.Reopen(ctx, id); reopenErr != nil {
				h.log.Error("purchase order submit compensation failed", "order_id", id, "error", reopenErr)
			}
		}
		h.handleError(c, err)
		return
	}
	h.recordAudit(c, "purchase.order.submit", "purchase_order", id, nil)
	httpx.OK(c, gin.H{"id": id, "action": "purchase.order.submit", "approval_pending": started})
}

func (h *Handler) approveOrder(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	comment, ok := parseApprovalComment(c)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid approval payload")
		return
	}
	actor, _ := auth.ActorFrom(ctx)
	pending, err := h.approvals.Pending(ctx, approvaldomain.DocumentPurchaseOrder, id)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if pending {
		final, approveErr := h.approvals.Approve(ctx, approvaldomain.DocumentPurchaseOrder, id, approvaldomain.Actor{
			UserID:       actor.UserID,
			IsSuperAdmin: actor.IsSuperAdmin,
		}, comment)
		if approveErr != nil {
			h.handleError(c, approveErr)
			return
		}
		if !final {
			pendingRequest, pendingErr := h.approvals.PendingRequest(ctx, approvaldomain.DocumentPurchaseOrder, id)
			if pendingErr != nil {
				h.handleError(c, pendingErr)
				return
			}
			if pendingRequest == nil {
				h.handleError(c, approvaldomain.ErrNoPending)
				return
			}
			h.recordAudit(c, "purchase.order.approve", "purchase_order", id, nil)
			httpx.OK(c, gin.H{"id": id, "action": "purchase.order.approve", "status": "pending", "current_step": pendingRequest.CurrentStep, "approval_pending": true})
			return
		}
		if err := h.orders.ApproveByApproval(ctx, id); err != nil {
			h.log.Error("approval final transition failed", "order_id", id, "document_type", "purchase_order", "error", err)
			h.handleError(c, err)
			return
		}
	} else {
		if err := h.orders.Approve(ctx, id); err != nil {
			h.handleError(c, err)
			return
		}
	}
	h.recordAudit(c, "purchase.order.approve", "purchase_order", id, nil)
	httpx.OK(c, gin.H{"id": id, "action": "purchase.order.approve", "approval_pending": false})
}

func (h *Handler) rejectOrder(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	comment, ok := parseApprovalComment(c)
	if !ok {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid rejection payload")
		return
	}
	if comment == "" {
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "rejection reason is required")
		return
	}
	actor, _ := auth.ActorFrom(ctx)
	if err := h.approvals.Reject(ctx, approvaldomain.DocumentPurchaseOrder, id, approvaldomain.Actor{
		UserID:       actor.UserID,
		IsSuperAdmin: actor.IsSuperAdmin,
	}, comment); err != nil {
		h.handleError(c, err)
		return
	}
	if err := h.orders.ReopenByApproval(ctx, id); err != nil {
		h.log.Error("approval rejection transition failed", "order_id", id, "document_type", "purchase_order", "error", err)
		h.handleError(c, err)
		return
	}
	h.recordAudit(c, "purchase.order.reject", "purchase_order", id, nil)
	httpx.OK(c, gin.H{"id": id, "action": "purchase.order.reject"})
}

func (h *Handler) cancelOrder(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	actor, _ := auth.ActorFrom(ctx)
	if err := h.approvals.Cancel(ctx, approvaldomain.DocumentPurchaseOrder, id, actor.UserID, "order cancelled"); err != nil {
		h.handleError(c, err)
		return
	}
	if err := h.orders.Cancel(ctx, id); err != nil {
		h.handleError(c, err)
		return
	}
	h.recordAudit(c, "purchase.order.cancel", "purchase_order", id, nil)
	httpx.OK(c, gin.H{"id": id, "action": "purchase.order.cancel"})
}

func (h *Handler) receiveOrder(c *gin.Context) {
	var request receiveRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid receive payload")
		return
	}
	input, err := parseReceiveInput(request)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid receive payload")
		return
	}

	ctx := c.Request.Context()
	orderID := c.Param("id")
	draft, err := h.receipts.PrepareReceiptApproval(ctx, orderID, input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	matched, err := h.approvals.MatchFlow(ctx, draft.OrgID, approvaldomain.DocumentPurchaseReceipt, draft.RequestedBaseAmount)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if !matched {
		receipt, err := h.receipts.Receive(ctx, orderID, input)
		if err != nil {
			h.handleError(c, err)
			return
		}
		response := toReceiptResponse(receipt)
		h.recordAudit(c, "purchase.receipt.create", "purchase_receipt", receipt.ID, response)
		httpx.Created(c, response)
		return
	}

	actor, _ := auth.ActorFrom(ctx)
	intent, err := h.intents.Create(ctx, approvalapp.CreateIntentInput{
		TenantID:            actor.TenantID,
		RequestedBy:         actor.UserID,
		OrgID:               draft.OrgID,
		DocumentType:        approvaldomain.DocumentPurchaseReceipt,
		SourceID:            draft.SourceID,
		DocumentCode:        draft.DocumentCode,
		Currency:            draft.Currency,
		RequestedAmount:     draft.RequestedAmount,
		RequestedBaseAmount: draft.RequestedBaseAmount,
		Reason:              draft.Reason,
		Payload:             draft.Payload,
	})
	if err != nil {
		if errors.Is(err, approvaldomain.ErrOperationPending) {
			httpx.Error(c, http.StatusConflict, "PURCHASE_RECEIPT_APPROVAL_PENDING", "purchase receipt has a pending approval request")
			return
		}
		h.handleError(c, err)
		return
	}

	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        draft.OrgID,
		DocumentType: approvaldomain.DocumentPurchaseReceipt,
		DocumentID:   intent.ID,
		DocumentCode: intent.DocumentCode,
		RequestedBy:  actor.UserID,
		Amount:       intent.RequestedAmount,
		BaseAmount:   intent.RequestedBaseAmount,
		Currency:     intent.Currency,
	})
	if err != nil {
		h.cancelApprovalIntent(ctx, intent.ID)
		h.handleError(c, err)
		return
	}
	if !started {
		receipt, err := h.operations.ExecuteReceipt(ctx, intent.ID)
		if err != nil {
			h.cancelApprovalIntent(ctx, intent.ID)
			h.handleError(c, err)
			return
		}
		response := toReceiptResponse(receipt)
		h.recordAudit(c, "purchase.receipt.create", "purchase_receipt", receipt.ID, response)
		httpx.Created(c, response)
		return
	}

	response := toApprovalPendingResponse(intent)
	h.recordAudit(c, "purchase.receipt.create_request", "purchase_order", draft.SourceID, response)
	httpx.Accepted(c, response)
}

func (h *Handler) listReceipts(c *gin.Context) {
	page, pageSize := parsePage(c)
	receipts, total, err := h.receipts.List(c.Request.Context(), c.Query("order_id"), page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}

	items := make([]receiptResponse, 0, len(receipts))
	for _, receipt := range receipts {
		items = append(items, toReceiptResponse(receipt))
	}
	httpx.OK(c, pagedResponse[receiptResponse]{Items: items, Total: total})
}

func (h *Handler) createReturn(c *gin.Context) {
	var request returnRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid purchase return payload")
		return
	}
	input, err := parseReturnInput(request)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid purchase return payload")
		return
	}

	ctx := c.Request.Context()
	receiptID := c.Param("id")
	draft, err := h.returns.PrepareReturnApproval(ctx, receiptID, input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	matched, err := h.approvals.MatchFlow(ctx, draft.OrgID, approvaldomain.DocumentPurchaseReturn, draft.RequestedBaseAmount)
	if err != nil {
		h.handleError(c, err)
		return
	}
	if !matched {
		item, err := h.returns.Create(ctx, receiptID, input)
		if err != nil {
			h.handleError(c, err)
			return
		}
		response := toPurchaseReturnResponse(item)
		h.recordAudit(c, "purchase.return.create", "purchase_return", item.ID, response)
		httpx.Created(c, response)
		return
	}

	actor, _ := auth.ActorFrom(ctx)
	intent, err := h.intents.Create(ctx, approvalapp.CreateIntentInput{
		TenantID:            actor.TenantID,
		RequestedBy:         actor.UserID,
		OrgID:               draft.OrgID,
		DocumentType:        approvaldomain.DocumentPurchaseReturn,
		SourceID:            draft.SourceID,
		DocumentCode:        draft.DocumentCode,
		Currency:            draft.Currency,
		RequestedAmount:     draft.RequestedAmount,
		RequestedBaseAmount: draft.RequestedBaseAmount,
		Reason:              draft.Reason,
		Payload:             draft.Payload,
	})
	if err != nil {
		if errors.Is(err, approvaldomain.ErrOperationPending) {
			httpx.Error(c, http.StatusConflict, "PURCHASE_RETURN_APPROVAL_PENDING", "purchase return has a pending approval request")
			return
		}
		h.handleError(c, err)
		return
	}

	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        draft.OrgID,
		DocumentType: approvaldomain.DocumentPurchaseReturn,
		DocumentID:   intent.ID,
		DocumentCode: intent.DocumentCode,
		RequestedBy:  actor.UserID,
		Amount:       intent.RequestedAmount,
		BaseAmount:   intent.RequestedBaseAmount,
		Currency:     intent.Currency,
	})
	if err != nil {
		h.cancelApprovalIntent(ctx, intent.ID)
		h.handleError(c, err)
		return
	}
	if !started {
		item, err := h.operations.ExecuteReturn(ctx, intent.ID)
		if err != nil {
			h.cancelApprovalIntent(ctx, intent.ID)
			h.handleError(c, err)
			return
		}
		response := toPurchaseReturnResponse(item)
		h.recordAudit(c, "purchase.return.create", "purchase_return", item.ID, response)
		httpx.Created(c, response)
		return
	}

	response := toApprovalPendingResponse(intent)
	h.recordAudit(c, "purchase.return.create_request", "purchase_receipt", draft.SourceID, response)
	httpx.Accepted(c, response)
}

func (h *Handler) cancelApprovalIntent(ctx context.Context, intentID string) {
	if err := h.intents.Cancel(ctx, intentID); err != nil && h.log != nil {
		h.log.Error("cancel purchase approval intent failed", "intent_id", intentID, "error", err)
	}
}

func toApprovalPendingResponse(intent *approvaldomain.OperationIntent) approvalPendingResponse {
	return approvalPendingResponse{
		Status:          approvaldomain.OperationIntentStatusPendingApproval,
		DocumentType:    string(intent.DocumentType),
		DocumentCode:    intent.DocumentCode,
		SourceID:        intent.SourceID,
		RequestID:       intent.ID,
		Amount:          intent.RequestedAmount.StringFixed(4),
		BaseAmount:      intent.RequestedBaseAmount.StringFixed(4),
		Currency:        intent.Currency,
		ApprovalPending: true,
	}
}

func (h *Handler) listReturns(c *gin.Context) {
	page, pageSize := parsePage(c)
	startDate, err := parseDate(c.Query("start_date"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid start_date")
		return
	}
	endDate, err := parseDate(c.Query("end_date"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid end_date")
		return
	}
	items, total, err := h.returns.List(
		c.Request.Context(),
		c.Query("receipt_id"),
		c.Query("supplier_id"),
		c.Query("keyword"),
		startDate,
		endDate,
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]purchaseReturnResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toPurchaseReturnResponse(item))
	}
	httpx.OK(c, pagedResponse[purchaseReturnResponse]{Items: responses, Total: total})
}

func (h *Handler) getReturn(c *gin.Context) {
	item, err := h.returns.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toPurchaseReturnResponse(item))
}

func parseApprovalComment(c *gin.Context) (string, bool) {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return "", true
	}
	var request struct {
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		if errors.Is(err, io.EOF) {
			return "", true
		}
		return "", false
	}
	return strings.TrimSpace(request.Comment), true
}

func parseOrderInput(c *gin.Context) (app.OrderInput, error) {
	var request orderRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		return app.OrderInput{}, err
	}
	orderDate, err := parseDate(request.OrderDate)
	if err != nil {
		return app.OrderInput{}, err
	}
	lines := make([]app.OrderLineInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		quantity, quantityErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if quantityErr != nil {
			return app.OrderInput{}, quantityErr
		}
		unitPrice, priceErr := decimal.NewFromString(strings.TrimSpace(line.UnitPrice))
		if priceErr != nil {
			return app.OrderInput{}, priceErr
		}
		lines = append(lines, app.OrderLineInput{
			MaterialID: line.MaterialID,
			Quantity:   quantity,
			UnitPrice:  unitPrice,
			TaxRateID:  line.TaxRateID,
		})
	}
	priceIncludesTax := true
	if request.PriceIncludesTax != nil {
		priceIncludesTax = *request.PriceIncludesTax
	}
	exchangeRate, err := parseOptionalDecimal(request.ExchangeRate)
	if err != nil {
		return app.OrderInput{}, err
	}
	return app.OrderInput{
		SupplierID: request.SupplierID, WarehouseID: request.WarehouseID,
		OrderDate: orderDate, Currency: request.Currency,
		ExchangeRate: exchangeRate, PriceIncludesTax: priceIncludesTax,
		Remark: request.Remark, Lines: lines,
	}, nil
}

func parseReceiveInput(request receiveRequest) (app.ReceiveInput, error) {
	receiptDate, err := parseDate(request.ReceiptDate)
	if err != nil {
		return app.ReceiveInput{}, err
	}
	exchangeRate, err := parseOptionalDecimal(request.ExchangeRate)
	if err != nil {
		return app.ReceiveInput{}, err
	}
	lines := make([]app.ReceiveLineInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		quantity, quantityErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if quantityErr != nil {
			return app.ReceiveInput{}, quantityErr
		}
		productionDate, dateErr := parseOptionalDate(line.ProductionDate)
		if dateErr != nil {
			return app.ReceiveInput{}, dateErr
		}
		expiryDate, dateErr := parseOptionalDate(line.ExpiryDate)
		if dateErr != nil {
			return app.ReceiveInput{}, dateErr
		}
		lines = append(lines, app.ReceiveLineInput{
			OrderLineID:    line.OrderLineID,
			Quantity:       quantity,
			BatchNo:        line.BatchNo,
			ProductionDate: productionDate,
			ExpiryDate:     expiryDate,
			Serials:        line.Serials,
		})
	}
	return app.ReceiveInput{ReceiptDate: receiptDate, ExchangeRate: exchangeRate, Remark: request.Remark, Lines: lines}, nil
}

func parseReturnInput(request returnRequest) (app.ReturnInput, error) {
	returnDate, err := parseDate(request.ReturnDate)
	if err != nil {
		return app.ReturnInput{}, err
	}
	if len(request.Lines) == 0 {
		return app.ReturnInput{}, domain.ErrInvalidInput
	}
	lines := make([]domain.ReturnLineInput, 0, len(request.Lines))
	for _, line := range request.Lines {
		quantity, quantityErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if quantityErr != nil {
			return app.ReturnInput{}, quantityErr
		}
		receiptLineID := strings.TrimSpace(line.ReceiptLineID)
		if receiptLineID == "" || !quantity.IsPositive() {
			return app.ReturnInput{}, domain.ErrInvalidInput
		}
		if _, parseErr := uuid.Parse(receiptLineID); parseErr != nil {
			return app.ReturnInput{}, domain.ErrInvalidInput
		}
		lines = append(lines, domain.ReturnLineInput{
			ReceiptLineID: receiptLineID,
			Quantity:      quantity,
			Serials:       line.Serials,
		})
	}
	return app.ReturnInput{ReturnDate: returnDate, Reason: request.Reason, Remark: request.Remark, Lines: lines}, nil
}

func parseOptionalDecimal(value string) (decimal.Decimal, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return decimal.Zero, nil
	}
	return decimal.NewFromString(value)
}

func parseDate(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}

func parseOptionalDate(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func formatOptionalDate(value *time.Time) *string {
	if value == nil || value.IsZero() {
		return nil
	}
	formatted := value.Format("2006-01-02")
	return &formatted
}

func parsePage(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	return page, pageSize
}

func (h *Handler) handleError(c *gin.Context, err error) {
	if status, code, message, ok := lottrack.MapError(err); ok {
		httpx.Error(c, status, code, message)
		return
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrReceiptLineNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "receipt line not found")
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, domain.ErrOverReceive):
		httpx.Error(c, http.StatusConflict, "OVER_RECEIVE", "received quantity exceeds remaining quantity")
	case errors.Is(err, domain.ErrOverReturn):
		httpx.Error(c, http.StatusConflict, "OVER_RETURN", "return quantity exceeds remaining receipt quantity")
	case errors.Is(err, domain.ErrReceiptApprovalPending):
		httpx.Error(c, http.StatusConflict, "PURCHASE_RECEIPT_APPROVAL_PENDING", "purchase receipt has a pending approval request")
	case errors.Is(err, domain.ErrReturnApprovalPending):
		httpx.Error(c, http.StatusConflict, "PURCHASE_RETURN_APPROVAL_PENDING", "purchase return has a pending approval request")
	case errors.Is(err, domain.ErrInsufficientStock):
		httpx.Error(c, http.StatusConflict, "INSUFFICIENT_STOCK", "insufficient inventory")
	case errors.Is(err, stockfreeze.ErrFrozen):
		httpx.Error(c, http.StatusConflict, "WAREHOUSE_FROZEN", "warehouse is frozen for stocktake")
	case errors.Is(err, costperiod.ErrClosed):
		httpx.Error(c, http.StatusConflict, "COST_PERIOD_CLOSED", "inventory cost period is closed")
	case errors.Is(err, domain.ErrCostValuationNegative):
		httpx.Error(c, http.StatusConflict, "COST_VALUATION_NEGATIVE", "cost adjustment required before this return")
	case errors.Is(err, domain.ErrCostVarianceResidual):
		httpx.Error(c, http.StatusConflict, "COST_VARIANCE_RESIDUAL", "cost adjustment required before full return")
	case errors.Is(err, domain.ErrInvalidStatus):
		httpx.Error(c, http.StatusConflict, "INVALID_STATUS", "order status does not allow this operation")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", "order or receipt is in conflict")
	case errors.Is(err, gldomain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "GL_CONFLICT", "general ledger posting is in conflict")
	case errors.Is(err, gldomain.ErrPeriodClosed):
		httpx.Error(c, http.StatusConflict, "PERIOD_CLOSED", "accounting period is closed")
	case errors.Is(err, gldomain.ErrAccountNotLeaf):
		httpx.Error(c, http.StatusBadRequest, "ACCOUNT_NOT_LEAF", "account must be a leaf")
	case errors.Is(err, gldomain.ErrAccountDisabled):
		httpx.Error(c, http.StatusBadRequest, "ACCOUNT_DISABLED", "account is disabled")
	case errors.Is(err, gldomain.ErrUnbalanced):
		httpx.Error(c, http.StatusBadRequest, "UNBALANCED", "automatic voucher is not balanced")
	case errors.Is(err, gldomain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "general ledger posting is not configured")
	case errors.Is(err, fx.ErrRateNotFound):
		httpx.Error(c, http.StatusBadRequest, "EXCHANGE_RATE_NOT_FOUND", "exchange rate not found")
	case errors.Is(err, fx.ErrInvalidRate):
		httpx.Error(c, http.StatusBadRequest, "INVALID_EXCHANGE_RATE", "invalid exchange rate")
	case errors.Is(err, approvaldomain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, approvaldomain.ErrInvalidFlow):
		httpx.Error(c, http.StatusBadRequest, "INVALID_APPROVAL_FLOW", "invalid approval flow")
	case errors.Is(err, approvaldomain.ErrFlowInUse):
		httpx.Error(c, http.StatusConflict, "FLOW_IN_USE", "approval flow has approval requests")
	case errors.Is(err, approvaldomain.ErrPendingExists):
		httpx.Error(c, http.StatusConflict, "PENDING_APPROVAL_EXISTS", "pending approval already exists")
	case errors.Is(err, approvaldomain.ErrOperationPending):
		httpx.Error(c, http.StatusConflict, "PENDING_APPROVAL_EXISTS", "pending approval already exists")
	case errors.Is(err, approvaldomain.ErrOperationNotPending):
		httpx.Error(c, http.StatusConflict, "INVALID_STATUS", "operation approval is not pending")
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
	case errors.Is(err, approvaldomain.ErrInvalidStatus):
		httpx.Error(c, http.StatusConflict, "INVALID_STATUS", "invalid approval status")
	default:
		h.log.Error("purchase request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func toOrderResponse(order *domain.Order) orderResponse {
	lines := make([]orderLineResponse, 0, len(order.Lines))
	for _, line := range order.Lines {
		lines = append(lines, orderLineResponse{
			ID: line.ID, LineNo: line.LineNo, MaterialID: line.MaterialID, MaterialName: line.MaterialName,
			Quantity: line.Quantity.String(), UnitPrice: line.UnitPrice.String(),
			TaxRateID: line.TaxRateID, TaxRate: line.TaxRate.String(),
			Amount: line.Amount.StringFixed(4), TaxAmount: line.TaxAmount.StringFixed(4),
			GrossAmount: line.GrossAmount.StringFixed(4),
			BaseAmount:  line.BaseAmount.StringFixed(4), BaseTaxAmount: line.BaseTaxAmount.StringFixed(4),
			BaseGrossAmount: line.BaseGrossAmount.StringFixed(4), ReceivedQty: line.ReceivedQty.String(),
			RemainingQty: line.Remaining().String(),
		})
	}
	return orderResponse{
		ID: order.ID, Code: order.Code, SupplierID: order.SupplierID, SupplierName: order.SupplierName,
		WarehouseID: order.WarehouseID, WarehouseName: order.WarehouseName,
		OrderDate: order.OrderDate.Format("2006-01-02"), Currency: order.Currency,
		ExchangeRate: order.ExchangeRate.StringFixed(8),
		Status:       string(order.Status), PriceIncludesTax: order.PriceIncludesTax,
		NetAmount: order.NetAmount.StringFixed(4), TaxAmount: order.TaxAmount.StringFixed(4),
		TotalAmount:   order.TotalAmount.StringFixed(4),
		BaseNetAmount: order.BaseNetAmount.StringFixed(4), BaseTaxAmount: order.BaseTaxAmount.StringFixed(4),
		BaseTotalAmount: order.BaseTotalAmount.StringFixed(4),
		Remark:          order.Remark, CreatedAt: order.CreatedAt, UpdatedAt: order.UpdatedAt, Lines: lines,
	}
}

func toReceiptResponse(receipt *domain.Receipt) receiptResponse {
	lines := make([]receiptLineResponse, 0, len(receipt.Lines))
	for _, line := range receipt.Lines {
		lines = append(lines, receiptLineResponse{
			ID:          line.ID,
			OrderLineID: line.OrderLineID, MaterialID: line.MaterialID, MaterialName: line.MaterialName,
			Quantity: line.Quantity.String(), UnitPrice: line.UnitPrice.String(),
			TaxRateID: line.TaxRateID, TaxRate: line.TaxRate.String(),
			Amount: line.Amount.StringFixed(4), TaxAmount: line.TaxAmount.StringFixed(4),
			GrossAmount: line.GrossAmount.StringFixed(4),
			BaseAmount:  line.BaseAmount.StringFixed(4), BaseTaxAmount: line.BaseTaxAmount.StringFixed(4),
			BaseGrossAmount: line.BaseGrossAmount.StringFixed(4),
			ReturnedQty:     line.ReturnedQty.String(),
			ReturnableQty:   line.Quantity.Sub(line.ReturnedQty).String(),
			BatchID:         line.BatchID,
			BatchNo:         line.BatchNo,
			ProductionDate:  formatOptionalDate(line.ProductionDate),
			ExpiryDate:      formatOptionalDate(line.ExpiryDate),
			Serials:         line.Serials,
		})
	}
	payableDueDate := ""
	if !receipt.PayableDueDate.IsZero() {
		payableDueDate = receipt.PayableDueDate.Format("2006-01-02")
	}
	return receiptResponse{
		ID: receipt.ID, Code: receipt.Code, OrderID: receipt.OrderID, OrderCode: receipt.OrderCode,
		SupplierName: receipt.SupplierName, WarehouseID: receipt.WarehouseID, WarehouseName: receipt.WarehouseName,
		ReceiptDate: receipt.ReceiptDate.Format("2006-01-02"), Status: receipt.Status,
		PriceIncludesTax: receipt.PriceIncludesTax, ExchangeRate: receipt.ExchangeRate.StringFixed(8),
		NetAmount: receipt.NetAmount.StringFixed(4), TaxAmount: receipt.TaxAmount.StringFixed(4),
		TotalAmount:   receipt.TotalAmount().StringFixed(4),
		BaseNetAmount: receipt.BaseNetAmount.StringFixed(4), BaseTaxAmount: receipt.BaseTaxAmount.StringFixed(4),
		BaseTotalAmount: receipt.BaseTotalAmount.StringFixed(4), Remark: receipt.Remark,
		PayableID: receipt.PayableID, PayableCode: receipt.PayableCode, PayableDueDate: payableDueDate, VoucherCode: receipt.VoucherCode,
		CreatedAt: receipt.CreatedAt, Lines: lines,
	}
}

func toPurchaseReturnResponse(item *domain.PurchaseReturn) purchaseReturnResponse {
	lines := make([]purchaseReturnLineResponse, 0, len(item.Lines))
	for _, line := range item.Lines {
		lines = append(lines, purchaseReturnLineResponse{
			ID: line.ID, LineNo: line.LineNo,
			ReceiptLineID: line.ReceiptLineID, OrderLineID: line.OrderLineID,
			MaterialID: line.MaterialID, MaterialName: line.MaterialName,
			Quantity: line.Quantity.String(), UnitPrice: line.UnitPrice.String(),
			TaxRateID: line.TaxRateID, TaxRate: line.TaxRate.String(),
			Amount: line.Amount.StringFixed(4), TaxAmount: line.TaxAmount.StringFixed(4),
			GrossAmount: line.GrossAmount.StringFixed(4),
			BaseAmount:  line.BaseAmount.StringFixed(4), BaseTaxAmount: line.BaseTaxAmount.StringFixed(4),
			BaseGrossAmount: line.BaseGrossAmount.StringFixed(4),
			UnitCost:        line.UnitCost.String(), CostAmount: line.CostAmount.StringFixed(4),
			Serials: line.Serials,
		})
	}
	return purchaseReturnResponse{
		ID: item.ID, Code: item.Code,
		ReceiptID: item.ReceiptID, ReceiptCode: item.ReceiptCode,
		OrderID: item.OrderID, OrderCode: item.OrderCode,
		SupplierID: item.SupplierID, SupplierName: item.SupplierName,
		WarehouseID: item.WarehouseID, WarehouseName: item.WarehouseName,
		ReturnDate: item.ReturnDate.Format("2006-01-02"), Status: item.Status,
		Currency: item.Currency, ExchangeRate: item.ExchangeRate.StringFixed(8),
		PriceIncludesTax: item.PriceIncludesTax,
		NetAmount:        item.NetAmount.StringFixed(4), TaxAmount: item.TaxAmount.StringFixed(4),
		TotalAmount:     item.TotalAmount.StringFixed(4),
		BaseNetAmount:   item.BaseNetAmount.StringFixed(4),
		BaseTaxAmount:   item.BaseTaxAmount.StringFixed(4),
		BaseTotalAmount: item.BaseTotalAmount.StringFixed(4),
		CostAmount:      item.CostAmount.StringFixed(4),
		InvoiceID:       item.InvoiceID, InvoiceCode: item.InvoiceCode,
		CreditNoteID: item.CreditNoteID, CreditNoteCode: item.CreditNoteCode,
		CreditNoteAmount:    item.CreditNoteAmount.StringFixed(4),
		CreditNoteApplied:   item.CreditNoteApplied.StringFixed(4),
		CreditNoteRemaining: item.CreditNoteRemaining.StringFixed(4),
		CreditNoteStatus:    item.CreditNoteStatus,
		VoucherCode:         item.VoucherCode, Reason: item.Reason, Remark: item.Remark,
		CreatedAt: item.CreatedAt, Lines: lines,
	}
}

func (h *Handler) recordAudit(c *gin.Context, action, resourceType, resourceID string, after any) {
	if h.audit == nil {
		return
	}
	_ = h.audit.Record(c.Request.Context(), systemapp.AuditInput{
		Action: action, ResourceType: resourceType, ResourceID: resourceID,
		RequestID: c.GetString(httpmw.RequestIDKey), IP: c.ClientIP(), UserAgent: c.Request.UserAgent(),
		After: after,
	})
}
