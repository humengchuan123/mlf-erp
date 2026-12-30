package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/shopspring/decimal"
)

// OperationApprovalService replays pending purchase operation approval intents
// through the same business services used by the legacy endpoints. The
// repositories lock and mark the intent executed inside the business
// transaction.
type OperationApprovalService struct {
	intents  *approvalapp.IntentService
	receipts *ReceiptService
	returns  *ReturnService
}

func NewOperationApprovalService(
	intents *approvalapp.IntentService,
	receipts *ReceiptService,
	returns *ReturnService,
) *OperationApprovalService {
	return &OperationApprovalService{intents: intents, receipts: receipts, returns: returns}
}

// ExecuteReceipt replays a pending purchase receipt intent through the normal
// receipt transaction. It returns (nil, nil) when the intent was already
// executed, making approved execution idempotent.
func (s *OperationApprovalService) ExecuteReceipt(ctx context.Context, intentID string) (*domain.Receipt, error) {
	intent, err := s.intents.Get(ctx, intentID)
	if err != nil {
		return nil, err
	}
	if intent.DocumentType != approvaldomain.DocumentPurchaseReceipt {
		return nil, approvaldomain.ErrOperationNotPending
	}
	switch intent.Status {
	case approvaldomain.OperationIntentStatusExecuted:
		return nil, nil
	case approvaldomain.OperationIntentStatusPendingApproval:
	default:
		return nil, approvaldomain.ErrOperationNotPending
	}

	orderID, input, err := decodeReceiptApprovalPayload(intent.Payload)
	if err != nil {
		return nil, err
	}
	execCtx := approvalapp.RequesterContext(ctx, intent)
	return s.receipts.ReceiveForApproval(execCtx, orderID, input, intent.ID)
}

// ExecuteReturn replays a pending purchase return intent through the normal
// return transaction. It returns (nil, nil) when the intent was already
// executed, making approved execution idempotent.
func (s *OperationApprovalService) ExecuteReturn(ctx context.Context, intentID string) (*domain.PurchaseReturn, error) {
	intent, err := s.intents.Get(ctx, intentID)
	if err != nil {
		return nil, err
	}
	if intent.DocumentType != approvaldomain.DocumentPurchaseReturn {
		return nil, approvaldomain.ErrOperationNotPending
	}
	switch intent.Status {
	case approvaldomain.OperationIntentStatusExecuted:
		return nil, nil
	case approvaldomain.OperationIntentStatusPendingApproval:
	default:
		return nil, approvaldomain.ErrOperationNotPending
	}

	receiptID, input, err := decodePurchaseReturnApprovalPayload(intent.Payload)
	if err != nil {
		return nil, err
	}
	execCtx := approvalapp.RequesterContext(ctx, intent)
	return s.returns.CreateForApproval(execCtx, receiptID, input, intent.ID)
}

func decodeReceiptApprovalPayload(raw []byte) (string, ReceiveInput, error) {
	var payload receiptApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	if orderID == "" {
		return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", fmt.Errorf("order_id is required"))
	}
	receiptDate, err := parseApprovalPayloadDate(payload.ReceiptDate)
	if err != nil {
		return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", err)
	}
	exchangeRate := decimal.Zero
	if rawRate := strings.TrimSpace(payload.ExchangeRate); rawRate != "" {
		exchangeRate, err = decimal.NewFromString(rawRate)
		if err != nil {
			return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", err)
		}
	}
	lines := make([]ReceiveLineInput, 0, len(payload.Lines))
	for _, line := range payload.Lines {
		quantity, parseErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if parseErr != nil {
			return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", parseErr)
		}
		productionDate, parseErr := parseOptionalApprovalPayloadDate(line.ProductionDate)
		if parseErr != nil {
			return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", parseErr)
		}
		expiryDate, parseErr := parseOptionalApprovalPayloadDate(line.ExpiryDate)
		if parseErr != nil {
			return "", ReceiveInput{}, invalidApprovalPayload("purchase receipt", parseErr)
		}
		lines = append(lines, ReceiveLineInput{
			OrderLineID:    strings.TrimSpace(line.OrderLineID),
			Quantity:       quantity,
			BatchNo:        line.BatchNo,
			ProductionDate: productionDate,
			ExpiryDate:     expiryDate,
			Serials:        line.Serials,
		})
	}
	return orderID, ReceiveInput{
		ReceiptDate:  receiptDate,
		ExchangeRate: exchangeRate,
		Remark:       payload.Remark,
		Lines:        lines,
	}, nil
}

func decodePurchaseReturnApprovalPayload(raw []byte) (string, ReturnInput, error) {
	var payload purchaseReturnApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", ReturnInput{}, invalidApprovalPayload("purchase return", err)
	}
	receiptID := strings.TrimSpace(payload.ReceiptID)
	if receiptID == "" {
		return "", ReturnInput{}, invalidApprovalPayload("purchase return", fmt.Errorf("receipt_id is required"))
	}
	returnDate, err := parseApprovalPayloadDate(payload.ReturnDate)
	if err != nil {
		return "", ReturnInput{}, invalidApprovalPayload("purchase return", err)
	}
	lines := make([]domain.ReturnLineInput, 0, len(payload.Lines))
	for _, line := range payload.Lines {
		quantity, parseErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if parseErr != nil {
			return "", ReturnInput{}, invalidApprovalPayload("purchase return", parseErr)
		}
		lines = append(lines, domain.ReturnLineInput{
			ReceiptLineID: strings.TrimSpace(line.ReceiptLineID),
			Quantity:      quantity,
			Serials:       line.Serials,
		})
	}
	return receiptID, ReturnInput{
		ReturnDate: returnDate,
		Reason:     payload.Reason,
		Remark:     payload.Remark,
		Lines:      lines,
	}, nil
}

func parseApprovalPayloadDate(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("date is required")
	}
	return time.Parse("2006-01-02", value)
}

func parseOptionalApprovalPayloadDate(value string) (*time.Time, error) {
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

func invalidApprovalPayload(kind string, err error) error {
	return fmt.Errorf("invalid %s approval payload (%v): %w", kind, err, domain.ErrInvalidInput)
}
