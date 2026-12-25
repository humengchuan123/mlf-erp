package domain

import "errors"

var (
	ErrNotFound               = errors.New("not found")
	ErrConflict               = errors.New("conflict")
	ErrInvalidInput           = errors.New("invalid input")
	ErrInvalidStatus          = errors.New("invalid order status")
	ErrOverReceive            = errors.New("received quantity exceeds remaining quantity")
	ErrOverReturn             = errors.New("return quantity exceeds remaining receipt quantity")
	ErrInsufficientStock      = errors.New("insufficient inventory")
	ErrReceiptLineNotFound    = errors.New("receipt line not found")
	ErrCostValuationNegative  = errors.New("cost valuation would become negative")
	ErrCostVarianceResidual   = errors.New("cost residual requires adjustment before full return")
	ErrReceiptApprovalPending = errors.New("purchase receipt has a pending approval request")
	ErrReturnApprovalPending  = errors.New("purchase return has a pending approval request")
)
