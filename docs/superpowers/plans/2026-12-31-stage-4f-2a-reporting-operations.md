# Stage 4F-2A 报表运营增强 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 4F-1 报表中心上交付保存视图、固定频率定时导出（独立 Worker + 本地存储 + 鉴权下载）与权限/范围感知的真实 Dashboard 摘要。

**Architecture:** 迁移 39 新增 `report_views`、`report_schedules`、`report_schedule_runs`；`reporting` 模块新增视图/方案/运行/Dashboard 的 domain/app/infra/http；`cmd/worker` 以 PostgreSQL 事务 + `FOR UPDATE SKIP LOCKED` 认领到期方案与 pending 运行，按创建者当前 actor/字段权限/数据范围复用 `ReportService.Export` 生成文件写入本地 `storage.Store`；`cmd/api` 提供 CRUD/立即执行/下载/`/dashboard/summary`；SDK `reportingApi` 扩展并新增 `dashboardApi`，OpenAPI 1.14.0；前端 `ReportCenterView` 支持保存视图，新增 `/report-schedules` 页面，`DashboardView` 接真实指标。

**Tech Stack:** Go 1.25 / Gin / pgx/v5 / shopspring/decimal / 标准库本地文件存储；Vue 3 + Element Plus + TypeScript；OpenAPI 3；PowerShell 双进程（API+Worker）集成脚本。

**Spec:** `docs/superpowers/specs/2026-12-31-stage-4f-2a-reporting-operations-design.md`

---

## 文件结构

- 迁移/配置/平台
  - Create: `db/migrations/000039_reporting_operations.up.sql`、`000039_reporting_operations.down.sql`
  - Modify: `db/migrations/README.md`
  - Modify: `internal/platform/config/config.go`（`ReportingConfig`）
  - Modify: `internal/platform/storage/storage.go`（`ErrNotFound`）
  - Create: `internal/platform/storage/localfs/localfs.go`、`localfs_test.go`
  - Create: `internal/platform/authmw/actor.go`、`actor_test.go`（共享 actor 上下文加载）
  - Modify: `internal/platform/authmw/middleware.go`（改用 `ResolveActorContext`）
  - Modify: `internal/platform/idempotency/config.go`、`config_test.go`（两个新幂等路径）
- reporting domain/app/infra/http
  - Create: `internal/modules/reporting/domain/view.go`、`schedule.go`、`dashboard.go`、`operations_test.go`
  - Modify: `internal/modules/reporting/domain/report.go`（新增错误 `ErrNotFound`/`ErrForbidden`/`ErrConflict`）
  - Create: `internal/modules/reporting/app/ops_params.go`、`view_service.go`、`schedule_service.go`、`dashboard_service.go`、`worker.go` 及对应 `*_test.go`
  - Create: `internal/modules/reporting/infra/postgres/view_repository.go`、`schedule_repository.go`、`dashboard_repository.go` 及 `*_test.go`（纯 helper/NextRun 复用 domain 单测）
  - Create: `internal/modules/reporting/http/ops_handler.go`、`ops_handler_test.go`（如可行）；Modify: `internal/modules/reporting/http/handler.go`（错误映射新增）
  - Modify: `cmd/api/main.go`、`cmd/worker/main.go`
- SDK / OpenAPI / 前端
  - Modify: `packages/sdk/src/reporting.ts`、`packages/sdk/src/index.ts`
  - Create: `packages/sdk/src/dashboard.ts`
  - Modify: `api/openapi.yaml`（1.14.0）
  - Modify: `apps/web/src/views/reporting/ReportCenterView.vue`
  - Create: `apps/web/src/views/reporting/ReportScheduleView.vue`
  - Modify: `apps/web/src/views/DashboardView.vue`、`apps/web/src/router/index.ts`、`apps/web/src/layouts/DefaultLayout.vue`
  - Modify: `scripts/test/check-frontend.mjs`
- 测试/脚本/文档
  - Create: `tests/api/stage4f2_test.go`、`scripts/test/stage4f2-api.ps1`
  - Modify: `package.json`（`test:api:stage4f2`）
  - Modify: `README.md`、`docs/superpowers/plans/2026-11-25-audit-follow-up.md`、`docs/api/README.md`
  - Create: `docs/reports/2026-12-31-stage-4f-2a-reporting-operations.md`（验证/复审后回填）

---

### Task 1: 迁移 39（视图/定时方案/运行表）

**Files:**
- Create: `db/migrations/000039_reporting_operations.up.sql`
- Create: `db/migrations/000039_reporting_operations.down.sql`
- Modify: `db/migrations/README.md`

- [ ] **Step 1: 写迁移 up**

`db/migrations/000039_reporting_operations.up.sql`：
```sql
CREATE TABLE IF NOT EXISTS erp.report_views (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES erp.tenants (id),
    owner_id uuid NOT NULL,
    name text NOT NULL CHECK (btrim(name) <> ''),
    report_key text NOT NULL CHECK (btrim(report_key) <> ''),
    params jsonb NOT NULL DEFAULT '{}'::jsonb,
    is_shared boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT report_views_owner_key UNIQUE (tenant_id, owner_id, report_key, name)
);

CREATE INDEX IF NOT EXISTS report_views_report_idx
    ON erp.report_views (tenant_id, report_key, is_shared);
CREATE INDEX IF NOT EXISTS report_views_owner_idx
    ON erp.report_views (tenant_id, owner_id);

CREATE TABLE IF NOT EXISTS erp.report_schedules (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES erp.tenants (id),
    owner_id uuid NOT NULL,
    name text NOT NULL CHECK (btrim(name) <> ''),
    report_key text NOT NULL CHECK (btrim(report_key) <> ''),
    params jsonb NOT NULL DEFAULT '{}'::jsonb,
    format text NOT NULL CHECK (format IN ('csv', 'xlsx')),
    frequency text NOT NULL CHECK (frequency IN ('daily', 'weekly', 'monthly')),
    hour smallint NOT NULL CHECK (hour BETWEEN 0 AND 23),
    minute smallint NOT NULL CHECK (minute BETWEEN 0 AND 59),
    day_of_week smallint CHECK (day_of_week BETWEEN 1 AND 7),
    day_of_month smallint CHECK (day_of_month BETWEEN 1 AND 28),
    enabled boolean NOT NULL DEFAULT true,
    next_run_at timestamptz,
    last_run_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT report_schedules_owner_name_key UNIQUE (tenant_id, owner_id, name),
    CONSTRAINT report_schedules_tenant_id_key UNIQUE (tenant_id, id),
    CONSTRAINT report_schedules_frequency_fields_check CHECK (
        (frequency = 'daily' AND day_of_week IS NULL AND day_of_month IS NULL) OR
        (frequency = 'weekly' AND day_of_week IS NOT NULL AND day_of_month IS NULL) OR
        (frequency = 'monthly' AND day_of_month IS NOT NULL AND day_of_week IS NULL)
    ),
    CONSTRAINT report_schedules_enabled_next_run_check CHECK (
        (enabled = false AND next_run_at IS NULL) OR (enabled = true AND next_run_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS report_schedules_due_idx
    ON erp.report_schedules (next_run_at) WHERE enabled = true;
CREATE INDEX IF NOT EXISTS report_schedules_owner_idx
    ON erp.report_schedules (tenant_id, owner_id);
CREATE INDEX IF NOT EXISTS report_schedules_report_idx
    ON erp.report_schedules (tenant_id, report_key);

CREATE TABLE IF NOT EXISTS erp.report_schedule_runs (
    id uuid PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES erp.tenants (id),
    schedule_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    report_key text NOT NULL,
    format text NOT NULL CHECK (format IN ('csv', 'xlsx')),
    params jsonb NOT NULL DEFAULT '{}'::jsonb,
    trigger text NOT NULL CHECK (trigger IN ('scheduled', 'manual')),
    scheduled_for timestamptz,
    status text NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed')),
    storage_key text,
    filename text,
    content_type text,
    size_bytes bigint,
    row_count integer,
    error_message text,
    started_at timestamptz,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT report_schedule_runs_scheduled_for_check CHECK (
        (trigger = 'scheduled' AND scheduled_for IS NOT NULL) OR (trigger = 'manual' AND scheduled_for IS NULL)
    ),
    CONSTRAINT report_schedule_runs_schedule_fk FOREIGN KEY (tenant_id, schedule_id)
        REFERENCES erp.report_schedules (tenant_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS report_schedule_runs_scheduled_key
    ON erp.report_schedule_runs (schedule_id, scheduled_for) WHERE trigger = 'scheduled';
CREATE INDEX IF NOT EXISTS report_schedule_runs_schedule_idx
    ON erp.report_schedule_runs (tenant_id, schedule_id, created_at DESC);
CREATE INDEX IF NOT EXISTS report_schedule_runs_status_idx
    ON erp.report_schedule_runs (status, created_at);
CREATE INDEX IF NOT EXISTS report_schedule_runs_owner_idx
    ON erp.report_schedule_runs (tenant_id, owner_id);
```

- [ ] **Step 2: 写迁移 down**

```sql
DROP TABLE IF EXISTS erp.report_schedule_runs;
DROP TABLE IF EXISTS erp.report_schedules;
DROP TABLE IF EXISTS erp.report_views;
```

- [ ] **Step 3: 同步 `db/migrations/README.md`**

在 `000038_reporting_core` 条目后追加：
```markdown
- `000039_reporting_operations`：新增 `report_views`（保存视图）、`report_schedules`（固定频率定时导出方案）、`report_schedule_runs`（运行/文件元数据）及索引/唯一约束；不新增权限码。Down 删除三张表。本迁移不修改既有业务数据，无需拒绝回滚。
```

- [ ] **Step 4: 迁移验证**

```powershell
$c = docker compose -f deploy/compose/docker-compose.dev.yml ps -q postgres
docker exec $c psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS mlf_erp_stage4f2_mig WITH (FORCE);" -c "CREATE DATABASE mlf_erp_stage4f2_mig OWNER mlf;"
$env:APP_ENV='test'; $env:DB_ENABLED='true'; $env:DATABASE_URL='postgres://mlf:mlf@localhost:5432/mlf_erp_stage4f2_mig?sslmode=disable'
go run ./cmd/migrate -direction up
docker exec $c psql -U mlf -d mlf_erp_stage4f2_mig -Atc "SELECT version||':'||dirty FROM schema_migrations; SELECT count(*) FROM information_schema.tables WHERE table_schema='erp' AND table_name IN ('report_views','report_schedules','report_schedule_runs');"
go run ./cmd/migrate -direction down -steps 1
docker exec $c psql -U mlf -d mlf_erp_stage4f2_mig -Atc "SELECT version||':'||dirty FROM schema_migrations; SELECT count(*) FROM information_schema.tables WHERE table_schema='erp' AND table_name IN ('report_views','report_schedules','report_schedule_runs');"
go run ./cmd/migrate -direction up
```
Expected：up `39:false`、表 3；down `38:false`、表 0；再次 up `39:false`、表 3。

- [ ] **Step 5: 提交**

```powershell
git add db/migrations/000039_reporting_operations.up.sql db/migrations/000039_reporting_operations.down.sql db/migrations/README.md
git commit -m "feat(stage-4f-2a): add reporting views schedules and runs tables"
```

---

### Task 2: 平台能力（配置、本地存储、共享 actor 加载、幂等路径）

**Files:**
- Modify: `internal/platform/config/config.go`
- Modify: `internal/platform/storage/storage.go`
- Create: `internal/platform/storage/localfs/localfs.go`、`localfs_test.go`
- Create: `internal/platform/authmw/actor.go`、`actor_test.go`
- Modify: `internal/platform/authmw/middleware.go`
- Modify: `internal/platform/idempotency/config.go`、`config_test.go`

- [ ] **Step 1: 配置 `ReportingConfig`**

`internal/platform/config/config.go` 新增：
```go
type ReportingConfig struct {
    StorageDir    string
    WorkerInterval time.Duration
    WorkerBatchSize int
    RunRetention  int
    RunStaleAfter time.Duration
}
```
`Config` 增加 `Reporting ReportingConfig`；`Load()` 初始化：
```go
Reporting: ReportingConfig{
    StorageDir:      getString("REPORT_STORAGE_DIR", "dist/report-exports"),
    WorkerInterval:  getDuration("REPORT_WORKER_INTERVAL", 30*time.Second),
    WorkerBatchSize: getInt("REPORT_WORKER_BATCH_SIZE", 20),
    RunRetention:    getInt("REPORT_RUN_RETENTION", 30),
    RunStaleAfter:   getDuration("REPORT_RUN_STALE_AFTER", 15*time.Minute),
},
```
校验：StorageDir 非空；WorkerInterval > 0；WorkerBatchSize > 0；RunRetention > 0；RunStaleAfter > 0，错误信息指明 env 名称。新增 `config_test.go`（如已有则追加）覆盖默认值与非法值（如 `REPORT_WORKER_INTERVAL=0s` 返回错误）。

- [ ] **Step 2: `storage.ErrNotFound` 与本地存储适配器（TDD）**

`internal/platform/storage/storage.go` 增加：
```go
var ErrNotFound = errors.New("storage object not found")
```
`localfs.go`：
```go
package localfs

type LocalStore struct {
    root string
}

func New(root string) (*LocalStore, error) {
    root = strings.TrimSpace(root)
    if root == "" { return nil, errors.New("localfs: root is required") }
    abs, err := filepath.Abs(root)
    if err != nil { return nil, err }
    if err := os.MkdirAll(abs, 0o750); err != nil { return nil, err }
    return &LocalStore{root: abs}, nil
}

func (s *LocalStore) path(key string) (string, error) {
    // 拒绝空 key、绝对路径、反斜杠、'..' 路径段；Clean 后必须以 root 为前缀且非 root 本身
    ...
}

func (s *LocalStore) Put(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
    // ctx.Err 检查；MkdirAll(Dir,0o750)；创建临时文件 os.CreateTemp(dir, ".upload-*")；io.Copy；
    // 关闭后 os.Rename(tmp, target)（覆盖）；失败清理临时文件
}
func (s *LocalStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
    // path(key)；os.Open；os.IsNotExist -> fmt.Errorf("%w: %s", storage.ErrNotFound, key)
}
func (s *LocalStore) Delete(ctx context.Context, key string) error {
    // path(key)；os.Remove；不存在返回 nil；其它错误返回
}
```
`localfs_test.go` 覆盖：Put/Get/Delete 往返与内容一致；覆盖写；Get 缺失 `errors.Is(err, storage.ErrNotFound)`；Delete 缺失返回 nil；key 穿越（`../x`、`/abs`、`a/../../b`、`a\\b`、空）全部拒绝；Get/Put 拒绝后不写 root 外文件；root 不存在自动创建。运行 `go test ./internal/platform/storage/... -count=1`。

- [ ] **Step 3: 共享 actor 上下文加载（authmw）**

新建 `internal/platform/authmw/actor.go`：
```go
type ActorDeps struct {
    Users      systemdomain.UserRepository
    Roles      systemdomain.RoleRepository
    Orgs       systemdomain.OrgRepository
    DataScopes DataScopeResolver
    Fields     fieldperm.AccessLoader
}

var ErrActorUnavailable = errors.New("actor unavailable")

// ResolveActorContext 按 HTTP 鉴权中间件相同的权限/数据范围/组织路径/字段访问语义构建上下文，
// 返回携带 tenant/auth/fieldperm 的 context 与 actor。
func ResolveActorContext(ctx context.Context, deps ActorDeps, user *systemdomain.User) (context.Context, auth.Actor, error) {
    // roleCodes := deps.Roles.RoleCodesByUserID; roleIDs := deps.Users.GetRoleIDs;
    // permissions := deps.Roles.PermissionCodesByUserID；错误返回 wrapped error
    // dataScope：deps.DataScopes != nil 时 Resolve(..., user.IsSuperAdmin)，错误回退 "self"；否则 users.DataScopeByUserID 回退 self；superadmin 强制 all
    // orgPath / companyPath：与 middleware.go 现有逻辑完全一致（org FindByID、company 祖先、失败时非 all → self）
    // 构造 actor，设置 PermissionVersion：deps.Fields != nil 时 PermissionVersion(ctx, tenant)；Fields.EffectiveFieldAccess(...) 取 access（错误返回）
    // ctx = tenant.With(ctx, tenant.Info{ID:user.TenantID, OrgID:user.OrgID}); ctx = auth.WithActor(ctx, actor); ctx = fieldperm.WithAccess(ctx, access)
    // return ctx, actor, nil
}

// LoadOwnerContext 加载用户并构建上下文（Worker 使用）；用户不存在/未激活返回 ErrActorUnavailable。
func LoadOwnerContext(ctx context.Context, deps ActorDeps, tenantID, userID string) (context.Context, auth.Actor, error)

// ContextLoader 适配 reporting Worker 的 OwnerContextLoader 接口。
type ContextLoader struct { Deps ActorDeps }
func (l *ContextLoader) LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error) {
    actorCtx, _, err := LoadOwnerContext(ctx, l.Deps, tenantID, userID)
    return actorCtx, err
}
```
- 修改 `middleware.go`：用户加载/激活校验后调用 `ResolveActorContext(ctx, deps, user)`；错误返回 500（字段/权限加载失败）；成功后将 `actor.PermissionVersion` 设置并写上下文/响应头；保留现有 status/错误文案（"failed to load roles/role ids/permissions/field permissions/permission version" 可合并为通用 500 日志，但现有中间件测试断言文案时需保持——若测试依赖具体 message，可在 helper 返回错误类型或中间件在调用前仍做同样日志；实现时检查 `internal/platform/authmw` 相关测试并保持通过）。
- `actor_test.go`：用真实 `fieldperm.BuildAccess`/fake repos 或 sqlmock? 优先用轻量 fake 实现接口验证：权限/角色/数据范围（含 superadmin/无规则 fallback self）、org/company path、field access、缺失上下文；`LoadOwnerContext` 用户不存在/禁用返回 `ErrActorUnavailable`。运行 `go test ./internal/platform/authmw -count=1`（既有中间件测试 + 新测试全部通过）。

- [ ] **Step 4: 幂等路径**

`internal/platform/idempotency/config.go` 的 `DefaultProtectedPaths` 增加：
```go
"/api/v1/report-schedules":            {},
"/api/v1/report-schedules/:id/run-now": {},
```
`config_test.go` 增加对这两条路径存在的断言。运行 `go test ./internal/platform/idempotency ./internal/platform/config -count=1`。

- [ ] **Step 5: 提交**

```powershell
git add internal/platform/config internal/platform/storage internal/platform/authmw internal/platform/idempotency
git commit -m "feat(stage-4f-2a): add reporting config local storage and actor loading"
```

---

### Task 3: reporting domain（视图/方案/运行/NextRun/Dashboard 类型，TDD）

**Files:**
- Modify: `internal/modules/reporting/domain/report.go`
- Create: `internal/modules/reporting/domain/view.go`、`schedule.go`、`dashboard.go`、`operations_test.go`

- [ ] **Step 1: 写失败测试**

`operations_test.go` 使用表驱动覆盖 `NextRun`：
- daily：now=2026-12-31T10:00:00Z、10:00 → 2027-01-01T10:00Z；10:01 → 2026-12-31T10:00；00:00 未到；秒归零。
- weekly：2026-12-31 是周四（ISO 4）；day_of_week=4 且时间未到 → 当天；时间已过 → 下周；day_of_week=1 → 下周一 2027-01-05? **注意实际日期以 `time.Date` 计算断言，不在计划硬编码错误**：测试中构造 `now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)`（周四），断言周一同日 09:00 → 2027-01-04 09:00? 2027-01-04 是周一（需实现后验证；测试用 `candidate.Weekday()/ISO weekday` 和 `candidate.After(now)`/差值 7 天关系断言，避免手算错误）。更稳妥：对每个用例断言 `got.After(now)`、`got.Location()==UTC`、`got.Hour()/Minute()/Second()==...`、`got.Weekday()` 对应 ISO 映射（周日→7），并断言 `got.Add(-7*24h)` 不满足条件（最小下一次）。
- monthly：day=31 非法（>28）；day=28 当月未过/已过/跨年（12 月 → 次年 1 月）；day=1 已过 → 下月 1 日；闰年 2 月 28 日。
- 非法：frequency 空/未知、hour<0/>23、minute<0/>59、weekly 缺 day_of_week、monthly 缺 day_of_month、daily 带 day 字段 → 返回错误。
- `ReportScheduleRun` JSON marshal/unmarshal 完整性（`storage_key` 字段不出现在 JSON；nil 时间/数值字段输出 null 或省略按 tag 定义）；`ReportView` params nil 规范化为 `{}`（如需在 domain 构造时保证；可在 repo/service 保证，测试类型 tag）。
运行 `go test ./internal/modules/reporting/domain -count=1` 预期失败（未定义类型/函数）。

- [ ] **Step 2: 实现 domain 类型**

`report.go` 追加错误：
```go
var (
    ErrNotFound  = errors.New("report resource not found")
    ErrForbidden = errors.New("report resource forbidden")
    ErrConflict  = errors.New("report conflict")
)
```
`view.go`：`ReportView` 结构（JSON tag 按 spec §3.2：`id,name,report_key,params,is_shared,is_owner,owner_id,owner_name,created_at,updated_at`；`TenantID` `json:"-"`；`OwnerName` `json:"owner_name"`）。
`schedule.go`：
```go
type ScheduleFrequency string
const (FrequencyDaily="daily"; FrequencyWeekly="weekly"; FrequencyMonthly="monthly")
type RunTrigger string
const (TriggerScheduled="scheduled"; TriggerManual="manual")
type RunStatus string
const (RunPending="pending"; RunRunning="running"; RunSucceeded="succeeded"; RunFailed="failed")

type ReportSchedule struct {
    ID, TenantID, OwnerID, OwnerName, Name, ReportKey string
    Params map[string]string
    Format string
    Frequency ScheduleFrequency
    Hour, Minute int
    DayOfWeek, DayOfMonth *int
    Enabled bool
    NextRunAt, LastRunAt *time.Time
    CreatedAt, UpdatedAt time.Time
} // JSON tags 按 spec §4.3，TenantID json:"-"

type ReportScheduleRun struct {
    ID, TenantID, ScheduleID, OwnerID, ReportKey, Format string
    Params map[string]string
    Trigger RunTrigger
    Status RunStatus
    ScheduledFor, StartedAt, FinishedAt *time.Time
    RowCount *int
    SizeBytes *int64
    Filename, ContentType, ErrorMessage *string
    StorageKey string `json:"-"`
    CreatedAt time.Time
} // JSON tags 按 spec §4.3

type RunCompletion struct {
    StorageKey, Filename, ContentType string
    SizeBytes int64
    RowCount int
    FinishedAt time.Time
}

func NextRun(frequency ScheduleFrequency, hour, minute int, dayOfWeek, dayOfMonth *int, now time.Time) (time.Time, error) {
    // 校验 hour/minute/频率字段；now = now.UTC()；按 spec §4.2 计算，秒纳秒 0
}
```
`dashboard.go`：
```go
type DashboardQuery struct {
    SalesOrders, PurchaseOrders, Inventory, InventoryAlerts, Invoices, Payments bool
}
type DashboardMetrics struct {
    SalesOrderCount int; SalesOrderBaseTotal string
    PurchaseOrderCount int; PurchaseOrderBaseTotal string
    InventoryMaterialCount int; InventoryTotalValue string
    AlertOpenCount int
    AROutstanding, APOutstanding string
    ReceiptCount int; ReceiptsBase string; PaymentCount int; PaymentsBase string
}
type SalesOrderMetric struct { Count int `json:"count"`; BaseTotal string `json:"base_total"` }
type PurchaseOrderMetric struct { Count int `json:"count"`; BaseTotal string `json:"base_total"` }
type InventoryMetric struct { MaterialCount int `json:"material_count"`; TotalValue *string `json:"total_value,omitempty"` }
type InventoryAlertMetric struct { OpenCount int `json:"open_count"` }
type FinanceMetric struct {
    AROutstanding *string `json:"ar_outstanding,omitempty"`
    APOutstanding *string `json:"ap_outstanding,omitempty"`
    ReceiptCount *int `json:"receipt_count,omitempty"`
    ReceiptsBase *string `json:"receipts_base,omitempty"`
    PaymentCount *int `json:"payment_count,omitempty"`
    PaymentsBase *string `json:"payments_base,omitempty"`
}
type DashboardSummary struct {
    GeneratedAt time.Time `json:"generated_at"`
    Month string `json:"month"`
    SalesOrders *SalesOrderMetric `json:"sales_orders"`
    PurchaseOrders *PurchaseOrderMetric `json:"purchase_orders"`
    Inventory *InventoryMetric `json:"inventory"`
    InventoryAlerts *InventoryAlertMetric `json:"inventory_alerts"`
    Finance *FinanceMetric `json:"finance"`
}
```
并定义仓储接口（放入对应文件或 `repositories_ops.go`，避免 `report.go` 膨胀）：
```go
type ViewRepository interface {
    ListAccessible(ctx context.Context, tenantID, actorUserID string, isSuperAdmin bool, reportKey string) ([]*ReportView, error)
    FindByID(ctx context.Context, tenantID, id string) (*ReportView, error)
    Create(ctx context.Context, view *ReportView) (*ReportView, error)
    Update(ctx context.Context, view *ReportView) (*ReportView, error)
    Delete(ctx context.Context, tenantID, id string) error
}

type ScheduleRepository interface {
    List(ctx context.Context, tenantID, ownerID string, allOwners bool) ([]*ReportSchedule, error)
    FindByID(ctx context.Context, tenantID, id string) (*ReportSchedule, error)
    Create(ctx context.Context, schedule *ReportSchedule) (*ReportSchedule, error)
    Update(ctx context.Context, schedule *ReportSchedule) (*ReportSchedule, error)
    Delete(ctx context.Context, tenantID, id string) ([]string, error) // 返回被删运行的 storage_key
    CreateRun(ctx context.Context, run *ReportScheduleRun) (*ReportScheduleRun, error)
    ListRuns(ctx context.Context, tenantID, scheduleID string, offset, limit int) ([]*ReportScheduleRun, int, error)
    FindRunByID(ctx context.Context, tenantID, runID string) (*ReportScheduleRun, error)
    EnqueueDueSchedules(ctx context.Context, now time.Time, limit int) (int, error)
    ClaimPendingRuns(ctx context.Context, now time.Time, limit int) ([]*ReportScheduleRun, error)
    CompleteRunSuccess(ctx context.Context, runID string, completion RunCompletion) error
    CompleteRunFailure(ctx context.Context, runID, message string, finishedAt time.Time) error
    RecoverStaleRuns(ctx context.Context, cutoff, now time.Time) (int, error)
    PruneRuns(ctx context.Context, tenantID, scheduleID string, retention int) ([]string, error)
}

type DashboardRepository interface {
    DashboardMetrics(ctx context.Context, filter scope.Filter, tenantID string, query DashboardQuery, now time.Time) (*DashboardMetrics, error)
}
```
- [ ] **Step 3: 运行 domain 测试**

Run: `go test ./internal/modules/reporting/domain -count=1`；Expected PASS。`gofmt`/`go vet` reporting domain。

- [ ] **Step 4: 提交**

```powershell
git add internal/modules/reporting/domain
git commit -m "feat(stage-4f-2a): add reporting operations domain types and next-run calculation"
```

---

### Task 4: PostgreSQL 仓储（视图/方案/运行/认领/清理/Dashboard）

**Files:**
- Create: `internal/modules/reporting/infra/postgres/view_repository.go`
- Create: `internal/modules/reporting/infra/postgres/schedule_repository.go`
- Create: `internal/modules/reporting/infra/postgres/dashboard_repository.go`

- [ ] **Step 1: 通用约定**

- 复用 `scanMapRows`、`appendOrgScope`、`addArg`（注意 `appendOrgScope` 仅用于报表源表别名；dashboard 查询同样使用它）；JSONB `params` 用 `json.Marshal(map[string]string)` 写、`params::text` 读出后 `json.Unmarshal` 到 `map[string]string`（nil/`{}` 规范化为空 map）。
- 唯一约束冲突映射：使用 `errors.As(err, &pgErr)`（`github.com/jackc/pgx/v5/pgconn`）`pgErr.Code == "23505"` → `fmt.Errorf("%w: duplicate name", domain.ErrConflict)`；无行更新/删除 → `domain.ErrNotFound`。
- 所有 `Find*` 返回 `OwnerName`（`LEFT JOIN erp.users u ON u.tenant_id = v.tenant_id AND u.id = v.owner_id`，`COALESCE(u.display_name,'')`）；`Params` 非 nil（`map[string]string{}`）。
- UUID 由 app 层生成/校验（repo 直接使用字符串）。

- [ ] **Step 2: `ViewRepository`（view_repository.go）**

`NewViewRepository(db *pgxpool.Pool) *ViewRepository` 实现 `domain.ViewRepository`（`var _ domain.ViewRepository = (*ViewRepository)(nil)`）：
- `ListAccessible`：`SELECT v.id::text, v.tenant_id::text, v.owner_id::text, v.name, v.report_key, v.params::text, v.is_shared, v.created_at, v.updated_at, COALESCE(u.display_name,'') AS owner_name FROM erp.report_views v LEFT JOIN erp.users u ON u.tenant_id=v.tenant_id AND u.id=v.owner_id WHERE v.tenant_id=$1 AND (v.owner_id=$2 OR v.is_shared = true OR $3::boolean)` + 可选 `AND v.report_key=$4` + `ORDER BY v.report_key ASC, (v.owner_id=$2) DESC, v.name ASC, v.id ASC`；设置 `IsOwner = view.OwnerID == actorUserID`。
- `FindByID`：同 SELECT `WHERE v.tenant_id=$1 AND v.id=$2`；无行返回 Nil/ErrNotFound（`pgx.ErrNoRows` → `domain.ErrNotFound`）；`IsOwner` 由 app 设置或 repo 不设置（app 根据 actor 计算；repo 返回 OwnerID/OwnerName 即可，`IsOwner` 在 app 设置/JSON 输出前计算）。
- `Create`：`INSERT INTO erp.report_views (id, tenant_id, owner_id, name, report_key, params, is_shared, created_at, updated_at) VALUES ($1..$9)`；成功返回 `FindByID`（调用者已设置 `CreatedAt/UpdatedAt=now`）；冲突映射 ErrConflict。
- `Update`：`UPDATE erp.report_views SET name=$3, report_key=$4, params=$5, is_shared=$6, updated_at=$7 WHERE tenant_id=$1 AND id=$2`；RowsAffected 0 → ErrNotFound；冲突映射；返回 FindByID。
- `Delete`：`DELETE FROM erp.report_views WHERE tenant_id=$1 AND id=$2`；rows 0 → ErrNotFound。

- [ ] **Step 3: `ScheduleRepository`（schedule_repository.go）**

`NewScheduleRepository(db *pgxpool.Pool) *ScheduleRepository` 实现 `domain.ScheduleRepository`：
- 行扫描 helper `scanSchedule(row)` / `scanRun(row)` 包含所有列（schedule 查询 join users 取 owner_name；run 查询包含 `storage_key` COALESCE 处理 null → `*string`）。nullable 列用指针/`sql.Null*` 或 pgx 扫描指针（pgx 支持 `*string`/`*time.Time`/`*int`/`*int64` 扫描 null）。
- `List`：`WHERE s.tenant_id=$1 AND ($2::boolean OR s.owner_id=$3) ORDER BY s.created_at DESC, s.id DESC`（`allOwners` 为超管 true；参数 $2=$2, $3=ownerID）。
- `FindByID`：join users，tenant/id；no rows → ErrNotFound。
- `Create`：INSERT 所有字段（id, tenant, owner, name, report_key, params::jsonb, format, frequency, hour, minute, day_of_week, day_of_month, enabled, next_run_at, last_run_at, created_at, updated_at）；冲突 23505 → ErrConflict（约束名可区分为 name conflict）；返回 FindByID。
- `Update`：UPDATE name/report_key/params/format/frequency/hour/minute/day_of_week/day_of_month/enabled/next_run_at/updated_at WHERE tenant_id/id（不改 owner/last_run_at/created_at/next_run 由服务传值）；rows 0 → ErrNotFound；冲突映射；返回 FindByID。
- `Delete`：事务内先 `SELECT 1 FROM erp.report_schedules WHERE tenant_id=$1 AND id=$2 FOR UPDATE` 锁定方案（无行 → ErrNotFound；同时阻塞并发新运行插入/更新），再 `SELECT COALESCE(storage_key,'') FROM erp.report_schedule_runs WHERE tenant_id=$1 AND schedule_id=$2 FOR UPDATE` **锁定全部运行行（不要加 `storage_key IS NOT NULL` 过滤，否则会漏锁尚在 running、即将写入 key 的运行）** 并由 `scanStorageKeys` 在 Go 中筛选非空 keys（阻塞 Worker 并发完成 `CompleteRunSuccess` 写入 storage_key，避免删除与完成竞态产生孤儿文件；Commit 后 Worker 的完成更新返回 ErrNotFound，由 Worker 清理已写文件），最后 `DELETE FROM erp.report_schedules WHERE tenant_id=$1 AND id=$2`（级联删运行），commit；返回非空 keys。
- `CreateRun`：INSERT id, tenant_id, schedule_id, owner_id, report_key, format, params::jsonb, trigger, scheduled_for, status, created_at；返回 run（其余 nullable 字段 nil）。冲突 23505（scheduled_for 唯一）返回 ErrConflict。
- `ListRuns`：在单个只读 `RepeatableRead` 事务中执行 count `SELECT count(*)::int FROM erp.report_schedule_runs WHERE tenant_id=$1 AND schedule_id=$2` 与 rows `... ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`（返回完整字段含 storage_key 内部但 JSON 隐藏）。
- `FindRunByID`：`WHERE tenant_id=$1 AND id=$2`；no rows → ErrNotFound。
- `EnqueueDueSchedules(ctx, now, limit)`：
  - `tx := r.db.BeginTx(ctx, pgx.TxOptions{})`；defer Rollback。
  - `SELECT id::text, tenant_id::text, owner_id::text, report_key, format, params::text, frequency, hour, minute, day_of_week, day_of_month, next_run_at FROM erp.report_schedules WHERE enabled = true AND next_run_at IS NOT NULL AND next_run_at <= $1 ORDER BY next_run_at ASC, id ASC LIMIT $2 FOR UPDATE SKIP LOCKED`。
  - 对每行：调用 `domain.NextRun(...)`（`now` 为参数；失败 return wrapped error 回滚）；插入 run（`uuid.NewString()`, trigger `scheduled`, scheduled_for=*oldNext, status pending, created_at=now），SQL 必须使用 `INSERT ... ON CONFLICT (schedule_id, scheduled_for) WHERE trigger = 'scheduled' DO NOTHING`（重复 scheduled_for 不阻塞同批其它方案，绝不因 23505 让批次回滚）；无论插入是否冲突仍更新 schedule `SET next_run_at=$newNext, last_run_at=$now, updated_at=$now WHERE tenant_id=$t AND id=$id`；仅统计实际插入数。commit 返回 count。
  - 注意参数顺序/大小写及 `day_of_week`/`day_of_month` null 扫描为 `*int`。
- `ClaimPendingRuns(ctx, now, limit)`：tx 内 `SELECT ... FROM erp.report_schedule_runs WHERE status='pending' ORDER BY created_at ASC, id ASC LIMIT $1 FOR UPDATE SKIP LOCKED`；逐行 `UPDATE ... SET status='running', started_at=$now WHERE id=$id AND tenant_id=$tenant AND status='pending'`；将内存 run 的 Status/StartedAt 更新；commit 返回。使用相同 scanRun 列顺序。
- `CompleteRunSuccess(ctx, runID, completion)`：`UPDATE erp.report_schedule_runs SET status='succeeded', storage_key=$2, filename=$3, content_type=$4, size_bytes=$5, row_count=$6, error_message=NULL, finished_at=$7 WHERE id=$1 AND status='running'`；rows 0 返回 ErrNotFound（或错误）。
- `CompleteRunFailure(ctx, runID, message, finishedAt)`：`UPDATE ... SET status='failed', error_message=$2, finished_at=$3 WHERE id=$1 AND status='running'`。
- `RecoverStaleRuns(ctx, cutoff, now)`：`UPDATE erp.report_schedule_runs SET status='failed', error_message='worker interrupted', finished_at=$2 WHERE status='running' AND started_at IS NOT NULL AND started_at < $1`；返回 RowsAffected。
- `PruneRuns(ctx, tenantID, scheduleID, retention)`：
  ```sql
  WITH ranked AS (
      SELECT id, storage_key,
             row_number() OVER (ORDER BY created_at DESC, id DESC) AS rn
      FROM erp.report_schedule_runs
      WHERE tenant_id = $1 AND schedule_id = $2
  )
  DELETE FROM erp.report_schedule_runs r
  USING ranked k
  WHERE r.id = k.id AND k.rn > $3 AND r.status IN ('succeeded', 'failed')
  RETURNING COALESCE(r.storage_key, '')
  ```
  返回非空 storage keys。

- [ ] **Step 4: `DashboardRepository`（dashboard_repository.go）**

`NewDashboardRepository(db *pgxpool.Pool) *DashboardRepository` 实现 `domain.DashboardRepository`：
`DashboardMetrics(ctx, filter, tenantID, query, now)`：
- `now = now.UTC()`；`monthStart := time.Date(now.Year(), now.Month(), 1, 0,0,0,0,time.UTC)`；`nextMonth := monthStart.AddDate(0,1,0)`；`today := now.Format("2006-01-02")`。
- 在单个 `ReadOnly` + `RepeatableRead` 事务中按 `query` 布尔值执行对应查询（未授权的分区不查询），结果填充 `*domain.DashboardMetrics`（初始零值 + 金额 `"0.0000"` 由查询 COALESCE 返回）。
- SQL（均参数化；scope 用 `appendOrgScope(where, args, alias, filter)` 追加）：
  - SalesOrders：`SELECT count(*)::int, round(COALESCE(SUM(o.base_total_amount),0),4)::text FROM erp.sales_orders o WHERE o.tenant_id = $1 AND o.status <> 'cancelled' AND o.order_date >= $2::date AND o.order_date < $3::date` + scope `o`（args: tenant, monthStart, nextMonth, scopeArgs...）。
  - PurchaseOrders：同表 `erp.purchase_orders o`。
  - Inventory：`SELECT (count(DISTINCT ib.material_id) FILTER (WHERE ib.on_hand > 0))::int, round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text FROM erp.inventory_balances ib WHERE ib.tenant_id = $1` + scope `ib`。
  - InventoryAlerts：`SELECT count(*)::int FROM erp.inventory_stock_alerts a JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id WHERE a.tenant_id = $1 AND a.status = 'active'` + scope `r`（`inventory_stock_alerts` 无 `org_id`，与既有库存预警列表一致对规则 `r.org_id` 应用数据范围）。
  - Invoices（AR/AP 一次查询）：`SELECT round(COALESCE(SUM(CASE WHEN i.invoice_type='receivable' THEN (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) ELSE 0 END),0),4)::text, round(COALESCE(SUM(CASE WHEN i.invoice_type='payable' THEN (...) ELSE 0 END),0),4)::text FROM erp.finance_invoices i WHERE i.tenant_id=$1 AND i.status IN ('open','partially_paid') AND i.invoice_date <= $2::date AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0` + scope `i`（$2=today）。
  - Payments：`SELECT (count(*) FILTER (WHERE p.payment_type='receipt'))::int, round(COALESCE(SUM(CASE WHEN p.payment_type='receipt' THEN p.base_amount ELSE 0 END),0),4)::text, (count(*) FILTER (WHERE p.payment_type='payment'))::int, round(COALESCE(SUM(CASE WHEN p.payment_type='payment' THEN p.base_amount ELSE 0 END),0),4)::text FROM erp.finance_payments p WHERE p.tenant_id=$1 AND p.payment_date >= $2::date AND p.payment_date < $3::date AND p.payment_type IN ('receipt','payment')` + scope `p`（$2=monthStart,$3=nextMonth）。
- 事务 commit 或 rollback；rows close；错误包装上下文。

- [ ] **Step 5: 验证并提交**

Run: `go build ./...`、`go test ./internal/modules/reporting/... -count=1`、`go vet ./internal/modules/reporting/...`、`gofmt -l internal/modules/reporting/infra/postgres`。Expected 全部 PASS。

```powershell
git add internal/modules/reporting/infra/postgres
git commit -m "feat(stage-4f-2a): add reporting views schedules runs and dashboard repositories"
```

---

### Task 5: app 服务（参数校验、保存视图、定时方案、下载信息，TDD）

**Files:**
- Create: `internal/modules/reporting/app/ops_params.go`、`view_service.go`、`schedule_service.go`
- Create: `internal/modules/reporting/app/ops_params_test.go`、`view_service_test.go`、`schedule_service_test.go`

- [ ] **Step 1: 参数规范化 helper（TDD）**

`ops_params.go`：
```go
// validateStoredParams 校验并规范化视图/方案参数：
// 仅允许 def.Params 声明的参数名（拒绝 page/page_size/未知 key）；值 trim 后空字符串忽略；
// 通过 resolveParams 校验（日期/UUID/枚举/keyword<=100 rune），返回只包含显式非空参数的新 map。
func validateStoredParams(def domain.ReportDefinition, raw map[string]string, now time.Time) (map[string]string, error)
```
实现要点：若 `raw` 为 nil 返回空 map；先遍历 raw key 检查必须在 `def.Params` 中（不区分大小写？严格相等；`page`/`page_size` 不在 def.Params 自然拒绝），非法返回 `fmt.Errorf("%w: %s", domain.ErrInvalidInput, key)`；构建 `declared := map[string]string{}` 仅加入 `strings.TrimSpace(raw[name]) != ""` 的已声明 key；**滚动默认规则**：若 `defaultSummaryDateReports[def.Key]` 为 true，检查 `start_date`/`end_date` 在 declared 中必须同时存在或同时缺失，仅有一个时返回 `fmt.Errorf("%w: start_date and end_date must be provided together", domain.ErrInvalidInput)`；调用 `resolveParams(def, declared, now)`；若 error 原样返回；按 def.Params 顺序遍历，对 declared 中存在的 key 取 `normalized[name]` 写入结果；返回非 nil map。注意 `declared` 中不能包含 page/page_size（def 参数不含）；resolveParams 自动加默认页码但结果仅取 def.Params 存在项，不会泄露默认日期/UUID 等未显式传入的参数。

`ops_params_test.go`：空/nil → `{}`；UUID/日期/枚举/关键字规范化（`customer_id` 大写/空格 → 小写；keyword trim）；未知 key、`page`、`page_size` → `ErrInvalidInput` 且 message 含 key；非法 UUID/日期/枚举/超长 keyword → ErrInvalidInput；summary 报表仅传 `customer_id` 时不写入默认 `start_date/end_date`；传 `start_date` 时只保存 start/end 中显式传入者（更准确：传 start_date 和 end_date 均写入；缺省者不写）。Run `go test ./internal/modules/reporting/app -run TestValidateStoredParams -count=1` 先失败后实现通过。

- [ ] **Step 2: 视图服务（TDD）**

`view_service.go`：
```go
type ViewInput struct {
    Name      string
    ReportKey string
    Params    map[string]string
    IsShared  bool
}

type ViewService struct {
    repo domain.ViewRepository
    now  func() time.Time
}
func NewViewService(repo domain.ViewRepository) *ViewService // now=time.Now
func (s *ViewService) List(ctx context.Context, reportKey string) ([]*domain.ReportView, error)
func (s *ViewService) Create(ctx context.Context, input ViewInput) (*domain.ReportView, error)
func (s *ViewService) Update(ctx context.Context, id string, input ViewInput) (*domain.ReportView, error)
func (s *ViewService) Delete(ctx context.Context, id string) error
```
行为：
- 所有方法要求 actor（`auth.ActorFrom`，tenant/user 非空；缺失返回 `domain.ErrInvalidInput`）。
- `validateViewInput(now)`：name trim 后 `utf8.RuneCountInString` 1–100，否则 `fmt.Errorf("%w: name", domain.ErrInvalidInput)`；`domain.Lookup(reportKey)` 不存在返回 `fmt.Errorf("%w: report_key", domain.ErrInvalidInput)`；`validateStoredParams(def, params, now)`；返回规范化 name/reportKey/params。
- `List`：直接调用 `repo.ListAccessible(ctx, actor.TenantID, actor.UserID, actor.IsSuperAdmin, strings.TrimSpace(reportKey))`；返回列表中每项设置 `IsOwner = view.OwnerID == actor.UserID`（repo 也可设置）；确保 `Params != nil`。
- `Create`：校验；构造 `ReportView{ID: uuid.NewString(), TenantID: actor.TenantID, OwnerID: actor.UserID, Name, ReportKey, Params, IsShared, IsOwner: true, CreatedAt: now, UpdatedAt: now}`；`repo.Create`；返回结果（`IsOwner=true`）。
- `Update`：先 `repo.FindByID(ctx, tenantID, id)`；`domain.ErrNotFound` 透传；若 `!actor.IsSuperAdmin && view.OwnerID != actor.UserID`：若 `view.IsShared` 返回 `domain.ErrForbidden`，否则返回 `domain.ErrNotFound`；校验输入（新 report_key 可改）；设置 Name/ReportKey/Params/IsShared/UpdatedAt=now，保留 OwnerID/CreatedAt；`repo.Update`；返回设置 `IsOwner`。
- `Delete`：同查找与权限判定；`repo.Delete`；`ErrNotFound` 透传。
- `view_service_test.go`（fake repo 记录调用）：create 验证/规范化与字段；duplicate ErrConflict 透传；update 所有者/共享非所有者 ErrForbidden/私有非所有者 ErrNotFound/超管可改/不存在 ErrNotFound；delete 同理；list 传参 actor/tenant/reportKey 与 IsOwner 设置；无 actor 报错；params 非 nil。

- [ ] **Step 3: 定时方案服务（TDD）**

`schedule_service.go`：
```go
type ScheduleInput struct {
    Name       string
    ReportKey  string
    Params     map[string]string
    Format     string
    Frequency  string
    Hour       *int
    Minute     *int
    DayOfWeek  *int
    DayOfMonth *int
    Enabled    *bool
}

type ScheduleService struct {
    repo  domain.ScheduleRepository
    store storage.Store
    now   func() time.Time
    log   *slog.Logger
}
func NewScheduleService(repo domain.ScheduleRepository, store storage.Store, log *slog.Logger) *ScheduleService
func (s *ScheduleService) List(ctx context.Context) ([]*domain.ReportSchedule, error)
func (s *ScheduleService) Get(ctx context.Context, id string) (*domain.ReportSchedule, error)
func (s *ScheduleService) Create(ctx context.Context, input ScheduleInput) (*domain.ReportSchedule, error)
func (s *ScheduleService) Update(ctx context.Context, id string, input ScheduleInput) (*domain.ReportSchedule, error)
func (s *ScheduleService) Delete(ctx context.Context, id string) error
func (s *ScheduleService) RunNow(ctx context.Context, id string) (*domain.ReportScheduleRun, error)
func (s *ScheduleService) Runs(ctx context.Context, scheduleID string, page, pageSize int) ([]*domain.ReportScheduleRun, int, error)
func (s *ScheduleService) RunForDownload(ctx context.Context, runID string) (*domain.ReportScheduleRun, error)
```
校验/规范化 helper（`normalizeScheduleInput(def, input, now, existing *domain.ReportSchedule) (*domain.ReportSchedule, error)`）：
- name 同视图规则（`ErrInvalidInput: name`）；report_key 存在（`ErrInvalidInput: report_key`）；params 用 `validateStoredParams`；format `strings.ToLower(strings.TrimSpace())` 必须 `csv`/`xlsx` 否则 `ErrInvalidInput: format`；frequency 转 `domain.ScheduleFrequency` 必须合法否则 `ErrInvalidInput: frequency`；hour/minute 指针必须非 nil 且范围 0–23/0–59（`ErrInvalidInput: hour`/`minute`）；day 字段按频率严格校验（weekly 必须 DayOfWeek 非 nil 1–7 且 DayOfMonth nil；monthly 必须 DayOfMonth 非 nil 1–28 且 DayOfWeek nil；daily 两者必须 nil；错误 message 指出 `day_of_week`/`day_of_month`）；enabled = input.Enabled==nil ? true : *input.Enabled；若 enabled 则 `next, err := domain.NextRun(freq, hour, minute, dayOfWeek, dayOfMonth, now)`（错误转 `ErrInvalidInput`）；否则 `next=nil`。
- 构造 schedule（Create 生成 `uuid.NewString()`，设置 tenant/owner（actor）、`CreatedAt=UpdatedAt=now`、`LastRunAt=nil`；Update 保留 existing ID/OwnerID/CreatedAt/LastRunAt，`UpdatedAt=now`）。
- 所有权 helper `ownedSchedule(ctx, id)`：加载 actor/tenant；`FindByID`；`ErrNotFound` 透传；非 owner 且非 superadmin → `domain.ErrNotFound`；返回 schedule。`List`：`repo.List(ctx, tenantID, actor.UserID, actor.IsSuperAdmin)`；`Get`：`ownedSchedule`；`Create`：校验 + repo.Create；`Update`：`ownedSchedule` 后校验（允许改 report_key/params/format/frequency/day/enabled）+ repo.Update；`Delete`：`ownedSchedule` → `repo.Delete` 返回 keys → 逐个 `store.Delete(ctx, key)`（errors logged，不影响返回）；`RunNow`：`ownedSchedule` → `repo.CreateRun` with `ID uuid.NewString`, TenantID, ScheduleID=schedule.ID, OwnerID=schedule.OwnerID, ReportKey/Format/Params snapshot, Trigger=manual, Status=pending, CreatedAt=now；`Runs`：`ownedSchedule` 后 `repo.ListRuns(ctx, tenantID, scheduleID, (page-1)*pageSize, pageSize)`（调用方已校验 page/pageSize，服务再兜底 page<1/pageSize<1 或 >200 返回 ErrInvalidInput）；`RunForDownload`：加载 actor；`repo.FindRunByID(ctx, tenantID, runID)`；若错误 ErrNotFound 透传；非 owner 且非 superadmin → ErrNotFound；`run.Status != domain.RunSucceeded || run.StorageKey == ""` → ErrNotFound；返回 run。
- `schedule_service_test.go`（fake repo/store/audit? 不审计）：创建校验（name/report_key/params/format/frequency/hour/minute/day 组合/enabled 默认 true/next_run 计算/nil & disabled next nil）；重名 ErrConflict 透传；list 参数（superadmin allOwners）；update 保留 ID/owner/created/重置 next；非 owner 404 语义所有方法；run-now 快照 & 不改 next_run_at（fake 检查未调用 Update）；runs 分页参数/不合法 400；download 仅 succeeded+有 storage key+owner/superadmin；delete 收集 keys 并删除文件（store fake 记录 Delete；删除错误不阻断）。

- [ ] **Step 4: 运行 app 测试与提交**

Run: `go test ./internal/modules/reporting/app -count=1`、`go vet ./internal/modules/reporting/app`、`gofmt -l internal/modules/reporting/app`；Expected PASS。

```powershell
git add internal/modules/reporting/app/ops_params.go internal/modules/reporting/app/view_service.go internal/modules/reporting/app/schedule_service.go internal/modules/reporting/app/ops_params_test.go internal/modules/reporting/app/view_service_test.go internal/modules/reporting/app/schedule_service_test.go
git commit -m "feat(stage-4f-2a): add report view and schedule services"
```

---

### Task 6: app Worker、Dashboard 服务与权限/字段遮蔽（TDD）

**Files:**
- Create: `internal/modules/reporting/app/dashboard_service.go`、`worker.go`
- Create: `internal/modules/reporting/app/dashboard_service_test.go`、`worker_test.go`

- [ ] **Step 1: Dashboard 服务（TDD）**

`dashboard_service.go`：
```go
type DashboardService struct {
    repo domain.DashboardRepository
    now  func() time.Time
}
func NewDashboardService(repo domain.DashboardRepository) *DashboardService
func (s *DashboardService) Summary(ctx context.Context) (*domain.DashboardSummary, error)
```
行为：
- actor 必须存在（tenant/user 非空；缺失 `ErrInvalidInput`）；`perm := func(code string) bool { return actor.IsSuperAdmin || actor.HasPermission(code) }`（或直接 actor.HasPermission 若包含 superadmin；实现确认 auth.Actor 语义后二者一致，显式 OR 更安全）。
- `query := domain.DashboardQuery{SalesOrders: perm("sales.order.read"), PurchaseOrders: perm("purchase.order.read"), Inventory: perm("inventory.balance.read"), InventoryAlerts: perm("inventory.alert.read"), Invoices: perm("finance.invoice.read"), Payments: perm("finance.payment.read")}`。
- `access := requestAccess(ctx)`（复用 access.go；缺失默认拒绝）。
- 若 `query` 全 false：不调用 repo，返回 `&DashboardSummary{GeneratedAt: now.UTC(), Month: now.UTC().Format("2006-01")}`（所有分区 nil）。
- 否则 `metrics, err := s.repo.DashboardMetrics(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, query, now.UTC())`；err 返回 wrapped（handler 映射 500，日志记录）。
- 组装：
  - SalesOrders 仅当 query.SalesOrders 非 nil：`{Count, BaseTotal: metrics.SalesOrderBaseTotal}`（repo 已 4 位）。
  - PurchaseOrders 同理。
  - Inventory 当 query.Inventory：`Metric{MaterialCount}`；`switch access.ReadMode("inventory.balance","avg_cost") { case ReadAllow: v:=metrics.InventoryTotalValue; TotalValue=&v; case ReadMask: v:=fieldperm.MaskedValue; TotalValue=&v; default: /*deny -> 省略*/ }`。
  - InventoryAlerts 当 query.InventoryAlerts：`{OpenCount}`。
  - Finance 当 query.Invoices || query.Payments：`f := &domain.FinanceMetric{}`；若 Invoices：按 `access.ReadMode("finance.invoice","total_amount")` allow→`AROutstanding=&metrics.AROutstanding`/`APOutstanding=&...`；mask→两个都 `"***"`；deny→省略；若 Payments：`ReceiptCount=&metrics.ReceiptCount; PaymentCount=&metrics.PaymentCount`（本地变量取址需复制避免循环变量问题；用 helper `intPtr`）；金额同理 `access.ReadMode("finance.payment","amount")` allow→`ReceiptsBase=&...`, `PaymentsBase=&...`；mask→两个 `"***"`；deny→省略。`Finance = f`（即使对象只有 counts 或空对象也非 nil，只要至少一个有权限模块）。
  - 其他无权分区 nil。`GeneratedAt=now.UTC()`, `Month=now.UTC().Format("2006-01")`。
- `dashboard_service_test.go`（fake repo 捕获 query/scope/tenant/now，返回固定 metrics）：无权限不调用 repo 所有分区 nil；每类权限单独出现时只有对应分区非 nil；finance 仅 invoice/仅 payment/两者；allow/mask/deny 对 5 个金额字段（deny 省略 key，mask `"***"`，allow 值）；计数不受 mask/deny 影响；缺失 fieldperm 上下文默认拒绝金额；superadmin 全权限 + AllowAll；scope 传递 filter；actor 缺失错误；repo 错误透传；JSON 序列化验证 deny key 不出现（`json.Marshal` 后不含字段名）、counts 为 0 仍出现（`receipt_count:0` 等）、分区 null。
Run `go test ./internal/modules/reporting/app -run TestDashboardService -count=1`。

- [ ] **Step 2: Worker（TDD）**

`worker.go` 定义：
```go
type ExportRunner interface {
    Export(ctx context.Context, key, format string, raw map[string]string) (*ExportFile, error)
}

type OwnerContextLoader interface {
    LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error)
}

type AuditRecorder interface {
    Record(ctx context.Context, input systemapp.AuditInput) error
}

type WorkerConfig struct {
    Interval   time.Duration
    BatchSize  int
    Retention  int
    StaleAfter time.Duration
}

type WorkerDeps struct {
    Schedules domain.ScheduleRepository
    Exporter  ExportRunner
    Storage   storage.Store
    Actors    OwnerContextLoader
    Audit     AuditRecorder
    Now       func() time.Time
    Log       *slog.Logger
}

type Worker struct { deps WorkerDeps; cfg WorkerConfig }
func NewWorker(deps WorkerDeps, cfg WorkerConfig) *Worker
func (w *Worker) Run(ctx context.Context) error // 立即 Tick 一次，然后按 cfg.Interval ticker 循环；Tick 错误 log.Error 并继续；ctx.Done 返回 nil
func (w *Worker) Tick(ctx context.Context) error
```
`Tick` 实现：
```go
now := w.deps.Now().UTC()
if n, err := w.deps.Schedules.RecoverStaleRuns(ctx, now.Add(-w.cfg.StaleAfter), now); err != nil {
    return fmt.Errorf("recover stale runs: %w", err)
} else if n > 0 { log }
if n, err := w.deps.Schedules.EnqueueDueSchedules(ctx, now, w.cfg.BatchSize); err != nil {
    return fmt.Errorf("enqueue due schedules: %w", err)
}
runs, err := w.deps.Schedules.ClaimPendingRuns(ctx, now, w.cfg.BatchSize)
if err != nil { return fmt.Errorf("claim pending runs: %w", err) }
for _, run := range runs { w.executeRun(ctx, run) }
return nil
```
`executeRun(ctx, run)`：
- `ownerCtx, err := w.deps.Actors.LoadOwnerContext(ctx, run.TenantID, run.OwnerID)`；若 err：若 `errors.Is(err, authmw.ErrActorUnavailable)` → `fail(run,"owner unavailable or inactive")`（不直接导入 authmw 也可用预定义 error？Worker app 导入 authmw 以判断 ErrActorUnavailable；允许）；否则 log error，fail `"owner permission load failed"`。
- actor, ok := auth.ActorFrom(ownerCtx)；若 !ok 或 `!actor.IsSuperAdmin && (!actor.HasPermission("report.read") || !actor.HasPermission("report.export"))` → fail `"owner lacks report permission"`。
- `file, err := w.deps.Exporter.Export(ownerCtx, run.ReportKey, run.Format, run.Params)`；错误映射：
  - `domain.ErrReportNotFound` → `"report not found"`
  - `domain.ErrInvalidInput` → `"invalid report params"`
  - `domain.ErrExportTooLarge` → `fmt.Sprintf("report export exceeds %d rows", domain.ExportRowLimit)`
  - 其他：log error → `"export failed"`；调用 fail。
- `storageKey := fmt.Sprintf("tenant/%s/reports/%s/%s.%s", run.TenantID, run.ScheduleID, run.ID, run.Format)`；`Put(ownerCtx, key, bytes.NewReader(file.Body), int64(len(file.Body)), file.ContentType)`；失败 log → fail `"storage write failed"`。
- `now := w.deps.Now().UTC()`；`completion := domain.RunCompletion{StorageKey: storageKey, Filename: file.Filename, ContentType: file.ContentType, SizeBytes: int64(len(file.Body)), RowCount: file.RowCount, FinishedAt: now}`；`err := Schedules.CompleteRunSuccess(ownerCtx, run.ID, completion)`；失败 log + 尝试 `Storage.Delete(ownerCtx, storageKey)` + 返回（不审计？可以仍返回；不要重复标失败因为 DB 更新失败）。
- 审计（成功更新后）：若 `w.deps.Audit != nil`：`err := Audit.Record(ownerCtx, systemapp.AuditInput{Action:"report.export", ResourceType:"report", ResourceID: run.ReportKey, After: map[string]any{"report_key":run.ReportKey,"format":file.Format,"params":file.Params,"row_count":file.RowCount,"schedule_id":run.ScheduleID,"run_id":run.ID,"trigger":string(run.Trigger)}})`；失败 log（不失败 run）。
- 保留清理：`keys, err := Schedules.PruneRuns(ownerCtx, run.TenantID, run.ScheduleID, w.cfg.Retention)`；失败 log；否则对每个 `key != ""` 调用 `Storage.Delete(ownerCtx, key)`，失败 log。
- `fail(run, message)`：`if err := Schedules.CompleteRunFailure(ctx, run.ID, message, w.deps.Now().UTC()); err != nil { log }`；不记录数据/SQL 到 message。日志含 run_id/schedule_id/message（不含报表行）。
- `worker_test.go`（fakes）：Tick 顺序/认领批次/空列表；到期方案由 fake Enqueue 返回；成功执行：导出调用使用 actorCtx（fake exporter 可检查 fieldperm/actor 存在、参数/格式）、storage Put key 内容、CompleteRunSuccess 字段、Audit 参数含 schedule_id/run_id/trigger 且无行数据、PruneRuns 调用及返回 key 删除；导出错误 4 类映射与未知错误脱敏；owner loader 失败 ErrActorUnavailable/其他；权限撤销（actor 权限不含 report.read/export）失败；storage Put 失败失败；CompleteRunSuccess 失败清理已写文件；审计失败不改变成功状态；Prune 失败不影响成功；保留清理保留 pending/running 由 fake 断言（fake Prune 可记录）；Recover/Enqueue/Claim 错误返回；`Run` 在取消 context 时退出（用短 Interval 与 cancel，不 sleep 过长）。
Run `go test ./internal/modules/reporting/app -count=1`。

- [ ] **Step 3: 提交**

```powershell
git add internal/modules/reporting/app/dashboard_service.go internal/modules/reporting/app/worker.go internal/modules/reporting/app/dashboard_service_test.go internal/modules/reporting/app/worker_test.go
git commit -m "feat(stage-4f-2a): add report export worker and dashboard service"
```

---

### Task 7: HTTP 路由、下载、Dashboard、API/Worker 接线

**Files:**
- Create: `internal/modules/reporting/http/ops_handler.go`
- Modify: `internal/modules/reporting/http/handler.go`（扩展 `handleError`）
- Create: `internal/modules/reporting/http/ops_handler_test.go`（尽可能覆盖处理器单元测试；不可行时至少测试 `requestParams`/错误映射/下载头）
- Modify: `cmd/api/main.go`、`cmd/worker/main.go`

- [ ] **Step 1: 扩展错误映射与 Ops Handler**

`handler.go` 的 `handleError` 增加：
```go
case errors.Is(err, domain.ErrNotFound):
    httpx.Error(c, http.StatusNotFound, httpx.CodeNotFound, "resource not found")
case errors.Is(err, domain.ErrForbidden):
    httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "forbidden")
case errors.Is(err, domain.ErrConflict):
    httpx.Error(c, http.StatusConflict, "CONFLICT", err.Error())
```
注意保持 `ErrReportNotFound` 分支先于通用 `ErrNotFound`（两者独立变量；当前 `ErrReportNotFound` 保持 404 "report not found"）。

`ops_handler.go`：
```go
type OpsHandler struct {
    views      *app.ViewService
    schedules  *app.ScheduleService
    dashboard  *app.DashboardService
    store      storage.Store
    audit      *systemapp.AuditService
    log        *slog.Logger
}
func RegisterOperations(
    group *gin.RouterGroup,
    views *app.ViewService,
    schedules *app.ScheduleService,
    dashboard *app.DashboardService,
    store storage.Store,
    audit *systemapp.AuditService,
    log *slog.Logger,
)
```
路由（挂 `protected`，位于 `auth`/`fieldmw`/`idempotency` 之后）：
- `GET /report-views` → `read` → listViews
- `POST /report-views` → `read` → createView
- `PUT /report-views/:id` → `read` → updateView
- `DELETE /report-views/:id` → `read` → deleteView
- `GET /report-schedules` → `read` → listSchedules
- `POST /report-schedules` → `read`, `report.export` → createSchedule
- `GET /report-schedules/:id` → `read` → getSchedule
- `PUT /report-schedules/:id` → `read`, `report.export` → updateSchedule
- `DELETE /report-schedules/:id` → `read`, `report.export` → deleteSchedule
- `POST /report-schedules/:id/run-now` → `read`, `report.export` → runSchedule
- `GET /report-schedules/:id/runs` → `read` → listRuns
- `GET /report-runs/:id/download` → `read`, `report.export` → downloadRun
- `GET /dashboard/summary` → 无额外 RequirePermission（仅 protected 组认证）→ dashboardSummary
（其中 `read = authmw.RequirePermission("report.read")`，`export := authmw.RequirePermission("report.export")`。）

请求/响应：
- JSON body 解码使用 `json.NewDecoder(c.Request.Body)`，`DisallowUnknownFields()`（可选但推荐）；非法 JSON/字段类型 → 400 `BAD_REQUEST`（message 不泄露内部）；struct：
  - `viewRequest { Name string; ReportKey string `json:"report_key"`; Params map[string]string; IsShared bool `json:"is_shared"` }`
  - `scheduleRequest { Name, ReportKey, Format, Frequency string; Params map[string]string; Hour *int; Minute *int; DayOfWeek *int; DayOfMonth *int; Enabled *bool }`
- `listViews`：`q := c.Query("report_key")`；调用 `views.List`；`httpx.OK(c, gin.H{"items": views})`（非 nil slice 保证 `[]`）。
- `createView`：调用 `views.Create`；成功记审计 `report.view.create`（resource_type `report_view`, resource_id view.ID, after map `{id,name,report_key,params,is_shared}`；使用 `h.recordAudit` 带 RequestID/IP/UA）；`httpx.Created(c, view)`；`updateView` 审计 `report.view.update`；`deleteView` 先 `views.Delete` 成功后审计 `report.view.delete` after `{id}`，返回 `httpx.OK(c, gin.H{"id": id})`。
- `listSchedules`：`schedules.List` → `{items}`；`getSchedule` → `httpx.OK`；`createSchedule`/`updateSchedule`：解码→调用→审计 `report.schedule.create`/`update`（after 含 `id,name,report_key,params,format,frequency,hour,minute,day_of_week,day_of_month,enabled,next_run_at`）→ 201/200 schedule；`deleteSchedule` → `schedules.Delete` → 审计 `report.schedule.delete` after `{id}` → 200 `{id}`；`runSchedule` → `schedules.RunNow` → 审计 `report.schedule.run` after `{run_id,schedule_id,trigger}` → `httpx.Accepted(c, run)`；`listRuns`：解析 `page`/`page_size`（默认 1/20，整数非法/<1/>200 返回 400），`schedules.Runs` → `{items,total,page,page_size}`（items 非 nil）；`downloadRun`：`run, err := schedules.RunForDownload`；`rc, err := store.Get(ctx, run.StorageKey)`；若 `errors.Is(err, storage.ErrNotFound)` → 404 `NOT_FOUND` "report file not available"；其他 err → 500 日志；headers：`Content-Type`（run.ContentType 非空否则 `application/octet-stream`）、`Content-Disposition: attachment; filename="<run.Filename>"`、`Content-Length`（run.SizeBytes 若 >0；否则省略由 net/http 处理或计算？设置已知 size_bytes），`c.Status(200)` 后将 `io.Copy(c.Writer, rc)`；错误在设置 headers 前处理；复制失败仅日志。审计下载？不需要（运行生成时已审计）。
- `dashboardSummary`：调用 `dashboard.Summary` → `httpx.OK(c, summary)`；无额外权限；`handleError` 映射 500。
- 审计 helper：`recordAudit(c, action, resourceType, resourceID string, after any)` 参考现有 handler；审计失败 `h.log.Error`，不影响响应。

- [ ] **Step 2: `cmd/api/main.go` 接线**

- 加载 config 已有 `cfg`；构建本地存储 `reportStore, err := localfs.New(cfg.Reporting.StorageDir)`；失败 `slog.Error`/`os.Exit(1)`。
- 构造 repositories：`viewRepository := reportingpostgres.NewViewRepository(db)`、`scheduleRepository := reportingpostgres.NewScheduleRepository(db)`、`dashboardRepository := reportingpostgres.NewDashboardRepository(db)`；services：`reportingapp.NewViewService(viewRepository)`、`reportingapp.NewScheduleService(scheduleRepository, reportStore, log)`、`reportingapp.NewDashboardService(dashboardRepository)`；在现有 `reportinghttp.Register(protected, reportService, auditService, log)` 之后调用 `reportinghttp.RegisterOperations(protected, viewService, scheduleService, dashboardService, reportStore, auditService, log)`。
- 确认 `protected` 中间件链保持不变（auth/fieldmw/idempotency），新路径不加入 `fieldperm` 路径映射。

- [ ] **Step 3: `cmd/worker/main.go` 重写**

```go
func main() {
    _ = godotenv.Load()
    cfg, err := config.Load(); if err != nil { slog.Error(...); os.Exit(1) }
    log := logger.New(cfg.Log.Level)
    if !cfg.DB.Enabled { slog.Error("worker requires database; set DB_ENABLED=true"); os.Exit(1) }
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()
    pool, err := database.Open(ctx, cfg) // 使用 internal/platform/database 现有打开函数；若签名不同按现有 cmd/api 方式创建 pgxpool
    if err != nil { log.Error(...); os.Exit(1) }
    defer pool.Close()
    store, err := localfs.New(cfg.Reporting.StorageDir); if err != nil { ...; os.Exit(1) }
    // system repositories: userRepository, roleRepository, orgRepository, dataScopeRepository, fieldPolicyRepository, auditRepository（名称参考 cmd/api/main.go 构造方式）
    auditService := systemapp.NewAuditService(auditRepository)
    deps := authmw.ActorDeps{Users: userRepository, Roles: roleRepository, Orgs: orgRepository, DataScopes: dataScopeRepository, Fields: fieldPolicyRepository}
    loader := &authmw.ContextLoader{Deps: deps} // Task 2 实现 LoadOwnerContext 适配器（见下）
    reportRepository := reportingpostgres.NewReportRepository(pool)
    reportService := reportingapp.NewReportService(reportRepository)
    scheduleRepository := reportingpostgres.NewScheduleRepository(pool)
    worker := reportingapp.NewWorker(reportingapp.WorkerDeps{
        Schedules: scheduleRepository, Exporter: reportService, Storage: store,
        Actors: loader, Audit: auditService, Now: time.Now, Log: log,
    }, reportingapp.WorkerConfig{
        Interval: cfg.Reporting.WorkerInterval, BatchSize: cfg.Reporting.WorkerBatchSize,
        Retention: cfg.Reporting.RunRetention, StaleAfter: cfg.Reporting.RunStaleAfter,
    })
    log.Info("report worker started", ...)
    if err := worker.Run(ctx); err != nil { log.Error(...); os.Exit(1) }
    log.Info("worker stopped")
}
```
- **Task 2 需同时实现 `authmw.ContextLoader`**（实现 reporting app 的 `LoadOwnerContext(ctx, tenantID, userID) (context.Context, error)`）：`type ContextLoader struct { Deps ActorDeps }`；调用 `LoadOwnerContext` 并丢弃 actor 返回 ctx；错误包装保留 `ErrActorUnavailable`（`errors.Is`）。Task 2 `actor.go` 中一并定义并在 `actor_test.go` 测试。若 `cmd/api` 的 database 打开方式与上述不同，按现有 `cmd/api/main.go` 实际代码适配（`pgxpool.New` + `Ping` 等）。

- [ ] **Step 4: 验证与提交**

Run: `go build ./...`、`go test ./internal/modules/reporting/... ./internal/platform/... -count=1`、`go vet ./...`、`gofmt -l internal/modules/reporting internal/platform/httpmw`。Expected PASS。
注意 `fieldmw`/`idempotency` 对新增 GET/POST 路由的兼容：POST `/report-schedules` 与 `/run-now` 加入幂等保护后，无 `Idempotency-Key` 时默认 `Required=false` 直接放行；有 key 时按现有幂等逻辑处理；测试见 Task 10。

```powershell
git add internal/modules/reporting/http cmd/api/main.go cmd/worker/main.go
git commit -m "feat(stage-4f-2a): expose reporting operations dashboard and wire worker"
```

---

### Task 8: SDK 扩展、Dashboard API 与 OpenAPI 1.14.0

**Files:**
- Modify: `packages/sdk/src/reporting.ts`、`packages/sdk/src/index.ts`
- Create: `packages/sdk/src/dashboard.ts`
- Modify: `api/openapi.yaml`
- Modify: `scripts/test/check-frontend.mjs`（SDK/OpenAPI 静态断言，前端页面断言在 Task 9 补齐）

- [ ] **Step 1: SDK `reporting.ts` 新增类型与方法**

类型见 spec §7.1（严格对齐后端 JSON tag；`ReportScheduleRun.StorageKey` 不导出；`params: Record<string,string>`）。新增方法：
```ts
views(params?: { report_key?: string }): Promise<ReportView[]> // GET /report-views + query; 解包 result.items ?? []
createView(input: ReportViewInput): Promise<ReportView> // api.post('/report-views', input)
updateView(id: string, input: ReportViewInput): Promise<ReportView> // api.put(`/report-views/${encodeURIComponent(id)}`, input)
deleteView(id: string): Promise<{ id: string }> // api.delete
schedules(): Promise<ReportSchedule[]> // GET /report-schedules 解包 items
schedule(id: string): Promise<ReportSchedule>
createSchedule(input: ReportScheduleInput): Promise<ReportSchedule> // api.post('/report-schedules', input)
updateSchedule(id: string, input: ReportScheduleInput): Promise<ReportSchedule>
deleteSchedule(id: string): Promise<{ id: string }>
runSchedule(id: string): Promise<ReportScheduleRun> // api.post(`/report-schedules/${encodeURIComponent(id)}/run-now`)
scheduleRuns(id: string, params?: { page?: number; page_size?: number }): Promise<ReportScheduleRunList>
downloadRun(id: string): Promise<DownloadFile> // api.download(`/report-runs/${encodeURIComponent(id)}/download`)
```
`buildQuery` 现有类型 `ReportParams` 可兼容数字/字符串；`views`/`scheduleRuns` 直接传对象。

- [ ] **Step 2: `dashboard.ts` 与导出**

```ts
import { api } from './client'

export interface SalesOrderMetric { count: number; base_total: string }
export interface PurchaseOrderMetric { count: number; base_total: string }
export interface InventoryMetric { material_count: number; total_value?: string }
export interface InventoryAlertMetric { open_count: number }
export interface FinanceMetric {
  ar_outstanding?: string
  ap_outstanding?: string
  receipt_count?: number
  receipts_base?: string
  payment_count?: number
  payments_base?: string
}
export interface DashboardSummary {
  generated_at: string
  month: string
  sales_orders: SalesOrderMetric | null
  purchase_orders: PurchaseOrderMetric | null
  inventory: InventoryMetric | null
  inventory_alerts: InventoryAlertMetric | null
  finance: FinanceMetric | null
}
export const dashboardApi = {
  summary: (): Promise<DashboardSummary> => api.get<DashboardSummary>('/dashboard/summary')
}
```
`index.ts` 追加 `export * from './dashboard'`。

- [ ] **Step 3: OpenAPI 1.14.0**

- `info.version: 1.14.0`；描述追加 Stage 4F-2A（保存视图、固定频率定时导出/Worker/本地存储下载、真实 Dashboard、无新权限码、`REPORT_RUN_*` 等）。
- 新增 paths（放在 `/reports*` 附近或 `/components` 前）：
  - `/report-views` GET（`report_key` query；200 `{items:[ReportView]}`；401/403）、POST（ReportViewInput；201 ReportView；400/401/403/409）
  - `/report-views/{id}` PUT（200 ReportView；400/401/403/404/409）、DELETE（200 `{id}`；401/403/404）
  - `/report-schedules` GET（200 `{items:[ReportSchedule]}`）、POST（ReportScheduleInput；201；400/401/403/409；`Idempotency-Key` optional header）
  - `/report-schedules/{id}` GET/PUT/DELETE
  - `/report-schedules/{id}/run-now` POST（202 ReportScheduleRun；400/401/403/404；`Idempotency-Key`）
  - `/report-schedules/{id}/runs` GET（`Page`/`PageSize` refs；200 `ReportScheduleRunList`）
  - `/report-runs/{id}/download` GET（200 声明真实媒体类型 `text/csv` 与 XLSX MIME、可选 `application/octet-stream` 回退，binary schema + `X-Permission-Version` + `Content-Disposition`/`Content-Length`；400/404/401/403 JSON）
  - `/dashboard/summary` GET（200 `DashboardSummary` + `X-Permission-Version`；401）
  - 所有 200/201/202 受保护响应带 `X-Permission-Version` 引用；错误用 `ApiResponse`。
- 新增 schemas：`ReportView`、`ReportViewInput`、`ReportSchedule`、`ReportScheduleInput`、`ReportScheduleRun`、`ReportScheduleRunList`、`DashboardSummary`、`SalesOrderMetric`、`PurchaseOrderMetric`、`InventoryMetric`、`InventoryAlertMetric`、`FinanceMetric`；可空字段 `type: [object, 'null']` 或 `nullable`（沿用现有 OpenAPI 3.1 风格，确保 goccy YAML 解析与 ref 解析均通过）。枚举：format csv/xlsx、frequency daily/weekly/monthly、trigger scheduled/manual、status pending/running/succeeded/failed。
- 更新 `scripts/test/check-frontend.mjs` 版本断言 `1.13.0 → 1.14.0` 与新增 paths/schemas/SDK 断言（`report-views`、`report-schedules`、`report-runs`、`/dashboard/summary`、`reportingApi.views`/`schedules`/`runSchedule`/`downloadRun`、`dashboardApi`、`DashboardSummary` 等）。
- 验证：`pnpm typecheck:web`、`pnpm test:frontend`；临时 Go 程序用 `github.com/goccy/go-yaml` 解析 OpenAPI，断言 version=1.14.0、新路径/schema 存在、全部 `$ref` 可解析（记录统计后删除临时文件）。

- [ ] **Step 4: 提交**

```powershell
git add packages/sdk/src/reporting.ts packages/sdk/src/dashboard.ts packages/sdk/src/index.ts api/openapi.yaml scripts/test/check-frontend.mjs
git commit -m "feat(stage-4f-2a): add reporting operations SDK and OpenAPI 1.14.0"
```

---

### Task 9: 前端（保存视图、定时导出页、真实 Dashboard、路由菜单与静态检查）

**Files:**
- Modify: `apps/web/src/views/reporting/ReportCenterView.vue`
- Create: `apps/web/src/views/reporting/ReportScheduleView.vue`
- Modify: `apps/web/src/views/DashboardView.vue`
- Modify: `apps/web/src/router/index.ts`、`apps/web/src/layouts/DefaultLayout.vue`
- Modify: `scripts/test/check-frontend.mjs`

- [ ] **Step 1: `ReportCenterView.vue` 保存视图**

在筛选区/工具栏增加视图区域（样式简洁，沿用 Element Plus）：
- 状态：`views = ref<ReportView[]>([])`, `viewsLoading`, `viewsError`, `viewSequence`, `selectedViewId`, `viewDialogVisible`, `viewSaving`, `viewForm = reactive({ name: '', isShared: false })`, `editingView = ref<ReportView | null>(null)`（新增/更新共用或独立按钮）。
- 加载：`loadViews()` 在加载当前报表 metadata 后（`selectReport`/`loadMetadata` 成功或 `reloadSelectedReport`、权限版本刷新后）以 `viewSequence` 序号请求 `reportingApi.views({ report_key: activeKey })`，错误显示提示/重试，空不显示错误；切换报表或权限刷新时丢弃过期响应。
- UI：当前报表视图下拉/列表（显示名称、共享标签），点击应用：将 `view.params` 写入 `formValues`（未在视图中的已声明参数重置为 `''` 或 metadata 默认值？按 spec：视图只存显式参数，应用时重置表单为默认值再覆盖视图 params，然后设置 `appliedParams` 为视图 params（仅声明参数非空），`page=1`，调用 `loadData()`；不要重新触发 `applyFilters` 的草稿校验；日期范围校验视图已由后端保存保证）。
- 按钮：“保存视图”打开对话框（名称输入、是否共享 checkbox）；**显式参数跟踪**：表单控件 `@input`/`@change` 标记对应参数为显式；元数据默认值仅用于查询初值/显示，不自动视为显式；应用视图时显式集合重置为视图 `params` 中声明的非空 key；重置筛选/切换报表清空显式集合。使用 `explicitSnapshotParams()`（仅已声明且显式非空的规范化参数）提交 `reportingApi.createView({name, report_key: activeKey, params: explicitSnapshotParams(), is_shared})`（摘要类报表同样检查 start_date/end_date 成对）；成功关闭、刷新列表、`ElMessage.success`；409/400 显示错误消息。对当前选中的本人视图显示“更新视图”（用当前 `explicitSnapshotParams()` 调用 `updateView`）、“删除”（确认后 `deleteView`，成功清空选中并刷新）；共享且非本人视图只显示“应用”，不显示更新/删除；手动查询/重置时清空选中视图高亮。
- 所有视图写操作仍由 `report.read` 页面访问；权限刷新时重新加载视图列表（保持当前报表与已应用参数）；切换报表时清空选中视图并重载列表。
- `snapshotParams()` 复用 `currentParams(false)`（仅声明参数非空，trim）；视图新建/更新错误处理 `ElMessage.error`。

- [ ] **Step 2: `ReportScheduleView.vue` 与路由/菜单**

路由（`apps/web/src/router/index.ts`）：
```ts
{
  path: 'report-schedules',
  name: 'report-schedules',
  component: () => import('@/views/reporting/ReportScheduleView.vue'),
  meta: { title: '定时导出', permission: 'report.read' }
},
```
菜单（`DefaultLayout.vue`）：在“报表中心”菜单项之后增加 `<el-menu-item v-if="authStore.hasPermission('report.read')" index="/report-schedules">`，图标可用 `Timer`（从 `@element-plus/icons-vue` 导入，确认存在）或 `Clock`，文本“定时导出”。

页面功能：
- `PageHeader title="定时导出" description="..."`；`canExport = computed(() => authStore.hasPermission('report.export'))`；新建按钮在 `!canExport` 时禁用并显示提示“需要导出权限（report.export）”。
- 加载：`loadSchedules()` 调用 `reportingApi.schedules()`（`scheduleSeq` 序号）；错误 `el-alert` + 重试；空态 `el-empty`。
- 表格列：名称、报表（key/标题可映射 catalog title）、格式（CSV/XLSX）、频率描述（每日/每周/每月 + 时间，weekly/monthly 附 day 字段）、启用状态 `el-tag`、`next_run_at`/`last_run_at` 格式化、操作：
  - 编辑（canExport；打开对话框加载现有值）、启用/禁用（canExport；调用 `updateSchedule` 全量提交并将 `enabled` 切换，保留其他字段；成功后刷新）、立即执行（canExport；`reportingApi.runSchedule(id)` → `ElMessage.success` 并刷新运行记录/列表）、运行记录（打开抽屉/对话框）、删除（`ElMessageBox.confirm` → `deleteSchedule` → 刷新）。
- 新建/编辑对话框：
  - `name` 输入；报表 `el-select` 来自 `reportingApi.catalog()`（加载失败提示）；格式 `el-radio-group`/select CSV/XLSX；频率 select daily/weekly/monthly；hour/minute 数字输入/select（0–23/0–59）；weekly 显示 `day_of_week` 1–7（label 周一..周日），monthly 显示 `day_of_month` 1–28；`enabled` switch；参数区域按选定报表 metadata 动态渲染（需调用 `reportingApi.get(reportKey)` 与 `reportingApi.options()`；日期/ UUID/枚举/字符串控件与 ReportCenterView 一致，选项映射同现有逻辑）。**表单参数初始化不得复制 `param.default_value`**：新方案各声明参数为空字符串，编辑时仅回填已保存的 `schedule.params`；默认值仅以 placeholder/说明展示（如“默认 X，留空按执行时计算”），摘要类报表日期成对校验基于实际提交参数。保存构造 `ReportScheduleInput`（params 只含非空字符串 map；空日期/`as_of` 省略以在每次执行时按当前时间计算滚动默认；不发送 `day_of_week`/`day_of_month` 若非对应频率，传 null 或省略）→ `createSchedule`/`updateSchedule`；成功后关闭并 `loadSchedules()`；400/409 消息展示；提交中 loading。
- 运行记录对话框：打开时调用 `reportingApi.scheduleRuns(id, { page, page_size: 20 })`；表格展示状态（标签颜色 pending/running/succeeded/failed）、trigger、创建/开始/结束时间、row_count、size_bytes、error_message；`succeeded` 行显示“下载”按钮（需 `canExport`）调用 `reportingApi.downloadRun(run.id)` 触发浏览器下载（object URL + `setTimeout` revoke）；分页控件；刷新按钮；请求序号丢弃过期响应；失败行显示 error_message（无 error 显示 `-`）。
- 权限刷新：`watch(() => authStore.permissionVersion, ...)` 重新加载列表/目录（保留对话框状态或关闭对话框）；`canExport` 随 store 计算响应式更新，权限撤销时关闭新建/编辑对话框并禁用相关操作。
- 请求序号：`scheduleSeq`、`catalogSeq`、`optionsSeq`、`runsSeq`，过期响应丢弃；日期显示用本地格式化 helper。

- [ ] **Step 3: `DashboardView.vue` 真实指标**

```vue
<template>
  <div>
    <PageHeader title="工作台" description="订单、库存与财务摘要（按当前权限与数据范围实时计算）">
      <el-button :loading="loading" @click="loadSummary">刷新</el-button>
    </PageHeader>
    <el-alert v-if="error" type="error" :title="error" show-icon :closable="false">...</el-alert>
    <div v-else v-loading="loading" class="dashboard">
      <!-- 根据 summary 分区渲染卡片；null 分区不渲染 -->
      <!-- 交付模式卡片始终显示 appStore.deliveryModeLabel -->
      <!-- 若无任何可见业务卡片显示 el-empty "暂无可查看的经营指标" -->
    </div>
  </div>
</template>
```
脚本：`import { onMounted, ref, computed } from 'vue'`、`dashboardApi`、`useAppStore`；`summary = ref<DashboardSummary | null>(null)`, `loading`, `error`, `requestSeq`；`loadSummary()` 使用序号请求 `dashboardApi.summary()`，错误设置 error（清除旧 summary）；`onMounted(loadSummary)`；格式化金额/时间 helper；`displayMetric(value)` 对 `undefined` 返回 `'按字段权限隐藏'`、`'***'` 原样、其它原样。卡片内容：
- 销售订单（本月）：`summary.sales_orders.count` 单 / `base_total`；
- 采购订单（本月）：`summary.purchase_orders.count` 单 / `base_total`；
- 库存：在库物料 `material_count`；库存价值取 `total_value`（undefined 显示隐藏提示、`***` 原样）；
- 库存预警：未处理 `open_count`；
- 财务：未结应收/应付（各自 undefined 隐藏提示、`***` 原样）；本月收款/付款（各 `count` 笔 + 金额 key，缺失显示隐藏提示）；若 finance 对象为空显示“金额按字段权限隐藏”提示；
- 交付模式卡片：`appStore.deliveryModeLabel`。
保留 `watch` 权限版本？可选；可随页面刷新/路由重新加载。请求序号防过期响应。
- 删除旧骨架静态卡片列表/旧 `PageHeader` 描述。

- [ ] **Step 4: `check-frontend.mjs` 断言**

新增：
- 路由：`path: 'report-schedules'`、`report-schedules`、`ReportScheduleView.vue`、`report.read`。
- 菜单：`index="/report-schedules"`、`定时导出`、`report.read`。
- SDK：`reportingApi` 新方法名、`report-views`、`report-schedules`、`run-now`、`report-runs`、`downloadRun`、`dashboard.ts`、`dashboardApi`、`DashboardSummary`、`index.ts` 导出 `./dashboard`。
- OpenAPI 版本/新路径/schema（Task 8 已加，可检查完整性）。
- `ReportCenterView.vue`：`reportingApi.views`、`createView`、`updateView`、`deleteView`、`保存视图`、`共享`、`viewSequence`。
- `ReportScheduleView.vue`：`reportingApi.schedules`、`createSchedule`、`updateSchedule`、`deleteSchedule`、`runSchedule`、`scheduleRuns`、`downloadRun`、`定时导出`、`运行记录`、`立即执行`、`report.export`、`el-empty`、`el-alert`、`scheduleSeq`。
- `DashboardView.vue`：`dashboardApi.summary`、`sales_orders`、`purchase_orders`、`inventory_alerts`、`finance`、`经营指标`、`el-alert`、`deliveryModeLabel`、`requestSeq`（或实际序号变量名）。
- `package.json` 断言后续 Task 10 加 `test:api:stage4f2`。

- [ ] **Step 5: 验证与提交**

Run: `pnpm typecheck:web`、`pnpm test:frontend`、`pnpm build:web`；Expected PASS（修复 TS 类型/模板问题后）。
```powershell
git add apps/web/src/views/reporting/ReportCenterView.vue apps/web/src/views/reporting/ReportScheduleView.vue apps/web/src/views/DashboardView.vue apps/web/src/router/index.ts apps/web/src/layouts/DefaultLayout.vue scripts/test/check-frontend.mjs
git commit -m "feat(stage-4f-2a): add saved views schedule page and live dashboard"
```

---

### Task 10: Stage 4F-2A 接口集成测试、脚本与 package.json

**Files:**
- Create: `tests/api/stage4f2_test.go`
- Create: `scripts/test/stage4f2-api.ps1`
- Modify: `package.json`
- Modify: `scripts/test/check-frontend.mjs`（加入 `test:api:stage4f2` 断言）

- [ ] **Step 1: 测试助手与夹具（`tests/api/stage4f2_test.go`）**

文件头 `//go:build integration`、`package api_test`；复用同包助手（`client`、`stage4ERaw`/`stage4EMustDo`/`stage4EMustArray`/`stage4EExpectError`、`stage4EEnsureRole`/`stage4EEnsureUser`/`stage4ESetRolePermissions`、`stage4EUpsertPolicy`/`stage4EListPolicies`/`stage4EDeletePolicy`、`stage4EAuditLogs`、`stage4EFindAudit`、`stage4BUnique`、`todayUTC`、`listItems`、`findItem`、`text`、`stage4BInt`、`stage4CStringArray`、`stage4FParseCSV`/`stage4FParseXLSX`/`stage4FCell` 等 4F 助手可直接复用；若需从非 4F 文件调用，确认同包可见）。
新增 `stage4F2*` 助手：
- `stage4F2DB(t)`：要求 `DATABASE_URL` 且库名以 `_test` 或 `_clean` 结尾（参考 `stage4FDB`）；pgxpool 连接与 `QueryRow/Exec` helper。
- `stage4F2WaitRun(t, admin, scheduleID, runID string, timeout time.Duration) map[string]any`：每 100ms 轮询 `GET /report-schedules/:id/runs?page_size=100` 找到 runID，直到 `status` 为 `succeeded`/`failed` 或超时；返回 run map；超时 fatal 并输出 runs 摘要。
- `stage4F2WaitNewRun(t, admin, scheduleID string, previousRunIDs map[string]bool, timeout)`：轮询运行列表直到出现新 run（用于 scheduled/run-now）。
- `stage4F2Download(t, c, runID) ([]byte, http.Header)`：GET `/report-runs/:id/download`，读取 headers/body；非 200 用 fatal 输出错误 JSON（或让调用方用 `stage4ERaw` 校验错误）。
- `stage4F2ReqBody` structs/helpers：创建 view/schedule 的 JSON body 构造（字段名与 SDK/OpenAPI 一致）。
- `stage4F2CleanupState`：删除测试创建的视图/方案/运行（通过 API DELETE；失败忽略/断言清理）、角色用户策略/数据范围规则（复用 stage4E cleanup 模式）；注意方案删除会清理文件（用 API DELETE）与运行；测试用户/角色可保留（专用库）。
- 如必要创建额外受限用户/角色（如 `stage4f2_viewer`、`stage4f2_scope_user` 等）并清理其 policies/rules。

`TestStage4F2` 顶层 setup：admin 登录、`db := stage4F2DB(t)`、`now := time.Now().UTC()`、`today := todayUTC()`、`tenantID` 查询；调用 `ensureTestYear(t, admin, now.Year())`、`stage4D1EnsureGLPeriodOpen(t, admin, now.Year(), int(now.Month()))`、`stage4C2EnsurePeriodOpen(t, admin, now.Year(), int(now.Month()))`（同 TestStage4F，测试结束 defer 恢复期间开放）；调用 `stage4B2ADeactivateActiveFlows(t, admin)` 避免审批拦截；调用现有 `stage4FEnsureEastData(t, admin, today)`（`tests/api/stage4f_test.go` 同包助手）确保 DEPT-EAST 有非空库存/订单夹具，供数据范围/字段权限测试使用；清理上轮遗留的 `stage4f2_*` 方案/视图（通过 API 列表删除自己创建的；或专用库脚本每次重置无需）。依次运行 5 个子测试（名字与 spec §8.2 一致）：

**(1) `saved_views_crud_sharing_and_validation`**
- admin 创建销售汇总视图 `{name:"我的销售视图", report_key:"sales-summary", params:{"customer_id": "<CUS-DEMO-001 id>", "start_date":"2026-12-01", "end_date":"2026-12-31"}, is_shared:false}` → 201；响应字段齐全，`is_owner=true`、`owner_name` 非空、params 规范化（UUID 小写、只含显式参数；不包含默认值之外的未传参数；先测试仅传 customer_id 的视图 params 只有 customer_id）；列表按 report_key 过滤可见；同名重复 → 409 `CONFLICT`；未知 report_key → 400；非法 params（`page`、`page_size`、`unknown_param`、非法 UUID/日期/doc_type）→ 400 且 message 含 key；非法名称（空/101 rune）→ 400。
- 更新：PUT 改名/params/is_shared=true → 200；重复名称冲突 409；不存在 id → 404；非法 UUID id → 404 或 400（统一非法 UUID 400，未知合法 UUID 404）。
- 共享/隔离：创建第二用户（有 `report.read`，无 `report.export`）→ GET `/report-views?report_key=sales-summary` 看到 admin 共享视图（`is_shared=true,is_owner=false,owner_name` 非空）+ 自己视图；对 admin 共享视图 PUT/DELETE → 403 `FORBIDDEN`；admin 私有视图对该用户不可见且 PUT/DELETE → 404；第二用户创建自己的视图 → 201（只读权限允许）；无 `report.read` 用户访问 `/report-views` → 403。
- 超管（admin 是否 superadmin？演示 admin 为 superadmin；若需要另建普通用户并提升？直接用 admin 断言可管理他人视图：admin 对第二用户视图 GET 可见（超管返回全部）、PUT/DELETE 成功）。
- 清理创建视图；检查审计 `report.view.create/update/delete` 存在，`after` 含定义且无数据行。

**(2) `schedules_crud_validation_and_owner_isolation`**
- admin 创建 daily 方案：`{name:"每日库存流水", report_key:"inventory-transactions", params:{"warehouse_id": whID}, format:"csv", frequency:"daily", hour: <当前 UTC 小时>, minute: <当前分钟>, enabled:true}` → 201；`next_run_at` 非空且 UTC 秒 0、严格大于当前时间（或至少等于 NextRun 规则；用 `stage4F2ExpectedNextRun` 或断言为未来 24h 内且时刻 hour/minute）；`day_of_week/day_of_month` null；`owner_id=adminID`；`owner_name` 非空；列表包含；同 owner 同名 409。
- 校验 400：name 空/超长；report_key 未知；params 未知/page/非法值；format `pdf`/空；frequency `hourly`；hour 24/-1/缺失；minute 60/-1/缺失；weekly 缺 day_of_week / day_of_week 0/8 / 同时带 day_of_month；monthly 缺 day_of_month / 29 / 同时带 day_of_week；daily 带 day 字段；enabled=false 时 `next_run_at` 为 null。
- weekly/monthly 正常创建：next_run_at weekday/日期与 time 匹配（使用 Go time 计算验证 UTC weekday/hour/minute 与 `After(now)`）。
- PUT 更新：改名/params/format/frequency → 200，next_run_at 重算；重名 409；不存在 404；enabled=false → next_run_at null，再启用 → 未来时间。
- 所有者隔离/权限：创建第二用户 `stage4f2_owner`（org east，密码 Demo@123456）赋予 `report.read`+`report.export`；其 GET `/report-schedules` 不包含 admin 方案；GET/PUT/DELETE/run-now/runs/download admin 方案 → 404；admin（超管）可 GET 该用户方案；仅 `report.read` 用户可 GET 列表/详情/runs，但 POST/PUT/DELETE/run-now/download → 403；无 `report.read` → 403 GET。
- 幂等：POST `/report-schedules` 带 `Idempotency-Key` 重复提交同 body → 第二次返回同响应/id（若现有幂等中间件保护生效；确认 body 时间等导致 next_run_at 相同或只断言同一 id/不重复创建）；`run-now` 带同一 key 重放返回同一 run id 且不新增运行。若幂等重放响应在配置 `Required=false` 下行为与现有模块一致，按现有 4A 测试方式断言（可参考 stage4a/stage3j 幂等测试）。
- DELETE 不存在/他人 → 404；删除成功 200 且后续 GET 404。

**(3) `scheduled_and_manual_export_worker_execution`**
- 使用 admin 创建 inventory-balance 或 inventory-transactions 方案（xlsx/csv），params 可留空或 warehouse 过滤，频率 daily（next_run 故意设为未来以免自动触发）；记录当前时间。
- **run-now**：`POST /report-schedules/:id/run-now` → 202，`status=="pending"`、`trigger=="manual"`、`scheduled_for==nil`、params/format/report_key 快照；`stage4F2WaitRun` 等待 `succeeded`（timeout 10s）；断言 `row_count>0`、`size_bytes>0`、filename 以 `report-<key>-` 开头、content_type 正确；下载文件：`stage4F2Download` 返回 body 与 headers；headers `Content-Type` 匹配、`Content-Disposition` 含 attachment+filename、`Content-Length` 等于 len(body)、`X-Permission-Version` 存在；解析 CSV/XLSX 校验表头/行数与同步导出（用 admin 直接调用同步导出同参数）数据一致（至少表头+行数+合计/关键单元格一致；CSV 公式防护一致）。
- 审计：`stage4EAuditLogs` 查找 `action="report.export"` 且 after_data 含 `schedule_id`/`run_id`/`trigger=="manual"`、不含数据行键；查找 `report.schedule.run` 审计 resource_id=schedule id 且 after `{run_id,schedule_id,trigger}`。
- **定时执行**：SQL `UPDATE erp.report_schedules SET next_run_at = now() - interval '1 minute' WHERE id=$1`；记录旧 next_run_at（或直接比较 scheduled_for 应为更新后的过去值）；轮询运行列表直到出现 `trigger=="scheduled"` 新 run；等待 succeeded；断言 `scheduled_for` 等于设置后的过去 next_run_at（毫秒精度比较或非空且早于 now），schedule `next_run_at` 推进到未来（> now）、`last_run_at` 非空且接近当前时间；再次等待/查询不应产生第二个相同 scheduled_for 运行（等待约 1s 后统计 scheduled run 数 = 预期）；再检查 schedule next_run_at 未变化（没有补跑风暴）。
- 禁用：PUT `enabled=false` → 200 且响应 `next_run_at=null`（数据库约束要求禁用时 next_run_at 为 NULL，Worker 不会认领）；对禁用方案调用 run-now 仍返回 202 并由 Worker 执行成功（不改变 `next_run_at`，保持 null）；再次 PUT `enabled=true` → `next_run_at` 重新计算为未来时间。
- 下载/隔离：第二用户（有 report.read/report.export）对 admin run 的 download/runs/schedule → 404；无 report.export 的用户 download → 403。
- **权限撤销失败**：用受限用户（有 report.read+report.export，创建自己的方案）→ run-now → 等待成功；随后管理员将其角色权限去掉 `report.export`（保留 report.read）→ run-now 等待 `failed`，`error_message=="owner lacks report permission"`（或 spec 约定精确文本），无 filename/storage；再恢复权限或禁用用户 → 另一次 run-now 失败 `"owner unavailable or inactive"`（可选禁用用户场景：管理员 PUT 用户 status disabled；用另一个受限用户验证权限撤销即可；至少覆盖权限撤销；如做禁用，重新启用清理）。
- **删除清理**：记录文件路径/下载 200；DELETE 方案 → 200；运行列表/下载 404；存储目录下对应 `tenant/<tenant>/reports/<scheduleID>/` 无残留（通过 `REPORT_STORAGE_DIR` 环境变量读取目录检查；测试脚本设置该 env 并继承给测试进程；若未设置则跳过文件系统断言或使用 API 404；脚本已设置）。补充：在方案存在 pending/running 运行或刚触发 run-now 时执行 DELETE，等待 Worker 收敛后断言无孤儿文件且运行列表/下载 404（验证删除与完成竞态加锁 + Worker 清理路径；若删除时运行已成功则按返回 keys 清理）。

**(4) `worker_applies_current_permissions_field_data_scope`**
- 创建受限用户角色 `stage4f2_worker_role` + 用户 `stage4f2_worker_user`（org DEPT-EAST，密码 Demo@123456），权限 `["report.read","report.export"]`，清理其 policies/rules；设置角色策略：`inventory.balance.avg_cost=mask`、`inventory.transaction.unit_cost=mask`、`inventory.transaction.amount=deny`（可与 4F 字段测试类似）以及数据范围默认 self（无规则）→ 创建 inventory-balance 方案格式 csv；run-now → 等待成功；下载 CSV 解析：表头含库存价值，所有数据行与合计行库存价值必为 `"***"`（且不包含 `avg_cost` 列：avg_cost 非合计列且 mask 应保留列? 注意 inventory-balance `avg_cost` 为 Summable=false，CSV 表头含 avg_cost（mask）与行值 `"***"`，合计行 avg_cost 空；断言行 avg_cost/inventory_value 均 `"***"`、合计 inventory_value `"***"`）；验证数据行 warehouses/materials 只属于 DEPT-EAST（self scope；用 SQL 计算 east org 的 `inventory_balances` 行数与 export 数据行数一致、且与 admin 同步导出不一致若存在非 east 数据）。
- 修改权限：管理员将角色 `inventory.balance.avg_cost` 改为 `deny` → 另一次 run-now → 下载文件表头不再含“平均成本/库存价值”，行 key 省略，数据行仍只含允许列；数据范围变更：PUT `/system/data-scope/rules` 角色 `data_scope="company"` → 下一次 run-now 数据行数与 SQL accessible-org（或 effective API）一致（若 dept east 有更广组织数据则更多；用 SQL 计算，不断言严格更大，除非 SQL 显示有额外数据）；`df` 规则清理。
- 撤销权限：去掉角色 `report.export` → run-now → 等待 failed 且 error 脱敏、无文件；恢复或清理。
- 审计：scheduled/manual 成功审计含 run_id/schedule_id，无 items/rows。

**(5) `dashboard_summary_metrics_permissions_fields_and_scope`**
- 管理员 GET `/dashboard/summary?`（无需 body）→ 200，`month` 为当前 UTC YYYY-MM，`generated_at` 可解析；各分区非 null（admin 超管）；与 SQL 对照：
  - `sales_orders.count` / `base_total` = 本月 `[monthStart,nextMonth)` 非 cancelled 订单 count / `round(SUM(base_total_amount),4)`；`purchase_orders` 同理；
  - `inventory.material_count` = `count(DISTINCT material_id) FILTER (WHERE on_hand>0)`；`inventory.total_value` = `round(SUM(round(on_hand*avg_cost,4)),4)`；
  - `inventory_alerts.open_count` = status='active' count；
  - `finance.ar_outstanding`/`ap_outstanding` = 未结应收/应付 sum（SQL 同口径，status open/partially_paid, invoice_date <= today UTC, outstanding >0）；
  - `finance.receipt_count`/`receipts_base`、`payment_count`/`payments_base` = 本月 receipt/payment 笔数与 base_amount 合计。
- 权限分区：
  - 新用户角色仅有 `sales.order.read` → summary `sales_orders` 非 null，其余（purchase/inventory/inventory_alerts/finance）全 null；
  - 新用户仅 `finance.invoice.read` → finance 非 null 且仅含 `ar_outstanding`/`ap_outstanding`（无 receipt/payment keys）；另仅 `finance.payment.read` → finance 仅含 receipt/payment keys；仅 `inventory.alert.read` → inventory null、inventory_alerts 非 null；无任何读权限用户 → 所有分区 null（200）。
  - 仅 `report.read` 无模块权限 → 所有 null。
- 字段策略：为角色（具备 `inventory.balance.read`、`finance.invoice.read`、`finance.payment.read`）设置 `inventory.balance.avg_cost=mask`、`finance.invoice.total_amount=mask`、`finance.payment.amount=mask` → summary `inventory.total_value=="***"`、`finance.ar_outstanding=="***"`、`ap_outstanding=="***"`、`receipts_base=="***"`、`payments_base=="***"`；counts 仍为数字；再将三者设为 deny → 对应金额 key 在 JSON 中完全不存在（检查 map 不存在 key），counts 仍存在；无策略（默认 deny）时金额 key 不存在；admin（超管）不受影响。
- 数据范围：受限用户（具备上述三个读权限 + 字段 allow 策略以显示金额）默认 self（org=DEPT-EAST）→ summary 各分区与 SQL 限定 org_id=east/相关范围一致；PUT 角色规则 `data_scope=company` → 下一请求 summary 与 SQL 使用 effective accessible organizations 一致（或按 org path 计算）；`dept` 同理（避免硬编码组织层级；用 `GET /system/data-scope/users/:id` 可访问组织或 SQL path）。检查响应头 `X-Permission-Version` 存在。
- 清理测试 policies/rules/角色用户相关状态。

- [ ] **Step 2: 脚本与 package.json**

`scripts/test/stage4f2-api.ps1`（基于 stage4f-api.ps1，双进程）：
- 变量：`$testDatabase='mlf_erp_stage4f2_test'`、`$apiPort=18109`、`$apiProcessName='api-stage4f2'`、`$workerProcessName='worker-stage4f2'`、`$storageDir=Join-Path $root 'dist/stage4f2-exports'`、`$env:REPORT_STORAGE_DIR=$storageDir`、`$env:REPORT_WORKER_INTERVAL='200ms'`、`$env:REPORT_WORKER_BATCH_SIZE='10'`、`$env:REPORT_RUN_RETENTION='5'`、`$env:REPORT_RUN_STALE_AFTER='1m'`。
- 端口检查（18109）、Docker/Postgres 等待、重置数据库、migrate up、seed、demo（沿用现有脚本结构）。
- 构建 API `dist/$apiProcessName.exe` 与 Worker `dist/$workerProcessName.exe`（`go build -o ... ./cmd/api` / `./cmd/worker`）；确保 `$storageDir` 事先存在/清空（`Remove-Item -Recurse -Force $storageDir -ErrorAction SilentlyContinue; New-Item -ItemType Directory -Force -Path $storageDir`）。
- 启动 API（`HTTP_ADDR=:18109`、`LOG_LEVEL=error`、stdout/stderr 重定向）→ 等 readyz；启动 Worker（相同环境变量、`LOG_LEVEL=error`、重定向 stdout/stderr）；确认两个进程存活。
- 运行 `go test -tags=integration ./tests/api -run 'TestStage4F2' -count=1 -v`；失败打印 API/Worker stderr 末尾。
- finally 终止 Worker 与 API（`taskkill /PID ... /T /F`）、清理日志/二进制/`$storageDir`（保留数据库或按现有脚本惯例）。
- `package.json` scripts 在 `test:api:stage4f` 后加 `"test:api:stage4f2": "powershell -ExecutionPolicy Bypass -File ./scripts/test/stage4f2-api.ps1"`；`check-frontend.mjs` 的 package.json 断言加 `'test:api:stage4f2'`。

- [ ] **Step 3: 运行与迭代**

Run: `pnpm test:api:stage4f2`（两次确认可重复，记录每次耗时与子测试耗时）；如失败修复实现或测试。再运行 `go vet ./...`、`go vet -tags=integration ./tests/api`、`go test ./... -count=1`、`pnpm test:frontend`。
- 若发现实现问题修复并单独提交 `fix(stage-4f-2a): ...`（报告说明）；测试代码提交 `test(stage-4f-2a): add reporting operations integration tests`。

- [ ] **Step 4: 提交**

```powershell
git add tests/api/stage4f2_test.go scripts/test/stage4f2-api.ps1 package.json scripts/test/check-frontend.mjs
git commit -m "test(stage-4f-2a): add reporting operations integration tests"
```

---

### Task 11: 迁移/干净库回归/数据/OpenAPI 验证、文档、报告与最终复审

**Files:**
- Modify: `README.md`、`docs/superpowers/plans/2026-11-25-audit-follow-up.md`、`docs/api/README.md`
- Create: `docs/reports/2026-12-31-stage-4f-2a-reporting-operations.md`
- 可能修改（仅验证问题修复）：实现/测试文件

- [ ] **Step 1: 迁移 39 验证**

空库 `mlf_erp_stage4f2_mig` up (`39:false`, 3 tables) → down (`38:false`, 0 tables) → up (`39:false`, 3 tables)。升级库 `mlf_erp_stage4f2_upgrade`：先完整 up（39）+ seed + demo，或按 38 状态预置数据后仅执行 39：验证已有 38 数据（policies/invoices/transactions）保留、新表空；重复执行 000039 up SQL 两次幂等（`CREATE TABLE IF NOT EXISTS`/`CREATE INDEX IF NOT EXISTS`，注意 `CREATE TABLE ... CONSTRAINT` 若表已存在则跳过；重复执行不报错）；down 删除表与索引且不触碰其它表。

- [ ] **Step 2: 干净库 Stage 3B–4F2 回归**

重建 `mlf_erp_stage4f_clean`，migrate up（39）、seed、demo；构建 API 与 Worker；以同一 `DATABASE_URL`、共享 `REPORT_STORAGE_DIR=dist/stage4f2-clean-exports`、短轮询（`REPORT_WORKER_INTERVAL=200ms`、`REPORT_WORKER_BATCH_SIZE=10`、`REPORT_RUN_RETENTION=5`、`REPORT_RUN_STALE_AFTER=1m`）启动 API（端口 18108）与 Worker；等待 readyz；运行 `go test -tags=integration ./tests/api -run 'TestStage3|TestStage4' -count=1 -v`；预期 **24 个顶层测试全部通过**（原 23 + `TestStage4F2`），记录总耗时、`TestStage4F2` 耗时/子测试耗时；结束后停止 API/Worker、清理临时存储/日志/exe。若发现实现问题修复并重跑；若测试断言需加固按 4F-1 方式处理并记录。

- [ ] **Step 3: 数据核对 SQL 与 OpenAPI 解析**

- 数据核对：三张新表及索引/约束存在；`report_views`/`report_schedules`/`report_schedule_runs` 无孤儿（`schedule_id` 引用、owner 关联）、测试留下的 `report.export` 审计含 schedule_id/run_id/trigger 且 after_data 无行数据；Worker 成功运行文件存在/大小与 DB 一致（可在测试库核对）；Dashboard 管理员摘要与 SQL 对照结果记录；旧 4F-1/4E 核对（权限、索引、策略）未回退。
- OpenAPI：临时 Go 程序 `github.com/goccy/go-yaml` 解析 `api/openapi.yaml`，断言 `info.version=1.14.0`、新路径（`/report-views`,`/report-views/{id}`,`/report-schedules`,`/report-schedules/{id}`,`/report-schedules/{id}/run-now`,`/report-schedules/{id}/runs`,`/report-runs/{id}/download`,`/dashboard/summary`）存在、新 schema 存在、全部 `$ref` 可解析、统计 paths/schemas/refs/`X-Permission-Version` 引用数并记录。

- [ ] **Step 4: 全量验证**

运行并记录实际输出：
`go vet ./...`、`go test ./... -count=1`、`pnpm typecheck:web`、`pnpm test:frontend`、`pnpm test:sdk:permission-version`、`pnpm build:web`、`pnpm test:api:stage4f`（4F-1 回归保持通过）、`pnpm test:api:stage4f2`（连续两次通过）。记录耗时。

- [ ] **Step 5: 文档与报告**

- `README.md`：顶部状态行追加 Stage 4F-2A；在 Stage 4F-1 小节后新增 `### Stage 4F-2A 报表运营增强`（迁移 39 三表；保存视图私有/共享只读；定时导出 daily/weekly/monthly UTC + 立即执行 + Worker 认领/恢复/保留 + 本地存储与下载；按创建者当前权限执行；Dashboard 分区指标/字段/范围；无新权限；env 配置；SDK/OpenAPI 1.14.0；前端页面；测试命令 `pnpm test:api:stage4f2`；已知限制：本地存储需共享目录、无 S3、无 cron/相对日期、无 VAT/财务报表导出/发票行级等 4F-2B/4G 待办）。
- `docs/superpowers/plans/2026-11-25-audit-follow-up.md`：更新顶部执行状态与 Stage 4F 状态（4F-2A 完成，报告链接；剩余 4F-2B/4G/4H 范围）。
- `docs/api/README.md`：补充 Stage 4F-2A 新路径/错误码/幂等/下载/权限/Worker 说明。
- `docs/reports/2026-12-31-stage-4f-2a-reporting-operations.md`：按 4F-1 报告结构记录范围/实现/提交表/验证证据（实际命令/耗时/测试数量/迁移结果/数据核对/OpenAPI 统计/复审）、已知限制与复审回填占位（待最终独立复审后由控制方回填）。
- 提交 `docs(stage-4f-2a): add reporting operations report and roadmap status`（不推送，待最终独立复审）。

- [ ] **Step 6: 最终独立复审与推送**

对最新 HEAD 发起独立规格合规复审与代码质量复审（子代理）；修复发现项并重新复审直至 **SPEC COMPLIANT / APPROVED**；回填报告复审结论（提交 docs 回填）、运行受影响检查后 `git push -u origin stage-4f-2a-reporting-operations`。

---

## 自检清单

- [ ] 规格 §1–§9 所有要求均映射到 Task 1–11：迁移 39 三表/索引/约束、配置/本地存储/actor 加载/幂等路径、domain NextRun/类型、视图 CRUD/共享/参数白名单、方案 CRUD/频率校验/next_run/run-now/runs/download/所有权、Worker 认领/执行/owner 当前权限/错误脱敏/审计/保留清理/卡死恢复/删除清理、Dashboard 五分区/字段 allow-mask-deny/数据范围/只读快照、SDK/OpenAPI 1.14.0/前端三个页面/静态检查、测试脚本双进程与 5 子测试、迁移/干净库 24 测试/OpenAPI/文档/复审。
- [ ] 类型/方法/字段名在 Task 2–10 间一致（`ReportView`/`ReportSchedule`/`ReportScheduleRun`/`NextRun`/`DashboardSummary`/`ViewService`/`ScheduleService`/`DashboardService`/`Worker`/`reportingApi` 新方法/`dashboardApi`）。
- [ ] 无占位符/TBD/TODO；SQL 与 API 路径/表名/约束/环境变量与规格一致。
- [ ] 兼容现有 4F-1 路由/导出/审计/测试与 4E 字段/数据范围/中间件语义，不新增第三方依赖。
