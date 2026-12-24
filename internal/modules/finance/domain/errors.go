package domain

import "errors"

var (
	ErrNotFound            = errors.New("not found")
	ErrInvalidInput        = errors.New("invalid input")
	ErrConflict            = errors.New("conflict")
	ErrTypeMismatch        = errors.New("invoice and payment type mismatch")
	ErrPartnerMismatch     = errors.New("invoice and payment partner mismatch")
	ErrCurrencyMismatch    = errors.New("invoice and payment currency mismatch")
	ErrOverAllocate        = errors.New("allocation exceeds outstanding amount")
	ErrInvoicePaid         = errors.New("invoice is already paid")
	ErrPaymentAllocated    = errors.New("payment is already fully allocated")
	ErrInvoiceStatus       = errors.New("invoice status does not allow this operation")
	ErrVatInvoiceDuplicate = errors.New("VAT invoice number is already used")

	ErrPaymentNotAllocated = errors.New("payment is not allocated")
	ErrAllocationNotFound  = errors.New("payment allocation not found")
	ErrReasonRequired      = errors.New("reversal reason is required")
	ErrDuplicateInvoice    = errors.New("duplicate invoice in reversal request")

	ErrCreditNoteClosed        = errors.New("credit note is not open")
	ErrOverApply               = errors.New("credit note allocation exceeds remaining amount")
	ErrCreditNoteOverInvoice   = errors.New("credit note allocation exceeds invoice outstanding")
	ErrOverRefund              = errors.New("credit note refund exceeds remaining amount")
	ErrInsufficientInvoiceBase = errors.New("insufficient invoice base amount")
	ErrInvoiceTypeMismatch     = errors.New("credit note and invoice type mismatch")
	ErrOrgMismatch             = errors.New("organization does not match")
	ErrRefundAmountTooSmall    = errors.New("refund cash base amount rounds to zero")
	ErrCrossRateAllocation     = errors.New("cross-rate credit note allocation is not supported")
	ErrRefundApprovalPending   = errors.New("credit note already has a pending refund approval")
	ErrRefundNotPending        = errors.New("credit note refund is not pending approval")

	ErrUnallocateApprovalPending = errors.New("payment already has a pending unallocation approval")
	ErrUnallocateNotPending      = errors.New("payment unallocation request is not pending approval")
)
