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
