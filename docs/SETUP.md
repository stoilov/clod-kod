# Setting up clod on each system

## Where things run

**The phone is only a screen.** Everything else runs on the PC, the way the Claude app on your phone shows work that runs on Anthropic's servers:

| Part | Where |
|---|---|
| **The model** (Ollama) | PC, on the GPU |
| **The agent** (clod: decides the next step, calls tools) | PC |
| **Code, files, simulations** (Python, Stim, …) | PC |
| **Your screen and keyboard** | Phone (Termux), or the PC itself |

clod's tools always act on the machine clod runs on, which is why clod runs on the PC. From the phone you attach to a clod session that lives on the PC:

- **Now:** `mosh` + `tmux`. The session keeps running when the phone sleeps or the connection drops, and you re-attach exactly where you were. See "Using the phone" below.
- **Later:** `clod serve`, a web interface in the phone's browser with notifications (planned; see [PLAN.md](PLAN.md)).

For a PC that's always on, follow "Windows PC with WSL" and "Keeping the PC available 24/7". tmux and mosh need Linux, which WSL provides; Ollama stays on Windows with the GPU.

The start scripts do the setup work for you:

| Script | For | What it does |
|---|---|---|
| `scripts\pc-start.ps1` | Windows | Exposes Ollama on the network, loads the model, opens the firewall port, creates and checks the quantum environment, prints how to connect |
| `scripts/pc-start.sh` | macOS, Linux, WSL | The same, minus the firewall step (and in WSL it uses the Ollama already running on Windows) |
| `scripts/check_quantum.py` | Any | Checks the quantum packages and runs a first error-correction experiment, with an optional plot |

---

## Windows PC (native)

**Install once:**

1. [Ollama for Windows](https://ollama.com/download)
2. [Git for Windows](https://git-scm.com). clod runs commands in its Git Bash.
3. [Go](https://go.dev/dl/), to build clod.
4. [Python 3](https://www.python.org/downloads/). Tick **"Add python.exe to PATH"** in the installer.

**Get and build clod** (PowerShell or Windows Terminal):

```powershell
git clone https://github.com/stoilov/clod-kod
cd clod-kod
go build -o clod.exe ./cmd/clod
```

**Start everything.** Run this each time you start a session; the first run also installs the quantum packages:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1 -Model "hf.co/bartowski/Qwen3.8-27B-GGUF:IQ3_M"
```

The script will:

- set `OLLAMA_HOST=0.0.0.0:11434` for your user, so Ollama accepts connections from your network;
- restart Ollama in the background (log in `%TEMP%\ollama.log`) and load the model into memory;
- open port 11434 for **private** networks. This needs an **administrator** PowerShell once; without one, the script tells you what to do;
- create `~\clod-quantum` (first run only), install [`requirements-quantum.txt`](../scripts/requirements-quantum.txt), and run the check: a repetition-code experiment whose table shows error correction at work;
- print the model's network address (for WSL or other machines) and how to reach the PC from the phone.

The restart replaces the Ollama tray app with a background server, so the tray icon disappears. That's expected; after a reboot the tray app starts again, already exposed.

**Use clod on the PC:**

```powershell
& "$HOME\clod-quantum\Scripts\Activate.ps1"   # so the model's `python` is the quantum environment
cd ~\my-research
~\clod-kod\clod.exe -m "hf.co/bartowski/Qwen3.8-27B-GGUF:IQ3_M"
```

Run clod in **Windows Terminal or PowerShell**, not the Git Bash window (mintty), where clod can't detect your keyboard as a terminal.

## Windows PC with WSL (Linux inside Windows)

This is the smoothest setup for the quantum packages. **Ollama stays on Windows** and uses the GPU directly, while clod and Python run in WSL.

1. **On Windows**, run `scripts\pc-start.ps1` as above. Add `-SkipQuantum` if all your quantum work will be in WSL.
2. **Let WSL reach Windows and use more memory.** Create `C:\Users\<you>\.wslconfig`:

   ```ini
   [wsl2]
   networkingMode=mirrored   # Windows 11: localhost works between Windows and WSL
   memory=24GB               # default is about half your RAM; leave ~8 GB for Windows
   processors=8              # cores WSL may use (default: all)
   ```

   Then run `wsl --shutdown` in PowerShell and reopen WSL.
3. **In WSL (Ubuntu):**

   ```bash
   sudo apt update && sudo apt install -y git curl python3-venv golang-go
   git clone https://github.com/stoilov/clod-kod ~/clod-kod && cd ~/clod-kod
   go build -o ~/bin/clod ./cmd/clod     # Ubuntu's Go may be too old: then use https://go.dev/dl
   scripts/pc-start.sh "hf.co/bartowski/Qwen3.8-27B-GGUF:IQ3_M"
   ```

   The script sees the Windows Ollama on `localhost` and doesn't start a second one. Without mirrored networking, point it at the PC's address instead:
   `OLLAMA_URL=http://192.168.0.3:11434 scripts/pc-start.sh <model>`.
4. **Keep projects in WSL's own disk** (`~/research`), not under `/mnt/c/...`, which is much slower.

## macOS (MacBook, 16 GB)

```bash
brew install go ollama python      # or install them from their websites
git clone https://github.com/stoilov/clod-kod ~/clod-kod && cd ~/clod-kod
go build -o ~/bin/clod ./cmd/clod
scripts/pc-start.sh qwen2.5-coder:14b
```

- With 16 GB of memory shared between the system and the model, use models up to about 14B. A 27B model won't fit alongside everything else.
- If the Ollama app is already running, the script uses it. For other devices to reach it, run `launchctl setenv OLLAMA_HOST 0.0.0.0:11434`, then quit and reopen the Ollama app.

## Linux

Install Go, git, Python 3 (with `python3-venv`) and [Ollama](https://ollama.com/download), then:

```bash
git clone https://github.com/stoilov/clod-kod ~/clod-kod && cd ~/clod-kod
go build -o ~/bin/clod ./cmd/clod
scripts/pc-start.sh <model>
```

If Ollama runs as a systemd service, the script uses it. To expose it on the network, run `sudo systemctl edit ollama`, add `Environment="OLLAMA_HOST=0.0.0.0"` under `[Service]`, then restart the service.

## Using the phone (Android, Termux)

The phone runs only `mosh`, a robust version of SSH, which shows a `tmux` session running on the PC. clod, the model and all code stay on the PC.

**1. In WSL on the PC (once):** install an SSH server, mosh and tmux, and start the SSH server automatically.

```bash
sudo apt install -y openssh-server mosh tmux
# Port 2222, so it does not clash with a Windows SSH server on port 22
sudo sed -i 's/^#\?Port .*/Port 2222/' /etc/ssh/sshd_config
# Start SSH as a normal service (Ubuntu's default socket activation ignores the port setting)
sudo systemctl disable --now ssh.socket 2>/dev/null; sudo systemctl enable --now ssh
```

- This needs systemd in WSL. Ubuntu enables it by default; otherwise add `[boot]` / `systemd=true` to `/etc/wsl.conf` and run `wsl --shutdown`.
- With mirrored networking, WSL listens on the PC's own address.
- Windows also has a separate firewall for WSL. To let the phone in, run this once in an **administrator** PowerShell (from Microsoft's WSL networking docs):

```powershell
New-NetFirewallHyperVRule -Name clod-ssh -DisplayName "clod SSH (WSL)" -Direction Inbound -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 2222
New-NetFirewallHyperVRule -Name clod-mosh -DisplayName "clod mosh (WSL)" -Direction Inbound -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol UDP -LocalPorts 60000-61000
```

**2. On the phone (once):**

```sh
pkg install mosh openssh
ssh-keygen -t ed25519                     # press Enter for the defaults
ssh-copy-id -p 2222 <wsl-user>@192.168.0.3   # log in with keys instead of a password
```

**3. Every time:**

```sh
mosh --ssh="ssh -p 2222" <wsl-user>@192.168.0.3 -- tmux new -A -s clod
```

This opens the `clod` tmux session on the PC, creating it the first time. Start clod in it, as on the PC:

```bash
source ~/clod-quantum/bin/activate && cd ~/research && clod -m "<model>"
```

To leave, close Termux or press Ctrl+B then D. clod keeps working, and the same command brings you back to where it was. While you're away, a task waits at any permission prompt until you return.

### Using the PC as a client too

On the PC, open a WSL (Ubuntu) tab in Windows Terminal and run the same command:

```bash
tmux new -A -s clod
```

You're in the same session as the phone: same conversation, same running task. Start something on the PC and check on it from the phone, or the other way round. Both can be attached at the same time.

tmux fits the window to the smallest attached screen, so the PC window shrinks to phone width while the phone is attached. To have the size follow whichever screen you used last, run this once in WSL:

```bash
echo 'set -g window-size latest' >> ~/.tmux.conf
tmux source-file ~/.tmux.conf 2>/dev/null || true   # applies it to a running tmux
```

Other options:

- `tmux attach -d -t clod` takes the session over and disconnects the other screen.
- Separate sessions run side by side, for example `tmux new -A -s sweep` for a long simulation and `tmux new -A -s chat` for questions, and either device can attach to either one.

## Keeping the PC available 24/7

- **No sleep:** Settings → System → Power → Screen and sleep → **when plugged in, put my device to sleep after: Never**. The screen may still turn off.
- **No surprise restarts:** Settings → Windows Update → Advanced options → **Active hours**. Set them to cover the times you work.
- **Ollama after a reboot:** the Ollama app starts when you sign in, already exposed to the network (`pc-start.ps1` saved `OLLAMA_HOST`).
- **WSL must stay running.** WSL can shut its Linux machine down when no Windows terminal is attached, which would end the tmux session and SSH server. Keep it alive with a task that starts at sign-in. In PowerShell (not as administrator):

  ```powershell
  $action  = New-ScheduledTaskAction -Execute "wsl.exe" -Argument "--exec sleep infinity"
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
  Register-ScheduledTask -TaskName "clod keep WSL running" -Action $action -Trigger $trigger `
      -Settings (New-ScheduledTaskSettingsSet -ExecutionTimeLimit 0 -AllowStartIfOnBatteries)
  Start-ScheduledTask -TaskName "clod keep WSL running"
  ```

  **Check that it works:** close every terminal window on the PC, wait two minutes, then connect from the phone.
- **After a reboot, nothing starts until someone signs in.** If the PC sits at home, turning on automatic sign-in for your account is the simplest fix; the screen can lock afterwards. Otherwise, sign in once after updates.

## Troubleshooting

| Problem | Fix |
|---|---|
| The phone can't connect | Check that the phone is on the same Wi-Fi; your Wi-Fi is a **Private** network in Windows settings; the WSL firewall rules above exist; and `ssh -p 2222 <wsl-user>@<PC IP>` works from the phone |
| mosh says "Nothing received from server" | The UDP rule for ports 60000–61000 is missing; plain `ssh -p 2222` still works meanwhile |
| The phone session is gone after some time | WSL was shut down. Set up the keep-running task above, then check it |
| "running scripts is disabled on this system" | Start it as shown: `powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1` |
| `bash not found: install Git for Windows` | Install Git for Windows; clod needs its Git Bash |
| The model is slow or Ollama runs out of memory | The model plus its context must fit in the GPU's 16 GB. Use a smaller quantization, or a smaller context with `clod -ctx 8192` |
| The model's Python lacks `stim` and similar packages | Activate the quantum environment before starting clod (the last lines of the start script show how) |
| The quantum check fails to install packages | Make sure Python is 64-bit and recent (3.10+), then delete `~/clod-quantum` and run the start script again |

## Security

- Exposing Ollama lets **anyone on your network** use your models; it has no password.
- SSH gives full access to your WSL user: use key login (`ssh-copy-id` above) and a strong password.
- Keep it to your home network: the firewall rule is for private networks only. Never forward port 11434 on your router.
- To use the PC from outside your home, use a VPN such as Tailscale instead.
