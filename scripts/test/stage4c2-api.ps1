$ErrorActionPreference = 'Stop'

$root = Resolve-Path (Join-Path $PSScriptRoot '../..')
Set-Location $root
$env:APP_ENV = 'test'
$env:DB_ENABLED = 'true'
$testDatabase = 'mlf_erp_stage4c2_test'
$env:DATABASE_URL = "postgres://mlf:mlf@localhost:5432/${testDatabase}?sslmode=disable"
$apiPort = 18099
$apiProcessName = 'api-stage4c2'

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

Write-Host "Resetting dedicated Stage 4C2 test database $testDatabase..."
docker exec $postgresContainer psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS $testDatabase WITH (FORCE);"
if ($LASTEXITCODE -ne 0) { throw 'drop Stage 4C2 test database failed' }
docker exec $postgresContainer psql -U mlf -d postgres -v ON_ERROR_STOP=1 -c "CREATE DATABASE $testDatabase OWNER mlf;"
if ($LASTEXITCODE -ne 0) { throw 'create Stage 4C2 test database failed' }

Write-Host 'Applying migrations and seed data...'
go run ./cmd/migrate -direction up
if ($LASTEXITCODE -ne 0) { throw 'migration failed' }
go run ./cmd/seed
if ($LASTEXITCODE -ne 0) { throw 'seed failed' }
go run ./cmd/demo
if ($LASTEXITCODE -ne 0) { throw 'demo seed failed' }

Write-Host 'Building API...'
New-Item -ItemType Directory -Force -Path dist | Out-Null
$apiBinary = Join-Path $root "dist/$apiProcessName.exe"
go build -o $apiBinary ./cmd/api
if ($LASTEXITCODE -ne 0) { throw 'api build failed' }

$env:HTTP_ADDR = ":$apiPort"
$env:LOG_LEVEL = 'error'
$stdout = Join-Path $root "dist/$apiProcessName.log"
$stderr = Join-Path $root "dist/$apiProcessName.err"
$process = Start-Process -FilePath $apiBinary `
    -WorkingDirectory $root -PassThru -NoNewWindow `
    -RedirectStandardOutput $stdout -RedirectStandardError $stderr

$testFailed = $false
try {
    Start-Sleep -Milliseconds 500
    if (-not (Get-Process -Id $process.Id -ErrorAction SilentlyContinue)) {
        throw "API process $($process.Id) exited immediately; port $apiPort may already be in use"
    }
    Wait-Api
    if (-not (Get-Process -Id $process.Id -ErrorAction SilentlyContinue)) {
        throw "API process $($process.Id) exited before tests started"
    }
    Write-Host 'Running Stage 4C + 4C2 + 4C2B API integration tests...'
    $env:TEST_API_BASE_URL = "http://localhost:$apiPort"
    go test -tags=integration ./tests/api -run 'TestStage4C|TestStage4C2|TestStage4C2B' -count=1 -v
    if ($LASTEXITCODE -ne 0) {
        $testFailed = $true
        throw 'Stage 4C + 4C2 + 4C2B API integration tests failed'
    }
    Write-Host 'Stage 4C + 4C2 + 4C2B API integration tests passed.'
} catch {
    $testFailed = $true
    Write-Host "Test run failed: $($_.Exception.Message)"
    if (Test-Path $stderr) {
        Write-Host '--- API stderr ---'
        Get-Content $stderr | Select-Object -Last 40
    }
    throw
} finally {
    if ($process -and -not $process.HasExited) {
        & taskkill /PID $process.Id /T /F | Out-Null
        if (Get-Process -Id $process.Id -ErrorAction SilentlyContinue) {
            Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue
        }
    }
    if (-not $testFailed) {
        Remove-Item -Force $stdout, $stderr, $apiBinary -ErrorAction SilentlyContinue
    }
}
