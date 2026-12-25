package domain

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

const (
	OperationIntentStatusPendingApproval = "pending_approval"
	OperationIntentStatusExecuted        = "executed"
	OperationIntentStatusRejected        = "rejected"
	OperationIntentStatusCancelled       = "cancelled"
)

var (
	ErrOperationPending    = errors.New("pending operation approval already exists")
	ErrOperationNotPending = errors.New("operation approval is not pending")
)

// OperationIntent captures the normalized parameters of a business operation
// that requires approval before it may be executed. ID is the approval
// request's document_id.
type OperationIntent struct {
	ID                  string
	TenantID            string
	OrgID               string
	DocumentType        DocumentType
	SourceID            string
	DocumentCode        string
	Currency            string
	RequestedAmount     decimal.Decimal
	RequestedBaseAmount decimal.Decimal
	Reason              string
	Payload             []byte
	Status              string
	CreatedBy           string
	CreatedAt           time.Time
	ExecutedAt          *time.Time
	ExecutedBy          string
}
