<#
.SYNOPSIS
    TASK-017 end-to-end smoke test for the Sheidan framework.

.DESCRIPTION
    Proves the whole stack from a clean state, in one run:

      1. Go: `go build ./...`, `go vet ./...`, `go test ./...`
         (-count=1, so cached results do not mask a regression).
      2. JS: `pnpm --filter @sheidan/core test` and the
         internal/build splitter tests (`node --test`).
      3. Scaffold: `sheidan new smokeproj` into a temp dir, then
         `go mod tidy`, `go build ./...`, and `sheidan build` on the
         scaffold (registry codegen + client/server bundle split).
      4. Notes example: build the notes binary, boot it on an
         ephemeral port with a temp SQLite DB (SHEIDAN_PORT /
         SHEIDAN_DB overrides), exercise create / duplicate-409 /
         list (JSON and SSR HTML) / get / patch / delete over real
         HTTP, restart on the same DB, and confirm the flushed note
         persisted while the deleted note stayed gone.

    The script removes its temp state on exit (pass -KeepTemp to
    retain it for debugging) and exits non-zero on the first failed
    step. It never weakens a check to get green: a failure is a
    defect to fix, not a step to relax.

    Why .ps1: this is a Windows-first repo (go version windows/amd64,
    CLion MinGW gcc for CGO). PowerShell is the native shell here,
    and Start-Process / Invoke-WebRequest give process and HTTP
    control without extra tooling. Run it with:

        pwsh -NoProfile -File scripts/smoke.ps1

    It may be invoked from any directory; all paths resolve from
    the script location.

    Prerequisites (see README.md): Go 1.27.5, Node 26, pnpm 12, and
    a C compiler for CGO/SQLite. The script sets CGO_ENABLED=1 and
    finds gcc on PATH, else in the known CLion MinGW locations
    (C:\Users\<you>\AppData\Local\Programs\CLion\bin\mingw\bin and
    %ProgramFiles%\JetBrains\CLion*\bin\mingw*\bin); pass -GccDir
    to point at a different compiler directory. If gcc cannot be
    found the script fails loudly instead of silently disabling CGO.

    Node dependencies are installed only when missing:
    `pnpm install --dir internal/build` when esbuild is absent, and
    a root `pnpm install` when @sheidan/core has no tsc. Booting the
    notes binary rebuilds its plugin bundles into the checkout's
    examples/notes/dist (gitignored), as a normal first boot would.

    Restart persistence relies on the JetStream dirty flush landing
    in the DB before shutdown (about a second, per
    examples/notes/README.md). The script therefore waits
    -FlushWaitSeconds (default 6) after the create and again after
    the delete before stopping the server, mirroring the flush wait
    in examples/notes/app/host_test.go.

.PARAMETER KeepTemp
    Keep the temp directory (binaries, scaffold, notes DB and server
    logs) after the run instead of deleting it. The path is printed.

.PARAMETER GccDir
    Directory containing gcc.exe, used when gcc is not already on
    PATH and the CLion MinGW locations do not contain it.

.PARAMETER FlushWaitSeconds
    Seconds to wait after a write before restarting, so the
    asynchronous JetStream flush reaches the SQLite file. Default 6.
#>
[CmdletBinding()]
param(
    [switch]$KeepTemp,
    [string]$GccDir = '',
    [int]$FlushWaitSeconds = 6
)

$ErrorActionPreference = 'Stop'

# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------

# Run-Step runs one named smoke step and aborts the whole run on
# failure, so a later step never papers over an earlier defect.
function Run-Step {
    param([string]$Name, [scriptblock]$Body)
    Write-Host "[smoke] $Name" -ForegroundColor Cyan
    try {
        & $Body
        Write-Host "[smoke] PASS: $Name" -ForegroundColor Green
    }
    catch {
        Write-Host "[smoke] FAIL: $Name - $_" -ForegroundColor Red
        throw
    }
}

# Invoke-Checked runs a native command and throws unless it exits 0.
function Invoke-Checked {
    param(
        [Parameter(Mandatory)][string]$FilePath,
        [string[]]$ArgumentList = @(),
        [string]$WorkDir = '',
        [string]$Description = $FilePath
    )
    $previous = Get-Location
    try {
        if ($WorkDir) { Set-Location $WorkDir }
        & $FilePath @ArgumentList
        if ($LASTEXITCODE -ne 0) {
            throw "$Description failed with exit code $LASTEXITCODE"
        }
    }
    finally {
        Set-Location $previous
    }
}

function Assert-True {
    param([bool]$Condition, [string]$Message)
    if (-not $Condition) { throw "assertion failed: $Message" }
}

function Assert-Status {
    param($Response, [int]$Expected, [string]$What)
    if ([int]$Response.Status -ne $Expected) {
        throw "$What = HTTP $($Response.Status), want $Expected (body: $($Response.Body))"
    }
}

# Ensure-Toolchain verifies go/node/pnpm, enables CGO, and puts a
# C compiler on PATH. Failing here is a blocker, not a warning:
# without gcc the db tests cannot build at all.
function Ensure-Toolchain {
    foreach ($tool in @('go', 'node', 'pnpm')) {
        if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
            throw "$tool not found on PATH"
        }
    }
    $env:CGO_ENABLED = '1'

    $gcc = Get-Command gcc -ErrorAction SilentlyContinue
    if (-not $gcc) {
        $candidates = @()
        if ($GccDir) {
            $candidates += (Join-Path $GccDir 'gcc.exe')
        }
        $candidates += @(
            (Join-Path $env:LOCALAPPDATA 'Programs\CLion\bin\mingw\bin\gcc.exe')
            (Join-Path $env:ProgramFiles 'JetBrains\CLion*\bin\mingw*\bin\gcc.exe')
        )
        foreach ($pattern in $candidates) {
            $found = Get-ChildItem -Path $pattern -ErrorAction SilentlyContinue |
                Select-Object -First 1
            if ($found) { $gcc = $found; break }
        }
        if (-not $gcc) {
            throw ("gcc not found on PATH, in -GccDir, or in the CLion MinGW " +
                "locations (e.g. `$env:LOCALAPPDATA\Programs\CLion\bin\mingw\bin). " +
                "CGO_ENABLED=1 plus a C compiler on PATH is required for the db tests.")
        }
        $env:Path = (Split-Path $gcc.FullName) + ';' + $env:Path
    }
    Invoke-Checked 'gcc' @('--version') -Description 'gcc --version'
    Write-Host "[smoke] CGO_ENABLED=1, gcc at $((Get-Command gcc).Source)"
}

# Ensure-JsDeps installs Node dependencies only when they are missing.
function Ensure-JsDeps {
    param([string]$Root)
    if (-not (Test-Path (Join-Path $Root 'internal\build\node_modules\esbuild\package.json'))) {
        Invoke-Checked 'pnpm' @('install', '--dir', 'internal/build') -WorkDir $Root -Description 'pnpm install --dir internal/build'
    }
    if (-not (Test-Path (Join-Path $Root 'packages\core\node_modules\.bin\tsc.cmd'))) {
        Invoke-Checked 'pnpm' @('install') -WorkDir $Root -Description 'pnpm install (root workspace)'
    }
    if (-not (Test-Path (Join-Path $Root 'internal\build\node_modules\esbuild\package.json'))) {
        throw 'internal/build dependencies still missing after pnpm install (esbuild)'
    }
    if (-not (Test-Path (Join-Path $Root 'packages\core\node_modules\.bin\tsc.cmd'))) {
        throw '@sheidan/core dependencies still missing after pnpm install (tsc)'
    }
}

function Get-FreePort {
    $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
    try {
        $listener.Start()
        return $listener.LocalEndpoint.Port
    }
    finally {
        $listener.Stop()
    }
}

# Invoke-Api performs one HTTP request and returns status + raw body
# (plus parsed JSON when the body is a JSON object/array).
function Invoke-Api {
    param(
        [string]$Base, [string]$Method, [string]$Path,
        $Body = $null, [string]$Accept = 'application/json'
    )
    $params = @{
        Uri             = $Base + $Path
        Method          = $Method
        Headers         = @{ Accept = $Accept }
        SkipHttpErrorCheck = $true
        TimeoutSec      = 15
    }
    if ($null -ne $Body) {
        $params.Body = ($Body | ConvertTo-Json -Compress)
        $params.ContentType = 'application/json'
    }
    $response = Invoke-WebRequest @params
    $json = $null
    if ($response.Content) {
        try { $json = $response.Content | ConvertFrom-Json } catch { }
    }
    return [pscustomobject]@{ Status = [int]$response.StatusCode; Body = [string]$response.Content; Json = $json }
}

# Start-NotesServer boots the notes binary on $Port against $Dsn.
# The child gets its own environment (parent PATH preserved, plus
# the SHEIDAN_* overrides), so the shell is never left polluted.
function Start-NotesServer {
    param([string]$Exe, [string]$WorkDir, [int]$Port, [string]$Dsn, [string]$Tag)
    $outLog = Join-Path $WorkDir "notes-$Tag.out.log"
    $errLog = Join-Path $WorkDir "notes-$Tag.err.log"
    $script:ServerLogs = @($outLog, $errLog)
    $childEnv = @{}
    Get-ChildItem Env: | ForEach-Object { $childEnv[$_.Name] = $_.Value }
    $childEnv['SHEIDAN_ADDRESS'] = '127.0.0.1'
    $childEnv['SHEIDAN_PORT'] = "$Port"
    $childEnv['SHEIDAN_DB'] = $Dsn
    $script:ServerProcess = Start-Process -FilePath $Exe -WorkingDirectory $WorkDir `
        -PassThru -WindowStyle Hidden -Environment $childEnv `
        -RedirectStandardOutput $outLog -RedirectStandardError $errLog
}

function Stop-ServerProcess {
    if ($script:ServerProcess -and -not $script:ServerProcess.HasExited) {
        Stop-Process -Id $script:ServerProcess.Id -Force -ErrorAction SilentlyContinue
        try { [void]$script:ServerProcess.WaitForExit(15000) } catch { }
    }
    $script:ServerProcess = $null
}

function Show-ServerLogs {
    foreach ($log in @($script:ServerLogs)) {
        if ($log -and (Test-Path $log)) {
            Write-Host "[smoke] --- $log (last 40 lines) ---" -ForegroundColor Yellow
            Get-Content $log -Tail 40 | ForEach-Object { Write-Host "    $_" }
        }
    }
}

# Wait-Healthy polls /healthz until 200 or the deadline passes.
function Wait-Healthy {
    param([string]$Base, [int]$TimeoutSeconds = 90)
    $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
    while ((Get-Date) -lt $deadline) {
        if ($script:ServerProcess -and $script:ServerProcess.HasExited) {
            Show-ServerLogs
            throw "notes server exited early (code $($script:ServerProcess.ExitCode))"
        }
        try {
            $response = Invoke-WebRequest -Uri "$Base/healthz" -SkipHttpErrorCheck -TimeoutSec 3
            if ($response.StatusCode -eq 200) { return }
        }
        catch { }
        Start-Sleep -Milliseconds 200
    }
    Show-ServerLogs
    throw "notes server at $Base did not become healthy within $TimeoutSeconds`s"
}

# Test-NotesE2E boots the notes binary twice against one temp DB and
# exercises the full HTTP flow, including restart persistence.
function Test-NotesE2E {
    param([string]$NotesExe, [string]$WorkDir)
    $dbPath = Join-Path $WorkDir 'sheidan.db'
    $dsn = 'file:' + $dbPath

    # First boot: create, list (JSON + SSR), patch, delete.
    $port = Get-FreePort
    $base = "http://127.0.0.1:$port"
    Start-NotesServer -Exe $NotesExe -WorkDir $WorkDir -Port $port -Dsn $dsn -Tag 'first'
    try {
        Wait-Healthy -Base $base
        $resp = Invoke-Api $base POST /notes @{ title = 'Smoke Note'; body = 'hello smoke' }
        Assert-Status $resp 201 'POST /notes'
        Assert-True ($resp.Json.id -eq 'urn:dc:local:notes:smoke-note') "created id = $($resp.Json.id), want urn:dc:local:notes:smoke-note"
        Assert-True ($resp.Json.title -eq 'Smoke Note') "created title = $($resp.Json.title)"

        $resp = Invoke-Api $base POST /notes @{ title = 'Smoke Note'; body = 'again' }
        Assert-Status $resp 409 'POST duplicate /notes'

        $resp = Invoke-Api $base GET /notes
        Assert-Status $resp 200 'GET /notes (JSON)'
        Assert-True ($resp.Body -match '"Smoke Note"') 'GET /notes JSON should contain the created note'

        $resp = Invoke-Api $base GET /notes -Accept 'text/html'
        Assert-Status $resp 200 'GET /notes (HTML)'
        Assert-True ($resp.Body -match 'Smoke Note' -and $resp.Body -match '<div id="app"' -and $resp.Body -match '/dist/notes/NoteList/client\.js') 'GET /notes HTML should be SSR markup with the client bundle'

        $resp = Invoke-Api $base GET '/note/-bad-'
        Assert-Status $resp 400 'GET /note/-bad-'
        $resp = Invoke-Api $base GET '/note/no-such-note'
        Assert-Status $resp 404 'GET /note/no-such-note'
        $resp = Invoke-Api $base POST /notes @{ title = '   '; body = 'x' }
        Assert-Status $resp 400 'POST /notes empty title'

        $resp = Invoke-Api $base PATCH '/note/smoke-note' @{ body = 'edited smoke' }
        Assert-Status $resp 200 'PATCH /note/smoke-note'
        Assert-True ($resp.Json.body -eq 'edited smoke' -and $resp.Json.title -eq 'Smoke Note') "patched note = $($resp.Body)"

        $resp = Invoke-Api $base POST /notes @{ title = 'Persistent Note'; body = 'survives restart' }
        Assert-Status $resp 201 'POST /notes (persistent)'
        Assert-True ($resp.Json.id -eq 'urn:dc:local:notes:persistent-note') "persistent id = $($resp.Json.id)"

        # Let the JetStream dirty flush reach SQLite before shutdown.
        Start-Sleep -Seconds $FlushWaitSeconds

        $resp = Invoke-Api $base DELETE '/note/smoke-note'
        Assert-Status $resp 204 'DELETE /note/smoke-note'
        $resp = Invoke-Api $base GET '/note/smoke-note'
        Assert-Status $resp 404 'GET deleted /note/smoke-note'

        # The delete must flush too, or the note could reappear on restart.
        Start-Sleep -Seconds $FlushWaitSeconds
    }
    finally {
        Stop-ServerProcess
    }

    # Restart on the same DB: the flushed note is back, the deleted
    # note stays gone.
    $port = Get-FreePort
    $base = "http://127.0.0.1:$port"
    Start-NotesServer -Exe $NotesExe -WorkDir $WorkDir -Port $port -Dsn $dsn -Tag 'restart'
    try {
        Wait-Healthy -Base $base
        $resp = Invoke-Api $base GET '/note/persistent-note'
        Assert-Status $resp 200 'GET /note/persistent-note after restart'
        Assert-True ($resp.Json.body -eq 'survives restart') "restarted note body = $($resp.Body)"

        $resp = Invoke-Api $base GET '/note/smoke-note'
        Assert-Status $resp 404 'GET deleted /note/smoke-note after restart'

        $resp = Invoke-Api $base GET /notes
        Assert-Status $resp 200 'GET /notes after restart'
        Assert-True ($resp.Body -match 'Persistent Note' -and $resp.Body -notmatch 'Smoke Note') 'restarted list should contain only the persistent note'
    }
    finally {
        Stop-ServerProcess
    }
}

# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------

$script:ServerProcess = $null
$script:ServerLogs = @()
$tmp = $null
$exitCode = 0

try {
    $root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('sheidan-smoke-' + [Guid]::NewGuid().ToString('N'))
    $binDir = Join-Path $tmp 'bin'
    $scaffoldWork = Join-Path $tmp 'scaffold-work'
    $notesWork = Join-Path $tmp 'notes-work'
    foreach ($dir in @($binDir, $scaffoldWork, $notesWork)) {
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
    }
    $sheidanExe = Join-Path $binDir 'sheidan.exe'
    $notesExe = Join-Path $binDir 'notes.exe'

    Run-Step 'toolchain (go/node/pnpm, CGO_ENABLED=1, gcc)' { Ensure-Toolchain }

    Run-Step 'go build ./...' { Invoke-Checked 'go' @('build', './...') -WorkDir $root -Description 'go build ./...' }
    Run-Step 'go vet ./...' { Invoke-Checked 'go' @('vet', './...') -WorkDir $root -Description 'go vet ./...' }
    Run-Step 'go test ./... (-count=1)' { Invoke-Checked 'go' @('test', '-count=1', './...') -WorkDir $root -Description 'go test ./...' }

    Run-Step 'build sheidan and notes binaries' {
        Invoke-Checked 'go' @('build', '-o', $sheidanExe, './cmd/sheidan') -WorkDir $root -Description 'go build ./cmd/sheidan'
        Invoke-Checked 'go' @('build', '-o', $notesExe, './examples/notes') -WorkDir $root -Description 'go build ./examples/notes'
    }

    Run-Step 'JS dependencies (pnpm install if needed)' { Ensure-JsDeps -Root $root }
    Run-Step '@sheidan/core tests' { Invoke-Checked 'pnpm' @('--filter', '@sheidan/core', 'test') -WorkDir $root -Description 'pnpm --filter @sheidan/core test' }
    Run-Step 'internal/build splitter tests' {
        Invoke-Checked 'node' @('--test', 'transform.test.mjs', 'plugin.test.mjs', 'vue.test.mjs', 'vue-ssr.test.mjs') -WorkDir (Join-Path $root 'internal\build') -Description 'node --test (internal/build)'
    }

    Run-Step 'sheidan new + build scaffold' {
        Invoke-Checked $sheidanExe @('new', 'smokeproj') -WorkDir $scaffoldWork -Description 'sheidan new smokeproj'
        $proj = Join-Path $scaffoldWork 'smokeproj'
        foreach ($file in @('go.mod', 'main.go', 'sheidan.yaml', 'plugins\smokeproj\sheidan.plugin.yaml')) {
            Assert-True (Test-Path (Join-Path $proj $file)) "scaffold missing $file"
        }
        Invoke-Checked 'go' @('mod', 'tidy') -WorkDir $proj -Description 'scaffold go mod tidy'
        Invoke-Checked 'go' @('build', './...') -WorkDir $proj -Description 'scaffold go build ./...'
        Invoke-Checked $sheidanExe @('build') -WorkDir $proj -Description 'sheidan build (scaffold)'
        foreach ($file in @(
            'internal\plugins\registry_gen.go',
            'dist\smokeproj\Hello\client.js',
            'dist\smokeproj\Hello\server.js',
            'dist\smokeproj\Hello\descriptor.json'
        )) {
            Assert-True (Test-Path (Join-Path $proj $file)) "scaffold build missing $file"
        }
        Invoke-Checked 'go' @('build', './...') -WorkDir $proj -Description 'scaffold go build ./... after codegen'
    }

    Run-Step 'notes HTTP flow + restart persistence' {
        Test-NotesE2E -NotesExe $notesExe -WorkDir $notesWork
    }

    Write-Host "[smoke] SMOKE OK: build, vet, tests, scaffold, and notes HTTP flow (incl. restart) all passed." -ForegroundColor Green
}
catch {
    $exitCode = 1
    Write-Host "[smoke] SMOKE FAILED: $_" -ForegroundColor Red
    if ($script:ServerLogs) { Show-ServerLogs }
}
finally {
    Stop-ServerProcess
    if ($tmp -and -not $KeepTemp -and (Test-Path $tmp)) {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
    elseif ($tmp) {
        Write-Host "[smoke] keeping temp state at $tmp"
    }
}

exit $exitCode
