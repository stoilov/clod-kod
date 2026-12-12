<#
.SYNOPSIS
  Set up and start the research PC on Windows: installs whatever is missing, then starts everything.
  Safe to run again: each step checks first and only changes what is missing.

.DESCRIPTION
  1. Installs, only if missing (with winget): Ollama, Git for Windows, Go, Python, Tailscale.
  2. Builds qubike from this repository (for Windows, and for WSL) and puts `qubike` on your PATH.
  3. Starts Ollama open to your network, downloads the model if needed and loads it.
  4. Firewall: opens the Ollama port for private networks and for your Tailscale devices.
  5. Tailscale: signs this PC in to your private network (a browser sign-in the first time).
  6. Creates the quantum Python environment (~\qubike-lab) and checks it.
  7. WSL (skip with -SkipWSL): uses your existing distribution or installs Ubuntu, then adds tmux,
     mosh, an SSH server on port 2222, qubike and the quantum environment, and keeps WSL running.
  8. A sign-in task, so Ollama and the model start again after a reboot.
  9. Prints how to connect from this PC and from the phone.

  Steps that need an administrator (firewall rules, installing WSL) are collected and run together
  in one administrator window, so Windows asks for permission once.
  Settings you pass (model, distribution, skips) are remembered for the next run.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1 -Model qwen2.5-coder:7b
.EXAMPLE
  powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1          # later: same settings again
#>
param(
    [string]$Model = "",
    [string]$Distro = "",                 # WSL distribution; default: your default distribution
    [string]$Venv = "$HOME\qubike-lab",
    [int]$Port = 11434,
    [string]$KeepAlive = "",              # how long the model stays loaded after the last request
    [switch]$SkipWSL,
    [switch]$SkipTailscale,
    [switch]$SkipQuantum,
    [switch]$Yes,                         # answer yes to every question
    [switch]$AtLogon,                     # used by the sign-in task: start things only, no installs or questions
    [string]$AdminTasks = ""              # internal: the administrator part, run in the elevated window
)
# Native commands report problems through exit codes. Windows PowerShell 5.1 turns their stderr
# into terminating errors under "Stop", so errors are checked explicitly instead.
$ErrorActionPreference = "Continue"
$repo = Split-Path -Parent $PSScriptRoot
$stateDir = Join-Path $env:LOCALAPPDATA "qubike"
$binDir = Join-Path $stateDir "bin"
$coreDir = Join-Path $binDir "core"
$settingsFile = Join-Path $stateDir "pc-settings.json"
$wslFirewallCreator = '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'   # WSL's id in the Hyper-V firewall
$tailnetRange = "100.64.0.0/10"                                   # the addresses Tailscale gives devices

function Step($text) { Write-Host "`n== $text" -ForegroundColor Cyan }
function Info($text) { Write-Host "   $text" }
function Warn($text) { Write-Host "   $text" -ForegroundColor Yellow }
function Fail($text) { Write-Host "`n$text" -ForegroundColor Red; exit 1 }
function Ask($question) {
    if ($Yes) { return $true }
    if ($AtLogon) { return $false }
    $a = Read-Host "   $question [y/N]"
    return $a -match '^(y|yes)$'
}
function IsAdmin {
    ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
        [Security.Principal.WindowsBuiltInRole]::Administrator)
}
function RefreshPath {
    $env:Path = [Environment]::GetEnvironmentVariable("Path", "Machine") + ";" + [Environment]::GetEnvironmentVariable("Path", "User")
}
function WriteUtf8($path, $text) {
    # UTF-8 without a byte-order mark: Go's JSON reader and Linux tools reject the mark.
    [IO.File]::WriteAllText($path, $text, (New-Object Text.UTF8Encoding($false)))
}

# =============================================================================================
# Administrator part: runs in the elevated window that the main part starts, then exits.
# =============================================================================================
if ($AdminTasks) {
    foreach ($task in $AdminTasks.Split(",")) {
        switch ($task) {
            "firewall-ollama" {
                $name = "Ollama $Port (qubike)"
                if (-not (Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue)) {
                    # Private networks (home Wi-Fi) only, never public ones.
                    New-NetFirewallRule -DisplayName $name -Direction Inbound -Protocol TCP -LocalPort $Port -Action Allow -Profile Private | Out-Null
                    Write-Host "Opened TCP port $Port for private networks."
                }
                $name = "Ollama $Port over Tailscale (qubike)"
                if (-not (Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue)) {
                    New-NetFirewallRule -DisplayName $name -Direction Inbound -Protocol TCP -LocalPort $Port -Action Allow -Profile Any -RemoteAddress $tailnetRange | Out-Null
                    Write-Host "Opened TCP port $Port for your Tailscale devices."
                }
            }
            "firewall-wsl" {
                if (-not (Get-NetFirewallHyperVRule -Name "qubike-ssh" -ErrorAction SilentlyContinue)) {
                    New-NetFirewallHyperVRule -Name "qubike-ssh" -DisplayName "qubike SSH (WSL)" -Direction Inbound -VMCreatorId $wslFirewallCreator -Protocol TCP -LocalPorts "2222" | Out-Null
                    Write-Host "Allowed SSH (TCP 2222) into WSL."
                }
                if (-not (Get-NetFirewallHyperVRule -Name "qubike-mosh" -ErrorAction SilentlyContinue)) {
                    New-NetFirewallHyperVRule -Name "qubike-mosh" -DisplayName "qubike mosh (WSL)" -Direction Inbound -VMCreatorId $wslFirewallCreator -Protocol UDP -LocalPorts "60000-61000" | Out-Null
                    Write-Host "Allowed mosh (UDP 60000-61000) into WSL."
                }
            }
            "install-wsl" {
                Write-Host "Installing WSL with Ubuntu..."
                & wsl.exe --install -d Ubuntu --no-launch
            }
        }
    }
    Write-Host "`nAdministrator steps done. This window closes in 5 seconds."
    Start-Sleep -Seconds 5
    exit 0
}

# =============================================================================================
# Settings: what you pass now, otherwise what you passed last time, otherwise the defaults.
# =============================================================================================
New-Item -ItemType Directory -Force -Path $coreDir | Out-Null
$saved = $null
if (Test-Path $settingsFile) { $saved = Get-Content $settingsFile -Raw | ConvertFrom-Json }
function Pick($now, $name, $default) {
    if ($now) { return $now }
    if ($saved -and $saved.$name) { return $saved.$name }
    return $default
}
$Model = Pick $Model "Model" "qwen2.5-coder:7b"
$KeepAlive = Pick $KeepAlive "KeepAlive" "30m"
$Distro = Pick $Distro "Distro" ""
if ($saved) {
    if (-not $PSBoundParameters.ContainsKey("SkipWSL") -and $saved.SkipWSL) { $SkipWSL = [switch]$true }
    if (-not $PSBoundParameters.ContainsKey("SkipTailscale") -and $saved.SkipTailscale) { $SkipTailscale = [switch]$true }
    if (-not $PSBoundParameters.ContainsKey("SkipQuantum") -and $saved.SkipQuantum) { $SkipQuantum = [switch]$true }
}
function SaveSettings {
    $s = [ordered]@{ Model = $Model; KeepAlive = $KeepAlive; Distro = $Distro
        SkipWSL = [bool]$SkipWSL; SkipTailscale = [bool]$SkipTailscale; SkipQuantum = [bool]$SkipQuantum }
    WriteUtf8 $settingsFile ($s | ConvertTo-Json)
}
SaveSettings
$adminNeeded = New-Object System.Collections.Generic.List[string]

function RunAdminTasks {
    if ($adminNeeded.Count -eq 0 -or $AtLogon) { return }
    $list = ($adminNeeded | Select-Object -Unique) -join ","
    if (IsAdmin) {
        & $PSCommandPath -AdminTasks $list -Port $Port
    } else {
        Info "Some steps need an administrator ($list). Windows asks for permission once."
        $argLine = "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -AdminTasks $list -Port $Port"
        try {
            Start-Process powershell.exe -Verb RunAs -Wait -ArgumentList $argLine
        } catch {
            Warn "Administrator permission was refused; these steps were skipped: $list"
        }
    }
    $adminNeeded.Clear()
}

# =============================================================================================
# 1. Programs
# =============================================================================================
function Ensure($label, $wingetId, $url, [scriptblock]$present) {
    if (& $present) { Info "$label`: installed"; return $true }
    if ($AtLogon) { Warn "$label is missing; run this script by hand to install it."; return $false }
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
        Warn "$label is missing and winget is not available. Install it from $url, then run this script again."
        return $false
    }
    Info "$label`: installing..."
    & winget install --id $wingetId --exact --silent --accept-package-agreements --accept-source-agreements
    RefreshPath
    if (& $present) { Info "$label`: installed"; return $true }
    Warn "$label could not be installed automatically. Install it from $url, then run this script again."
    return $false
}
$tailscaleExe = Join-Path $env:ProgramFiles "Tailscale\tailscale.exe"

if (-not $AtLogon) {
    Step "Programs"
    $ok = Ensure "Ollama" "Ollama.Ollama" "https://ollama.com/download" {
        [bool](Get-Command ollama -ErrorAction SilentlyContinue) }
    if (-not $ok) { Fail "Ollama is required." }
    $null = Ensure "Git for Windows (qubike's bash)" "Git.Git" "https://git-scm.com/download/win" {
        [bool](Get-Command git -ErrorAction SilentlyContinue) }
    $haveGo = Ensure "Go (builds qubike)" "GoLang.Go" "https://go.dev/dl/" {
        [bool](Get-Command go -ErrorAction SilentlyContinue) }
    if (-not $SkipQuantum) {
        $null = Ensure "Python" "Python.Python.3.12" "https://www.python.org/downloads/" {
            [bool](Get-Command py -ErrorAction SilentlyContinue) }
    }
    if (-not $SkipTailscale) {
        $null = Ensure "Tailscale" "tailscale.tailscale" "https://tailscale.com/download/windows" {
            Test-Path $tailscaleExe }
    }

    # ==========================================================================================
    # 2. qubike
    # ==========================================================================================
    Step "qubike"
    if ($haveGo) {
        Push-Location $repo
        $env:CGO_ENABLED = "0"
        & go build -o (Join-Path $coreDir "qubike.exe") ./cmd/qubike
        $winOk = ($LASTEXITCODE -eq 0)
        $env:GOOS = "linux"
        $env:GOARCH = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
        & go build -o (Join-Path $coreDir "qubike-linux") ./cmd/qubike
        $linuxOk = ($LASTEXITCODE -eq 0)
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
        Pop-Location
        if (-not $winOk -or -not $linuxOk) { Fail "Building qubike failed; see the messages above." }
        Info "built qubike for Windows and for WSL"
    } elseif (Test-Path (Join-Path $coreDir "qubike.exe")) {
        Warn "Go is missing, so qubike was not rebuilt; using the existing build."
    } else {
        Fail "Go is needed to build qubike. Install it from https://go.dev/dl/ and run this script again."
    }
    # `qubike` starts qubike with the quantum Python environment active.
    $cmd = "@echo off`r`nset `"VIRTUAL_ENV=$Venv`"`r`nset `"PATH=$Venv\Scripts;%PATH%`"`r`n`"%~dp0core\qubike.exe`" %*`r`n"
    WriteUtf8 (Join-Path $binDir "qubike.cmd") $cmd
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (($userPath -split ";") -notcontains $binDir) {
        [Environment]::SetEnvironmentVariable("Path", ($userPath.TrimEnd(";") + ";" + $binDir), "User")
        Info "added $binDir to your PATH (new terminals see it)"
    }
    RefreshPath
    # The default model for qubike, unless you have already chosen one in qubike.
    $cfgPath = Join-Path $env:APPDATA "qubike\config.json"
    $cfg = if (Test-Path $cfgPath) { Get-Content $cfgPath -Raw | ConvertFrom-Json } else { New-Object psobject }
    if (-not $cfg.model) {
        $cfg | Add-Member -NotePropertyName model -NotePropertyValue $Model -Force
        New-Item -ItemType Directory -Force -Path (Split-Path $cfgPath) | Out-Null
        WriteUtf8 $cfgPath ($cfg | ConvertTo-Json)
        Info "qubike's default model: $Model"
    }
}

# =============================================================================================
# 3. Ollama, open to your network, with the model loaded
# =============================================================================================
Step "Ollama"
if (-not (Get-Command ollama -ErrorAction SilentlyContinue)) { Fail "Ollama is not installed: https://ollama.com/download" }
$hostValue = "0.0.0.0:$Port"
if ([Environment]::GetEnvironmentVariable("OLLAMA_HOST", "User") -ne $hostValue) {
    # Saved for your user, so the Ollama app also listens on the network after a reboot.
    [Environment]::SetEnvironmentVariable("OLLAMA_HOST", $hostValue, "User")
    Info "saved OLLAMA_HOST=$hostValue for your user"
}
$env:OLLAMA_HOST = $hostValue
$env:OLLAMA_KEEP_ALIVE = $KeepAlive
Get-Process -Name "ollama app", "ollama" -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Seconds 1
$log = Join-Path $env:TEMP "ollama.log"
Start-Process -FilePath "ollama" -ArgumentList "serve" -WindowStyle Hidden -RedirectStandardError $log
$api = "http://127.0.0.1:$Port"
$v = $null
for ($i = 0; $i -lt 30 -and -not $v; $i++) {
    try { $v = Invoke-RestMethod "$api/api/version" -TimeoutSec 2 } catch { Start-Sleep -Seconds 1 }
}
if (-not $v) { Fail "Ollama did not start; see $log" }
Info "Ollama $($v.version) listening on port $Port (log: $log)"

$installed = (Invoke-RestMethod "$api/api/tags").models | ForEach-Object { $_.name }
if ($installed -notcontains $Model) {
    if ($AtLogon) { Fail "Model $Model is not downloaded; run this script by hand." }
    Info "downloading $Model..."
    & ollama pull $Model
    if ($LASTEXITCODE -ne 0) { Fail "ollama pull $Model failed." }
}
Info "loading $Model (the first time can take a minute)..."
$body = @{ model = $Model; keep_alive = $KeepAlive } | ConvertTo-Json
try {
    Invoke-RestMethod "$api/api/generate" -Method Post -Body $body -ContentType "application/json" -TimeoutSec 600 | Out-Null
    Info "$Model is loaded and stays in memory for $KeepAlive after the last request"
} catch { Warn "Loading $Model failed: $($_.Exception.Message)" }

if ($AtLogon) { exit 0 }   # the sign-in task stops here; Tailscale and WSL start by themselves

# =============================================================================================
# 4. Firewall for Ollama (administrator; collected and run together later)
# =============================================================================================
if (-not (Get-NetFirewallRule -DisplayName "Ollama $Port (qubike)" -ErrorAction SilentlyContinue) -or
    -not (Get-NetFirewallRule -DisplayName "Ollama $Port over Tailscale (qubike)" -ErrorAction SilentlyContinue)) {
    $adminNeeded.Add("firewall-ollama")
}

# =============================================================================================
# 5. Tailscale
# =============================================================================================
$tsIp = $null
if (-not $SkipTailscale -and (Test-Path $tailscaleExe)) {
    Step "Tailscale"
    $state = $null
    try { $state = (& $tailscaleExe status --json | Out-String | ConvertFrom-Json).BackendState } catch { }
    if ($state -ne "Running") {
        Info "Signing this PC in to Tailscale: a browser page opens, or a link appears below."
        Info "Sign in with the same account you will use on the phone."
        & $tailscaleExe up
    }
    $tsIp = & $tailscaleExe ip -4 | Select-Object -First 1
    if ($tsIp) { Info "this PC's Tailscale address: $tsIp" } else { Warn "Tailscale is not connected yet; run this script again after signing in." }
}

# =============================================================================================
# 6. Quantum Python environment
# =============================================================================================
if (-not $SkipQuantum) {
    Step "Quantum environment ($Venv)"
    $python = Join-Path $Venv "Scripts\python.exe"
    if (-not (Test-Path $python)) {
        if (-not (Get-Command py -ErrorAction SilentlyContinue)) { Fail "Python is missing: https://www.python.org/downloads/" }
        Info "creating the environment (first run only)..."
        & py -3 -m venv $Venv
        & $python -m pip install -q --upgrade pip
    }
    & $python -m pip install -q -r (Join-Path $repo "scripts\requirements-quantum.txt")
    if ($LASTEXITCODE -ne 0) { Fail "Installing the quantum packages failed." }
    & $python (Join-Path $repo "scripts\check_quantum.py")
    if ($LASTEXITCODE -ne 0) { Warn "The quantum check failed; see the messages above." }
}

# =============================================================================================
# 7. WSL
# =============================================================================================
$wslUser = $null
$env:WSL_UTF8 = "1"   # plain text output from wsl.exe instead of UTF-16
function WslLines([string[]]$wslArgs) {
    $out = & wsl.exe @wslArgs
    return @($out | ForEach-Object { ($_ -replace "`0", "").Trim() } | Where-Object { $_ })
}
function ToWslPath($winPath) {
    return (WslLines @("-d", $Distro, "--exec", "wslpath", "-a", ($winPath -replace '\\', '/'))) | Select-Object -First 1
}
function IniHasKey($lines, $section, $key) {
    $in = $false
    foreach ($l in $lines) {
        $t = $l.Trim()
        if ($t -match '^\[(.+)\]$') { $in = ($Matches[1] -ieq $section); continue }
        if ($in -and $t -match "^$key\s*=") { return $true }
    }
    return $false
}
function SetIniKey([System.Collections.Generic.List[string]]$lines, $section, $key, $value) {
    for ($i = 0; $i -lt $lines.Count; $i++) {
        if ($lines[$i].Trim() -ieq "[$section]") { $lines.Insert($i + 1, "$key=$value"); return }
    }
    if ($lines.Count -gt 0 -and $lines[$lines.Count - 1].Trim()) { $lines.Add("") }
    $lines.Add("[$section]"); $lines.Add("$key=$value")
}

if (-not $SkipWSL) {
    Step "WSL"
    $list = @()
    if (Get-Command wsl.exe -ErrorAction SilentlyContinue) {
        $list = @(WslLines @("--list", "--verbose") | Select-Object -Skip 1 | Where-Object { $_ -notmatch 'docker-desktop' })
    }
    if ($list.Count -eq 0) {
        if (Ask "No WSL distribution found. Install WSL with Ubuntu now? (needs an administrator and a restart)") {
            $adminNeeded.Add("install-wsl")
            RunAdminTasks
            Warn "Next: restart Windows if asked, open 'Ubuntu' from the Start menu once and choose a"
            Warn "Linux user name and password, then run this script again to finish the WSL part."
        } else {
            Warn "Skipping WSL. Run with -SkipWSL to stop being asked."
        }
    } else {
        # Lines look like "* Ubuntu    Running    2"; the star marks the default distribution.
        $rows = foreach ($l in $list) {
            $parts = ($l.TrimStart("*").Trim() -split '\s+')
            [pscustomobject]@{ Name = $parts[0]; Version = $parts[-1]; IsDefault = $l.StartsWith("*") }
        }
        if (-not $Distro) { $Distro = ($rows | Where-Object { $_.IsDefault } | Select-Object -First 1).Name }
        if (-not $Distro) { $Distro = $rows[0].Name }
        $row = $rows | Where-Object { $_.Name -eq $Distro }
        if (-not $row) { Fail "WSL distribution '$Distro' not found. Installed: $(($rows | ForEach-Object Name) -join ', ')" }
        SaveSettings
        Info "using distribution: $Distro"
        $build = [Environment]::OSVersion.Version.Build
        if ($row.Version -ne "2") {
            Warn "$Distro runs on WSL 1. Convert it with: wsl --set-version $Distro 2   (then run this script again)"
        } else {
            # --- .wslconfig: your values stay; only missing settings are added ---------------
            $wslconfig = Join-Path $HOME ".wslconfig"
            $lines = New-Object System.Collections.Generic.List[string]
            if (Test-Path $wslconfig) { Get-Content $wslconfig | ForEach-Object { $lines.Add($_) } }
            $wanted = @()
            if ($build -ge 22621) {
                if (-not (IniHasKey $lines "wsl2" "networkingMode")) {
                    $wanted += ,@("wsl2", "networkingMode", "mirrored", "WSL shares this PC's network address, so the phone and localhost reach it")
                }
            } else {
                Warn "Mirrored networking needs Windows 11 22H2 or newer; phone access to WSL depends on it."
            }
            if (-not (IniHasKey $lines "wsl2" "memory")) {
                $gb = [math]::Floor((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory / 1GB / 2)
                $wanted += ,@("wsl2", "memory", "${gb}GB", "the most WSL may use: a limit, not a reservation")
            }
            if (-not (IniHasKey $lines "experimental" "autoMemoryReclaim")) {
                $wanted += ,@("experimental", "autoMemoryReclaim", "gradual", "WSL hands unused memory back to Windows")
            }
            foreach ($l in $lines) {
                if ($l -match '^\s*networkingMode\s*=\s*(\S+)' -and $Matches[1] -ne "mirrored") {
                    Warn ".wslconfig sets networkingMode=$($Matches[1]); phone access to WSL assumes 'mirrored'."
                }
            }
            if ($wanted.Count -gt 0) {
                Info "Your .wslconfig is missing these settings:"
                foreach ($w in $wanted) { Info ("  [{0}] {1}={2}   ({3})" -f $w[0], $w[1], $w[2], $w[3]) }
                if (Ask "Add them? Your other settings stay as they are, and a backup is kept.") {
                    if (Test-Path $wslconfig) { Copy-Item $wslconfig "$wslconfig.bak-$(Get-Date -Format yyyyMMdd-HHmmss)" }
                    foreach ($w in $wanted) { SetIniKey $lines $w[0] $w[1] $w[2] }
                    WriteUtf8 $wslconfig (($lines -join "`r`n") + "`r`n")
                    Info "updated $wslconfig"
                    if (Ask "WSL must restart to use them, which ends anything running in WSL now (tmux sessions too). Restart WSL now?") {
                        & wsl.exe --shutdown
                        Info "WSL restarted"
                    } else {
                        Warn "The new settings apply after the next WSL restart (wsl --shutdown)."
                    }
                }
            }

            # --- Inside WSL -----------------------------------------------------------------
            $wslUser = (WslLines @("-d", $Distro, "--exec", "id", "-un")) | Select-Object -First 1
            if ($wslUser -eq "root") {
                Warn "$Distro has no normal user (it signs in as root). Create one and make it the default,"
                Warn "then run this script again:  wsl -d $Distro -u root -- adduser <name>"
                Warn "and add these two lines to /etc/wsl.conf:  [user]  default=<name>"
            } else {
                # A copy of the setup script with Linux line endings, whatever git did on checkout.
                $setupCopy = Join-Path $stateDir "wsl-setup.sh"
                WriteUtf8 $setupCopy ((Get-Content (Join-Path $repo "scripts\wsl-setup.sh") -Raw) -replace "`r`n", "`n")
                $wslSetup = ToWslPath $setupCopy
                $wslRepo = ToWslPath $repo
                $wslBin = ToWslPath (Join-Path $coreDir "qubike-linux")

                Info "system part: packages, SSH server on port 2222 (as root)..."
                & wsl.exe -d $Distro -u root --exec bash $wslSetup root
                if ($LASTEXITCODE -eq 10) {
                    & wsl.exe --terminate $Distro
                    & wsl.exe -d $Distro -u root --exec bash $wslSetup root
                }
                if ($LASTEXITCODE -ne 0) {
                    Warn "The WSL system part failed (exit code $LASTEXITCODE); see the messages above."
                } elseif ($build -ge 22621) {
                    $haveRules = $false
                    try {
                        $haveRules = [bool](Get-NetFirewallHyperVRule -Name "qubike-ssh" -ErrorAction Stop) -and
                                     [bool](Get-NetFirewallHyperVRule -Name "qubike-mosh" -ErrorAction Stop)
                    } catch { }
                    if (-not $haveRules) { $adminNeeded.Add("firewall-wsl") }
                }

                Info "your part: qubike, quantum environment, shell and tmux settings..."
                & wsl.exe -d $Distro --exec bash $wslSetup user $wslRepo $wslBin
                if ($LASTEXITCODE -ne 0) { Warn "The WSL user part failed (exit code $LASTEXITCODE); see the messages above." }

                # --- Keep WSL running after every window closes ------------------------------
                $keepName = "qubike keep WSL running"
                $keepAction = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -Command wsl.exe -d '$Distro' --exec sleep infinity"
                $keepTrigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
                $keepSettings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
                Register-ScheduledTask -TaskName $keepName -Action $keepAction -Trigger $keepTrigger -Settings $keepSettings -Force | Out-Null
                if ((Get-ScheduledTask -TaskName $keepName).State -ne "Running") { Start-ScheduledTask -TaskName $keepName }
                Info "WSL keeps running in the background (task '$keepName')"
            }
        }
    }
}

# =============================================================================================
# 8. Administrator steps, then the sign-in task
# =============================================================================================
if ($adminNeeded.Count -gt 0) { Step "Administrator steps"; RunAdminTasks }

Step "Start at sign-in"
$startName = "qubike start"
$startAction = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$PSCommandPath`" -AtLogon"
$startTrigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$startSettings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName $startName -Action $startAction -Trigger $startTrigger -Settings $startSettings -Force | Out-Null
Info "task '$startName' starts Ollama with $Model when you sign in"

# =============================================================================================
# 9. How to connect
# =============================================================================================
Step "Connect"
$addresses = @()
Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.IPAddress -notmatch '^(127\.|169\.254\.|100\.)' -and $_.InterfaceAlias -notmatch 'vEthernet|WSL|Loopback|Tailscale' } |
    ForEach-Object { $addresses += ,@($_.IPAddress, "at home") }
if ($tsIp) { $addresses += ,@($tsIp, "anywhere, through Tailscale") }

Info "On this PC (open a new terminal first, so it sees the updated PATH):"
Info "  cd <your project folder>; qubike"
if ($wslUser -and $wslUser -ne "root") {
    Info "In WSL, in a session that survives disconnects:"
    Info "  wsl -d $Distro     then:  tmux new -A -s qubike     then:  qubike"
    Info ""
    Info "From the phone (Termux), once:  pkg install mosh openssh; ssh-keygen -t ed25519"
    foreach ($a in $addresses) { Info "  ssh-copy-id -p 2222 $wslUser@$($a[0])      ($($a[1]); asks for your WSL password)" }
    Info "Every time:"
    foreach ($a in $addresses) { Info "  mosh --ssh=`"ssh -p 2222`" $wslUser@$($a[0]) -- tmux new -A -s qubike      ($($a[1]))" }
    Info ""
}
foreach ($a in $addresses) { Info "Model API for other machines: http://$($a[0]):$Port   ($($a[1]))" }
Info ""
Info "Run this script again any time: it only installs or changes what is missing."
