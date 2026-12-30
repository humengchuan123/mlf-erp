package app

import (
	"context"
	"testing"
	"time"

	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

const (
	testTenantID           = "tenant-1"
	testOrgID              = "org-1"
	testShipmentID         = "11111111-1111-4111-8111-111111111111"
	testShipmentLineID1    = "shipment-line-1"
	testShipmentLineID2    = "shipment-line-2"
	testShipmentIntentID   = "22222222-2222-4222-8222-222222222222"
	testReturnIntentID     = "33333333-3333-4333-8333-333333333333"
	testApproverID         = "approver-9"
	testRequesterID        = "requester-1"
	testShipmentDateString = "2026-12-20"
)

func salesTestContext(userID, dataScope string) context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: testTenantID, OrgID: testOrgID})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    userID,
		TenantID:  testTenantID,
		OrgID:     testOrgID,
		DataScope: dataScope,
	})
}

func salesTestDate() time.Time {
	return time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC)
}

func salesDec(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

type stubOrderRepo struct {
	order  *domain.Order
	getErr error

	getCalls      int
	lastGetFilter scope.Filter
	lastGetTenant string
	lastGetID     string

	shipErr        error
	shipCalls      int
	lastShipment   *domain.Shipment
	lastShipFilter scope.Filter

	cancelErr    error
	cancelCalls  int
	lastCancelID string
	lastCancelBy string
}

func (r *stubOrderRepo) Create(context.Context, *domain.Order) error {
	return nil
}

func (r *stubOrderRepo) UpdateDraft(context.Context, scope.Filter, *domain.Order) error {
	return nil
}

func (r *stubOrderRepo) Get(_ context.Context, filter scope.Filter, tenantID, id string) (*domain.Order, error) {
	r.getCalls++
	r.lastGetFilter = filter
	r.lastGetTenant = tenantID
	r.lastGetID = id
	if r.getErr != nil {
		return nil, r.getErr
	}
	if r.order == nil {
		return nil, domain.ErrNotFound
	}
	return r.order, nil
}

func (r *stubOrderRepo) List(context.Context, scope.Filter, string, string, string, int, int) ([]*domain.Order, int, error) {
	return nil, 0, nil
}

func (r *stubOrderRepo) UpdateStatus(context.Context, scope.Filter, string, string, domain.Status, domain.Status, string) (bool, error) {
	return false, nil
}

func (r *stubOrderRepo) CancelOrder(_ context.Context, _ scope.Filter, _, userID, id string) error {
	r.cancelCalls++
	r.lastCancelID = id
	r.lastCancelBy = userID
	return r.cancelErr
}

func (r *stubOrderRepo) Ship(_ context.Context, filter scope.Filter, shipment *domain.Shipment) error {
	r.shipCalls++
	r.lastShipFilter = filter
	r.lastShipment = shipment
	if r.shipErr != nil {
		return r.shipErr
	}
	return nil
}

func (r *stubOrderRepo) ListShipments(context.Context, scope.Filter, string, string, int, int) ([]*domain.Shipment, int, error) {
	return nil, 0, nil
}

type stubReturnRepo struct {
	source     *domain.ReturnSource
	prepareErr error

	prepareCalls          int
	lastPrepareFilter     scope.Filter
	lastPrepareTenant     string
	lastPrepareShipmentID string

	createErr        error
	createdReturn    *domain.SalesReturn
	createCalls      int
	lastCreateFilter scope.Filter
	lastCreateTenant string
	lastCreateUserID string
	lastCreateParams domain.ReturnCreateParams
}

func (r *stubReturnRepo) Create(_ context.Context, filter scope.Filter, tenantID, userID string, params domain.ReturnCreateParams) (*domain.SalesReturn, error) {
	r.createCalls++
	r.lastCreateFilter = filter
	r.lastCreateTenant = tenantID
	r.lastCreateUserID = userID
	r.lastCreateParams = params
	if r.createErr != nil {
		return nil, r.createErr
	}
	if r.createdReturn != nil {
		return r.createdReturn, nil
	}
	return &domain.SalesReturn{
		ID:         "return-1",
		Code:       params.ReturnCode,
		ShipmentID: params.ShipmentID,
		ReturnDate: params.ReturnDate,
		Reason:     params.Reason,
		Remark:     params.Remark,
	}, nil
}

func (r *stubReturnRepo) Prepare(_ context.Context, filter scope.Filter, tenantID, shipmentID string) (*domain.ReturnSource, error) {
	r.prepareCalls++
	r.lastPrepareFilter = filter
	r.lastPrepareTenant = tenantID
	r.lastPrepareShipmentID = shipmentID
	if r.prepareErr != nil {
		return nil, r.prepareErr
	}
	if r.source == nil {
		return nil, domain.ErrNotFound
	}
	return r.source, nil
}

func (r *stubReturnRepo) List(context.Context, scope.Filter, string, string, string, string, time.Time, time.Time, int, int) ([]*domain.SalesReturn, int, error) {
	return nil, 0, nil
}

func (r *stubReturnRepo) Get(context.Context, scope.Filter, string, string) (*domain.SalesReturn, error) {
	return nil, domain.ErrNotFound
}

type stubCodes struct {
	calls   []string
	nextErr error
	values  map[string]string
}

func (g *stubCodes) Next(_ context.Context, _, entity string) (string, error) {
	g.calls = append(g.calls, entity)
	if g.nextErr != nil {
		return "", g.nextErr
	}
	if value, ok := g.values[entity]; ok {
		return value, nil
	}
	return "CODE-" + entity, nil
}

type stubRates struct {
	rate decimal.Decimal
	err  error

	calls        int
	lastTenant   string
	lastCurrency string
	lastDate     time.Time
}

func (r *stubRates) Latest(_ context.Context, tenantID, currency string, date time.Time) (decimal.Decimal, error) {
	r.calls++
	r.lastTenant = tenantID
	r.lastCurrency = currency
	r.lastDate = date
	if r.err != nil {
		return decimal.Zero, r.err
	}
	if !r.rate.IsPositive() {
		return decimal.Zero, fx.ErrRateNotFound
	}
	return r.rate, nil
}

type stubIntentRepo struct {
	intents map[string]*approvaldomain.OperationIntent
	getErr  error

	getCalls      int
	lastGetTenant string
	lastGetID     string
}

func newStubIntentRepo() *stubIntentRepo {
	return &stubIntentRepo{intents: make(map[string]*approvaldomain.OperationIntent)}
}

func stubIntentKey(tenantID, id string) string {
	return tenantID + "/" + id
}

func (r *stubIntentRepo) CreateOperationIntent(_ context.Context, intent *approvaldomain.OperationIntent) error {
	r.intents[stubIntentKey(intent.TenantID, intent.ID)] = intent
	return nil
}

func (r *stubIntentRepo) GetOperationIntent(_ context.Context, tenantID, id string) (*approvaldomain.OperationIntent, error) {
	r.getCalls++
	r.lastGetTenant = tenantID
	r.lastGetID = id
	if r.getErr != nil {
		return nil, r.getErr
	}
	intent, ok := r.intents[stubIntentKey(tenantID, id)]
	if !ok {
		return nil, approvaldomain.ErrNotFound
	}
	copied := *intent
	copied.Payload = append([]byte(nil), intent.Payload...)
	return &copied, nil
}

func (r *stubIntentRepo) MarkOperationIntentStatus(context.Context, string, string, string, string) error {
	return nil
}

func (r *stubIntentRepo) HasPendingOperationIntent(context.Context, string, approvaldomain.DocumentType, string, string) (bool, error) {
	return false, nil
}

func testOrder() *domain.Order {
	return &domain.Order{
		ID:               "order-1",
		TenantID:         testTenantID,
		OrgID:            testOrgID,
		Code:             "SO-001",
		CustomerID:       "customer-1",
		CustomerName:     "Customer A",
		WarehouseID:      "warehouse-1",
		WarehouseName:    "Main Warehouse",
		OrderDate:        time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Currency:         "USD",
		ExchangeRate:     salesDec("7.2"),
		Status:           domain.StatusApproved,
		PriceIncludesTax: false,
		Lines: []*domain.OrderLine{
			{
				ID:           "line-1",
				TenantID:     testTenantID,
				OrderID:      "order-1",
				LineNo:       1,
				MaterialID:   "material-1",
				MaterialName: "Material A",
				Quantity:     salesDec("10"),
				UnitPrice:    salesDec("100"),
				TaxRateID:    "tax-1",
				TaxRate:      salesDec("0.13"),
				ShippedQty:   salesDec("2"),
			},
			{
				ID:           "line-2",
				TenantID:     testTenantID,
				OrderID:      "order-1",
				LineNo:       2,
				MaterialID:   "material-2",
				MaterialName: "Material B",
				Quantity:     salesDec("5"),
				UnitPrice:    salesDec("20"),
				TaxRate:      decimal.Zero,
				ShippedQty:   decimal.Zero,
			},
		},
	}
}

func testShipInput() ShipInput {
	return ShipInput{
		ShipmentDate: salesTestDate(),
		ExchangeRate: decimal.Zero,
		Remark:       "  handle with care  ",
		Lines: []ShipLineInput{
			{OrderLineID: "line-1", Quantity: salesDec("1")},
			{OrderLineID: "line-2", Quantity: salesDec("1")},
			{OrderLineID: "line-1", Quantity: salesDec("2")},
		},
	}
}

func testReturnSource() *domain.ReturnSource {
	return &domain.ReturnSource{
		Shipment: &domain.Shipment{
			ID:               testShipmentID,
			TenantID:         testTenantID,
			OrgID:            testOrgID,
			Code:             "SH-001",
			OrderID:          "order-1",
			OrderCode:        "SO-001",
			CustomerID:       "customer-1",
			WarehouseID:      "warehouse-1",
			ShipmentDate:     time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
			Status:           "posted",
			PriceIncludesTax: false,
			ExchangeRate:     salesDec("7.2"),
			Lines: []*domain.ShipmentLine{
				{
					ID:              testShipmentLineID1,
					TenantID:        testTenantID,
					OrderLineID:     "order-line-1",
					MaterialID:      "material-1",
					MaterialName:    "Material A",
					Quantity:        salesDec("10"),
					UnitPrice:       salesDec("100"),
					TaxRateID:       "tax-1",
					TaxRate:         salesDec("0.13"),
					Amount:          salesDec("1000"),
					TaxAmount:       salesDec("130"),
					GrossAmount:     salesDec("1130"),
					BaseAmount:      salesDec("7200"),
					BaseTaxAmount:   salesDec("936"),
					BaseGrossAmount: salesDec("8136"),
					UnitCost:        salesDec("60"),
					CostAmount:      salesDec("600"),
				},
				{
					ID:              testShipmentLineID2,
					TenantID:        testTenantID,
					OrderLineID:     "order-line-2",
					MaterialID:      "material-2",
					MaterialName:    "Material B",
					Quantity:        salesDec("10"),
					UnitPrice:       salesDec("50"),
					TaxRate:         decimal.Zero,
					Amount:          salesDec("500"),
					TaxAmount:       decimal.Zero,
					GrossAmount:     salesDec("500"),
					BaseAmount:      salesDec("3600"),
					BaseTaxAmount:   decimal.Zero,
					BaseGrossAmount: salesDec("3600"),
					UnitCost:        decimal.Zero,
					CostAmount:      decimal.Zero,
				},
			},
		},
		Currency: "USD",
	}
}

func testReturnInput() ReturnInput {
	return ReturnInput{
		ReturnDate: salesTestDate(),
		Reason:     "  damaged goods  ",
		Remark:     "  handle with care  ",
		Lines: []domain.ReturnLineInput{
			{ShipmentLineID: testShipmentLineID1, Quantity: salesDec("2")},
			{ShipmentLineID: testShipmentLineID2, Quantity: salesDec("5")},
		},
	}
}

func assertDecimalEqual(t *testing.T, name string, got, want decimal.Decimal) {
	t.Helper()
	if !got.Equal(want) {
		t.Fatalf("%s = %s, want %s", name, got.String(), want.String())
	}
}
