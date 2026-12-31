$ErrorActionPreference = 'Stop'

$root = Resolve-Path (Join-Path $PSScriptRoot '../..')
Set-Location $root
$env:APP_ENV = 'test'
$env:DB_ENABLED = 'true'
$testDatabase = 'mlf_erp_stage4f2_test'
$env:DATABASE_URL = "postgres://mlf:mlf@localhost:5432/${testDatabase}?sslmode=disable"
$apiPort = 18109
$apiProcessName = 'api-stage4f2'
$workerProcessName = 'worker-stage4f2'
$storageDir = Join-Path $root 'dist/stage4f2-exports'
$env:REPORT_STORAGE_DIR = $storageDir
$env:REPORT_WORKER_INTERVAL = '200ms'
$env:REPORT_WORKER_BATCH_SIZE = '10'
$env:REPORT_RUN_RETENTION = '5'
$env:REPORT_RUN_STALE_AFTER = '1m'

function Assert-PortFree {
    $listeners = $null
    if (Get-Command Get-NetTCPConnection -ErrorAction SilentlyContinue) {
        $listeners = Get-NetTCPConnection -LocalPort $apiPort -State Listen -ErrorAction SilentlyContinue
    } else {
        $lines = netstat -ano | Select-String ":$apiPort\s" | Select-String 'LISTENING'
        if ($lines) {
            $listeners = $lines
        }
    }
    if ($listeners) {
        throw "Port $apiPort is already in use; refusing to test a stale server"
    }
}

function Wait-Docker {
    $path = 'C:\Program Files\Docker\Docker\Docker Desktop.exe'
    cmd /c "docker info >nul 2>&1"
    if ($LASTEXITCODE -ne 0 -and (Test-Path $path)) {
        Start-Process -FilePath $path
    }
    for ($i = 0; $i -lt 60; $i++) {
        cmd /c "docker info >nul 2>&1"
        if ($LASTEXITCODE -eq 0) {
            return
        }
        Start-Sleep -Seconds 2
    }
    throw 'Docker engine is not ready'
}

function Get-PostgresContainer {
    $id = docker compose -f deploy/compose/docker-compose.dev.yml ps -q postgres 2>$null
    if ($id) {
        return $id.Trim()
    }
    return $null
}

function Wait-Postgres {
    for ($i = 0; $i -lt 60; $i++) {
        $container = Get-PostgresContainer
        if ($container) {
            $status = docker inspect --format='{{.State.Health.Status}}' $container 2>$null
            if ($status -eq 'healthy') {
                return
            }
        }
        Start-Sleep -Seconds 2
    }
    throw 'PostgreSQL container is not healthy'
}

function Wait-Api {
    for ($i = 0; $i -lt 30; $i++) {
        try {
            $response = Invoke-RestMethod -Uri "http://localhost:$apiPort/readyz" -TimeoutSec 2
            if ($response.code -eq 'OK') {
                return
            }
        } catch {
        }
        Start-Sleep -Seconds 1
    }
    throw "API is not ready on http://localhost:$apiPort"
}

Assert-PortFree
Wait-Docker

$postgresContainer = Get-PostgresContainer
$postgresStatus = $null
if ($postgresContainer) {
    $postgresStatus = docker inspect --format='{{.State.Health.Status}}' $postgresContainer 2>$null
}
if ($postgresStatus -ne 'healthy') {
    docker compose -f deploy/compose/docker-compose.dev.yml up -d postgres
}
Wait-Postgres
$postgresContainer = Get-PostgresContainer
if (-not $postgresContainer) {
    throw 'PostgreSQL container not found'
}

Write-Host "Resetting dedicated Stage 4F-2A test database $testDatabase..."
docker exec $postgresContainer psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS $testDatabase WITH (FORCE);"
if ($LASTEXITCODE -ne 0) { throw 'drop Stage 4F-2A test database failed' }
docker exec $postgresContainer psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "CREATE DATABASE $testDatabase OWNER mlf;"
if ($LASTEXITCODE -ne 0) { throw 'create Stage 4F-2A test database failed' }

Write-Host 'Applying migrations and seed data...'
go run ./cmd/migrate -direction up
if ($LASTEXITCODE -ne 0) { throw 'migration failed' }
go run ./cmd/seed
if ($LASTEXITCODE -ne 0) { throw 'seed failed' }
go run ./cmd/demo
if ($LASTEXITCODE -ne 0) { throw 'demo seed failed' }

Write-Host 'Building API and Worker...'
New-Item -ItemType Directory -Force -Path dist | Out-Null
$apiBinary = Join-Path $root "dist/$apiProcessName.exe"
$workerBinary = Join-Path $root "dist/$workerProcessName.exe"
go build -o $apiBinary ./cmd/api
if ($LASTEXITCODE -ne 0) { throw 'api build failed' }
go build -o $workerBinary ./cmd/worker
if ($LASTEXITCODE -ne 0) { throw 'worker build failed' }

Remove-Item -Recurse -Force $storageDir -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $storageDir | Out-Null

$env:HTTP_ADDR = ":$apiPort"
$env:LOG_LEVEL = 'error'
$apiStdout = Join-Path $root "dist/$apiProcessName.log"
$apiStderr = Join-Path $root "dist/$apiProcessName.err"
$workerStdout = Join-Path $root "dist/$workerProcessName.log"
$workerStderr = Join-Path $root "dist/$workerProcessName.err"
$apiProcess = Start-Process -FilePath $apiBinary `
    -WorkingDirectory $root -PassThru -NoNewWindow `
    -RedirectStandardOutput $apiStdout -RedirectStandardError $apiStderr
$workerProcess = $null

$testFailed = $false
try {
    Start-Sleep -Milliseconds 500
    if (-not (Get-Process -Id $apiProcess.Id -ErrorAction SilentlyContinue)) {
        throw "API process $($apiProcess.Id) exited immediately; port $apiPort may already be in use"
    }
    Wait-Api
    if (-not (Get-Process -Id $apiProcess.Id -ErrorAction SilentlyContinue)) {
        throw "API process $($apiProcess.Id) exited before tests started"
    }

    $workerProcess = Start-Process -FilePath $workerBinary `
        -WorkingDirectory $root -PassThru -NoNewWindow `
        -RedirectStandardOutput $workerStdout -RedirectStandardError $workerStderr
    Start-Sleep -Milliseconds 800
    if (-not (Get-Process -Id $workerProcess.Id -ErrorAction SilentlyContinue)) {
        throw "Worker process $($workerProcess.Id) exited immediately"
    }

    Write-Host 'Running Stage 4F-2A API integration tests...'
    $env:TEST_API_BASE_URL = "http://localhost:$apiPort"
    go test -tags=integration ./tests/api -run 'TestStage4F2' -count=1 -v
    if ($LASTEXITCODE -ne 0) {
        $testFailed = $true
        throw 'Stage 4F-2A API integration tests failed'
    }
    if (-not (Get-Process -Id $apiProcess.Id -ErrorAction SilentlyContinue)) {
        throw "API process $($apiProcess.Id) exited during tests"
    }
    if (-not (Get-Process -Id $workerProcess.Id -ErrorAction SilentlyContinue)) {
        throw "Worker process $($workerProcess.Id) exited during tests"
    }
    Write-Host 'Stage 4F-2A API integration tests passed.'
} catch {
    $testFailed = $true
    Write-Host "Test run failed: $($_.Exception.Message)"
    if (Test-Path $apiStdout) {
        Write-Host '--- API stdout ---'
        Get-Content $apiStdout | Select-Object -Last 40
    }
    if (Test-Path $apiStderr) {
        Write-Host '--- API stderr ---'
        Get-Content $apiStderr | Select-Object -Last 40
    }
    if (Test-Path $workerStdout) {
        Write-Host '--- Worker stdout ---'
        Get-Content $workerStdout | Select-Object -Last 40
    }
    if (Test-Path $workerStderr) {
        Write-Host '--- Worker stderr ---'
        Get-Content $workerStderr | Select-Object -Last 40
    }
    throw
} finally {
    if ($workerProcess -and -not $workerProcess.HasExited) {
        & taskkill /PID $workerProcess.Id /T /F | Out-Null
        if (Get-Process -Id $workerProcess.Id -ErrorAction SilentlyContinue) {
            Stop-Process -Id $workerProcess.Id -Force -ErrorAction SilentlyContinue
        }
    }
    if ($apiProcess -and -not $apiProcess.HasExited) {
        & taskkill /PID $apiProcess.Id /T /F | Out-Null
        if (Get-Process -Id $apiProcess.Id -ErrorAction SilentlyContinue) {
            Stop-Process -Id $apiProcess.Id -Force -ErrorAction SilentlyContinue
        }
    }
    Remove-Item -Recurse -Force $storageDir -ErrorAction SilentlyContinue
    if (-not $testFailed) {
        Remove-Item -Force $apiStdout, $apiStderr, $workerStdout, $workerStderr, $apiBinary, $workerBinary -ErrorAction SilentlyContinue
    }
}
