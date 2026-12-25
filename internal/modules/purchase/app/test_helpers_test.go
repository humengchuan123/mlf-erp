package app

import (
	"context"
	"testing"
	"time"

	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

const (
	testTenantID        = "tenant-1"
	testOrgID           = "org-1"
	testReceiptID       = "11111111-1111-4111-8111-111111111111"
	testReceiptLineID1  = "receipt-line-1"
	testReceiptLineID2  = "receipt-line-2"
	testReceiptIntentID = "22222222-2222-4222-8222-222222222222"
	testReturnIntentID  = "33333333-3333-4333-8333-333333333333"
	testRequesterID     = "requester-1"
	testApproverID      = "approver-9"
	testReceiptDateStr  = "2026-12-20"
)

func purchaseTestContext(userID, dataScope string) context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: testTenantID, OrgID: testOrgID})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    userID,
		TenantID:  testTenantID,
		OrgID:     testOrgID,
		DataScope: dataScope,
	})
}

func purchaseTestDate() time.Time {
	return time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC)
}

func purchaseDec(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}

type stubOrderRepo struct {
	order  *domain.Order
	getErr error

	getCalls      int
	lastGetFilter scope.Filter
	lastGetTenant string
	lastGetID     string

	receiveErr        error
	receiveCalls      int
	lastReceipt       *domain.Receipt
	lastReceiveFilter scope.Filter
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

func (r *stubOrderRepo) Receive(_ context.Context, filter scope.Filter, receipt *domain.Receipt) error {
	r.receiveCalls++
	r.lastReceiveFilter = filter
	r.lastReceipt = receipt
	if r.receiveErr != nil {
		return r.receiveErr
	}
	return nil
}

func (r *stubOrderRepo) ListReceipts(context.Context, scope.Filter, string, string, int, int) ([]*domain.Receipt, int, error) {
	return nil, 0, nil
}

type stubReturnRepo struct {
	receipt    *domain.Receipt
	prepareErr error

	prepareCalls         int
	lastPrepareFilter    scope.Filter
	lastPrepareTenant    string
	lastPrepareReceiptID string
	lastPrepareDate      time.Time

	createErr        error
	createdReturn    *domain.PurchaseReturn
	createCalls      int
	lastCreateFilter scope.Filter
	lastCreateTenant string
	lastCreateUserID string
	lastCreateParams domain.ReturnCreateParams
}

func (r *stubReturnRepo) Prepare(
	_ context.Context,
	filter scope.Filter,
	tenantID, receiptID string,
	returnDate time.Time,
) (*domain.Receipt, error) {
	r.prepareCalls++
	r.lastPrepareFilter = filter
	r.lastPrepareTenant = tenantID
	r.lastPrepareReceiptID = receiptID
	r.lastPrepareDate = returnDate
	if r.prepareErr != nil {
		return nil, r.prepareErr
	}
	if r.receipt == nil {
		return nil, domain.ErrNotFound
	}
	return r.receipt, nil
}

func (r *stubReturnRepo) Create(
	_ context.Context,
	filter scope.Filter,
	tenantID, userID string,
	params domain.ReturnCreateParams,
) (*domain.PurchaseReturn, error) {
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
	return &domain.PurchaseReturn{
		ID:         "return-1",
		Code:       params.ReturnCode,
		ReceiptID:  params.ReceiptID,
		ReturnDate: params.ReturnDate,
		Reason:     params.Reason,
		Remark:     params.Remark,
	}, nil
}

func (r *stubReturnRepo) List(context.Context, scope.Filter, string, string, string, string, time.Time, time.Time, int, int) ([]*domain.PurchaseReturn, int, error) {
	return nil, 0, nil
}

func (r *stubReturnRepo) Get(context.Context, scope.Filter, string, string) (*domain.PurchaseReturn, error) {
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

func seedStubIntent(repo *stubIntentRepo, tenantID, id string, documentType approvaldomain.DocumentType, status string, payload []byte) *approvaldomain.OperationIntent {
	intent := &approvaldomain.OperationIntent{
		ID:           id,
		TenantID:     tenantID,
		OrgID:        testOrgID,
		DocumentType: documentType,
		SourceID:     "order-1",
		DocumentCode: "PO-001",
		Currency:     "USD",
		Status:       status,
		CreatedBy:    testRequesterID,
		Payload:      append([]byte(nil), payload...),
	}
	repo.intents[stubIntentKey(tenantID, id)] = intent
	return intent
}

func testOrder() *domain.Order {
	return &domain.Order{
		ID:               "order-1",
		TenantID:         testTenantID,
		OrgID:            testOrgID,
		Code:             "PO-001",
		SupplierID:       "supplier-1",
		SupplierName:     "Supplier A",
		WarehouseID:      "warehouse-1",
		WarehouseName:    "Main Warehouse",
		OrderDate:        time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Currency:         "USD",
		ExchangeRate:     purchaseDec("7.2"),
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
				Quantity:     purchaseDec("10"),
				UnitPrice:    purchaseDec("100"),
				TaxRateID:    "tax-1",
				TaxRate:      purchaseDec("0.13"),
				ReceivedQty:  purchaseDec("2"),
			},
			{
				ID:           "line-2",
				TenantID:     testTenantID,
				OrderID:      "order-1",
				LineNo:       2,
				MaterialID:   "material-2",
				MaterialName: "Material B",
				Quantity:     purchaseDec("5"),
				UnitPrice:    purchaseDec("20"),
				TaxRate:      decimal.Zero,
				ReceivedQty:  decimal.Zero,
			},
		},
	}
}

func testReceiveInput() ReceiveInput {
	return ReceiveInput{
		ReceiptDate:  purchaseTestDate(),
		ExchangeRate: decimal.Zero,
		Remark:       "  handle with care  ",
		Lines: []ReceiveLineInput{
			{OrderLineID: "line-1", Quantity: purchaseDec("1")},
			{OrderLineID: "line-2", Quantity: purchaseDec("1")},
			{OrderLineID: "line-1", Quantity: purchaseDec("2")},
		},
	}
}

func testReturnReceipt() *domain.Receipt {
	return &domain.Receipt{
		ID:               testReceiptID,
		TenantID:         testTenantID,
		OrgID:            testOrgID,
		Code:             "PR-001",
		OrderID:          "order-1",
		OrderCode:        "PO-001",
		Currency:         "USD",
		WarehouseID:      "warehouse-1",
		ReceiptDate:      time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		Status:           "posted",
		PriceIncludesTax: false,
		ExchangeRate:     purchaseDec("7.2"),
		Lines: []*domain.ReceiptLine{
			{
				ID:              testReceiptLineID1,
				TenantID:        testTenantID,
				ReceiptID:       testReceiptID,
				OrderLineID:     "order-line-1",
				MaterialID:      "material-1",
				MaterialName:    "Material A",
				Quantity:        purchaseDec("10"),
				UnitPrice:       purchaseDec("100"),
				TaxRateID:       "tax-1",
				TaxRate:         purchaseDec("0.13"),
				Amount:          purchaseDec("1000"),
				TaxAmount:       purchaseDec("130"),
				GrossAmount:     purchaseDec("1130"),
				BaseAmount:      purchaseDec("7200"),
				BaseTaxAmount:   purchaseDec("936"),
				BaseGrossAmount: purchaseDec("8136"),
			},
			{
				ID:              testReceiptLineID2,
				TenantID:        testTenantID,
				ReceiptID:       testReceiptID,
				OrderLineID:     "order-line-2",
				MaterialID:      "material-2",
				MaterialName:    "Material B",
				Quantity:        purchaseDec("10"),
				UnitPrice:       purchaseDec("50"),
				TaxRate:         decimal.Zero,
				Amount:          purchaseDec("500"),
				TaxAmount:       decimal.Zero,
				GrossAmount:     purchaseDec("500"),
				BaseAmount:      purchaseDec("3600"),
				BaseTaxAmount:   decimal.Zero,
				BaseGrossAmount: purchaseDec("3600"),
			},
		},
	}
}

func testReturnInput() ReturnInput {
	return ReturnInput{
		ReturnDate: purchaseTestDate(),
		Reason:     "  damaged goods  ",
		Remark:     "  handle with care  ",
		Lines: []domain.ReturnLineInput{
			{ReceiptLineID: testReceiptLineID1, Quantity: purchaseDec("2")},
			{ReceiptLineID: testReceiptLineID2, Quantity: purchaseDec("5")},
		},
	}
}

func assertPurchaseDecimalEqual(t *testing.T, name string, got, want decimal.Decimal) {
	t.Helper()
	if !got.Equal(want) {
		t.Fatalf("%s = %s, want %s", name, got.String(), want.String())
	}
}
