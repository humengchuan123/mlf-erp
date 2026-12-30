package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/shopspring/decimal"
)

// OperationApprovalService executes sales shipment and sales return operation
// approval intents by replaying their normalized payloads through the normal
// business services with the requester's identity and full data scope.
type OperationApprovalService struct {
	intents   *approvalapp.IntentService
	shipments *ShipmentService
	returns   *ReturnService
}

func NewOperationApprovalService(intents *approvalapp.IntentService, shipments *ShipmentService, returns *ReturnService) *OperationApprovalService {
	return &OperationApprovalService{intents: intents, shipments: shipments, returns: returns}
}

type shipmentApprovalPayload struct {
	OrderID      string                        `json:"order_id"`
	ShipmentDate string                        `json:"shipment_date"`
	ExchangeRate string                        `json:"exchange_rate,omitempty"`
	Remark       string                        `json:"remark"`
	Lines        []shipmentApprovalLinePayload `json:"lines"`
}

type shipmentApprovalLinePayload struct {
	OrderLineID string   `json:"order_line_id"`
	Quantity    string   `json:"quantity"`
	Serials     []string `json:"serials,omitempty"`
}

type returnApprovalPayload struct {
	ShipmentID string                      `json:"shipment_id"`
	ReturnDate string                      `json:"return_date"`
	Reason     string                      `json:"reason"`
	Remark     string                      `json:"remark"`
	Lines      []returnApprovalLinePayload `json:"lines"`
}

type returnApprovalLinePayload struct {
	ShipmentLineID string   `json:"shipment_line_id"`
	Quantity       string   `json:"quantity"`
	Serials        []string `json:"serials,omitempty"`
}

// ExecuteShipment replays a pending sales shipment intent through the normal
// shipment transaction. It returns (nil, nil) when the intent was already
// executed, making approved execution idempotent.
func (s *OperationApprovalService) ExecuteShipment(ctx context.Context, intentID string) (*domain.Shipment, error) {
	intent, err := s.intents.Get(ctx, intentID)
	if err != nil {
		return nil, err
	}
	if intent.DocumentType != approvaldomain.DocumentSalesShipment {
		return nil, approvaldomain.ErrOperationNotPending
	}
	switch intent.Status {
	case approvaldomain.OperationIntentStatusExecuted:
		return nil, nil
	case approvaldomain.OperationIntentStatusPendingApproval:
	default:
		return nil, approvaldomain.ErrOperationNotPending
	}

	orderID, input, err := decodeShipmentApprovalPayload(intent.Payload)
	if err != nil {
		return nil, err
	}
	execCtx := approvalapp.RequesterContext(ctx, intent)
	return s.shipments.ShipForApproval(execCtx, orderID, input, intent.ID)
}

// ExecuteReturn replays a pending sales return intent through the normal
// return transaction. It returns (nil, nil) when the intent was already
// executed, making approved execution idempotent.
func (s *OperationApprovalService) ExecuteReturn(ctx context.Context, intentID string) (*domain.SalesReturn, error) {
	intent, err := s.intents.Get(ctx, intentID)
	if err != nil {
		return nil, err
	}
	if intent.DocumentType != approvaldomain.DocumentSalesReturn {
		return nil, approvaldomain.ErrOperationNotPending
	}
	switch intent.Status {
	case approvaldomain.OperationIntentStatusExecuted:
		return nil, nil
	case approvaldomain.OperationIntentStatusPendingApproval:
	default:
		return nil, approvaldomain.ErrOperationNotPending
	}

	shipmentID, input, err := decodeReturnApprovalPayload(intent.Payload)
	if err != nil {
		return nil, err
	}
	execCtx := approvalapp.RequesterContext(ctx, intent)
	return s.returns.CreateForApproval(execCtx, shipmentID, input, intent.ID)
}

func decodeShipmentApprovalPayload(raw []byte) (string, ShipInput, error) {
	var payload shipmentApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", ShipInput{}, invalidApprovalPayload("shipment", err)
	}
	orderID := strings.TrimSpace(payload.OrderID)
	if orderID == "" {
		return "", ShipInput{}, invalidApprovalPayload("shipment", fmt.Errorf("order_id is required"))
	}
	shipmentDate, err := parseApprovalPayloadDate(payload.ShipmentDate)
	if err != nil {
		return "", ShipInput{}, invalidApprovalPayload("shipment", err)
	}
	exchangeRate := decimal.Zero
	if rawRate := strings.TrimSpace(payload.ExchangeRate); rawRate != "" {
		exchangeRate, err = decimal.NewFromString(rawRate)
		if err != nil {
			return "", ShipInput{}, invalidApprovalPayload("shipment", err)
		}
	}
	lines := make([]ShipLineInput, 0, len(payload.Lines))
	for _, line := range payload.Lines {
		quantity, parseErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if parseErr != nil {
			return "", ShipInput{}, invalidApprovalPayload("shipment", parseErr)
		}
		lines = append(lines, ShipLineInput{
			OrderLineID: line.OrderLineID,
			Quantity:    quantity,
			Serials:     line.Serials,
		})
	}
	return orderID, ShipInput{
		ShipmentDate: shipmentDate,
		ExchangeRate: exchangeRate,
		Remark:       payload.Remark,
		Lines:        lines,
	}, nil
}

func decodeReturnApprovalPayload(raw []byte) (string, ReturnInput, error) {
	var payload returnApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", ReturnInput{}, invalidApprovalPayload("return", err)
	}
	shipmentID := strings.TrimSpace(payload.ShipmentID)
	if shipmentID == "" {
		return "", ReturnInput{}, invalidApprovalPayload("return", fmt.Errorf("shipment_id is required"))
	}
	returnDate, err := parseApprovalPayloadDate(payload.ReturnDate)
	if err != nil {
		return "", ReturnInput{}, invalidApprovalPayload("return", err)
	}
	lines := make([]domain.ReturnLineInput, 0, len(payload.Lines))
	for _, line := range payload.Lines {
		quantity, parseErr := decimal.NewFromString(strings.TrimSpace(line.Quantity))
		if parseErr != nil {
			return "", ReturnInput{}, invalidApprovalPayload("return", parseErr)
		}
		lines = append(lines, domain.ReturnLineInput{
			ShipmentLineID: line.ShipmentLineID,
			Quantity:       quantity,
			Serials:        line.Serials,
		})
	}
	return shipmentID, ReturnInput{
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

func invalidApprovalPayload(kind string, err error) error {
	return fmt.Errorf("invalid %s approval payload (%v): %w", kind, err, domain.ErrInvalidInput)
}
