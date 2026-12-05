#!/usr/bin/env bash
set -euo pipefail

VERSION=""
CHANNEL=stable
CONTROLLER_URL=""
TOKEN_TYPE="discovery"
TOKEN_TYPE_EXPLICIT=false
TOKEN=""
TOKEN_FILE=""
INSTANCE_ID=""
INSTANCE_NAME=""
PUBLIC_ADDR=""
LISTEN_ADDR="0.0.0.0:53"
WORKERS=""
RRL_QPS=""
RRL_BURST=""
SNAPSHOT_INTERVAL=""
STATE_DIR="/var/lib/openflare-dns"
INSTALL_DIR="/opt/openflare-dns"
GEOIP_DIR=""
REPO="XiaoLong-Taiwan/longshang-openflare"
SKIP_GEOIP=false
CREATE_SERVICE=true

log() { printf '[openflare-dns] %s\n' "$*"; }
die() { printf '[openflare-dns] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
OpenFlare SmartDNS Installer

Usage:
  install-openflare-dns.sh [canary] [OPTIONS]

Required:
  --controller-url URL           OpenFlare Controller URL (alias: --server-url)
  --token TOKEN                  Discovery or instance access token
  --discovery-token TOKEN        Discovery token (sets --token-type discovery)
  --access-token TOKEN           Instance access token (sets --token-type instance)
  --token-file PATH              Read token from PATH (alternative to inline token)

Options:
  canary                         Install the latest published SmartDNS canary prerelease
  --canary                       Same as canary
  --channel CHANNEL              Release channel: stable or canary (default: stable)
  --token-type TYPE              discovery or instance (default: discovery)
  --instance-id ID               Explicit SmartDNS instance ID
  --name NAME                    Display name for self-registration
  --public-addr ADDR             Public IP/host announced by this instance
  --listen ADDR                  UDP/TCP bind address (default: 0.0.0.0:53)
  --workers N                    SO_REUSEPORT UDP worker count (0 = auto)
  --rrl-qps N                    Per-prefix RRL steady rate (default: 1000)
  --rrl-burst N                  Per-prefix RRL burst size (default: 2000)
  --snapshot-interval N          Snapshot sync interval seconds (default: 10)
  --version TAG                  Pin vX.Y.Z[.N] or a legacy dns-v* tag (requires jq)
  --repo OWNER/NAME              Release repository (default: XiaoLong-Taiwan/longshang-openflare)
  --install-dir DIR              Default: /opt/openflare-dns
  --state-dir DIR                Default: /var/lib/openflare-dns
  --geoip-dir DIR                Default: <state-dir>/geoip
  --skip-geoip                   Skip downloading open GeoIP MMDB databases
  --no-service                   Do not create or restart systemd service
  -h, --help                     Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    canary|--canary) CHANNEL=canary; shift ;;
    --channel) CHANNEL="$2"; shift 2 ;;
    --controller-url|--server-url) CONTROLLER_URL="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --discovery-token) TOKEN="$2"; TOKEN_TYPE="discovery"; TOKEN_TYPE_EXPLICIT=true; shift 2 ;;
    --access-token) TOKEN="$2"; TOKEN_TYPE="instance"; TOKEN_TYPE_EXPLICIT=true; shift 2 ;;
    --token-file) TOKEN_FILE="$2"; shift 2 ;;
    --token-type) TOKEN_TYPE="$2"; TOKEN_TYPE_EXPLICIT=true; shift 2 ;;
    --instance-id) INSTANCE_ID="$2"; shift 2 ;;
    --name) INSTANCE_NAME="$2"; shift 2 ;;
    --public-addr) PUBLIC_ADDR="$2"; shift 2 ;;
    --listen) LISTEN_ADDR="$2"; shift 2 ;;
    --workers) WORKERS="$2"; shift 2 ;;
    --rrl-qps) RRL_QPS="$2"; shift 2 ;;
    --rrl-burst) RRL_BURST="$2"; shift 2 ;;
    --snapshot-interval) SNAPSHOT_INTERVAL="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --install-dir) INSTALL_DIR="$2"; shift 2 ;;
    --state-dir) STATE_DIR="$2"; shift 2 ;;
    --geoip-dir) GEOIP_DIR="$2"; shift 2 ;;
    --skip-geoip) SKIP_GEOIP=true; shift ;;
    --no-service) CREATE_SERVICE=false; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

[[ "$CHANNEL" == "stable" || "$CHANNEL" == "canary" ]] || die "--channel must be stable or canary"
[[ "$CHANNEL" != "canary" || -z "$VERSION" ]] || die "canary and --version are mutually exclusive"
[[ -n "$CONTROLLER_URL" ]] || die "--controller-url is required"
[[ -n "$TOKEN" || -n "$TOKEN_FILE" ]] || die "--token, --discovery-token, --access-token, or --token-file is required"
if [[ "$TOKEN_TYPE" == "access" ]]; then TOKEN_TYPE="instance"; fi
[[ "$TOKEN_TYPE" == "discovery" || "$TOKEN_TYPE" == "instance" ]] || die "--token-type must be discovery or instance"
if [[ -n "$INSTANCE_ID" && "$TOKEN_TYPE_EXPLICIT" != true ]]; then
  TOKEN_TYPE="discovery"
fi
if [[ -z "$GEOIP_DIR" ]]; then
  GEOIP_DIR="${STATE_DIR}/geoip"
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported architecture: $ARCH" ;;
esac
[[ "$OS" == "linux" ]] || die "this installer supports Linux only"

if [[ -n "$TOKEN_FILE" ]]; then
  [[ -r "$TOKEN_FILE" ]] || die "token file is not readable: $TOKEN_FILE"
  TOKEN="$(tr -d '[:space:]' < "$TOKEN_FILE")"
fi
[[ -n "$TOKEN" ]] || die "token is empty"

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"
command -v sha256sum >/dev/null 2>&1 || die "sha256sum is required"
command -v install >/dev/null 2>&1 || die "install is required"
command -v flock >/dev/null 2>&1 || die "flock is required"
SYSTEMCTL_AVAILABLE=false
if command -v systemctl >/dev/null 2>&1; then SYSTEMCTL_AVAILABLE=true; fi
if [[ "$CREATE_SERVICE" == true && "$SYSTEMCTL_AVAILABLE" != true ]]; then
  die "--no-service is required when systemd is unavailable"
fi

# 保留單檔執行；release 選擇邏輯與其他元件腳本同步。
resolve_release() {
  local legacy="$1" packages="$2" channel="${CHANNEL:-stable}"
  local number='(0|[1-9][0-9]*)'
  local identifier="(${number}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
  local pattern="^(v${number}(\.${number}){2,3}|${legacy}-v${number}(\.${number}){2})(-${identifier}(\.${identifier})*)?$"
  local api="https://api.github.com/repos/${REPO}/releases"
  local page json rows candidates="" best
  local version_key=2Vr
  if [[ "$channel" == canary ]]; then version_key=2r; fi
  [[ -z "$VERSION" || "$VERSION" =~ $pattern ]] || die "invalid release tag: $VERSION"
  command -v jq >/dev/null 2>&1 || die "jq is required to parse GitHub releases; install jq and retry"
  if [[ -z "$VERSION" ]]; then log "resolving latest ${channel} release from ${REPO}"; fi
  for ((page = 1; ; page++)); do
    if [[ -n "$VERSION" ]]; then
      json="$(curl -fsSL "${api}/tags/${VERSION}")" || die "could not fetch release ${VERSION}"
    else
      json="$(curl -fsSL "${api}?per_page=100&page=${page}")" || die "could not fetch releases (page ${page})"
    fi
    rows="$(jq -r --arg pattern "$pattern" --arg version "$VERSION" --arg channel "$channel" \
      --arg packages "$packages" --arg arch "$ARCH" '
      (if $version != "" then
         if .tag_name == $version then [.] else error("release tag mismatch") end
       elif type == "array" then . else error("expected a release array") end)
      | length, (.[] | select(.draft == false) | .tag_name as $tag
        | select($tag | strings | test($pattern[0:-1] + "\\z"))
        | ($tag | sub("^([a-z]+-)?v"; "")) as $bare
        | select($version != "" or (if $channel == "canary" then
            .prerelease == true and (.published_at | strings | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z\\z"))
          else .prerelease == false and ($bare | contains("-") | not) end))
        | . as $release
        | first(($packages | split(" ")[]) as $package
          | "\($package)_\($tag)_linux_\($arch).tar.gz" as $name
          | $release.assets[]? | select(.name == $name and .state == "uploaded")
          | .browser_download_url as $url
          | select($url | strings | test("^https://[^[:space:][:cntrl:]]+\\z"))
          | [$name, $url]) as $asset
        | (if $channel == "canary" then [0, .published_at]
           else [(if $tag | startswith("v") then 1 else 0 end),
                 (if ($bare | split(".") | length) == 3 then $bare + ".0" else $bare end)] end)
          + [$tag] + $asset | @tsv)
    ' <<< "$json")" || die "invalid GitHub release response"
    [[ -n "$rows" ]] || die "empty GitHub release response"
    if [[ "$rows" == *$'\n'* ]]; then candidates+="${rows#*$'\n'}"$'\n'; fi
    [[ -z "$VERSION" && "${rows%%$'\n'*}" == 100 ]] || break
  done
  if [[ -z "$candidates" ]]; then
    [[ -z "$VERSION" ]] || die "release asset not found for ${VERSION} (linux/${ARCH}; ${packages})"
    die "no ${channel} release with a matching uploaded asset in ${REPO} (linux/${ARCH}; ${packages})"
  fi
  # 穩定版以四段數字排序，舊前綴只作備援；canary 仍按發布時間排序。
  best="$(printf '%s' "$candidates" | LC_ALL=C sort -t $'\t' -k1,1nr -k"$version_key" -k3,3r)"
  IFS=$'\t' read -r _ _ VERSION ASSET DOWNLOAD_URL <<< "$best"
  BARE_VERSION="${VERSION#"${legacy}-"}"
  BARE_VERSION="${BARE_VERSION#v}"
}
resolve_release dns openflare-dns

TMP_DIR="$(mktemp -d "/tmp/openflare-dns.XXXXXX")"
STAGED_BIN=""
cleanup() {
  if [[ -n "$STAGED_BIN" ]]; then rm -f -- "$STAGED_BIN"; fi
  rm -rf -- "$TMP_DIR"
}
trap cleanup EXIT

log "downloading ${ASSET}"
curl -fsSL -o "$TMP_DIR/$ASSET" "$DOWNLOAD_URL"
tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR"
PACKAGE_DIR="$(find "$TMP_DIR" -mindepth 1 -maxdepth 1 -type d -name "openflare-dns_${VERSION}_linux_${ARCH}" | head -n1)"
[[ -n "$PACKAGE_DIR" ]] || die "release archive layout is invalid"
[[ -x "$PACKAGE_DIR/openflare-dns" ]] || die "release binary is not executable"
[[ -r "$PACKAGE_DIR/SHA256SUMS" ]] || die "release archive missing SHA256SUMS"
(cd "$PACKAGE_DIR" && sha256sum -c SHA256SUMS)
VER_OUT="$("$PACKAGE_DIR/openflare-dns" --version 2>/dev/null)" && [[ "$VER_OUT" == "openflare-dns $BARE_VERSION" ]] ||
  die "unexpected openflare-dns --version output: $VER_OUT"

mkdir -p "$INSTALL_DIR" "$STATE_DIR" "$GEOIP_DIR"
exec 9>"$INSTALL_DIR/.install.lock"
flock -n 9 || die "another SmartDNS installation or update holds $INSTALL_DIR/.install.lock"
STAGED_BIN="$INSTALL_DIR/.openflare-dns.new"

if [[ "$SKIP_GEOIP" != true && -x "$PACKAGE_DIR/scripts/fetch-netintel-dbs.sh" ]]; then
  log "refreshing open GeoIP databases in ${GEOIP_DIR} (best-effort)"
  if ! NETINTEL_OUT_DIR="$GEOIP_DIR" NETINTEL_SKIP_BGPTOOLS=true "$PACKAGE_DIR/scripts/fetch-netintel-dbs.sh" 9>&-; then
    log "WARNING: GeoIP database download failed; continuing without refreshed MMDB files"
  fi
fi

ensure_runtime_user() {
  if id openflare >/dev/null 2>&1; then return; fi
  if command -v useradd >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --shell /usr/sbin/nologin openflare 9>&-
  else
    die "useradd is required to create the openflare service account"
  fi
}
if [[ "$CREATE_SERVICE" == true ]]; then ensure_runtime_user; fi

INSTALL_TOKEN_FILE="${STATE_DIR}/bootstrap-token"
if [[ -n "$TOKEN_FILE" ]]; then
  if [[ "$TOKEN_FILE" -ef "$INSTALL_TOKEN_FILE" ]]; then
    chmod 600 "$INSTALL_TOKEN_FILE"
  else
    install -m 0600 "$TOKEN_FILE" "$INSTALL_TOKEN_FILE"
  fi
else
  printf '%s' "$TOKEN" > "$INSTALL_TOKEN_FILE"
  chmod 600 "$INSTALL_TOKEN_FILE"
fi
chmod 0750 "$STATE_DIR" "$GEOIP_DIR" 2>/dev/null || true

BIN="$INSTALL_DIR/current"

for value in "$CONTROLLER_URL" "$INSTALL_TOKEN_FILE" "$STATE_DIR" "$GEOIP_DIR" "$LISTEN_ADDR" "$INSTANCE_ID" "$INSTANCE_NAME" "$PUBLIC_ADDR" "$WORKERS" "$RRL_QPS" "$RRL_BURST" "$SNAPSHOT_INTERVAL"; do
  [[ "$value" != *[[:space:]\'\"*?\[\]\{\}\$\`\;\&\|\<\>\#]* ]] || die "argument contains unsupported shell or systemd characters: $value"
done

RUN_ARGS=(serve --controller-url "$CONTROLLER_URL" --token-type "$TOKEN_TYPE" --token-file "$INSTALL_TOKEN_FILE" --listen "$LISTEN_ADDR" --cache-dir "$STATE_DIR" --geoip-dir "$GEOIP_DIR")
if [[ -n "$INSTANCE_ID" ]]; then RUN_ARGS+=(--instance-id "$INSTANCE_ID"); fi
if [[ -n "$INSTANCE_NAME" ]]; then RUN_ARGS+=(--name "$INSTANCE_NAME"); fi
if [[ -n "$PUBLIC_ADDR" ]]; then RUN_ARGS+=(--public-addr "$PUBLIC_ADDR"); fi
if [[ -n "$WORKERS" ]]; then RUN_ARGS+=(--workers "$WORKERS"); fi
if [[ -n "$RRL_QPS" ]]; then RUN_ARGS+=(--rrl-qps "$RRL_QPS"); fi
if [[ -n "$RRL_BURST" ]]; then RUN_ARGS+=(--rrl-burst "$RRL_BURST"); fi
if [[ -n "$SNAPSHOT_INTERVAL" ]]; then RUN_ARGS+=(--snapshot-interval-secs "$SNAPSHOT_INTERVAL"); fi

service_ready() {
  local pid deadline
  deadline=$((SECONDS + 30))
  while (( SECONDS < deadline )); do
    if [[ -r "$STATE_DIR/ready.json" ]] && systemctl is-active --quiet openflare-dns; then
      pid="$(systemctl show -p MainPID --value openflare-dns 2>/dev/null || true)"
      if [[ "$pid" =~ ^[1-9][0-9]*$ ]] &&
        [[ "$BIN" -ef "/proc/$pid/exe" ]] &&
        grep -Eq '"pid":'"$pid"'[,}]' "$STATE_DIR/ready.json" &&
        grep -Fq '"binary_version":"'"$BARE_VERSION"'"' "$STATE_DIR/ready.json"; then
        return 0
      fi
    fi
    sleep 0.5
  done
  return 1
}

install -m 0755 "$PACKAGE_DIR/openflare-dns" "$STAGED_BIN"
if [[ "$CREATE_SERVICE" == true && -f /etc/systemd/system/openflare-dns.service ]]; then
  systemctl stop openflare-dns 9>&- || die "could not stop openflare-dns"
fi
if [[ "$CREATE_SERVICE" == true ]]; then chown -hR openflare:openflare "$STATE_DIR" "$GEOIP_DIR"; fi
mv -Tf -- "$STAGED_BIN" "$BIN"
rm -f -- "$STATE_DIR/ready.json"

if [[ "$CREATE_SERVICE" == true ]]; then
  SERVICE_PATH="/etc/systemd/system/openflare-dns.service"
  log "writing openflare-dns.service"
  exec_args="${RUN_ARGS[*]}"
  rw_paths="$STATE_DIR"
  if [[ "$GEOIP_DIR" != "$STATE_DIR" && "$GEOIP_DIR" != "$STATE_DIR/"* ]]; then
    rw_paths="${rw_paths} ${GEOIP_DIR}"
  fi
  cat > "${SERVICE_PATH}.tmp" <<SERVICE_EOF
[Unit]
Description=OpenFlare SmartDNS Authoritative Server
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
User=openflare
Group=openflare
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictNamespaces=true
SystemCallFilter=@system-service
LimitNOFILE=65536
LimitCORE=0
UMask=0077
ReadWritePaths=$rw_paths
ExecStart=$BIN $exec_args
WorkingDirectory=$STATE_DIR
Restart=always
RestartSec=5
KillSignal=SIGTERM
TimeoutStartSec=30
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
SERVICE_EOF
  chmod 0644 "${SERVICE_PATH}.tmp"
  mv -Tf -- "${SERVICE_PATH}.tmp" "$SERVICE_PATH"
  updater="$PACKAGE_DIR/scripts/update-openflare-dns.sh"
  if [[ -f "$updater" ]] && grep -q -- '--enable-remote)' "$updater"; then
    bash "$updater" --enable-remote --repo "$REPO" --install-dir "$INSTALL_DIR" --state-dir "$STATE_DIR" 9>&-
  fi
  systemctl daemon-reload 9>&-
  if ! systemctl is-active --quiet openflare-dns; then
    systemctl enable openflare-dns 9>&-
  fi
  log "starting openflare-dns (readiness timeout: 30 seconds)"
  if ! systemctl restart openflare-dns 9>&- || ! service_ready; then
    journalctl -u openflare-dns -n 50 --no-pager 9>&- || true
    die "${VERSION} is installed at ${BIN}, but openflare-dns did not become ready"
  fi
  log "openflare-dns is ready"
else
  log "manual start command:"
  printf '  %q' "$BIN"
  printf ' %q' "${RUN_ARGS[@]}"
  printf '\n'
fi

log "installed ${VERSION} at ${BIN}"
