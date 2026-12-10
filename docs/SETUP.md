# Setting up clod on each system

clod has three parts. They can share one machine or be spread across several:

| Part | What it is | Where it belongs |
|---|---|---|
| **Model server** | Ollama with the AI model | The machine with the GPU: your Windows PC |
| **Quantum environment** | Python with Stim, PyMatching, ldpc, Qiskit… | The machine where clod runs |
| **clod** | The assistant you type to | PC, WSL, Mac, Linux or phone |

**Important:** clod's tools (running Python, editing files) work on the machine clod itself runs on. To run quantum simulations, run clod on the PC (natively or in WSL). From the phone you have two options:

- **SSH into the PC** and run clod there. This uses the PC's files, Python and model, and works today; see "Using the phone" below.
- **Run clod on the phone** and use only the PC's model. That's fine for chatting and light coding, but simulations would run on the phone.

A web interface the phone can open (`clod serve`) is planned; see [PLAN.md](PLAN.md).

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
- print the commands to connect from the phone and from WSL.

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

**Option 1: SSH into the PC (recommended for quantum work)**

Everything runs on the PC; the phone is only a screen and keyboard.

1. **On Windows:**
   - Go to Settings → System → Optional features → add **OpenSSH Server**.
   - In an administrator PowerShell, run `Start-Service sshd; Set-Service sshd -StartupType Automatic`.
   - For WSL, you can instead run an SSH server inside WSL.
2. **On the phone:** run `pkg install openssh`, then `ssh <your-windows-user>@192.168.0.3`, then start clod as on the PC.

**Option 2: clod on the phone, model on the PC**

Good for chatting and light coding; simulations would run on the phone.

```sh
pkg install golang git
git clone https://github.com/stoilov/clod-kod && cd clod-kod && go build -o ~/bin/clod ./cmd/clod
clod -host 192.168.0.3:11434 -m "hf.co/bartowski/Qwen3.8-27B-GGUF:IQ3_M"
```

`pc-start.ps1` prints the exact `-host` address at the end.

## Troubleshooting

| Problem | Fix |
|---|---|
| The phone can't connect | Check that `pc-start.ps1` printed your IP; the firewall port is open (run the script once as administrator); your Wi-Fi is a **Private** network in Windows settings; and the phone is on the same Wi-Fi |
| "running scripts is disabled on this system" | Start it as shown: `powershell -ExecutionPolicy Bypass -File scripts\pc-start.ps1` |
| `bash not found: install Git for Windows` | Install Git for Windows; clod needs its Git Bash |
| The model is slow or Ollama runs out of memory | The model plus its context must fit in the GPU's 16 GB. Use a smaller quantization, or a smaller context with `clod -ctx 8192` |
| The model's Python lacks `stim` and similar packages | Activate the quantum environment before starting clod (the last lines of the start script show how) |
| The quantum check fails to install packages | Make sure Python is 64-bit and recent (3.10+), then delete `~/clod-quantum` and run the start script again |

## Security

- Exposing Ollama lets **anyone on your network** use your models; it has no password.
- Keep it to your home network: the firewall rule is for private networks only. Never forward port 11434 on your router.
- To use the PC from outside your home, use a VPN such as Tailscale instead.
