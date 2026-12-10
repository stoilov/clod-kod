<#
.SYNOPSIS
  Start the clod PC: Ollama with a model, open to other devices, and the quantum Python environment.

.DESCRIPTION
  1. Makes Ollama listen on the network (OLLAMA_HOST=0.0.0.0:11434) and (re)starts it.
  2. Downloads the model if needed and loads it into memory.
  3. Opens the firewall port for your local network (needs an administrator PowerShell; skipped otherwise).
  4. Creates the quantum Python environment on first run (~\clod-quantum) and checks it.
  5. Prints the model's network address and how to reach the PC from the phone.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1 -Model qwen2.5-coder:7b
#>
param(
    [string]$Model = "qwen2.5-coder:7b",
    [string]$Venv = "$HOME\clod-quantum",
    [int]$Port = 11434,
    [string]$KeepAlive = "30m",   # how long the model stays in memory after the last request
    [switch]$SkipQuantum
)
$ErrorActionPreference = "Stop"
$repo = Split-Path -Parent $PSScriptRoot

function Step($text) { Write-Host "`n== $text" -ForegroundColor Cyan }

# --- 1. Ollama, listening on the network -------------------------------------------------------
Step "Ollama"
if (-not (Get-Command ollama -ErrorAction SilentlyContinue)) {
    throw "Ollama is not installed. Get it from https://ollama.com/download, then run this script again."
}
$hostValue = "0.0.0.0:$Port"
if ([Environment]::GetEnvironmentVariable("OLLAMA_HOST", "User") -ne $hostValue) {
    # Saved for your user, so the Ollama tray app also listens on the network after a reboot.
    [Environment]::SetEnvironmentVariable("OLLAMA_HOST", $hostValue, "User")
    Write-Host "Saved OLLAMA_HOST=$hostValue for your user."
}
$env:OLLAMA_HOST = $hostValue
$env:OLLAMA_KEEP_ALIVE = $KeepAlive

# Restart Ollama so it picks up the setting (the tray app and any running server).
Get-Process -Name "ollama app", "ollama" -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 1
$log = Join-Path $env:TEMP "ollama.log"
Start-Process -FilePath "ollama" -ArgumentList "serve" -WindowStyle Hidden -RedirectStandardError $log
$api = "http://127.0.0.1:$Port"
$ready = $false
for ($i = 0; $i -lt 30 -and -not $ready; $i++) {
    try { $v = Invoke-RestMethod "$api/api/version" -TimeoutSec 2; $ready = $true } catch { Start-Sleep -Seconds 1 }
}
if (-not $ready) { throw "Ollama did not start; see $log" }
Write-Host "Ollama $($v.version) is listening on port $Port (log: $log)."

# --- 2. The model ------------------------------------------------------------------------------
Step "Model $Model"
$installed = (Invoke-RestMethod "$api/api/tags").models | ForEach-Object { $_.name }
if ($installed -notcontains $Model) {
    & ollama pull $Model
    if ($LASTEXITCODE -ne 0) { throw "ollama pull $Model failed." }
}
Write-Host "Loading $Model into memory (the first time can take a minute)..."
$body = @{ model = $Model; keep_alive = $KeepAlive } | ConvertTo-Json
Invoke-RestMethod "$api/api/generate" -Method Post -Body $body -ContentType "application/json" -TimeoutSec 600 | Out-Null
Write-Host "$Model is loaded and stays in memory for $KeepAlive after the last request."

# --- 3. Firewall -------------------------------------------------------------------------------
Step "Firewall"
$ruleName = "Ollama $Port (clod)"
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
if (Get-NetFirewallRule -DisplayName $ruleName -ErrorAction SilentlyContinue) {
    Write-Host "Firewall rule '$ruleName' already exists."
} elseif ($isAdmin) {
    # Private networks only (home Wi-Fi), never public ones.
    New-NetFirewallRule -DisplayName $ruleName -Direction Inbound -Protocol TCP -LocalPort $Port -Action Allow -Profile Private | Out-Null
    Write-Host "Opened TCP port $Port for private networks."
} else {
    Write-Host "Not an administrator: run this script once in an administrator PowerShell to open port $Port," -ForegroundColor Yellow
    Write-Host "or allow Ollama when Windows asks. Make sure your Wi-Fi is set to a Private network." -ForegroundColor Yellow
}

# --- 4. Quantum Python environment -------------------------------------------------------------
if (-not $SkipQuantum) {
    Step "Quantum environment ($Venv)"
    $python = Join-Path $Venv "Scripts\python.exe"
    if (-not (Test-Path $python)) {
        $launcher = if (Get-Command py -ErrorAction SilentlyContinue) { "py" } elseif (Get-Command python -ErrorAction SilentlyContinue) { "python" } else { $null }
        if (-not $launcher) { throw "Python is not installed. Get it from https://www.python.org/downloads/ (tick 'Add python.exe to PATH')." }
        Write-Host "Creating the environment (first run only)..."
        if ($launcher -eq "py") { & py -3 -m venv $Venv } else { & python -m venv $Venv }
        & $python -m pip install --upgrade pip
        & $python -m pip install -r (Join-Path $repo "scripts\requirements-quantum.txt")
        if ($LASTEXITCODE -ne 0) { throw "Installing the quantum packages failed." }
    }
    & $python (Join-Path $repo "scripts\check_quantum.py")
    if ($LASTEXITCODE -ne 0) { throw "The quantum check failed; see the messages above." }
}

# --- 5. How to connect -------------------------------------------------------------------------
Step "Connect"
$ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.IPAddress -notmatch '^(127\.|169\.254\.)' -and $_.InterfaceAlias -notmatch 'vEthernet|WSL|Loopback' } |
    ForEach-Object { $_.IPAddress }
foreach ($ip in $ips) {
    Write-Host "Model API for WSL or other machines:  http://${ip}:$Port"
}
Write-Host "From the phone: connect with mosh to a tmux session in WSL (docs/SETUP.md, 'Using the phone');"
Write-Host "clod itself runs on this PC, never on the phone."
if (-not $SkipQuantum) {
    Write-Host "To run clod natively here, first activate the quantum environment:"
    Write-Host "  & '$Venv\Scripts\Activate.ps1'; clod -m $Model"
}
