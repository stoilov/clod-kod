# Setting up qubike on each system

## Where things run

**The phone is only a screen.** Everything else runs on the PC, the way the Claude app on your phone shows work that runs on Anthropic's servers:

| Part | Where |
|---|---|
| **The model** (Ollama) | PC, on the GPU |
| **The agent** (qubike: decides the next step, calls tools) | PC |
| **Code, files, simulations** (Python, Stim, …) | PC |
| **Your screen and keyboard** | Phone (Termux), or the PC itself |

qubike's tools always act on the machine qubike runs on, which is why qubike runs on the PC. From the phone you attach to a qubike session that lives on the PC:

- **Now:** `mosh` + `tmux` in WSL. The session keeps running when the phone sleeps or the connection drops, and you re-attach exactly where you were. See "Using the phone" below.
- **Later:** `qubike serve`, a web interface in the phone's browser with notifications (planned; see [PLAN.md](PLAN.md)). It runs on plain Windows, without WSL.

The scripts:

| Script | For | What it does |
|---|---|---|
| `scripts\pc-start.ps1` | Windows | **One script for everything:** installs what is missing, starts it all, sets up WSL and Tailscale. Safe to run again |
| `scripts/wsl-setup.sh` | WSL | The WSL part, called by `pc-start.ps1`; you don't run it yourself |
| `scripts/pc-start.sh` | macOS, Linux | Starts Ollama with the model, creates and checks the quantum environment |
| `scripts/check_quantum.py` | Any | Checks the quantum packages and runs a first error-correction experiment, with an optional plot |

---

## Windows PC

**You need:** Windows 10 or 11 with winget (built in on current versions), and this repository. If git isn't installed yet, download the repository as a ZIP from GitHub and unpack it; later runs can use git.

```powershell
git clone https://github.com/stoilov/qubike
cd qubike
powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1 -Model "<model>"
```

Run it again any time, without `-Model`: it remembers your settings, installs or changes only what is missing, and starts everything. A sign-in task runs the start part after every reboot.

**What it does, in order:**

1. **Programs:** installs Ollama, Git for Windows (qubike runs commands in its bash), Go (builds qubike), Python and Tailscale, each only if missing.
2. **qubike:** builds it for Windows and for WSL, and puts a `qubike` command on your PATH that starts qubike with the quantum Python environment active. Sets the model as qubike's default unless you've already chosen one.
3. **Ollama:** sets `OLLAMA_HOST=0.0.0.0:11434` for your user so other devices can reach it, restarts it in the background (log in `%TEMP%\ollama.log`), downloads the model if needed and loads it. The Ollama tray icon disappears while the background server runs; that's expected.
4. **Firewall:** opens port 11434 for private networks (home Wi-Fi, never public networks) and for your Tailscale devices.
5. **Tailscale:** the first time, a browser page asks you to sign in. Use the same account on the phone. The script then prints the PC's Tailscale address, which works from anywhere.
6. **Quantum environment:** creates `~\qubike-lab`, installs [`requirements-quantum.txt`](../scripts/requirements-quantum.txt) and runs the check: a repetition-code experiment whose table shows error correction at work.
7. **WSL** (skip with `-SkipWSL`), described below.
8. **Sign-in task** `qubike start`: starts Ollama with the model after every reboot.
9. **How to connect:** prints the exact commands for this PC, WSL and the phone, with your addresses filled in.

Steps that need an administrator (firewall rules, installing WSL) are collected and run together at the end, so Windows asks for permission once.

**Options:** `-Model <name>`, `-Distro <WSL distribution>`, `-SkipWSL`, `-SkipTailscale`, `-SkipQuantum`, `-KeepAlive 30m` (how long the model stays loaded after the last request), `-Yes` (answer yes to every question).

**Use qubike on the PC:** open a new terminal (so it sees the updated PATH), go to a project folder and run `qubike`. Use **Windows Terminal or PowerShell**, not the Git Bash window (mintty), where qubike can't detect your keyboard as a terminal.

### The WSL part

WSL is only needed for phone access through mosh and tmux, which don't exist for Windows. **An existing WSL is reused**: nothing is reinstalled, and only missing pieces are added.

- **No WSL yet:** the script offers to install WSL with Ubuntu. That needs one restart; then open **Ubuntu** from the Start menu once to choose a Linux user name and password, and run the script again.
- **Your distribution:** your default one, or `-Distro <name>`. Ubuntu and Debian are supported, and it must run on WSL 2.
- **`.wslconfig`:** your values stay as they are. If any of these settings is missing, the script shows it and asks before adding it, keeping a backup of the file:

  ```ini
  [wsl2]
  networkingMode=mirrored    # WSL shares the PC's address: localhost works both ways, and the phone can reach WSL (Windows 11 22H2+)
  memory=<half your RAM>GB   # the most WSL may use: a limit, not a reservation
  [experimental]
  autoMemoryReclaim=gradual  # WSL hands unused memory back to Windows
  ```

  WSL restarts to apply them, which ends anything running in WSL; the script asks first.
- **As root inside WSL:** installs git, curl, Python's venv, tmux, mosh and an SSH server; turns on systemd if needed; runs SSH on **port 2222** (port 22 may belong to Windows) and starts it with WSL.
- **As your WSL user:** installs qubike in `~/bin`; adds a marked block to `~/.bashrc` that puts `~/bin` on PATH, points qubike at the Windows Ollama and starts qubike with the quantum environment; sets tmux's `window-size latest`; creates `~/qubike-lab` and runs the check.
- **Windows side:** the firewall rules that let the phone into WSL (TCP 2222, UDP 60000–61000), and a hidden task, `qubike keep WSL running`, that keeps WSL running after every window closes, so tmux sessions survive.

Keep projects in WSL's own disk (`~/research`), not under `/mnt/c/...`, which is much slower.

## macOS (MacBook, 16 GB)

```bash
brew install go ollama python      # or install them from their websites
git clone https://github.com/stoilov/qubike ~/qubike && cd ~/qubike
go build -o ~/bin/qubike ./cmd/qubike
scripts/pc-start.sh qwen2.5-coder:14b
```

- With 16 GB of memory shared between the system and the model, use models up to about 14B. A 27B model won't fit alongside everything else.
- If the Ollama app is already running, the script uses it. For other devices to reach it, run `launchctl setenv OLLAMA_HOST 0.0.0.0:11434`, then quit and reopen the Ollama app.

## Linux

Install Go, git, Python 3 (with `python3-venv`) and [Ollama](https://ollama.com/download), then:

```bash
git clone https://github.com/stoilov/qubike ~/qubike && cd ~/qubike
go build -o ~/bin/qubike ./cmd/qubike
scripts/pc-start.sh <model>
```

If Ollama runs as a systemd service, the script uses it. To expose it on the network, run `sudo systemctl edit ollama`, add `Environment="OLLAMA_HOST=0.0.0.0"` under `[Service]`, then restart the service.

## Using the phone (Android, Termux)

The phone runs only `mosh`, a robust version of SSH, which shows a `tmux` session running on the PC. qubike, the model and all code stay on the PC.

**1. On the PC:** `pc-start.ps1` sets up WSL for this (SSH on port 2222, mosh, tmux, the firewall rules, keeping WSL running). At the end it prints the commands below with your user name and addresses filled in.

**2. On the phone (once):**

- Install [Tailscale](https://tailscale.com/download) and sign in with the same account as on the PC. The PC is then reachable from anywhere, not only at home.
- In Termux:

```sh
pkg install mosh openssh
ssh-keygen -t ed25519                          # press Enter for the defaults
ssh-copy-id -p 2222 <wsl-user>@<PC address>    # log in with keys instead of a password
```

`<PC address>` is the PC's home address (for example `192.168.x.x`) or its Tailscale address (`100.x.y.z`), which works at home and away. `ssh-copy-id` asks for your WSL password once.

**3. Every time:**

```sh
mosh --ssh="ssh -p 2222" <wsl-user>@<PC address> -- tmux new -A -s qubike
```

This opens the `qubike` tmux session on the PC, creating it the first time. Start qubike in it, as on the PC:

```bash
cd ~/research && qubike
```

To leave, close Termux or press Ctrl+B then D. qubike keeps working, and the same command brings you back to where it was. While you're away, a task waits at any permission prompt until you return.

### Using the PC as a client too

On the PC, open a WSL (Ubuntu) tab in Windows Terminal and run the same command:

```bash
tmux new -A -s qubike
```

You're in the same session as the phone: same conversation, same running task. Start something on the PC and check on it from the phone, or the other way round. Both can be attached at the same time.

tmux fits the window to the smallest attached screen, so the PC window shrinks to phone width while the phone is attached. To have the size follow whichever screen you used last, run this once in WSL:

```bash
echo 'set -g window-size latest' >> ~/.tmux.conf
tmux source-file ~/.tmux.conf 2>/dev/null || true   # applies it to a running tmux
```

Other options:

- `tmux attach -d -t qubike` takes the session over and disconnects the other screen.
- Separate sessions run side by side, for example `tmux new -A -s sweep` for a long simulation and `tmux new -A -s chat` for questions, and either device can attach to either one.

## Keeping the PC available 24/7

- **No sleep:** Settings → System → Power → Screen and sleep → **when plugged in, put my device to sleep after: Never**. The screen may still turn off.
- **No surprise restarts:** Settings → Windows Update → Advanced options → **Active hours**. Set them to cover the times you work.
- **After a reboot:** the `qubike start` task starts Ollama with the model, the `qubike keep WSL running` task starts WSL (and with it the SSH server), and Tailscale starts as a Windows service. All three are set up by `pc-start.ps1`.
- **Check that WSL stays up:** close every terminal window on the PC, wait two minutes, then connect from the phone.
- **After a reboot, nothing starts until someone signs in.** If the PC sits at home, turning on automatic sign-in for your account is the simplest fix; the screen can lock afterwards. Otherwise, sign in once after updates.

## Troubleshooting

| Problem | Fix |
|---|---|
| The phone can't connect | Away from home, use the Tailscale address and check Tailscale is on in the phone. At home, check the phone is on the same Wi-Fi and your Wi-Fi is a **Private** network in Windows settings. Then check `ssh -p 2222 <wsl-user>@<PC address>` works from the phone |
| winget is missing or an install fails | Install that program from the link the script prints, then run the script again |
| `systemd is turned on ... but is not running` | Update WSL: `wsl --update`, then `wsl --shutdown`, then run the script again |
| mosh says "Nothing received from server" | The UDP rule for ports 60000–61000 is missing; plain `ssh -p 2222` still works meanwhile |
| The phone session is gone after some time | WSL was shut down. Check that the `qubike keep WSL running` task exists in Task Scheduler and is running; run `pc-start.ps1` again to recreate it |
| "running scripts is disabled on this system" | Start it as shown: `powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1` |
| `bash not found: install Git for Windows` | Install Git for Windows; qubike needs its Git Bash |
| The model is slow or Ollama runs out of memory | The model plus its context must fit in the GPU's memory. Use a smaller quantization, or a smaller context with `qubike -ctx 8192` |
| The model's Python lacks `stim` and similar packages | Start qubike with the `qubike` command the script installed: it activates the quantum environment. In an old terminal, open a new one first |
| The quantum check fails to install packages | Make sure Python is 64-bit and recent (3.10+), then delete `~/qubike-lab` and run the start script again |

## Security

- Exposing Ollama lets **anyone on your network** use your models; it has no password.
- SSH gives full access to your WSL user: use key login (`ssh-copy-id` above) and a strong password.
- Keep it to your home network: the firewall rule is for private networks only. Never forward port 11434 on your router.
- To use the PC from outside your home, use Tailscale (set up by `pc-start.ps1`), never router port forwarding. Only devices signed in to your Tailscale account can reach the PC.
