#!/usr/bin/env bash
# Sets up a WSL (Ubuntu/Debian) distribution for qubike. Called by scripts/pc-start.ps1 on Windows;
# safe to run again: every step checks first and only changes what is missing.
#
#   wsl-setup.sh root                         as root: packages, systemd, SSH server on port 2222
#   wsl-setup.sh user REPO QUBIKE_BIN [VENV]    as your normal user: qubike, the quantum environment,
#                                             shell settings, tmux settings
# Exit code 10 from "root" means WSL must restart (systemd was just turned on).
set -euo pipefail

SSH_PORT=2222
say() { printf '   %s\n' "$*"; }

root_part() {
    command -v apt-get >/dev/null || { echo "Only Ubuntu or Debian distributions are supported." >&2; exit 3; }

    # Packages: only the missing ones.
    local need=() p
    for p in git curl ca-certificates tmux mosh openssh-server python3-venv python3-pip iproute2; do
        dpkg -s "$p" >/dev/null 2>&1 || need+=("$p")
    done
    if ((${#need[@]})); then
        say "installing: ${need[*]}"
        export DEBIAN_FRONTEND=noninteractive
        apt-get update -q
        apt-get install -y -q "${need[@]}"
    else
        say "packages: all present"
    fi

    # systemd, so the SSH server starts by itself when WSL starts.
    if [ "$(ps -p 1 -o comm= 2>/dev/null)" != systemd ]; then
        if grep -qs '^[[:space:]]*systemd[[:space:]]*=[[:space:]]*true' /etc/wsl.conf; then
            echo "systemd is turned on in /etc/wsl.conf but is not running." >&2
            echo "Update WSL in PowerShell with: wsl --update   then: wsl --shutdown   and run this again." >&2
            exit 5
        elif grep -qs '^[[:space:]]*systemd[[:space:]]*=' /etc/wsl.conf; then
            sed -i 's/^[[:space:]]*systemd[[:space:]]*=.*/systemd=true/' /etc/wsl.conf
        elif grep -qs '^\[boot\]' /etc/wsl.conf; then
            sed -i '/^\[boot\]/a systemd=true' /etc/wsl.conf
        else
            printf '\n[boot]\nsystemd=true\n' >> /etc/wsl.conf
        fi
        say "turned on systemd in /etc/wsl.conf; WSL needs a restart"
        exit 10
    fi

    # SSH server on port 2222 (port 22 may belong to a Windows SSH server).
    local conf=/etc/ssh/sshd_config.d/qubike.conf
    if grep -qs '^Include /etc/ssh/sshd_config.d/' /etc/ssh/sshd_config; then
        if [ "$(cat "$conf" 2>/dev/null)" != "Port $SSH_PORT" ]; then
            echo "Port $SSH_PORT" > "$conf"
            say "SSH port set to $SSH_PORT ($conf)"
        fi
    elif ! grep -q "^Port $SSH_PORT\$" /etc/ssh/sshd_config; then
        sed -i "s/^#\\?Port .*/Port $SSH_PORT/" /etc/ssh/sshd_config
        grep -q "^Port $SSH_PORT\$" /etc/ssh/sshd_config || echo "Port $SSH_PORT" >> /etc/ssh/sshd_config
        say "SSH port set to $SSH_PORT (/etc/ssh/sshd_config)"
    fi
    ssh-keygen -A >/dev/null
    # Newer Ubuntu starts SSH through ssh.socket, which ignores the port setting: use the service.
    if systemctl list-unit-files ssh.socket >/dev/null 2>&1; then
        systemctl disable --now ssh.socket >/dev/null 2>&1 || true
    fi
    systemctl enable ssh >/dev/null 2>&1 || systemctl enable sshd >/dev/null 2>&1 || true
    systemctl restart ssh 2>/dev/null || systemctl restart sshd
    sleep 1
    if ss -ltn 2>/dev/null | grep -q ":$SSH_PORT "; then
        say "SSH server listening on port $SSH_PORT"
    else
        echo "The SSH server is not listening on port $SSH_PORT; see: systemctl status ssh" >&2
        exit 4
    fi
}

user_part() {
    local repo=$1 bin=$2 venv=${3:-$HOME/qubike-lab}
    [ "$(id -u)" != 0 ] || { echo "Run the user part as your normal user, not root." >&2; exit 3; }

    # qubike
    mkdir -p "$HOME/bin"
    if ! cmp -s "$bin" "$HOME/bin/qubike"; then
        install -m 755 "$bin" "$HOME/bin/qubike"
        say "installed qubike in ~/bin"
    fi

    # Where the Windows Ollama answers: localhost with mirrored networking, otherwise the
    # Windows host, which is the default gateway seen from WSL.
    local ollama=""
    if curl -fsS -m 3 http://127.0.0.1:11434/api/version >/dev/null 2>&1; then
        ollama="127.0.0.1:11434"
    else
        local gw
        gw=$(ip route show default 2>/dev/null | awk '{print $3; exit}')
        if [ -n "$gw" ] && curl -fsS -m 3 "http://$gw:11434/api/version" >/dev/null 2>&1; then
            ollama="$gw:11434"
        fi
    fi
    [ -n "$ollama" ] && say "Ollama reachable at $ollama" || say "warning: Ollama on Windows is not reachable from WSL yet"

    # Shell settings, in one marked block that is replaced on every run.
    local rc="$HOME/.bashrc" tmp
    tmp=$(mktemp)
    awk '/^# >>> qubike >>>/{skip=1} !skip{print} /^# <<< qubike <<</{skip=0}' "$rc" 2>/dev/null > "$tmp" || true
    {
        echo "# >>> qubike >>> (managed by qubike's pc-start script; edits here are replaced)"
        echo 'case ":$PATH:" in *":$HOME/bin:"*) ;; *) export PATH="$HOME/bin:$PATH" ;; esac'
        [ -n "$ollama" ] && echo "export OLLAMA_HOST=$ollama"
        echo "# qubike starts with the quantum Python environment active"
        echo "qubike() { VIRTUAL_ENV=\"$venv\" PATH=\"$venv/bin:\$PATH\" command qubike \"\$@\"; }"
        echo "# <<< qubike <<<"
    } >> "$tmp"
    if ! cmp -s "$tmp" "$rc"; then
        cp "$tmp" "$rc"
        say "updated the qubike block in ~/.bashrc"
    fi
    rm -f "$tmp"

    # tmux: the window follows whichever screen (phone or PC) was used last.
    if ! grep -qs 'window-size latest' "$HOME/.tmux.conf"; then
        echo 'set -g window-size latest' >> "$HOME/.tmux.conf"
        say "added 'window-size latest' to ~/.tmux.conf"
    fi

    # Quantum Python environment.
    if [ ! -x "$venv/bin/python" ]; then
        say "creating the quantum environment in $venv (first run only)..."
        python3 -m venv "$venv"
        "$venv/bin/python" -m pip install -q --upgrade pip
    fi
    "$venv/bin/python" -m pip install -q -r "$repo/scripts/requirements-quantum.txt"
    "$venv/bin/python" "$repo/scripts/check_quantum.py"
}

case "${1:-}" in
    root) root_part ;;
    user) shift; [ $# -ge 2 ] || { echo "usage: $0 user REPO QUBIKE_BIN [VENV]" >&2; exit 2; }; user_part "$1" "$2" "${3:-}" ;;
    *) echo "usage: $0 root | user REPO QUBIKE_BIN VENV" >&2; exit 2 ;;
esac
