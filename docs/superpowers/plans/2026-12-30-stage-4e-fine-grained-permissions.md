# Stage 4E Fine-Grained Permissions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add server-enforced field-level read/write/mask permissions, data-scope rule management with preview and audit, permission version propagation with automatic frontend permission refresh, permission catalog CRUD/role-permission matrix APIs and management UI, plus full unit/API/regression coverage.

**Architecture:** Migration 37 adds `tenants.permission_version`, `permissions.is_system`, `field_permissions`, `data_scope_rules`, new system permissions and backfill. A new pure `internal/platform/fieldperm` package owns the protected field catalog, route mapping, effective-access resolution, response filtering and write checks. `internal/platform/fieldmw` runs on the protected API group to load effective field access + permission version per request, enforce write-field permissions before handlers, and filter 2xx JSON response bodies (including idempotent replays) before writing them out. System module gains permission CRUD, field policy and data scope repositories/services/handlers; auth middleware resolves effective data scope from rules; auth login/refresh/me responses expose `permission_version` and `field_access`. SDK/OpenAPI 1.12.0 and Vue pages add permission/field/data-scope management and field-aware columns.

**Tech Stack:** Go 1.25, Gin, pgx/v5, PostgreSQL, Vue 3 + Element Plus + TypeScript SDK, OpenAPI 3, PowerShell integration scripts.

---

## File Map

- Docs: `docs/superpowers/specs/2026-12-30-stage-4e-fine-grained-permissions-design.md`, `docs/superpowers/plans/2026-12-30-stage-4e-fine-grained-permissions.md`, `docs/reports/2026-12-30-stage-4e-fine-grained-permissions.md`, `README.md`, `docs/superpowers/plans/2026-11-25-audit-follow-up.md`, module READMEs as needed.
- Migration/seed: `db/migrations/000037_fine_grained_permissions.up.sql` / `.down.sql`, `db/migrations/README.md`, `cmd/seed/main.go`, `cmd/demo/main.go`.
- Platform: `internal/platform/fieldperm/{catalog,access,filter,loader}.go` + `fieldperm_test.go`; `internal/platform/fieldmw/middleware.go` + test; `internal/platform/auth/context.go`; `internal/platform/authmw/middleware.go` (extend Actor with RoleIDs/PermissionVersion, effective data scope resolver, `RequireAnyPermission`).
- System domain: `internal/modules/system/domain/{permission,field_policy,data_scope,repositories,errors}.go`.
- System app: `auth_service.go` (permission version + field access in token issue), `role_service.go`, `user_service.go`, `permission_service.go` (new CRUD), `field_policy_service.go`, `data_scope_service.go`; fakes/tests updated + new service tests.
- System infra: `internal/modules/system/infra/postgres/{permission_repository,field_policy_repository,data_scope_repository}.go`; `role_repository.go` (permission code validation/dedupe).
- System HTTP: `auth_handler.go`, `dto.go`, `role_handler.go`, `user_handler.go`, new `permission_handler.go`, `field_policy_handler.go`, `data_scope_handler.go`; wires in `cmd/api/main.go`.
- SDK/API: `packages/sdk/src/{client,auth,system}.ts`, `api/openapi.yaml` (version 1.12.0).
- Web: `apps/web/src/{main.ts,stores/auth.ts,router/index.ts,layouts/DefaultLayout.vue}`, new `views/system/{PermissionListView,PermissionMatrixView,FieldPolicyView,DataScopeView}.vue`, field-aware `views/masterdata/{PartnerListView,MaterialListView}.vue`, `views/finance/{InvoiceListView,PaymentListView,CreditNoteListView}.vue`, `views/sales/{ShipmentListView,SalesReturnListView}.vue`, `views/purchase/PurchaseReturnListView.vue`, `views/inventory/{BalanceListView,TransactionListView,CostAdjustmentListView,CostReportView,TransferListView,StocktakeListView}.vue`, `views/system/UserListView.vue`.
- Tests/scripts: `tests/api/stage4e_test.go`, `scripts/test/stage4e-api.ps1`, `package.json`, `scripts/test/check-frontend.mjs`.

---

### Task 1: Migration 37, seed/demo grants, migration README

**Files:** `db/migrations/000037_fine_grained_permissions.up.sql`, `.down.sql`, `db/migrations/README.md`, `cmd/seed/main.go`, `cmd/demo/main.go`.

- [ ] Write migration 37 up:
  - `ALTER TABLE erp.tenants ADD COLUMN permission_version bigint NOT NULL DEFAULT 1;`
  - `ALTER TABLE erp.permissions ADD COLUMN is_system boolean NOT NULL DEFAULT false, ADD COLUMN owner_tenant_id uuid REFERENCES erp.tenants(id); UPDATE erp.permissions SET is_system = true, owner_tenant_id = NULL WHERE is_system = false AND owner_tenant_id IS NULL;` (custom permissions keep their owner when migration 37 is re-applied).
  - Create `erp.field_permissions` (unique `(tenant_id, subject_type, subject_id, resource, field_key)`, read_mode/write_allowed checks, `updated_by`, timestamps) and index `(tenant_id, subject_type, subject_id)`.
  - Create `erp.data_scope_rules` (PK `(tenant_id, subject_type, subject_id)`, subject/scope checks, `updated_by`, timestamps).
  - Insert six new system permissions with `is_system=true` and grant to roles with `code='admin'` (`ON CONFLICT DO NOTHING`).
  - Backfill field permissions: every `admin` role gets all catalog fields `allow` + `write_allowed=true`; other roles get module fields `allow`, `write_allowed=false` when they already hold any permission in that module. Catalog fields match `fieldperm.Catalog()` exactly (17 fields in the final catalog, including `finance.invoice.seller_tax_no`; see design §3.1).
- [ ] Write down: refuse when `permissions.is_system=false`, `field_permissions` non-empty, or `data_scope_rules` non-empty; otherwise remove new permission grants/permissions, drop new tables, drop `permissions.owner_tenant_id`, `permissions.is_system` and `tenants.permission_version`.
- [ ] Update `cmd/seed/main.go`: add six permission rows (`is_system=true`), upsert `is_system`; after admin role/permissions, insert admin field grants for every `fieldperm.Catalog()` field (`ON CONFLICT DO NOTHING`).
- [ ] Update `cmd/demo/main.go`: after `ensureDemoRole`, grant `demo_viewer` all catalog fields `allow + write_allowed=true` (upsert) so existing demo/regression flows keep seeing fields.
- [ ] Update `db/migrations/README.md` entry 37.

### Task 2: `fieldperm` package (catalog, resolution, filter, write-check, loader)

**Files:** `internal/platform/fieldperm/*.go`, `fieldperm_test.go`.

- [ ] Define `FieldDef`/`ResourceDef`/catalog with the 17 final fields (including `seller_tax_no`, derived-key aliases and credit-note mapping) and read path prefixes + method+path regex write routes from design §3.1; expose `Catalog()`, `Resources()`, `Lookup(resource, field)`, `ResourceForPath(path)`, `WriteRequirements(method, path)`.
- [ ] Define `Policy`, `Subject`, `FieldAccess`, `Access`; implement `BuildAccess(policies, subject)` with super bypass, user > role union (`allow > mask > deny`, write any true) > org > default deny, and `List()` returning catalog-ordered access; implement `AllowAll()`.
- [ ] Context helpers `WithAccess`/`AccessFrom`.
- [ ] Implement `FilterEnvelope(access, path, body []byte) ([]byte, bool)` / filter helpers: parse `{code,message,data,request_id}` preserving envelope, recursive map/slice walk with `json.Decoder.UseNumber`, delete keys for deny, replace with `"***"` for mask; no-op fast path if super, unmapped resource, or all mapped fields allow; preserve numeric types/strings.
- [ ] Implement `CheckWriteRequest(access, method, path) *WriteForbiddenError`: for mutating methods, iterate catalog fields whose write route patterns match; if any lacks `write_allowed`, return error naming the first denied field.
- [ ] Define `AccessLoader` interface (`EffectiveFieldAccess(ctx, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool) (Access, error)`, `PermissionVersion(ctx, tenantID string) (int64, error)`).
- [ ] Unit tests for catalog/route map, precedence, filter nested/arrays/mask/deny, super bypass, write route matching.

### Task 3: Field middleware + auth/data-scope wiring

**Files:** `internal/platform/fieldmw/middleware.go`, `internal/platform/auth/context.go`, `internal/platform/authmw/middleware.go`, `internal/platform/fieldperm/fieldmw_test.go`.

- [ ] Extend `auth.Actor` with `RoleIDs []string` and `PermissionVersion int64`; authmw loads `users.GetRoleIDs` and injects into Actor.
- [ ] Auth middleware resolves effective data scope via injectable `DataScopeResolver` (`Resolve(ctx, tenantID, userID, orgID, roleIDs, isSuperAdmin)`), falling back to existing `data_scope` logic only if resolver nil; preserve org path/company path and superadmin `all`; if org missing apply existing fallback (keep explicit `all`).
- [ ] Add `RequireAnyPermission(codes ...string)`.
- [ ] Implement `fieldmw.Middleware(loader fieldperm.AccessLoader, log *slog.Logger)`:
  - require actor, load access + permission version, store access in context and version on Actor (re-inject), set `X-Permission-Version`.
  - for mutating methods call `fieldperm.CheckWriteRequest`; on error return 403 `FIELD_WRITE_FORBIDDEN` with denied field message and abort.
  - wrap response with buffering gin.ResponseWriter (implement Write/WriteHeader/WriteHeaderNow/WriteString/Status/Size/Written/Flush/Hijack/CloseNotify/Pusher), `c.Next()`, restore writer, for 2xx JSON bodies call `FilterEnvelope` and write modified body (delete Content-Length, preserve headers/status; pass non-JSON/empty/errors unchanged); defer writer restore for panic safety.
  - load errors return 500 `INTERNAL`.
- [ ] Tests for buffer/filter/write-check behavior (unit test using gin + httptest + fake loader).

### Task 4: System domain + postgres repositories

**Files:** `internal/modules/system/domain/*`, `internal/modules/system/infra/postgres/*`.

- [ ] Extend `Permission` with `IsSystem`; add `FieldPolicy`, `DataScopeRule`, `DataScopeResolution`, `DataScopeInputs`, `ResolveDataScope` pure function, valid scope/read mode constants, new errors `ErrSystemPermission`, `ErrPermissionInUse`.
- [ ] Extend `PermissionRepository` interface with `FindByCode`, `Create`, `Update`, `Delete`, `AssignedRoleCount`, `GetVersion`, `BumpVersion`; add `FieldPolicyRepository` and `DataScopeRepository` interfaces (list/find/upsert/delete, effective access loader, resolve/load inputs/users for subject).
- [ ] Postgres `PermissionRepository`: CRUD SQL with `is_system`; `GetVersion`/`BumpVersion` on `erp.tenants`; map pg errors.
- [ ] Postgres `FieldPolicyRepository`: list with subject code/name joins; find by id/subject+field; upsert returning row (`ON CONFLICT ... DO UPDATE`); delete; `EffectiveFieldAccess` loading policies for user/roles/org via text casts and calling `fieldperm.BuildAccess`; `PermissionVersion`.
- [ ] Postgres `DataScopeRepository`: `LoadInputs` (user rule, role rules map, org rule, membership fallback by primary org only ordered created_at), `Resolve` via pure function, `ListRules` with subject join, `FindRule`, `UpsertRule`, `DeleteRule`, `UsersForSubject` (user -> find; role -> user_roles; org -> primary_org_id).
- [ ] RoleRepository.SetPermissions: dedupe codes, verify all codes exist in `erp.permissions` (return `domain.ErrInvalidInput` if missing), transaction rollback safe.

### Task 5: System app services + auth response metadata

**Files:** `auth_service.go`, `role_service.go`, `user_service.go`, `permission_service.go`, new `field_policy_service.go`, `data_scope_service.go`, tests/fakes.

- [ ] Update constructors: `NewUserService(users, roles, tokens, permissions)`, `NewRoleService(roles, permissions)`, `NewAuthService(..., accessLoader fieldperm.AccessLoader)`; update `cmd/api/main.go`, `cmd/demo/main.go`, unit tests/fakes.
- [ ] Bump permission version after: role create/update/delete/setPermissions; user create/update/disable/setRoles; permission create/update/delete; field policy upsert/delete; data scope upsert/delete. Nil-safe helper for tests.
- [ ] `PermissionService`: list (keep), create/update/delete with validation (code regex, type allowed, name/module, system/in-use errors, duplicate conflict mapping).
- [ ] `FieldPolicyService`: catalog, list, upsert (validate subject exists/catalog field/read mode), delete; return before/after for audit.
- [ ] `DataScopeService`: list/upsert/delete rules (validate subject/scope, return before/after), preview (affected users + current/preview resolution), effective user info + accessible orgs.
- [ ] `AuthService`: `LoginResult` adds `PermissionVersion`, `FieldAccess`; `issueTokens` loads version and effective field access (via users.GetRoleIDs and loader); `Me` remains roles/permissions/user; handlers enrich `/auth/me` from Actor.PermissionVersion + context Access.
- [ ] Service unit tests: permission CRUD guard, field policy validation/version, data scope resolution/preview/version; update existing auth/authorization tests for new constructor args/fakes.

### Task 6: System HTTP handlers + routes + audit

**Files:** `internal/modules/system/http/{auth_handler,role_handler,permission_handler,field_policy_handler,data_scope_handler,dto}.go`, `cmd/api/main.go`.

- [ ] `auth_handler.go`: login/refresh/me responses add `permission_version` and `field_access` (`resource,field,read_mode,write_allowed,write_protected`); login/refresh from `LoginResult`, me from actor/context. `/auth/me` works under fieldmw.
- [ ] `RoleHandler`: list permissions includes `is_system`; guard GET permissions & new matrix with `RequireAnyPermission("system.role.read","system.permission.read")`; add `GET /system/role-permission-matrix` returning `{roles, permissions}`.
- [ ] `PermissionHandler`: POST/PUT/DELETE `/system/permissions` with `system.permission.write`, audit `permission.create/update/delete`, errors mapped (`SYSTEM_PERMISSION`, `PERMISSION_IN_USE`, `CONFLICT`).
- [ ] `FieldPolicyHandler`: catalog/list/upsert/delete routes & DTOs, audit `field_policy.upsert/delete` with before/after.
- [ ] `DataScopeHandler`: rules list/upsert/delete, preview, user effective routes & DTOs, audit `data_scope.rule.upsert/delete` with before/after.
- [ ] `dto.go` handleError add new errors; update `permissionResponse`.
- [ ] `cmd/api/main.go`: create new repos/services/handlers, pass access loader to AuthService/fieldmw, pass DataScopeRepository to authmw.Auth, mount `fieldmw.Middleware` on protected group before idempotency middleware, register new handlers.
- [ ] `cmd/demo/main.go` constructor updates.

### Task 7: SDK, OpenAPI 1.12.0

**Files:** `packages/sdk/src/{client,auth,system}.ts`, `api/openapi.yaml`.

- [ ] SDK client: permission version state, `setPermissionVersion`/`getPermissionVersion`, `setPermissionVersionHandler`, monotonic header sync with deduped async callback; apply header on every response.
- [ ] SDK auth: add `FieldAccess`, `permission_version`, `field_access` to login/me responses; reset version on clear via store.
- [ ] SDK system: `Permission.is_system`; permissions create/update/remove; rolePermissionMatrix; field policy types + catalog/list/upsert/remove; data scope types + rules/upsert/remove/preview/userEffective.
- [ ] OpenAPI: bump `info.version` to `1.12.0`, add Stage 4E description; add paths/schemas for `/system/permissions` CRUD, `/system/role-permission-matrix`, `/system/field-policies` (+catalog, {id}), `/system/data-scope/rules` (+delete), `/system/data-scope/preview`, `/system/data-scope/users/{id}`; extend Permission/LoginResponse/MeResponse; document `X-Permission-Version` header, `FIELD_WRITE_FORBIDDEN`, `SYSTEM_PERMISSION`, `PERMISSION_IN_USE`, new permission codes.
- [ ] Validate YAML parses (node/yaml or python).

### Task 8: Web auth sync + management UI + field-aware views

**Files:** web files listed in File Map, `scripts/test/check-frontend.mjs`.

- [ ] `main.ts`: register permission version handler -> `authStore.loadMe()`, `ElMessage.info('权限已更新，菜单与字段权限已刷新')`, redirect to 403 if current route permission no longer allowed; clear/reset SDK version on logout via store.
- [ ] `stores/auth.ts`: `permissionVersion`, `fieldAccess`, `fieldMode/canReadField/canWriteField`, update on apply/loadMe, reset on clear/restore.
- [ ] New views: PermissionListView (CRUD, system disable), PermissionMatrixView (rows permissions, columns roles, immediate save with loading/error revert, system role edit restriction), FieldPolicyView (catalog + policies + subject selection + upsert/delete), DataScopeView (rules table, upsert/delete dialog with preview affected users, user effective lookup with accessible orgs).
- [ ] Router + DefaultLayout menu entries with proper permissions; check-frontend updated checks.
- [ ] Field-aware columns/controls: PartnerListView (phone/email/tax_no columns & form fields), MaterialListView (barcode), InvoiceListView (net/tax/total/vat/buyer columns, detail, issue dialog inputs disabled when !canWriteField and dialog/action require `finance.invoice.total_amount` allow), PaymentListView (amount/derived/reference columns & detail, create/allocation/reversal gates), CreditNoteListView (amount columns/detail, allocation/refund gates), ShipmentListView (total_cost/unit_cost/cost_amount columns, detail and return preview cost), SalesReturnListView/PurchaseReturnListView (cost/unit_cost/cost_amount and credit-note amount columns/detail), BalanceListView (avg_cost), TransactionListView (unit_cost/amount), CostAdjustmentListView (total_amount and avg_cost creation gate), CostReportView (valuation/COGS/reconciliation/cost-period columns and summaries), TransferListView/StocktakeListView (unit_cost/amount columns), UserListView (email column/form).
- [ ] Masked backend `"***"` values rendered as-is; hidden fields removed from columns/forms; no frontend-only enforcement assumptions.

### Task 9: API integration test + script + package.json

**Files:** `tests/api/stage4e_test.go`, `scripts/test/stage4e-api.ps1`, `package.json`.

- [ ] Add `test:api:stage4e` script; copy stage4d2 script with DB `mlf_erp_stage4e_test`, port `18105`, process name `api-stage4e`, test command `-run 'TestStage4E'`.
- [ ] Write `TestStage4E` covering design §9: field catalog/policy CRUD/validation/audit/version; custom role/user field read deny/mask/allow, user override, write forbidden & allowed, finance/inventory/masterdata/credit-note/sales shipment & return/purchase return fields for admin vs restricted (including scoped audit snapshots and approval request/action/audit filtering by document type); permission CRUD/system/in-use/matrix; data scope preview/upsert/delete/effective precedence/no-relogin/audit/version and org fallback parity; same-token permission change 200↔403; login/me metadata; non-authorized 403s. Use fresh DB seed+demo data and unique codes; helper for response headers.
- [ ] Run script twice consecutively; fix issues.

### Task 10: Verification, docs, report, review

- [ ] `go vet ./...`, `go test ./...`, `pnpm typecheck:web`, `pnpm test:frontend`, `pnpm build:web`.
- [ ] Stage 4E script twice; clean DB regression Stage 3B–4E on `mlf_erp_stage4e_clean` (all 22 top-level tests) and data-check SQL (0 violations).
- [ ] Empty DB migration up→down→up; seeded DB migration down refuses with clear message; inspect schema.
- [ ] Update `README.md`, roadmap checkboxes (Stage 4E), module READMEs if present; write report with verification evidence.
- [ ] Independent spec-compliance and code-quality review via subagents; fix findings; rerun affected verification; final commit and push branch.
