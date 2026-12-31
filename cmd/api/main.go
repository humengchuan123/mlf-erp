package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	approvalhttp "github.com/mlf-erp/mlf-erp/internal/modules/approval/http"
	approvalpostgres "github.com/mlf-erp/mlf-erp/internal/modules/approval/infra/postgres"
	financeapp "github.com/mlf-erp/mlf-erp/internal/modules/finance/app"
	financedomain "github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	financehttp "github.com/mlf-erp/mlf-erp/internal/modules/finance/http"
	financepostgres "github.com/mlf-erp/mlf-erp/internal/modules/finance/infra/postgres"
	glapp "github.com/mlf-erp/mlf-erp/internal/modules/gl/app"
	glhttp "github.com/mlf-erp/mlf-erp/internal/modules/gl/http"
	glpostgres "github.com/mlf-erp/mlf-erp/internal/modules/gl/infra/postgres"
	inventoryapp "github.com/mlf-erp/mlf-erp/internal/modules/inventory/app"
	inventoryhttp "github.com/mlf-erp/mlf-erp/internal/modules/inventory/http"
	inventorypostgres "github.com/mlf-erp/mlf-erp/internal/modules/inventory/infra/postgres"
	masterapp "github.com/mlf-erp/mlf-erp/internal/modules/masterdata/app"
	masterdomain "github.com/mlf-erp/mlf-erp/internal/modules/masterdata/domain"
	masterhttp "github.com/mlf-erp/mlf-erp/internal/modules/masterdata/http"
	masterpostgres "github.com/mlf-erp/mlf-erp/internal/modules/masterdata/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/app"
	purchasehttp "github.com/mlf-erp/mlf-erp/internal/modules/purchase/http"
	purchasepostgres "github.com/mlf-erp/mlf-erp/internal/modules/purchase/infra/postgres"
	reportingapp "github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	reportinghttp "github.com/mlf-erp/mlf-erp/internal/modules/reporting/http"
	reportingpostgres "github.com/mlf-erp/mlf-erp/internal/modules/reporting/infra/postgres"
	salesapp "github.com/mlf-erp/mlf-erp/internal/modules/sales/app"
	saleshttp "github.com/mlf-erp/mlf-erp/internal/modules/sales/http"
	salespostgres "github.com/mlf-erp/mlf-erp/internal/modules/sales/infra/postgres"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	systemhttp "github.com/mlf-erp/mlf-erp/internal/modules/system/http"
	systempostgres "github.com/mlf-erp/mlf-erp/internal/modules/system/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/config"
	"github.com/mlf-erp/mlf-erp/internal/platform/database"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpserver"
	"github.com/mlf-erp/mlf-erp/internal/platform/idempotency"
	"github.com/mlf-erp/mlf-erp/internal/platform/logger"
	"github.com/mlf-erp/mlf-erp/internal/platform/security"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage/localfs"
)

var version = "dev"

func main() {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	log := logger.New(cfg.Log.Level)
	log.Info("starting api",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"version", version,
		"delivery_mode", cfg.App.DeliveryMode,
	)

	if !cfg.DB.Enabled {
		log.Error("database is required; set DB_ENABLED=true")
		os.Exit(1)
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), cfg.DB.ConnectTimeout)
	db, connectErr := database.NewPostgres(connectCtx, cfg.DB)
	cancelConnect()
	if connectErr != nil {
		log.Error("connect database", "error", connectErr)
		os.Exit(1)
	}
	defer db.Close()

	engine := httpserver.New(cfg, log, db)

	userRepository := systempostgres.NewUserRepository(db)
	roleRepository := systempostgres.NewRoleRepository(db)
	permissionRepository := systempostgres.NewPermissionRepository(db)
	orgRepository := systempostgres.NewOrgRepository(db)
	refreshTokenRepository := systempostgres.NewRefreshTokenRepository(db)
	auditRepository := systempostgres.NewAuditRepository(db)
	loginLogRepository := systempostgres.NewLoginLogRepository(db)
	codeRuleRepository := systempostgres.NewCodeRuleRepository(db)
	fieldPolicyRepository := systempostgres.NewFieldPolicyRepository(db)
	dataScopeRepository := systempostgres.NewDataScopeRepository(db)

	tokenService := security.NewTokenService(cfg.Auth.JWTSecret, cfg.Auth.JWTIssuer, cfg.Auth.AccessTokenTTL)
	authService := systemapp.NewAuthService(
		userRepository,
		roleRepository,
		refreshTokenRepository,
		loginLogRepository,
		tokenService,
		cfg.Auth.RefreshTokenTTL,
		fieldPolicyRepository,
	)
	userService := systemapp.NewUserService(userRepository, roleRepository, refreshTokenRepository, permissionRepository)
	roleService := systemapp.NewRoleService(roleRepository, permissionRepository)
	permissionService := systemapp.NewPermissionService(permissionRepository)
	fieldPolicyService := systemapp.NewFieldPolicyService(
		fieldPolicyRepository, userRepository, roleRepository, orgRepository, permissionRepository,
	)
	dataScopeService := systemapp.NewDataScopeService(
		dataScopeRepository, userRepository, roleRepository, orgRepository, permissionRepository,
	)
	orgService := systemapp.NewOrgService(orgRepository)
	auditService := systemapp.NewAuditService(auditRepository)
	codeRuleService := systemapp.NewCodeRuleService(codeRuleRepository)

	authHandler := systemhttp.NewAuthHandler(authService, cfg.App.DefaultTenantID, log)
	userHandler := systemhttp.NewUserHandler(userService, auditService, log)
	roleHandler := systemhttp.NewRoleHandler(roleService, permissionService, auditService, log)
	permissionHandler := systemhttp.NewPermissionHandler(permissionService, auditService, log)
	fieldPolicyHandler := systemhttp.NewFieldPolicyHandler(fieldPolicyService, auditService, log)
	dataScopeHandler := systemhttp.NewDataScopeHandler(dataScopeService, auditService, log)
	orgHandler := systemhttp.NewOrgHandler(orgService, auditService, log)
	auditHandler := systemhttp.NewAuditHandler(auditService, log)
	codeRuleHandler := systemhttp.NewCodeRuleHandler(codeRuleService, auditService, log)

	partnerRepository := masterpostgres.NewRepository[masterdomain.Partner](db)
	materialRepository := masterpostgres.NewRepository[masterdomain.Material](db)
	warehouseRepository := masterpostgres.NewRepository[masterdomain.Warehouse](db)
	unitRepository := masterpostgres.NewRepository[masterdomain.Unit](db)
	currencyRepository := masterpostgres.NewRepository[masterdomain.Currency](db)
	taxRateRepository := masterpostgres.NewRepository[masterdomain.TaxRate](db)

	partnerService := masterapp.NewPartnerService(partnerRepository, codeRuleService)
	materialService := masterapp.NewMaterialService(materialRepository, unitRepository, taxRateRepository, codeRuleService)
	warehouseService := masterapp.NewWarehouseService(warehouseRepository, codeRuleService)
	unitService := masterapp.NewUnitService(unitRepository)
	currencyService := masterapp.NewCurrencyService(currencyRepository)
	taxRateService := masterapp.NewTaxRateService(taxRateRepository)

	partnerHandler := masterhttp.NewPartnerHandler(partnerService, auditService, log)
	materialHandler := masterhttp.NewMaterialHandler(materialService, auditService, log)
	warehouseHandler := masterhttp.NewWarehouseHandler(warehouseService, auditService, log)
	unitHandler := masterhttp.NewUnitHandler(unitService, auditService, log)
	currencyHandler := masterhttp.NewCurrencyHandler(currencyService, auditService, log)
	taxRateHandler := masterhttp.NewTaxRateHandler(taxRateService, auditService, log)

	api := engine.Group("/api/v1")
	authHandler.RegisterPublic(api)

	protected := api.Group("", authmw.Auth(tokenService, userRepository, roleRepository, orgRepository, dataScopeRepository))
	protected.Use(fieldmw.Middleware(fieldPolicyRepository, log))

	idempotencyRepository := idempotency.NewPostgresRepository(db)
	protected.Use(idempotency.Middleware(idempotencyRepository, log, idempotency.Config{
		TTL:              cfg.Idempotency.TTL,
		Required:         cfg.Idempotency.Required,
		MaxBodyBytes:     cfg.Idempotency.MaxBodyBytes,
		MaxResponseBytes: cfg.Idempotency.MaxResponseBytes,
		ProtectedPaths:   idempotency.DefaultProtectedPaths,
	}))
	cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
	defer cancelCleanup()
	go idempotency.RunCleanup(cleanupCtx, idempotencyRepository, log, cfg.Idempotency.CleanupInterval)

	authHandler.RegisterProtected(protected)
	userHandler.Register(protected)
	roleHandler.Register(protected)
	permissionHandler.Register(protected)
	fieldPolicyHandler.Register(protected)
	dataScopeHandler.Register(protected)
	orgHandler.Register(protected)
	auditHandler.Register(protected)
	codeRuleHandler.Register(protected)
	partnerHandler.Register(protected)
	materialHandler.Register(protected)
	warehouseHandler.Register(protected)
	unitHandler.Register(protected)
	currencyHandler.Register(protected)
	taxRateHandler.Register(protected)

	approvalFlowRepository := approvalpostgres.NewFlowRepository(db)
	approvalRequestRepository := approvalpostgres.NewRequestRepository(db)
	approvalValidator := approvalpostgres.NewValidator(db)
	approvalFlowService := approvalapp.NewFlowService(approvalFlowRepository, approvalValidator)
	approvalRequestService := approvalapp.NewRequestService(approvalFlowRepository, approvalRequestRepository)
	approvalIntentRepository := approvalpostgres.NewOperationIntentRepository(db)
	approvalIntentService := approvalapp.NewIntentService(approvalIntentRepository)
	approvalExecutors := approvalapp.NewExecutorRegistry()

	exchangeRateRepository := financepostgres.NewExchangeRateRepository(db)
	purchaseRepository := purchasepostgres.NewRepository(db)
	orderService := app.NewOrderService(
		purchaseRepository,
		codeRuleService,
		partnerRepository,
		materialRepository,
		warehouseRepository,
		taxRateRepository,
		exchangeRateRepository,
	)
	receiptService := app.NewReceiptService(purchaseRepository, codeRuleService, exchangeRateRepository)
	purchaseReturnRepository := purchasepostgres.NewReturnRepository(db)
	purchaseReturnService := app.NewReturnService(purchaseReturnRepository, codeRuleService)
	purchaseOperationService := app.NewOperationApprovalService(approvalIntentService, receiptService, purchaseReturnService)
	purchasehttp.Register(
		protected, orderService, receiptService, purchaseReturnService,
		approvalRequestService, approvalIntentService, purchaseOperationService, auditService, log,
	)

	inventoryRepository := inventorypostgres.NewQueryRepository(db)
	inventoryService := inventoryapp.NewQueryService(inventoryRepository)
	inventoryHandler := inventoryhttp.NewHandler(inventoryService, log)
	inventoryHandler.Register(protected)

	inventoryBatchRepository := inventorypostgres.NewBatchRepository(db)
	inventoryBatchService := inventoryapp.NewBatchService(inventoryBatchRepository)
	inventoryhttp.RegisterBatches(protected, inventoryBatchService, log)

	inventoryCostRepository := inventorypostgres.NewCostRepository(db)
	inventoryCostService := inventoryapp.NewCostService(inventoryCostRepository, codeRuleService)
	inventoryhttp.RegisterCost(protected, inventoryCostService, auditService, log)

	inventoryCostPeriodRepository := inventorypostgres.NewCostPeriodRepository(db, codeRuleService)
	inventoryCostPeriodService := inventoryapp.NewCostPeriodService(inventoryCostPeriodRepository)
	inventoryCostPeriodOperationService := inventoryapp.NewOperationApprovalService(approvalIntentService, inventoryCostPeriodService)
	inventoryhttp.RegisterCostPeriod(
		protected, inventoryCostPeriodService,
		approvalRequestService, approvalIntentService, inventoryCostPeriodOperationService, auditService, log,
	)

	inventoryTransferService := inventoryapp.NewTransferService(inventorypostgres.NewTransferRepository(db), codeRuleService)
	inventoryStocktakeService := inventoryapp.NewStocktakeService(inventorypostgres.NewStocktakeRepository(db), codeRuleService)
	inventoryReservationService := inventoryapp.NewReservationService(inventorypostgres.NewReservationRepository(db), codeRuleService)
	inventoryAlertService := inventoryapp.NewAlertService(inventorypostgres.NewAlertRepository(db))
	inventoryhttp.RegisterOperations(
		protected, inventoryTransferService, inventoryStocktakeService,
		inventoryReservationService, inventoryAlertService, auditService, log,
	)

	salesRepository := salespostgres.NewRepository(db)
	salesOrderService := salesapp.NewOrderService(
		salesRepository,
		codeRuleService,
		partnerRepository,
		materialRepository,
		warehouseRepository,
		taxRateRepository,
		exchangeRateRepository,
	)
	salesShipmentService := salesapp.NewShipmentService(salesRepository, codeRuleService, exchangeRateRepository)
	returnRepository := salespostgres.NewReturnRepository(db)
	returnService := salesapp.NewReturnService(returnRepository, codeRuleService)
	salesOperationService := salesapp.NewOperationApprovalService(approvalIntentService, salesShipmentService, returnService)
	saleshttp.Register(
		protected, salesOrderService, salesShipmentService, returnService,
		approvalRequestService, approvalIntentService, salesOperationService, auditService, log,
	)

	invoiceRepository := financepostgres.NewInvoiceRepository(db)
	creditNoteRepository := financepostgres.NewCreditNoteRepository(db)
	paymentRepository := financepostgres.NewPaymentRepository(db, codeRuleService)
	invoiceService := financeapp.NewInvoiceService(invoiceRepository)
	creditNoteService := financeapp.NewCreditNoteService(creditNoteRepository, codeRuleService, exchangeRateRepository)
	paymentService := financeapp.NewPaymentService(paymentRepository, codeRuleService, partnerRepository, exchangeRateRepository)
	exchangeRateService := financeapp.NewExchangeRateService(exchangeRateRepository)
	approvalExecutors.Register(approvaldomain.DocumentCreditNoteRefund, refundApprovalExecutor{service: creditNoteService})
	approvalExecutors.Register(approvaldomain.DocumentPaymentUnallocate, unallocateApprovalExecutor{service: paymentService})
	financehttp.Register(protected, invoiceService, creditNoteService, approvalRequestService, paymentService, exchangeRateService, auditService, log)

	glAccountRepository := glpostgres.NewAccountRepository(db)
	glPeriodRepository := glpostgres.NewPeriodRepository(db)
	glVoucherRepository := glpostgres.NewVoucherRepository(db)
	glReportRepository := glpostgres.NewReportRepository(db)
	glDimensionRepository := glpostgres.NewDimensionRepository(db)
	glAccountService := glapp.NewAccountService(glAccountRepository)
	glPeriodService := glapp.NewPeriodService(glPeriodRepository, codeRuleService)
	glPeriodOperationService := glapp.NewOperationApprovalService(approvalIntentService, glPeriodService)
	glVoucherService := glapp.NewVoucherService(glVoucherRepository, codeRuleService)
	glReportService := glapp.NewReportService(glReportRepository)
	glDimensionService := glapp.NewDimensionService(glDimensionRepository)
	glhttp.Register(
		protected, glAccountService, glPeriodService, glVoucherService, glReportService, glDimensionService,
		approvalRequestService, approvalIntentService, glPeriodOperationService, auditService, log,
	)

	reportStore, err := localfs.New(cfg.Reporting.StorageDir)
	if err != nil {
		log.Error("init report storage", "error", err)
		os.Exit(1)
	}
	reportRepository := reportingpostgres.NewReportRepository(db)
	reportService := reportingapp.NewReportService(reportRepository)
	viewRepository := reportingpostgres.NewViewRepository(db)
	scheduleRepository := reportingpostgres.NewScheduleRepository(db)
	dashboardRepository := reportingpostgres.NewDashboardRepository(db)
	viewService := reportingapp.NewViewService(viewRepository)
	scheduleService := reportingapp.NewScheduleService(scheduleRepository, reportStore, log)
	dashboardService := reportingapp.NewDashboardService(dashboardRepository)
	reportinghttp.Register(protected, reportService, auditService, log)
	reportinghttp.RegisterOperations(
		protected, viewService, scheduleService, dashboardService, reportStore, auditService, log,
	)

	approvalExecutors.Register(approvaldomain.DocumentSalesShipment, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			_, err := salesOperationService.ExecuteShipment(ctx, intentID)
			return err
		}))
	approvalExecutors.Register(approvaldomain.DocumentSalesReturn, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			_, err := salesOperationService.ExecuteReturn(ctx, intentID)
			return err
		}))
	approvalExecutors.Register(approvaldomain.DocumentPurchaseReceipt, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			_, err := purchaseOperationService.ExecuteReceipt(ctx, intentID)
			return err
		}))
	approvalExecutors.Register(approvaldomain.DocumentPurchaseReturn, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			_, err := purchaseOperationService.ExecuteReturn(ctx, intentID)
			return err
		}))
	approvalExecutors.Register(approvaldomain.DocumentGLPeriodReopen, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			return glPeriodOperationService.ExecuteReopen(ctx, intentID)
		}))
	approvalExecutors.Register(approvaldomain.DocumentCostPeriodReopen, approvalapp.NewOperationExecutor(approvalIntentService,
		func(ctx context.Context, intentID string) error {
			return inventoryCostPeriodOperationService.ExecuteReopen(ctx, intentID)
		}))
	approvalhttp.Register(protected, approvalFlowService, approvalRequestService, approvalExecutors, auditService, log)

	server := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Info("http server listening", "addr", cfg.HTTP.Addr)
		if serveErr := server.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Error("http server failed", "error", serveErr)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Info("shutting down api")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
	}

	log.Info("api stopped")
}

type refundApprovalExecutor struct {
	service *financeapp.CreditNoteService
}

func (e refundApprovalExecutor) ExecuteApproved(ctx context.Context, documentID, requestID string) error {
	return e.service.ExecuteRefundForApproval(ctx, documentID)
}

func (e refundApprovalExecutor) ExecuteRejected(ctx context.Context, documentID, requestID string) error {
	return e.service.RejectRefundForApproval(ctx, documentID)
}

func (e refundApprovalExecutor) ExecuteCancelled(ctx context.Context, documentID, requestID string) error {
	return e.service.CancelRefund(ctx, documentID)
}

func (e refundApprovalExecutor) ValidateCancel(ctx context.Context, documentID, requestID string) error {
	if err := e.service.ValidateCancelRefund(ctx, documentID); err != nil {
		if errors.Is(err, financedomain.ErrRefundNotPending) {
			return approvaldomain.ErrInvalidStatus
		}
		return err
	}
	return nil
}

type unallocateApprovalExecutor struct {
	service *financeapp.PaymentService
}

func (e unallocateApprovalExecutor) ExecuteApproved(ctx context.Context, documentID, requestID string) error {
	return e.service.ExecuteUnallocateForApproval(ctx, documentID)
}

func (e unallocateApprovalExecutor) ExecuteRejected(ctx context.Context, documentID, requestID string) error {
	return e.service.RejectUnallocateForApproval(ctx, documentID)
}

func (e unallocateApprovalExecutor) ExecuteCancelled(ctx context.Context, documentID, requestID string) error {
	return e.service.CancelUnallocateRequest(ctx, documentID)
}

func (e unallocateApprovalExecutor) ValidateCancel(ctx context.Context, documentID, requestID string) error {
	if err := e.service.ValidateCancelUnallocateRequest(ctx, documentID); err != nil {
		if errors.Is(err, financedomain.ErrUnallocateNotPending) {
			return approvaldomain.ErrInvalidStatus
		}
		return err
	}
	return nil
}
