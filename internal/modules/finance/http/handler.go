package financehttp

import (
	"errors"
	"hash/fnv"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/finance/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	gldomain "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/shopspring/decimal"
)

type Handler struct {
	invoices      *app.InvoiceService
	creditNotes   *app.CreditNoteService
	approvals     *approvalapp.RequestService
	payments      *app.PaymentService
	exchangeRates *app.ExchangeRateService
	audit         *systemapp.AuditService
	log           *slog.Logger

	// refundLocks serializes refund requests for the same credit note within
	// this process so concurrent no-flow refunds keep the legacy
	// CREDIT_NOTE_CLOSED behavior instead of racing on the pending index.
	refundLocks [64]sync.Mutex
	// paymentLocks serializes payment allocation changes (allocate and
	// unallocate) for the same payment within this process so concurrent
	// no-flow reversals keep their legacy conflict codes and do not observe
	// transient pending intents; cross-process races are guarded by row locks
	// and the partial unique pending index.
	paymentLocks [64]sync.Mutex
}

func Register(
	group *gin.RouterGroup,
	invoices *app.InvoiceService,
	creditNotes *app.CreditNoteService,
	approvals *approvalapp.RequestService,
	payments *app.PaymentService,
	exchangeRates *app.ExchangeRateService,
	audit *systemapp.AuditService,
	log *slog.Logger,
) {
	handler := &Handler{
		invoices: invoices, creditNotes: creditNotes, approvals: approvals,
		payments: payments, exchangeRates: exchangeRates, audit: audit, log: log,
	}
	finance := group.Group("/finance")
	finance.GET("/invoices", authmw.RequirePermission("finance.invoice.read"), handler.listInvoices)
	finance.GET("/invoices/:id", authmw.RequirePermission("finance.invoice.read"), handler.getInvoice)
	finance.POST("/invoices/:id/issue", authmw.RequirePermission("finance.invoice.write"), handler.issueInvoice)
	finance.POST("/invoices/:id/void", authmw.RequirePermission("finance.invoice.write"), handler.voidInvoice)
	finance.GET("/credit-notes", authmw.RequirePermission("finance.invoice.read"), handler.listCreditNotes)
	finance.GET("/credit-notes/:id", authmw.RequirePermission("finance.invoice.read"), handler.getCreditNote)
	finance.POST("/credit-notes/:id/allocations", authmw.RequirePermission("finance.credit_note.apply"), handler.allocateCreditNote)
	finance.GET("/credit-notes/:id/allocation-candidates", authmw.RequirePermission("finance.credit_note.apply"), handler.creditNoteAllocationCandidates)
	finance.POST("/credit-notes/:id/refunds", authmw.RequirePermission("finance.credit_note.refund"), handler.refundCreditNote)
	finance.GET("/exchange-rates", authmw.RequirePermission("finance.exchange_rate.read"), handler.listExchangeRates)
	finance.GET("/exchange-rates/latest", authmw.RequirePermission("finance.exchange_rate.read"), handler.latestExchangeRate)
	finance.POST("/exchange-rates", authmw.RequirePermission("finance.exchange_rate.write"), handler.upsertExchangeRate)
	finance.PUT("/exchange-rates/:id", authmw.RequirePermission("finance.exchange_rate.write"), handler.updateExchangeRate)
	finance.GET("/payments", authmw.RequirePermission("finance.payment.read"), handler.listPayments)
	finance.GET("/payments/:id", authmw.RequirePermission("finance.payment.read"), handler.getPayment)
	finance.POST("/payments", authmw.RequirePermission("finance.payment.write"), handler.createPayment)
	finance.POST("/payments/:id/allocate", authmw.RequirePermission("finance.payment.write"), handler.allocatePayment)
	finance.POST("/payments/:id/unallocate", authmw.RequirePermission("finance.payment.reverse"), handler.unallocatePayment)
}

type invoiceResponse struct {
	ID                 string    `json:"id"`
	Code               string    `json:"code"`
	InvoiceType        string    `json:"invoice_type"`
	SourceType         string    `json:"source_type"`
	SourceID           string    `json:"source_id"`
	SourceCode         string    `json:"source_code"`
	PartnerID          string    `json:"partner_id"`
	PartnerName        string    `json:"partner_name"`
	InvoiceDate        string    `json:"invoice_date"`
	DueDate            string    `json:"due_date"`
	Currency           string    `json:"currency"`
	ExchangeRate       string    `json:"exchange_rate"`
	Status             string    `json:"status"`
	NetAmount          string    `json:"net_amount"`
	TaxAmount          string    `json:"tax_amount"`
	TotalAmount        string    `json:"total_amount"`
	BaseNetAmount      string    `json:"base_net_amount"`
	BaseTaxAmount      string    `json:"base_tax_amount"`
	BaseTotalAmount    string    `json:"base_total_amount"`
	BasePaidAmount     string    `json:"base_paid_amount"`
	BaseRevaluedAmount string    `json:"base_revalued_amount"`
	PaidAmount         string    `json:"paid_amount"`
	OutstandingAmount  string    `json:"outstanding_amount"`
	CreditedAmount     string    `json:"credited_amount"`
	BaseCreditedAmount string    `json:"base_credited_amount"`
	VatInvoiceNo       string    `json:"vat_invoice_no"`
	VatInvoiceType     string    `json:"vat_invoice_type"`
	VatInvoiceDate     string    `json:"vat_invoice_date"`
	VatInvoiceStatus   string    `json:"vat_invoice_status"`
	BuyerTaxNo         string    `json:"buyer_tax_no"`
	SellerTaxNo        string    `json:"seller_tax_no"`
	Remark             string    `json:"remark"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type allocationResponse struct {
	ID          string    `json:"id"`
	PaymentID   string    `json:"payment_id"`
	PaymentCode string    `json:"payment_code"`
	PaymentType string    `json:"payment_type"`
	PaymentDate string    `json:"payment_date"`
	Amount      string    `json:"amount"`
	CreatedAt   time.Time `json:"created_at"`
}

type invoiceCreditNoteAllocationResponse struct {
	ID             string `json:"id"`
	CreditNoteID   string `json:"credit_note_id"`
	CreditNoteCode string `json:"credit_note_code"`
	CreditType     string `json:"credit_type"`
	NoteDate       string `json:"note_date"`
	InvoiceID      string `json:"invoice_id"`
	Amount         string `json:"amount"`
	BaseAmount     string `json:"base_amount"`
	AllocationDate string `json:"allocation_date"`
}

type invoiceDetailResponse struct {
	invoiceResponse
	Allocations                []allocationResponse                  `json:"allocations"`
	CreditNoteAllocations      []invoiceCreditNoteAllocationResponse `json:"credit_note_allocations"`
	PaymentAllocationReversals []paymentAllocationReversalResponse   `json:"payment_allocation_reversals"`
}

type creditNoteAllocationResponse struct {
	ID             string `json:"id"`
	CreditNoteID   string `json:"credit_note_id"`
	InvoiceID      string `json:"invoice_id"`
	InvoiceCode    string `json:"invoice_code"`
	InvoiceDate    string `json:"invoice_date"`
	Amount         string `json:"amount"`
	BaseAmount     string `json:"base_amount"`
	AllocationDate string `json:"allocation_date"`
}

type creditNoteRefundResponse struct {
	ID             string `json:"id"`
	Code           string `json:"code"`
	CreditNoteID   string `json:"credit_note_id"`
	RefundDate     string `json:"refund_date"`
	Status         string `json:"status"`
	Currency       string `json:"currency"`
	ExchangeRate   string `json:"exchange_rate"`
	Amount         string `json:"amount"`
	BaseAmount     string `json:"base_amount"`
	CashBaseAmount string `json:"cash_base_amount"`
	FXAdjustment   string `json:"fx_adjustment"`
	Method         string `json:"method"`
	Reference      string `json:"reference"`
	Remark         string `json:"remark"`
	VoucherCode    string `json:"voucher_code"`
}

type creditNoteSummaryResponse struct {
	ID                  string    `json:"id"`
	Code                string    `json:"code"`
	CreditType          string    `json:"credit_type"`
	SourceType          string    `json:"source_type"`
	SourceID            string    `json:"source_id"`
	SourceCode          string    `json:"source_code"`
	InvoiceID           string    `json:"invoice_id"`
	InvoiceCode         string    `json:"invoice_code"`
	PartnerID           string    `json:"partner_id"`
	PartnerName         string    `json:"partner_name"`
	NoteDate            string    `json:"note_date"`
	Currency            string    `json:"currency"`
	ExchangeRate        string    `json:"exchange_rate"`
	Amount              string    `json:"amount"`
	BaseAmount          string    `json:"base_amount"`
	AppliedAmount       string    `json:"applied_amount"`
	AppliedBaseAmount   string    `json:"applied_base_amount"`
	RefundedAmount      string    `json:"refunded_amount"`
	RefundedBaseAmount  string    `json:"refunded_base_amount"`
	RemainingAmount     string    `json:"remaining_amount"`
	RemainingBaseAmount string    `json:"remaining_base_amount"`
	Status              string    `json:"status"`
	Reason              string    `json:"reason"`
	Remark              string    `json:"remark"`
	CreatedAt           time.Time `json:"created_at"`
}

type creditNoteResponse struct {
	creditNoteSummaryResponse
	Allocations []creditNoteAllocationResponse `json:"allocations"`
	Refunds     []creditNoteRefundResponse     `json:"refunds"`
}

type creditNoteAllocationRequest struct {
	AllocationDate string `json:"allocation_date"`
	Allocations    []struct {
		InvoiceID string `json:"invoice_id"`
		Amount    string `json:"amount"`
	} `json:"allocations"`
}

type creditNoteRefundRequest struct {
	RefundDate   string `json:"refund_date"`
	Amount       string `json:"amount"`
	ExchangeRate string `json:"exchange_rate"`
	Method       string `json:"method"`
	Reference    string `json:"reference"`
	Remark       string `json:"remark"`
}

type refundPendingResponse struct {
	Status          string `json:"status"`
	CreditNoteID    string `json:"credit_note_id"`
	CreditNoteCode  string `json:"credit_note_code"`
	RefundID        string `json:"refund_id"`
	RefundCode      string `json:"refund_code"`
	Amount          string `json:"amount"`
	Currency        string `json:"currency"`
	ApprovalPending bool   `json:"approval_pending"`
}

type unallocatePendingResponse struct {
	Status          string `json:"status"`
	PaymentID       string `json:"payment_id"`
	PaymentCode     string `json:"payment_code"`
	RequestID       string `json:"request_id"`
	Amount          string `json:"amount"`
	Currency        string `json:"currency"`
	ApprovalPending bool   `json:"approval_pending"`
}

type paymentResponse struct {
	ID                  string    `json:"id"`
	Code                string    `json:"code"`
	PaymentType         string    `json:"payment_type"`
	PartnerID           string    `json:"partner_id"`
	PartnerName         string    `json:"partner_name"`
	PaymentDate         string    `json:"payment_date"`
	Currency            string    `json:"currency"`
	ExchangeRate        string    `json:"exchange_rate"`
	Amount              string    `json:"amount"`
	BaseAmount          string    `json:"base_amount"`
	AllocatedAmount     string    `json:"allocated_amount"`
	BaseAllocatedAmount string    `json:"base_allocated_amount"`
	UnallocatedAmount   string    `json:"unallocated_amount"`
	Status              string    `json:"status"`
	Method              string    `json:"method"`
	Reference           string    `json:"reference"`
	Remark              string    `json:"remark"`
	VoucherCode         string    `json:"voucher_code"`
	CreatedAt           time.Time `json:"created_at"`
}

type paymentAllocationResponse struct {
	ID                string    `json:"id"`
	PaymentID         string    `json:"payment_id"`
	InvoiceID         string    `json:"invoice_id"`
	InvoiceCode       string    `json:"invoice_code"`
	InvoiceDate       string    `json:"invoice_date"`
	Amount            string    `json:"amount"`
	BaseAmount        string    `json:"base_amount"`
	InvoiceBaseAmount string    `json:"invoice_base_amount"`
	CreatedAt         time.Time `json:"created_at"`
}

type paymentAllocationReversalResponse struct {
	ID                     string    `json:"id"`
	PaymentID              string    `json:"payment_id"`
	PaymentCode            string    `json:"payment_code"`
	PaymentDate            string    `json:"payment_date"`
	InvoiceID              string    `json:"invoice_id"`
	InvoiceCode            string    `json:"invoice_code"`
	InvoiceDate            string    `json:"invoice_date"`
	Amount                 string    `json:"amount"`
	BaseAmount             string    `json:"base_amount"`
	InvoiceBaseAmount      string    `json:"invoice_base_amount"`
	ReversalDate           string    `json:"reversal_date"`
	Reason                 string    `json:"reason"`
	FXReversalVoucherCodes []string  `json:"fx_reversal_voucher_codes"`
	CreatedBy              string    `json:"created_by"`
	CreatedAt              time.Time `json:"created_at"`
}

type paymentDetailResponse struct {
	paymentResponse
	Allocations []paymentAllocationResponse         `json:"allocations"`
	Reversals   []paymentAllocationReversalResponse `json:"reversals"`
}

type createPaymentRequest struct {
	PaymentType  string `json:"payment_type"`
	PartnerID    string `json:"partner_id"`
	PaymentDate  string `json:"payment_date"`
	Currency     string `json:"currency"`
	ExchangeRate string `json:"exchange_rate"`
	Amount       string `json:"amount"`
	Method       string `json:"method"`
	Reference    string `json:"reference"`
	Remark       string `json:"remark"`
}

type allocationRequest struct {
	InvoiceID string `json:"invoice_id"`
	Amount    string `json:"amount"`
}

type allocatePaymentRequest struct {
	Allocations []allocationRequest `json:"allocations"`
}

type unallocatePaymentRequest struct {
	InvoiceIDs []string `json:"invoice_ids"`
	// ReversalDate defaults to today in PaymentService.Unallocate when empty.
	ReversalDate string `json:"reversal_date"`
	Reason       string `json:"reason"`
}

type pagedResponse[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

type issueInvoiceRequest struct {
	VatInvoiceNo   string `json:"vat_invoice_no"`
	VatInvoiceType string `json:"vat_invoice_type"`
	VatInvoiceDate string `json:"vat_invoice_date"`
	BuyerTaxNo     string `json:"buyer_tax_no"`
	SellerTaxNo    string `json:"seller_tax_no"`
}

func (h *Handler) issueInvoice(c *gin.Context) {
	var request issueInvoiceRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid invoice payload")
		return
	}
	invoiceDate, err := time.Parse("2006-01-02", request.VatInvoiceDate)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid vat invoice date")
		return
	}
	input := domain.IssueInput{
		VatInvoiceNo:   strings.TrimSpace(request.VatInvoiceNo),
		VatInvoiceType: strings.TrimSpace(request.VatInvoiceType),
		VatInvoiceDate: invoiceDate,
		BuyerTaxNo:     strings.TrimSpace(request.BuyerTaxNo),
		SellerTaxNo:    strings.TrimSpace(request.SellerTaxNo),
	}
	if input.VatInvoiceNo == "" ||
		(input.VatInvoiceType != domain.VatInvoiceTypeSpecial && input.VatInvoiceType != domain.VatInvoiceTypeGeneral) {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid vat invoice payload")
		return
	}
	invoice, err := h.invoices.Issue(c.Request.Context(), c.Param("id"), input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toInvoiceResponse(invoice)
	h.recordAudit(c, "finance.invoice.issue", "finance_invoice", invoice.ID, response)
	httpx.OK(c, response)
}

func (h *Handler) voidInvoice(c *gin.Context) {
	invoice, err := h.invoices.Void(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toInvoiceResponse(invoice)
	h.recordAudit(c, "finance.invoice.void", "finance_invoice", invoice.ID, response)
	httpx.OK(c, response)
}

type exchangeRateRequest struct {
	CurrencyCode string `json:"currency_code"`
	RateDate     string `json:"rate_date"`
	Rate         string `json:"rate"`
}

type exchangeRateResponse struct {
	ID           string    `json:"id"`
	CurrencyCode string    `json:"currency_code"`
	RateDate     string    `json:"rate_date"`
	Rate         string    `json:"rate"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (h *Handler) listExchangeRates(c *gin.Context) {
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
	items, total, err := h.exchangeRates.List(c.Request.Context(), c.Query("currency"), startDate, endDate, page, pageSize)
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]exchangeRateResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toExchangeRateResponse(item))
	}
	httpx.OK(c, pagedResponse[exchangeRateResponse]{Items: responses, Total: total})
}

func (h *Handler) latestExchangeRate(c *gin.Context) {
	date, err := parseDate(c.Query("date"))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid date")
		return
	}
	if date.IsZero() {
		date = time.Now()
	}
	rate, err := h.exchangeRates.Latest(c.Request.Context(), c.Query("currency"), date)
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, gin.H{"currency_code": c.Query("currency"), "date": date.Format("2006-01-02"), "rate": rate.StringFixed(8)})
}

func (h *Handler) upsertExchangeRate(c *gin.Context) {
	var request exchangeRateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate payload")
		return
	}
	input, err := parseExchangeRateInput(request)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate payload")
		return
	}
	item, err := h.exchangeRates.Upsert(c.Request.Context(), input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toExchangeRateResponse(item)
	h.recordAudit(c, "finance.exchange_rate.upsert", "finance_exchange_rate", item.ID, response)
	httpx.Created(c, response)
}

func (h *Handler) updateExchangeRate(c *gin.Context) {
	var request exchangeRateRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate payload")
		return
	}
	input, err := parseExchangeRateInput(request)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate payload")
		return
	}
	item, err := h.exchangeRates.Update(c.Request.Context(), c.Param("id"), input)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toExchangeRateResponse(item)
	h.recordAudit(c, "finance.exchange_rate.update", "finance_exchange_rate", item.ID, response)
	httpx.OK(c, response)
}

func parseExchangeRateInput(request exchangeRateRequest) (domain.ExchangeRateInput, error) {
	rateDate, err := parseDate(request.RateDate)
	if err != nil || rateDate.IsZero() {
		return domain.ExchangeRateInput{}, domain.ErrInvalidInput
	}
	rate, err := decimal.NewFromString(strings.TrimSpace(request.Rate))
	if err != nil || !rate.IsPositive() {
		return domain.ExchangeRateInput{}, domain.ErrInvalidInput
	}
	return domain.ExchangeRateInput{
		CurrencyCode: request.CurrencyCode,
		RateDate:     rateDate,
		Rate:         rate,
	}, nil
}

func toExchangeRateResponse(item *domain.ExchangeRate) exchangeRateResponse {
	return exchangeRateResponse{
		ID: item.ID, CurrencyCode: item.CurrencyCode,
		RateDate: item.RateDate.Format("2006-01-02"), Rate: item.Rate.StringFixed(8),
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func (h *Handler) listInvoices(c *gin.Context) {
	page, pageSize := parsePage(c)
	items, total, err := h.invoices.List(
		c.Request.Context(),
		c.Query("invoice_type"),
		c.Query("status"),
		c.Query("vat_invoice_status"),
		c.Query("partner_id"),
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]invoiceResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toInvoiceResponse(item))
	}
	httpx.OK(c, pagedResponse[invoiceResponse]{Items: responses, Total: total})
}

func (h *Handler) getInvoice(c *gin.Context) {
	detail, err := h.invoices.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}

	allocations := make([]allocationResponse, 0, len(detail.Allocations))
	for _, item := range detail.Allocations {
		allocations = append(allocations, allocationResponse{
			ID: item.ID, PaymentID: item.PaymentID, PaymentCode: item.PaymentCode,
			PaymentType: item.PaymentType, PaymentDate: item.PaymentDate.Format("2006-01-02"),
			Amount: item.Amount.StringFixed(4), CreatedAt: item.CreatedAt,
		})
	}
	creditNoteAllocations := make([]invoiceCreditNoteAllocationResponse, 0, len(detail.CreditNoteAllocations))
	for _, item := range detail.CreditNoteAllocations {
		creditNoteAllocations = append(creditNoteAllocations, invoiceCreditNoteAllocationResponse{
			ID: item.ID, CreditNoteID: item.CreditNoteID, CreditNoteCode: item.CreditNoteCode,
			CreditType: item.CreditType, NoteDate: item.NoteDate.Format("2006-01-02"),
			InvoiceID: item.InvoiceID, Amount: item.Amount.StringFixed(4),
			BaseAmount:     item.BaseAmount.StringFixed(4),
			AllocationDate: item.AllocationDate.Format("2006-01-02"),
		})
	}
	paymentAllocationReversals := make([]paymentAllocationReversalResponse, 0, len(detail.PaymentAllocationReversals))
	for _, item := range detail.PaymentAllocationReversals {
		paymentAllocationReversals = append(paymentAllocationReversals, toPaymentAllocationReversalResponse(item))
	}
	httpx.OK(c, invoiceDetailResponse{
		invoiceResponse:            toInvoiceResponse(detail.Invoice),
		Allocations:                allocations,
		CreditNoteAllocations:      creditNoteAllocations,
		PaymentAllocationReversals: paymentAllocationReversals,
	})
}

func (h *Handler) listCreditNotes(c *gin.Context) {
	page, pageSize := parsePage(c)
	items, total, err := h.creditNotes.List(
		c.Request.Context(),
		c.Query("credit_type"),
		c.Query("status"),
		c.Query("partner_id"),
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]creditNoteSummaryResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toCreditNoteSummaryResponse(item))
	}
	httpx.OK(c, pagedResponse[creditNoteSummaryResponse]{Items: responses, Total: total})
}

func (h *Handler) getCreditNote(c *gin.Context) {
	item, err := h.creditNotes.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toCreditNoteResponse(item))
}

func (h *Handler) allocateCreditNote(c *gin.Context) {
	var request creditNoteAllocationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid credit note allocation payload")
		return
	}
	allocationDate, err := parseDate(request.AllocationDate)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid allocation date")
		return
	}
	if len(request.Allocations) == 0 {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "at least one allocation is required")
		return
	}
	allocations := make([]domain.AllocationInput, 0, len(request.Allocations))
	for _, item := range request.Allocations {
		invoiceID := strings.TrimSpace(item.InvoiceID)
		amount, err := decimal.NewFromString(strings.TrimSpace(item.Amount))
		if err != nil || invoiceID == "" || !amount.IsPositive() {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid credit note allocation payload")
			return
		}
		allocations = append(allocations, domain.AllocationInput{
			InvoiceID: invoiceID,
			Amount:    amount,
		})
	}

	note, err := h.creditNotes.Allocate(c.Request.Context(), c.Param("id"), allocationDate, allocations)
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toCreditNoteResponse(note)
	h.recordAudit(c, "finance.credit_note.allocate", "finance_credit_note", note.ID, response)
	httpx.OK(c, response)
}

func (h *Handler) creditNoteAllocationCandidates(c *gin.Context) {
	items, err := h.creditNotes.AllocationCandidates(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	responses := make([]invoiceResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toInvoiceResponse(item))
	}
	httpx.OK(c, responses)
}

func (h *Handler) refundCreditNote(c *gin.Context) {
	var request creditNoteRefundRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid credit note refund payload")
		return
	}
	if strings.TrimSpace(request.RefundDate) == "" || strings.TrimSpace(request.Method) == "" {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "refund date and method are required")
		return
	}
	refundDate, err := parseDate(request.RefundDate)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid refund date")
		return
	}
	amount, err := decimal.NewFromString(strings.TrimSpace(request.Amount))
	if err != nil || !amount.IsPositive() {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid refund amount")
		return
	}
	exchangeRate := decimal.Zero
	if strings.TrimSpace(request.ExchangeRate) != "" {
		exchangeRate, err = decimal.NewFromString(strings.TrimSpace(request.ExchangeRate))
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate")
			return
		}
		if !exchangeRate.IsPositive() {
			httpx.Error(c, http.StatusBadRequest, "INVALID_EXCHANGE_RATE", "invalid exchange rate")
			return
		}
	}

	unlock := h.lockCreditNoteRefund(c.Param("id"))
	defer unlock()

	prepared, note, err := h.creditNotes.PrepareRefund(c.Request.Context(), c.Param("id"), domain.RefundInput{
		RefundDate:   refundDate,
		Amount:       amount,
		ExchangeRate: exchangeRate,
		Method:       request.Method,
		Reference:    request.Reference,
		Remark:       request.Remark,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}

	ctx := c.Request.Context()
	actor, _ := auth.ActorFrom(ctx)
	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        prepared.OrgID,
		DocumentType: approvaldomain.DocumentCreditNoteRefund,
		DocumentID:   prepared.ID,
		DocumentCode: prepared.Code,
		RequestedBy:  actor.UserID,
		Amount:       prepared.Amount,
		BaseAmount:   prepared.BaseAmount,
		Currency:     prepared.Currency,
	})
	if err != nil {
		_ = h.creditNotes.CancelRefund(ctx, prepared.ID)
		h.handleError(c, err)
		return
	}
	if !started {
		if _, err := h.creditNotes.ExecuteRefund(ctx, prepared.ID); err != nil {
			_ = h.creditNotes.CancelRefund(ctx, prepared.ID)
			h.handleError(c, err)
			return
		}
		noteDetail, err := h.creditNotes.Get(ctx, note.ID)
		if err != nil {
			h.handleError(c, err)
			return
		}
		response := toCreditNoteResponse(noteDetail)
		h.recordAudit(c, "finance.credit_note.refund", "finance_credit_note", noteDetail.ID, response)
		httpx.OK(c, response)
		return
	}

	response := refundPendingResponse{
		Status:          domain.CreditNoteRefundStatusPendingApproval,
		CreditNoteID:    note.ID,
		CreditNoteCode:  note.Code,
		RefundID:        prepared.ID,
		RefundCode:      prepared.Code,
		Amount:          prepared.Amount.StringFixed(4),
		Currency:        prepared.Currency,
		ApprovalPending: true,
	}
	h.recordAudit(c, "finance.credit_note.refund_request", "finance_credit_note", note.ID, response)
	httpx.Accepted(c, response)
}

func (h *Handler) lockCreditNoteRefund(id string) func() {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(id))
	mu := &h.refundLocks[int(hasher.Sum32()%uint32(len(h.refundLocks)))]
	mu.Lock()
	return mu.Unlock
}

func (h *Handler) listPayments(c *gin.Context) {
	page, pageSize := parsePage(c)
	items, total, err := h.payments.List(
		c.Request.Context(),
		c.Query("payment_type"),
		c.Query("status"),
		c.Query("partner_id"),
		c.Query("keyword"),
		page,
		pageSize,
	)
	if err != nil {
		h.handleError(c, err)
		return
	}

	responses := make([]paymentResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, toPaymentResponse(item))
	}
	httpx.OK(c, pagedResponse[paymentResponse]{Items: responses, Total: total})
}

func (h *Handler) getPayment(c *gin.Context) {
	detail, err := h.payments.GetDetail(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.handleError(c, err)
		return
	}
	httpx.OK(c, toPaymentDetailResponse(detail))
}

func (h *Handler) createPayment(c *gin.Context) {
	var request createPaymentRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid payment payload")
		return
	}
	amount, err := decimal.NewFromString(strings.TrimSpace(request.Amount))
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid payment amount")
		return
	}
	paymentDate, err := parseDate(request.PaymentDate)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid payment date")
		return
	}
	exchangeRate := decimal.Zero
	if strings.TrimSpace(request.ExchangeRate) != "" {
		exchangeRate, err = decimal.NewFromString(strings.TrimSpace(request.ExchangeRate))
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid exchange rate")
			return
		}
	}

	payment, err := h.payments.Create(c.Request.Context(), app.PaymentInput{
		PaymentType:  request.PaymentType,
		PartnerID:    request.PartnerID,
		PaymentDate:  paymentDate,
		Currency:     request.Currency,
		ExchangeRate: exchangeRate,
		Amount:       amount,
		Method:       request.Method,
		Reference:    request.Reference,
		Remark:       request.Remark,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toPaymentResponse(payment)
	h.recordAudit(c, "finance.payment.create", "finance_payment", payment.ID, response)
	httpx.Created(c, response)
}

func (h *Handler) lockPayment(id string) func() {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(id))
	mu := &h.paymentLocks[int(hasher.Sum32()%uint32(len(h.paymentLocks)))]
	mu.Lock()
	return mu.Unlock
}

func (h *Handler) allocatePayment(c *gin.Context) {
	unlock := h.lockPayment(c.Param("id"))
	defer unlock()

	var request allocatePaymentRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid allocation payload")
		return
	}
	allocations := make([]domain.AllocationInput, 0, len(request.Allocations))
	for _, item := range request.Allocations {
		amount, err := decimal.NewFromString(strings.TrimSpace(item.Amount))
		if err != nil {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid allocation amount")
			return
		}
		allocations = append(allocations, domain.AllocationInput{
			InvoiceID: strings.TrimSpace(item.InvoiceID),
			Amount:    amount,
		})
	}

	payment, err := h.payments.Allocate(c.Request.Context(), c.Param("id"), app.AllocateInput{Allocations: allocations})
	if err != nil {
		h.handleError(c, err)
		return
	}
	response := toPaymentResponse(payment)
	h.recordAudit(c, "finance.payment.allocate", "finance_payment", payment.ID, response)
	httpx.OK(c, response)
}

func (h *Handler) unallocatePayment(c *gin.Context) {
	var request unallocatePaymentRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid unallocation payload")
		return
	}
	reversalDate, err := parseDate(request.ReversalDate)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid reversal date")
		return
	}
	invoiceIDs := make([]string, 0, len(request.InvoiceIDs))
	for _, item := range request.InvoiceIDs {
		invoiceID := strings.TrimSpace(item)
		if invoiceID == "" {
			httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invoice ids must not be blank")
			return
		}
		invoiceIDs = append(invoiceIDs, invoiceID)
	}
	if len(invoiceIDs) == 0 {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "at least one invoice is required")
		return
	}
	reason := strings.TrimSpace(request.Reason)
	if reason == "" {
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "reversal reason is required")
		return
	}

	unlock := h.lockPayment(c.Param("id"))
	defer unlock()

	ctx := c.Request.Context()
	intent, payment, err := h.payments.PrepareUnallocate(ctx, c.Param("id"), domain.UnallocateInput{
		InvoiceIDs:   invoiceIDs,
		ReversalDate: reversalDate,
		Reason:       reason,
	})
	if err != nil {
		h.handleError(c, err)
		return
	}

	actor, _ := auth.ActorFrom(ctx)
	started, err := h.approvals.Start(ctx, approvaldomain.StartInput{
		TenantID:     actor.TenantID,
		OrgID:        intent.OrgID,
		DocumentType: approvaldomain.DocumentPaymentUnallocate,
		DocumentID:   intent.ID,
		DocumentCode: payment.Code,
		RequestedBy:  actor.UserID,
		Amount:       intent.RequestedAmount,
		BaseAmount:   intent.RequestedBaseAmount,
		Currency:     intent.Currency,
	})
	if err != nil {
		_ = h.payments.CancelUnallocateRequest(ctx, intent.ID)
		h.handleError(c, err)
		return
	}
	if !started {
		if err := h.payments.ExecuteUnallocateRequest(ctx, intent.ID); err != nil {
			_ = h.payments.CancelUnallocateRequest(ctx, intent.ID)
			h.handleError(c, err)
			return
		}
		detail, err := h.payments.GetDetail(ctx, payment.ID)
		if err != nil {
			h.handleError(c, err)
			return
		}
		response := toPaymentDetailResponse(detail)
		h.recordAudit(c, "finance.payment.unallocate", "finance_payment", detail.Payment.ID, response)
		httpx.OK(c, response)
		return
	}

	response := unallocatePendingResponse{
		Status:          domain.PaymentUnallocationStatusPendingApproval,
		PaymentID:       payment.ID,
		PaymentCode:     payment.Code,
		RequestID:       intent.ID,
		Amount:          intent.RequestedAmount.StringFixed(4),
		Currency:        intent.Currency,
		ApprovalPending: true,
	}
	h.recordAudit(c, "finance.payment.unallocate_request", "finance_payment", payment.ID, response)
	httpx.Accepted(c, response)
}

func parseDate(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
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
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
	case errors.Is(err, domain.ErrInvalidInput):
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid input")
	case errors.Is(err, fx.ErrRateNotFound):
		httpx.Error(c, http.StatusBadRequest, "EXCHANGE_RATE_NOT_FOUND", "exchange rate not found")
	case errors.Is(err, fx.ErrInvalidRate):
		httpx.Error(c, http.StatusBadRequest, "INVALID_EXCHANGE_RATE", "invalid exchange rate")
	case errors.Is(err, domain.ErrTypeMismatch):
		httpx.Error(c, http.StatusBadRequest, "PAYMENT_TYPE_MISMATCH", "invoice and payment type mismatch")
	case errors.Is(err, domain.ErrPartnerMismatch):
		httpx.Error(c, http.StatusBadRequest, "PARTNER_MISMATCH", "invoice and payment partner mismatch")
	case errors.Is(err, domain.ErrCurrencyMismatch):
		httpx.Error(c, http.StatusBadRequest, "CURRENCY_MISMATCH", "invoice and payment currency mismatch")
	case errors.Is(err, domain.ErrInvoiceTypeMismatch):
		httpx.Error(c, http.StatusBadRequest, "INVOICE_TYPE_MISMATCH", "invoice type does not match credit note")
	case errors.Is(err, domain.ErrOrgMismatch):
		httpx.Error(c, http.StatusBadRequest, "ORG_MISMATCH", "organization does not match")
	case errors.Is(err, domain.ErrOverAllocate):
		httpx.Error(c, http.StatusBadRequest, "OVER_ALLOCATE", "allocation exceeds outstanding amount")
	case errors.Is(err, domain.ErrCreditNoteClosed):
		httpx.Error(c, http.StatusConflict, "CREDIT_NOTE_CLOSED", "credit note is not open")
	case errors.Is(err, domain.ErrCrossRateAllocation):
		httpx.Error(c, http.StatusConflict, "CROSS_RATE_ALLOCATION", "cross-rate credit note allocation is not supported")
	case errors.Is(err, domain.ErrOverApply):
		httpx.Error(c, http.StatusConflict, "OVER_APPLY", "credit note allocation exceeds remaining amount")
	case errors.Is(err, domain.ErrCreditNoteOverInvoice):
		httpx.Error(c, http.StatusConflict, "OVER_APPLY", "credit note allocation exceeds invoice outstanding amount")
	case errors.Is(err, domain.ErrOverRefund):
		httpx.Error(c, http.StatusConflict, "OVER_REFUND", "credit note refund exceeds remaining amount")
	case errors.Is(err, domain.ErrRefundApprovalPending):
		httpx.Error(c, http.StatusConflict, "REFUND_APPROVAL_PENDING", "credit note already has a pending refund approval")
	case errors.Is(err, domain.ErrRefundNotPending):
		httpx.Error(c, http.StatusConflict, "REFUND_NOT_PENDING", "credit note refund is not pending approval")
	case errors.Is(err, domain.ErrUnallocateApprovalPending):
		httpx.Error(c, http.StatusConflict, "UNALLOCATE_APPROVAL_PENDING", "payment already has a pending unallocation approval")
	case errors.Is(err, domain.ErrUnallocateNotPending):
		httpx.Error(c, http.StatusConflict, "UNALLOCATE_NOT_PENDING", "payment unallocation request is not pending approval")
	case errors.Is(err, approvaldomain.ErrPendingExists):
		httpx.Error(c, http.StatusConflict, "PENDING_APPROVAL_EXISTS", "pending approval already exists")
	case errors.Is(err, approvaldomain.ErrNoPending):
		httpx.Error(c, http.StatusConflict, "NO_PENDING_APPROVAL", "no pending approval")
	case errors.Is(err, approvaldomain.ErrNoApprover):
		httpx.Error(c, http.StatusConflict, "APPROVAL_NO_APPROVER", "no eligible approver")
	case errors.Is(err, approvaldomain.ErrInvalidFlow):
		httpx.Error(c, http.StatusBadRequest, "INVALID_APPROVAL_FLOW", "invalid approval flow")
	case errors.Is(err, domain.ErrInsufficientInvoiceBase):
		httpx.Error(c, http.StatusConflict, "INSUFFICIENT_INVOICE_BASE", "insufficient invoice base amount")
	case errors.Is(err, domain.ErrRefundAmountTooSmall):
		httpx.Error(c, http.StatusBadRequest, "REFUND_AMOUNT_TOO_SMALL", "refund cash base amount rounds to zero")
	case errors.Is(err, domain.ErrInvoicePaid):
		httpx.Error(c, http.StatusConflict, "INVOICE_PAID", "invoice is already paid")
	case errors.Is(err, domain.ErrPaymentNotAllocated):
		httpx.Error(c, http.StatusConflict, "PAYMENT_NOT_ALLOCATED", "payment is not allocated")
	case errors.Is(err, domain.ErrAllocationNotFound):
		httpx.Error(c, http.StatusConflict, "ALLOCATION_NOT_FOUND", "payment allocation not found")
	case errors.Is(err, domain.ErrReasonRequired):
		httpx.Error(c, http.StatusBadRequest, "REASON_REQUIRED", "reversal reason is required")
	case errors.Is(err, domain.ErrDuplicateInvoice):
		httpx.Error(c, http.StatusBadRequest, "DUPLICATE_INVOICE", "duplicate invoice in reversal request")
	case errors.Is(err, domain.ErrPaymentAllocated):
		httpx.Error(c, http.StatusConflict, "PAYMENT_ALLOCATED", "payment is already fully allocated")
	case errors.Is(err, domain.ErrInvoiceStatus):
		httpx.Error(c, http.StatusConflict, "INVOICE_STATUS", "invoice status does not allow this operation")
	case errors.Is(err, domain.ErrVatInvoiceDuplicate):
		httpx.Error(c, http.StatusConflict, "VAT_INVOICE_NO_DUPLICATE", "VAT invoice number is already used")
	case errors.Is(err, domain.ErrConflict):
		httpx.Error(c, http.StatusConflict, "CONFLICT", "finance record is in conflict")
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
	default:
		h.log.Error("finance request failed",
			"error", err,
			"request_id", c.GetString(httpmw.RequestIDKey),
			"path", c.Request.URL.Path,
		)
		httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, "internal server error")
	}
}

func toInvoiceResponse(item *domain.Invoice) invoiceResponse {
	vatInvoiceDate := ""
	if item.VatInvoiceDate != nil {
		vatInvoiceDate = item.VatInvoiceDate.Format("2006-01-02")
	}
	return invoiceResponse{
		ID: item.ID, Code: item.Code, InvoiceType: item.InvoiceType,
		SourceType: item.SourceType, SourceID: item.SourceID, SourceCode: item.SourceCode,
		PartnerID: item.PartnerID, PartnerName: item.PartnerName,
		InvoiceDate: item.InvoiceDate.Format("2006-01-02"), DueDate: item.DueDate.Format("2006-01-02"),
		Currency: item.Currency, ExchangeRate: item.ExchangeRate.StringFixed(8), Status: item.Status,
		NetAmount: item.NetAmount.StringFixed(4), TaxAmount: item.TaxAmount.StringFixed(4),
		TotalAmount:   item.TotalAmount.StringFixed(4),
		BaseNetAmount: item.BaseNetAmount.StringFixed(4), BaseTaxAmount: item.BaseTaxAmount.StringFixed(4),
		BaseTotalAmount: item.BaseTotalAmount.StringFixed(4), BasePaidAmount: item.BasePaidAmount.StringFixed(4),
		BaseRevaluedAmount: item.BaseRevaluedAmount.StringFixed(4),
		PaidAmount:         item.PaidAmount.StringFixed(4),
		OutstandingAmount:  item.Outstanding().StringFixed(4),
		CreditedAmount:     item.CreditedAmount.StringFixed(4),
		BaseCreditedAmount: item.BaseCreditedAmount.StringFixed(4),
		VatInvoiceNo:       item.VatInvoiceNo, VatInvoiceType: item.VatInvoiceType,
		VatInvoiceDate: vatInvoiceDate, VatInvoiceStatus: item.VatInvoiceStatus,
		BuyerTaxNo: item.BuyerTaxNo, SellerTaxNo: item.SellerTaxNo,
		Remark:    item.Remark,
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func toCreditNoteSummaryResponse(item *domain.CreditNote) creditNoteSummaryResponse {
	return creditNoteSummaryResponse{
		ID: item.ID, Code: item.Code, CreditType: item.CreditType,
		SourceType: item.SourceType, SourceID: item.SourceID, SourceCode: item.SourceCode,
		InvoiceID: item.InvoiceID, InvoiceCode: item.InvoiceCode,
		PartnerID: item.PartnerID, PartnerName: item.PartnerName,
		NoteDate: item.NoteDate.Format("2006-01-02"), Currency: item.Currency,
		ExchangeRate: item.ExchangeRate.StringFixed(8),
		Amount:       item.Amount.StringFixed(4), BaseAmount: item.BaseAmount.StringFixed(4),
		AppliedAmount:       item.AppliedAmount.StringFixed(4),
		AppliedBaseAmount:   item.AppliedBaseAmount.StringFixed(4),
		RefundedAmount:      item.RefundedAmount.StringFixed(4),
		RefundedBaseAmount:  item.RefundedBaseAmount.StringFixed(4),
		RemainingAmount:     item.RemainingAmount.StringFixed(4),
		RemainingBaseAmount: item.RemainingBaseAmount.StringFixed(4),
		Status:              item.Status, Reason: item.Reason, Remark: item.Remark,
		CreatedAt: item.CreatedAt,
	}
}

func toCreditNoteResponse(item *domain.CreditNote) creditNoteResponse {
	allocations := make([]creditNoteAllocationResponse, 0, len(item.Allocations))
	for _, allocation := range item.Allocations {
		allocations = append(allocations, creditNoteAllocationResponse{
			ID: allocation.ID, CreditNoteID: allocation.CreditNoteID,
			InvoiceID: allocation.InvoiceID, InvoiceCode: allocation.InvoiceCode,
			InvoiceDate:    allocation.InvoiceDate.Format("2006-01-02"),
			Amount:         allocation.Amount.StringFixed(4),
			BaseAmount:     allocation.BaseAmount.StringFixed(4),
			AllocationDate: allocation.AllocationDate.Format("2006-01-02"),
		})
	}
	refunds := make([]creditNoteRefundResponse, 0, len(item.Refunds))
	for _, refund := range item.Refunds {
		refunds = append(refunds, creditNoteRefundResponse{
			ID: refund.ID, Code: refund.Code, CreditNoteID: refund.CreditNoteID,
			RefundDate: refund.RefundDate.Format("2006-01-02"), Status: refund.Status,
			Currency: refund.Currency, ExchangeRate: refund.ExchangeRate.StringFixed(8),
			Amount: refund.Amount.StringFixed(4), BaseAmount: refund.BaseAmount.StringFixed(4),
			CashBaseAmount: refund.CashBaseAmount.StringFixed(4),
			FXAdjustment:   refund.FXAdjustment.StringFixed(4),
			Method:         refund.Method, Reference: refund.Reference, Remark: refund.Remark,
			VoucherCode: refund.VoucherCode,
		})
	}
	return creditNoteResponse{
		creditNoteSummaryResponse: toCreditNoteSummaryResponse(item),
		Allocations:               allocations,
		Refunds:                   refunds,
	}
}

func toPaymentResponse(item *domain.Payment) paymentResponse {
	return paymentResponse{
		ID: item.ID, Code: item.Code, PaymentType: item.PaymentType,
		PartnerID: item.PartnerID, PartnerName: item.PartnerName,
		PaymentDate: item.PaymentDate.Format("2006-01-02"), Currency: item.Currency,
		ExchangeRate: item.ExchangeRate.StringFixed(8),
		Amount:       item.Amount.StringFixed(4), BaseAmount: item.BaseAmount.StringFixed(4),
		AllocatedAmount:     item.AllocatedAmount.StringFixed(4),
		BaseAllocatedAmount: item.BaseAllocatedAmount.StringFixed(4),
		UnallocatedAmount:   item.Unallocated().StringFixed(4), Status: item.Status,
		Method: item.Method, Reference: item.Reference, Remark: item.Remark,
		VoucherCode: item.VoucherCode, CreatedAt: item.CreatedAt,
	}
}

func toPaymentDetailResponse(detail *app.PaymentDetail) paymentDetailResponse {
	allocations := make([]paymentAllocationResponse, 0, len(detail.Allocations))
	for _, item := range detail.Allocations {
		allocations = append(allocations, paymentAllocationResponse{
			ID: item.ID, PaymentID: item.PaymentID, InvoiceID: item.InvoiceID,
			InvoiceCode: item.InvoiceCode, InvoiceDate: item.InvoiceDate.Format("2006-01-02"),
			Amount: item.Amount.StringFixed(4), BaseAmount: item.BaseAmount.StringFixed(4),
			InvoiceBaseAmount: item.InvoiceBaseAmount.StringFixed(4), CreatedAt: item.CreatedAt,
		})
	}
	reversals := make([]paymentAllocationReversalResponse, 0, len(detail.Reversals))
	for _, item := range detail.Reversals {
		reversals = append(reversals, toPaymentAllocationReversalResponse(item))
	}
	return paymentDetailResponse{
		paymentResponse: toPaymentResponse(detail.Payment),
		Allocations:     allocations,
		Reversals:       reversals,
	}
}

func toPaymentAllocationReversalResponse(item *domain.PaymentAllocationReversal) paymentAllocationReversalResponse {
	codes := item.FXReversalVoucherCodes
	if codes == nil {
		codes = []string{}
	}
	return paymentAllocationReversalResponse{
		ID: item.ID, PaymentID: item.PaymentID, PaymentCode: item.PaymentCode,
		PaymentDate: item.PaymentDate.Format("2006-01-02"),
		InvoiceID:   item.InvoiceID, InvoiceCode: item.InvoiceCode,
		InvoiceDate:       item.InvoiceDate.Format("2006-01-02"),
		Amount:            item.Amount.StringFixed(4),
		BaseAmount:        item.BaseAmount.StringFixed(4),
		InvoiceBaseAmount: item.InvoiceBaseAmount.StringFixed(4),
		ReversalDate:      item.ReversalDate.Format("2006-01-02"),
		Reason:            item.Reason, FXReversalVoucherCodes: codes,
		CreatedBy: item.CreatedBy, CreatedAt: item.CreatedAt,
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
