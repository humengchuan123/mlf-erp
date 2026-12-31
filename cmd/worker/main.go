package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	reportingapp "github.com/mlf-erp/mlf-erp/internal/modules/reporting/app"
	reportingpostgres "github.com/mlf-erp/mlf-erp/internal/modules/reporting/infra/postgres"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	systempostgres "github.com/mlf-erp/mlf-erp/internal/modules/system/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/config"
	"github.com/mlf-erp/mlf-erp/internal/platform/database"
	"github.com/mlf-erp/mlf-erp/internal/platform/logger"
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
	log.Info("starting worker",
		"app", cfg.App.Name,
		"env", cfg.App.Env,
		"version", version,
	)

	if !cfg.DB.Enabled {
		log.Error("database is required; set DB_ENABLED=true")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), cfg.DB.ConnectTimeout)
	db, connectErr := database.NewPostgres(connectCtx, cfg.DB)
	cancelConnect()
	if connectErr != nil {
		log.Error("connect database", "error", connectErr)
		os.Exit(1)
	}
	defer db.Close()

	reportStore, err := localfs.New(cfg.Reporting.StorageDir)
	if err != nil {
		log.Error("init report storage", "error", err)
		os.Exit(1)
	}

	userRepository := systempostgres.NewUserRepository(db)
	roleRepository := systempostgres.NewRoleRepository(db)
	orgRepository := systempostgres.NewOrgRepository(db)
	dataScopeRepository := systempostgres.NewDataScopeRepository(db)
	fieldPolicyRepository := systempostgres.NewFieldPolicyRepository(db)
	auditRepository := systempostgres.NewAuditRepository(db)
	auditService := systemapp.NewAuditService(auditRepository)

	actorLoader := &authmw.ContextLoader{Deps: authmw.ActorDeps{
		Users:      userRepository,
		Roles:      roleRepository,
		Orgs:       orgRepository,
		DataScopes: dataScopeRepository,
		Fields:     fieldPolicyRepository,
	}}

	reportRepository := reportingpostgres.NewReportRepository(db)
	reportService := reportingapp.NewReportService(reportRepository)
	scheduleRepository := reportingpostgres.NewScheduleRepository(db)

	worker := reportingapp.NewWorker(reportingapp.WorkerDeps{
		Schedules: scheduleRepository,
		Exporter:  reportService,
		Storage:   reportStore,
		Actors:    actorLoader,
		Audit:     auditService,
		Now:       time.Now,
		Log:       log,
	}, reportingapp.WorkerConfig{
		Interval:   cfg.Reporting.WorkerInterval,
		BatchSize:  cfg.Reporting.WorkerBatchSize,
		Retention:  cfg.Reporting.RunRetention,
		StaleAfter: cfg.Reporting.RunStaleAfter,
	})

	log.Info("report worker started",
		"interval", cfg.Reporting.WorkerInterval,
		"batch_size", cfg.Reporting.WorkerBatchSize,
		"retention", cfg.Reporting.RunRetention,
		"stale_after", cfg.Reporting.RunStaleAfter,
	)
	if err := worker.Run(ctx); err != nil {
		log.Error("report worker stopped with error", "error", err)
		os.Exit(1)
	}
	log.Info("worker stopped")
}
