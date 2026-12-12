#!/usr/bin/env bash
# Start the qubike machine on macOS, Linux or WSL: Ollama with a model, open to other devices,
# and the quantum Python environment. See docs/SETUP.md.
#
#   scripts/pc-start.sh [model]            e.g. scripts/pc-start.sh qwen2.5-coder:7b
#
# Settings (environment variables): PORT (11434), VENV (~/qubike-lab), KEEP_ALIVE (30m),
# SKIP_QUANTUM=1 to skip the Python part, OLLAMA_URL to use an Ollama that runs elsewhere
# (e.g. on Windows when this runs in WSL).
set -euo pipefail

MODEL="${1:-qwen2.5-coder:7b}"
PORT="${PORT:-11434}"
VENV="${VENV:-$HOME/qubike-lab}"
KEEP_ALIVE="${KEEP_ALIVE:-30m}"
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
API="${OLLAMA_URL:-http://127.0.0.1:$PORT}"

step() { printf '\n\033[36m== %s\033[0m\n' "$1"; }
up() { curl -fsS -m 2 "$API/api/version" >/dev/null 2>&1; }

# --- 1. Ollama ---------------------------------------------------------------------------------
step "Ollama"
if up; then
    echo "Ollama already answers at $API."
    if grep -qi microsoft /proc/version 2>/dev/null; then
        echo "(This is WSL; if that is the Windows Ollama, run scripts\\pc-start.ps1 on Windows to expose it.)"
    elif [ "$(uname)" = Darwin ]; then
        echo "To reach it from other devices, it must listen on the network:"
        echo "  launchctl setenv OLLAMA_HOST 0.0.0.0:$PORT   then quit and reopen the Ollama app."
    fi
else
    command -v ollama >/dev/null || { echo "Ollama is not installed: https://ollama.com/download" >&2; exit 1; }
    LOG="$HOME/ollama.log"
    OLLAMA_HOST="0.0.0.0:$PORT" OLLAMA_KEEP_ALIVE="$KEEP_ALIVE" nohup ollama serve >"$LOG" 2>&1 &
    for _ in $(seq 30); do up && break; sleep 1; done
    up || { echo "Ollama did not start; see $LOG" >&2; exit 1; }
    echo "Started Ollama on port $PORT, open to your network (log: $LOG)."
fi

# --- 2. The model ------------------------------------------------------------------------------
step "Model $MODEL"
if ! curl -fsS "$API/api/tags" | grep -q "\"name\":\"$MODEL\""; then
    if command -v ollama >/dev/null && [ -z "${OLLAMA_URL:-}" ]; then
        ollama pull "$MODEL"
    else
        curl -fsS "$API/api/pull" -d "{\"model\":\"$MODEL\",\"stream\":false}" >/dev/null
    fi
fi
echo "Loading $MODEL into memory (the first time can take a minute)..."
curl -fsS -m 600 "$API/api/generate" -d "{\"model\":\"$MODEL\",\"keep_alive\":\"$KEEP_ALIVE\"}" >/dev/null
echo "$MODEL is loaded and stays in memory for $KEEP_ALIVE after the last request."

# --- 3. Quantum Python environment -------------------------------------------------------------
if [ -z "${SKIP_QUANTUM:-}" ]; then
    step "Quantum environment ($VENV)"
    if [ ! -x "$VENV/bin/python" ]; then
        command -v python3 >/dev/null || { echo "Python 3 is not installed." >&2; exit 1; }
        echo "Creating the environment (first run only)..."
        python3 -m venv "$VENV" || { echo "On Debian/Ubuntu/WSL: sudo apt install python3-venv" >&2; exit 1; }
        "$VENV/bin/python" -m pip install --upgrade pip
        "$VENV/bin/python" -m pip install -r "$REPO/scripts/requirements-quantum.txt"
    fi
    "$VENV/bin/python" "$REPO/scripts/check_quantum.py"
fi

# --- 4. How to connect -------------------------------------------------------------------------
step "Connect"
if [ -z "${OLLAMA_URL:-}" ]; then
    ips=$( (hostname -I 2>/dev/null || ipconfig getifaddr en0 2>/dev/null || true) | tr ' ' '\n' | grep -E '^[0-9]+\.' | grep -v '^127\.' || true)
    for ip in $ips; do echo "Model API for other machines: http://$ip:$PORT"; done
fi
act=""
[ -z "${SKIP_QUANTUM:-}" ] && act="source $VENV/bin/activate && "
echo "Start qubike here (best inside tmux, so it survives disconnects):"
echo "  tmux new -A -s qubike"
echo "  ${act}qubike -host $API -m $MODEL"
echo "From the phone: mosh into this machine and attach the same tmux session (docs/SETUP.md, 'Using the phone')."
