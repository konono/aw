#!/bin/bash
# aw-init.sh — shared container initialization for aw.
# Sourced by entrypoint scripts (both built-in and custom).
# Uses AW_USER / AW_HOME env vars set by the aw CLI at container launch.
set -e

aw_log() { echo "[aw:entrypoint] $1" >&2; }

run_as_user() {
  /bin/bash -lc "$1"
}

# aw_fix_mise_shims — fix non-standard binary names installed by mise.
# Call after "mise install" with MISE_CMD as the first argument.
# Fixes: podman shim naming, docker-compose shim naming, podman compose plugin.
aw_fix_mise_shims() {
  local mise_cmd="$1"

  # podman: podman-remote-static-linux_<arch> -> podman
  # Uses subshell (cd ...) so the glob expands relative to $PODMAN_DIR/bin/
  run_as_user "$mise_cmd && \
    PODMAN_DIR=\$(mise where podman 2>/dev/null) && \
    mkdir -p \"\$PODMAN_DIR/bin\" && \
    (cd \"\$PODMAN_DIR/bin\" && ln -sf ../podman-remote-static-linux_* podman)" || true

  # docker-compose: docker-cli-plugin-docker-compose -> docker-compose
  run_as_user "$mise_cmd && \
    DC_DIR=\$(mise where docker-compose 2>/dev/null) && \
    mkdir -p \"\$DC_DIR/bin\" && \
    (cd \"\$DC_DIR/bin\" && ln -sf ../docker-cli-plugin-docker-compose docker-compose)" || true

  # podman compose plugin: podman searches ~/.docker/cli-plugins/ not PATH
  if [ -S /run/container.sock ]; then
    run_as_user "$mise_cmd && \
      DC_DIR=\$(mise where docker-compose 2>/dev/null) && \
      mkdir -p \"$AW_HOME/.docker/cli-plugins\" && \
      ln -sf \"\$DC_DIR/docker-cli-plugin-docker-compose\" \"$AW_HOME/.docker/cli-plugins/docker-compose\"" || true
  fi

  run_as_user "$mise_cmd && mise reshim" 2>/dev/null || true
}

# ---------------------------------------------------------------------------
# Resolve core variables
# ---------------------------------------------------------------------------
AW_USER="${AW_USER:-agent}"
AW_HOME="${AW_HOME:-/home/$AW_USER}"
AW_WORKSPACE="${HOST_WORKSPACE:-${AW_WORKSPACE:-/workspace}}"
export AW_USER AW_HOME AW_WORKSPACE

AW_ENV_FILE="$AW_HOME/.aw_env.sh"
BASHRC_FILE="$AW_HOME/.bashrc"
BASH_PROFILE_FILE="$AW_HOME/.bash_profile"

# ---------------------------------------------------------------------------
# Dynamic /etc/passwd injection (OpenShift GID 0 pattern)
# ---------------------------------------------------------------------------
# The image is built with a fixed UID (1001) but runs with the host user's
# UID:GID via --user UID:GID --group-add 0.  Container runtimes (e.g.
# Podman --userns=keep-id) may inject a passwd entry with the host's home
# path, which breaks tools that use getpwuid() instead of $HOME (ssh, git).
_aw_uid=$(id -u)
_aw_gid=$(id -g)
if [ "$_aw_uid" != "0" ]; then
  _aw_tmp=$(grep -v -e "^[^:]*:[^:]*:${_aw_uid}:" -e "^${AW_USER}:" /etc/passwd) && printf '%s\n' "$_aw_tmp" > /etc/passwd || true
  echo "${AW_USER}:x:${_aw_uid}:${_aw_gid}:${AW_USER}:${AW_HOME}:/bin/bash" >> /etc/passwd
fi
unset _aw_uid _aw_gid _aw_tmp
export HOME="$AW_HOME"

# ---------------------------------------------------------------------------
# Fix ownership when runtime UID differs from build-time UID (1001)
# ---------------------------------------------------------------------------
if [ "$(stat -c '%u' "$AW_HOME")" != "$(id -u)" ]; then
  aw_log "Fixing file ownership for UID $(id -u)..."
  sudo chown -R "$(id -u):$(id -g)" "$AW_HOME" 2>/dev/null || true
fi

# ---------------------------------------------------------------------------
# Extra package installation
# ---------------------------------------------------------------------------
if [ -n "${AW_PACKAGES:-}" ]; then
  IFS=',' read -ra _aw_pkgs <<< "$AW_PACKAGES"
  _aw_install=()
  if command -v apt-get > /dev/null 2>&1; then
    for _p in "${_aw_pkgs[@]}"; do
      _p=$(echo "$_p" | xargs)
      [ -z "$_p" ] && continue
      # dpkg -s also succeeds for packages removed with config files left
      # behind. Check the actual installed state before skipping apt-get.
      _aw_status=$(dpkg-query -W -f='${Status}' "$_p" 2>/dev/null) || _aw_status=""
      case "$_aw_status" in
        'install ok installed'|'hold ok installed') ;;
        *) _aw_install+=("$_p") ;;
      esac
    done
    if [ ${#_aw_install[@]} -gt 0 ]; then
      aw_log "Installing packages: ${_aw_install[*]}"
      if ! sudo apt-get update -qq; then
        aw_log "ERROR: apt-get update failed; required packages are unavailable."
        exit 1
      fi
      if ! sudo apt-get install -y --no-install-recommends "${_aw_install[@]}"; then
        aw_log "ERROR: apt-get install failed; required packages are unavailable."
        exit 1
      fi
      sudo rm -rf /var/lib/apt/lists/* || true
    fi
  elif command -v dnf > /dev/null 2>&1; then
    for _p in "${_aw_pkgs[@]}"; do
      _p=$(echo "$_p" | xargs)
      [ -z "$_p" ] && continue
      rpm -q "$_p" > /dev/null 2>&1 || _aw_install+=("$_p")
    done
    if [ ${#_aw_install[@]} -gt 0 ]; then
      aw_log "Installing packages: ${_aw_install[*]}"
      if ! sudo dnf install -y "${_aw_install[@]}"; then
        aw_log "ERROR: dnf install failed; required packages are unavailable."
        exit 1
      fi
      sudo dnf clean all || true
    fi
  else
    aw_log "ERROR: cannot install OS packages (${_aw_pkgs[*]}): neither apt-get nor dnf is available."
    aw_log "Use an apt/dnf-based image, or install them in the custom Dockerfile and remove them from packages.txt or the profile's packages: setting."
    exit 1
  fi
fi

# ---------------------------------------------------------------------------
# Tool config symlinks
# ---------------------------------------------------------------------------
if [ -n "$AW_CONTAINER_CONFIG_DIR" ] && [ -f "$AW_CONTAINER_CONFIG_DIR/.claude.json" ]; then
  ln -sfn "$AW_CONTAINER_CONFIG_DIR/.claude.json" "$AW_HOME/.claude.json"
fi

if [ -n "$AW_DATA_SYMLINKS" ]; then
  IFS=',' read -ra LINKS <<< "$AW_DATA_SYMLINKS"
  for link in "${LINKS[@]}"; do
    LINK_PATH="${link%%:*}"
    TARGET_PATH="${link##*:}"
    mkdir -p "$TARGET_PATH"
    mkdir -p "$(dirname "$LINK_PATH")"
    ln -sfn "$TARGET_PATH" "$LINK_PATH"
  done
fi

# ---------------------------------------------------------------------------
# SSH
# ---------------------------------------------------------------------------
aw_log "Setting up SSH..."
if [ -d "$AW_HOME/.ssh-host" ]; then
  echo "Configuring SSH keys..."
  # The host keys are copied so ssh accepts their permissions. The copy lives
  # on /dev/shm, which must be a tmpfs mount: docker/podman commit leave
  # mounts out, so `aw save` never bakes private keys into an image. Without
  # it the keys are not copied at all.
  if [ "$(awk '$2 == "/dev/shm" { t = $3 } END { print t }' /proc/mounts 2>/dev/null)" != "tmpfs" ] || [ ! -w /dev/shm ]; then
    aw_log "ERROR: mount_ssh needs /dev/shm as a writable tmpfs mount so the SSH keys stay out of the image."
    aw_log "Use ssh_agent_forwarding instead, or run the container with its default /dev/shm."
    exit 1
  fi
  _aw_ssh_dir="/dev/shm/aw-ssh-$(id -u)"
  rm -rf "$_aw_ssh_dir"
  # An early, friendlier error; the copy below is still checked.
  _aw_ssh_need=$(du -sk "$AW_HOME/.ssh-host" 2>/dev/null | awk '{ print $1 }')
  _aw_shm_free=$(df -Pk /dev/shm | awk 'NR == 2 { print $4 }')
  if [ "${_aw_ssh_need:-0}" -ge "${_aw_shm_free:-0}" ]; then
    aw_log "ERROR: /dev/shm has ${_aw_shm_free:-0} KiB free but the SSH keys need ${_aw_ssh_need:-0} KiB."
    aw_log "Free up /dev/shm, raise the container's shm size, or use ssh_agent_forwarding."
    exit 1
  fi
  (umask 077 && mkdir -p "$_aw_ssh_dir")
  # Host files and directories this user cannot read (a different owner UID
  # under Docker, say) are skipped. Everything else must list and copy
  # completely: a failure such as a full /dev/shm stops startup before ~/.ssh
  # is touched. The listing goes to a file so find's exit status is checked.
  _aw_ssh_list="$_aw_ssh_dir.list"
  _aw_ssh_failed=""
  if ! find "$AW_HOME/.ssh-host" -mindepth 1 \
      \( -type d \( ! -readable -o ! -executable \) -print0 -prune \) -o -print0 > "$_aw_ssh_list"; then
    _aw_ssh_failed="the list of files in .ssh-host"
  fi
  while [ -z "$_aw_ssh_failed" ] && IFS= read -r -d '' _aw_src; do
    _aw_dst="$_aw_ssh_dir/${_aw_src#"$AW_HOME/.ssh-host/"}"
    if [ -L "$_aw_src" ]; then
      cp -P "$_aw_src" "$_aw_dst" || _aw_ssh_failed="${_aw_src#"$AW_HOME/"}"
    elif [ -d "$_aw_src" ] && [ -r "$_aw_src" ] && [ -x "$_aw_src" ]; then
      mkdir -p "$_aw_dst" || _aw_ssh_failed="${_aw_src#"$AW_HOME/"}"
    elif [ -f "$_aw_src" ] && [ -r "$_aw_src" ]; then
      cp --preserve=mode,timestamps "$_aw_src" "$_aw_dst" || _aw_ssh_failed="${_aw_src#"$AW_HOME/"}"
    else
      aw_log "Skipping ${_aw_src#"$AW_HOME/"}: not readable."
    fi
  done < "$_aw_ssh_list"
  rm -f "$_aw_ssh_list"
  if [ -n "$_aw_ssh_failed" ]; then
    rm -rf "$_aw_ssh_dir"
    aw_log "ERROR: could not copy $_aw_ssh_failed to /dev/shm."
    aw_log "Free up /dev/shm, raise the container's shm size, or use ssh_agent_forwarding."
    exit 1
  fi
  # Replaces a real ~/.ssh too, including keys baked in by an older aw save.
  rm -rf "$AW_HOME/.ssh"
  ln -s "$_aw_ssh_dir" "$AW_HOME/.ssh"
  chmod 700 "$AW_HOME/.ssh/"
  chmod 600 "$AW_HOME/.ssh/"* 2>/dev/null || true
  chmod 644 "$AW_HOME/.ssh/"*.pub 2>/dev/null || true
  chmod 644 "$AW_HOME/.ssh/known_hosts" 2>/dev/null || true
  chmod 644 "$AW_HOME/.ssh/config" 2>/dev/null || true
fi

# A saved image may carry the ~/.ssh link without its /dev/shm target.
if [ -L "$AW_HOME/.ssh" ] && [ ! -e "$AW_HOME/.ssh" ]; then
  rm -f "$AW_HOME/.ssh"
fi

if [ -n "$SSH_AUTH_SOCK" ] && [ ! -d "$AW_HOME/.ssh" ]; then
  mkdir -p "$AW_HOME/.ssh"
  chmod 700 "$AW_HOME/.ssh"
  cat > "$AW_HOME/.ssh/config" <<SSHCFG
Host *
  StrictHostKeyChecking accept-new
  UserKnownHostsFile $AW_HOME/.ssh/known_hosts
SSHCFG
  chmod 644 "$AW_HOME/.ssh/config"
fi

# ---------------------------------------------------------------------------
# Git credential helper
# ---------------------------------------------------------------------------
aw_log "Setting up git credentials..."
if [ -n "$GITHUB_TOKEN" ]; then
  cat > "$AW_HOME/.git-credential-token" <<'CRED'
#!/bin/sh
echo username=x-access-token
echo "password=${GITHUB_TOKEN}"
CRED
  chmod +x "$AW_HOME/.git-credential-token"
fi

# ---------------------------------------------------------------------------
# Container runtime socket
# ---------------------------------------------------------------------------
aw_log "Setting up container socket..."
if [ -S /run/container.sock ]; then
  sudo chmod 666 /run/container.sock 2>/dev/null || true
fi

# ---------------------------------------------------------------------------
# Zellij socket relay
# ---------------------------------------------------------------------------
if [ -n "${AW_ZELLIJ_RELAY_PORT:-}" ] && [ -n "${ZELLIJ_SESSION_NAME:-}" ] && command -v aw-sockrelay >/dev/null 2>&1; then
  _zellij_sock_dir="/tmp/zellij-$(id -u)/contract_version_1"
  mkdir -p "$_zellij_sock_dir"
  _zellij_host="${AW_ZELLIJ_RELAY_HOST:-host.containers.internal}"
  _zellij_socket_dir="$(dirname "$_zellij_sock_dir")"
  export ZELLIJ_SOCKET_DIR="$_zellij_socket_dir"
  aw-sockrelay --unix "$_zellij_sock_dir/$ZELLIJ_SESSION_NAME" --tcp "$_zellij_host:$AW_ZELLIJ_RELAY_PORT" &
  for _i in 1 2 3 4 5; do
    [ -S "$_zellij_sock_dir/$ZELLIJ_SESSION_NAME" ] && break
    sleep 0.2
  done
  if [ -S "$_zellij_sock_dir/$ZELLIJ_SESSION_NAME" ]; then
    aw_log "Zellij relay started: $ZELLIJ_SESSION_NAME -> $_zellij_host:$AW_ZELLIJ_RELAY_PORT"
  else
    aw_log "Warning: zellij relay socket not ready after 1s"
  fi
  unset _zellij_sock_dir _zellij_host _zellij_socket_dir
fi

# ---------------------------------------------------------------------------
# Generate shell environment files
# ---------------------------------------------------------------------------
aw_log "Generating shell environment..."
export HOME="$AW_HOME"

echo "Initializing shell environment..."

# Values that come from the host go into the file shell-quoted: it is sourced
# by every shell, so an unquoted path would be re-evaluated each time.
printf -v _aw_trusted_q '%q' "${HOST_WORKSPACE:-$AW_WORKSPACE}"
_aw_zellij_export=""
if [ -n "${ZELLIJ_SOCKET_DIR:-}" ]; then
  printf -v _aw_zellij_export 'export ZELLIJ_SOCKET_DIR=%q' "$ZELLIJ_SOCKET_DIR"
fi
cat > "$AW_ENV_FILE" <<ENVEOF
if [ -n "\${AW_BASH_ENV_LOADED:-}" ]; then
  return 0
fi
AW_BASH_ENV_LOADED=1
export HOME=$AW_HOME

case ":\${PATH}:" in
  *:$AW_HOME/.local/bin:*) ;;
  *) export PATH="$AW_HOME/.local/bin:\${PATH}" ;;
esac
case ":\${PATH}:" in
  *:$AW_HOME/.local/share/mise/shims:*) ;;
  *) export PATH="$AW_HOME/.local/share/mise/shims:\${PATH}" ;;
esac
export MISE_TRUSTED_CONFIG_PATHS=$_aw_trusted_q
export MISE_YES=1
if [ -S /run/container.sock ]; then
  [ -z "\${DOCKER_HOST:-}" ] && export DOCKER_HOST="unix:///run/container.sock"
  [ -z "\${CONTAINER_HOST:-}" ] && export CONTAINER_HOST="unix:///run/container.sock"
fi
$_aw_zellij_export
if [ -n "\${GITHUB_TOKEN:-}" ] && [ -x "$AW_HOME/.git-credential-token" ]; then
  export GIT_CONFIG_COUNT=1
  export GIT_CONFIG_KEY_0="credential.https://github.com.helper"
  export GIT_CONFIG_VALUE_0="!$AW_HOME/.git-credential-token"
fi
ENVEOF

cat > "$BASHRC_FILE" <<BASHRC
if [ -f $AW_HOME/.aw_env.sh ]; then
  . $AW_HOME/.aw_env.sh
fi
BASHRC

cat > "$BASH_PROFILE_FILE" <<BASH_PROFILE
if [ -f $AW_HOME/.bashrc ]; then
  . $AW_HOME/.bashrc
fi
BASH_PROFILE

# ---------------------------------------------------------------------------
# aw_exec — final exec wrapper for entrypoint scripts
# ---------------------------------------------------------------------------
# aw_cmd_string — the command line handed to `bash -lc`.
# A single argument is kept as a shell string, so `aw p -- "a && b"` and the
# legacy `-c "npm run build"` keep working. Several arguments are quoted one
# by one, so `aw p -- claude -p "two words"` reaches claude as three
# arguments instead of being re-split on spaces.
aw_cmd_string() {
  if [ "$#" -eq 1 ]; then
    printf '%s' "$1"
  else
    printf '%q ' "$@"
  fi
}

aw_exec() {
  local cmd
  cmd=$(aw_cmd_string "$@")
  aw_log "Launching: $cmd"
  if [ "${AW_SESSION_LOG}" = "1" ]; then
    if ! command -v pty-logger >/dev/null 2>&1; then
      aw_log "ERROR: AW_SESSION_LOG=1 but pty-logger is not installed."
      aw_log "Build the image with 'aw build --no-cache' and session_log: true."
      exit 1
    fi
    aw_log "Session logging enabled — wrapping with script + pty-logger"
    local typescript=/tmp/aw-typescript
    local pty_cols=${PTY_LOGGER_COLS:-120}
    local pty_rows=${PTY_LOGGER_ROWS:-40}
    : > "$typescript"
    PTY_LOGGER_COLS=$pty_cols PTY_LOGGER_ROWS=$pty_rows pty-logger "$typescript" &
    sleep 0.3
    # The command travels in AW_EXEC_CMD so script's own shell (possibly sh)
    # never has to parse bash quoting.
    exec env HOME="$AW_HOME" BASH_ENV="$AW_ENV_FILE" AW_EXEC_CMD="$cmd" \
      script -qf "$typescript" -c "stty cols $pty_cols rows $pty_rows 2>/dev/null; bash -lc \"\$AW_EXEC_CMD\"" >/dev/null 2>&1
  fi
  exec env HOME="$AW_HOME" BASH_ENV="$AW_ENV_FILE" \
    bash -lc "$cmd"
}
