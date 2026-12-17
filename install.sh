#!/usr/bin/env bash
set -euo pipefail

# Install the latest DZMap release and start it as a systemd service.
# A fresh install downloads the official maps. Set DZMAP_MAPS="" for all maps.
# Updates preserve .env and config.yaml.
# Run as root or allow sudo to request privileges.
#
# Override the defaults below with environment variables.
# Use absolute paths, dedicated config and data directories,
# and a GitHub repository URL.
#
#   DZMAP_BIN=/opt/bin/dzmap DZMAP_CACHE_DIR=/srv/dzmap bash install.sh
#   DZMAP_MAPS=chernarusplus,enoch DZMAP_PORT=9090 bash install.sh
#
#   curl -fsSL https://raw.githubusercontent.com/WoozyMasta/dzmap/master/install.sh | \
#     DZMAP_CONF=/etc/dzmap DZMAP_UNIT=/etc/systemd/system/dzmap.service bash
#
# To change server settings, edit .env in DZMAP_CONF and restart the service.

if (( EUID != 0 )); then
  ! command -v sudo >/dev/null && {
    >&2 echo "sudo is unavailable. Run the installer as root."
    exit 1
  }

  keep=()
  for name in "${!DZMAP_@}"; do
    keep+=("--preserve-env=$name")
  done

  args=(-s --)
  [[ -n ${BASH_SOURCE[0]:-} ]] && args=(-- "${BASH_SOURCE[0]}")
  exec sudo "${keep[@]}" bash "${args[@]}" "$@"
fi

{

# Internal installer vars
: "${DZMAP_BIN:=/usr/local/bin/dzmap}"
: "${DZMAP_CONF:=/etc/dzmap}"
: "${DZMAP_REPO:=https://github.com/WoozyMasta/dzmap}"
: "${DZMAP_UNIT:=/etc/systemd/system/dzmap.service}"

# DZMap global vars
: "${DZMAP_CACHE_DIR:=/var/lib/dzmap}"
: "${DZMAP_ADDR:=127.0.0.1}"
: "${DZMAP_PORT:=8080}"
: "${DZMAP_NO_MANAGE:=true}"
: "${DZMAP_OFFLINE:=false}"
: "${DZMAP_LAYERS:=auto}"
: "${DZMAP_MAPS=vanilla}"
: "${DZMAP_LOG_LEVEL:=info}"
: "${DZMAP_LOG_FORMAT:=text}"
: "${DZMAP_LOG_TIMESTAMP:=none}"

DZMAP_YAML_CONFIG="$DZMAP_CONF/config.yaml"
DZMAP_ENV_CONFIG="$DZMAP_CONF/.env"

# Reuse the service's download settings
# shellcheck disable=SC1090
[[ -f $DZMAP_ENV_CONFIG ]] && . "$DZMAP_ENV_CONFIG"

[[ $(uname -s) != Linux || ! -d /run/systemd/system ]] && {
  >&2 echo "DZMap requires Linux with systemd for this installation."
  exit 1
}

case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

mkdir -p "$(dirname "$DZMAP_BIN")" "$(dirname "$DZMAP_UNIT")"
tmp=$(mktemp -d "$DZMAP_BIN.XXXXXXXX")
trap 'rm -f "$tmp/dzmap" "$tmp/config.yaml"; rmdir "$tmp"' EXIT

release=$(
  curl -fsSL -o /dev/null -w '%{url_effective}' "$DZMAP_REPO/releases/latest"
)
tag=${release##*/}

echo "Installing DZMap $tag for linux/$arch"
curl -#fSL --retry 3 -o "$tmp/dzmap" \
  "$DZMAP_REPO/releases/download/$tag/dzmap-linux-$arch"
chmod 0755 "$tmp/dzmap"

! id -u dzmap >/dev/null 2>&1 && useradd \
  --system \
  --user-group \
  --home-dir "$DZMAP_CACHE_DIR" \
  --shell /usr/sbin/nologin dzmap

install -d -o root -g dzmap -m 0750 "$DZMAP_CONF"
install -d -o dzmap -g dzmap -m 0750 "$DZMAP_CACHE_DIR"

[[ ! -e $DZMAP_YAML_CONFIG ]] && {
  curl -#fsSL --retry 3 \
    -o "$tmp/config.yaml" "$DZMAP_REPO/raw/$tag/config.yaml"
  install -o root -g dzmap -m 0640 \
    "$tmp/config.yaml" "$DZMAP_YAML_CONFIG"
}

[[ ! -e $DZMAP_ENV_CONFIG ]] && (
  umask 077
  cat > "$DZMAP_ENV_CONFIG" <<ENV
DZMAP_CONFIG=$DZMAP_YAML_CONFIG
DZMAP_CACHE_DIR=$DZMAP_CACHE_DIR
DZMAP_ADDR=$DZMAP_ADDR
DZMAP_PORT=$DZMAP_PORT
DZMAP_NO_MANAGE=$DZMAP_NO_MANAGE
DZMAP_OFFLINE=$DZMAP_OFFLINE
DZMAP_LAYERS=$DZMAP_LAYERS
DZMAP_MAPS=$DZMAP_MAPS
DZMAP_LOG_LEVEL=$DZMAP_LOG_LEVEL
DZMAP_LOG_FORMAT=$DZMAP_LOG_FORMAT
DZMAP_LOG_TIMESTAMP=$DZMAP_LOG_TIMESTAMP
ENV
)

mv -f "$tmp/dzmap" "$DZMAP_BIN"

[[ ! -f $DZMAP_CACHE_DIR/index.json ]] &&
  DZMAP_OFFLINE=false runuser -u dzmap -- \
    "$DZMAP_BIN" \
      --no-env \
      --cache-dir "$DZMAP_CACHE_DIR" \
      --layers "$DZMAP_LAYERS" \
      pull ${DZMAP_MAPS:+"$DZMAP_MAPS"}

cat > "$DZMAP_UNIT" <<UNIT
[Unit]
Description=DZMap - DayZ map viewer and tile server
Documentation=$DZMAP_REPO
After=network.target

[Service]
User=dzmap
Group=dzmap
WorkingDirectory=$DZMAP_CACHE_DIR
EnvironmentFile=$DZMAP_ENV_CONFIG
ExecStart="$DZMAP_BIN" --no-env serve
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectSystem=full
ProtectHome=true

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable "$DZMAP_UNIT"
systemctl restart "${DZMAP_UNIT##*/}"

echo "Settings: $DZMAP_ENV_CONFIG"
echo "Logs: journalctl -u ${DZMAP_UNIT##*/} -f"

}
