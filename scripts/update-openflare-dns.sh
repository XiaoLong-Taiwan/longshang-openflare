#!/usr/bin/env bash
set -euo pipefail

VERSION=""
CHANNEL=stable
REPO="XiaoLong-Taiwan/longshang-openflare"
INSTALL_DIR="/opt/openflare-dns"
STATE_DIR="/var/lib/openflare-dns"
SERVICE_NAME="openflare-dns"
SERVICE_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
INSTALL_DIR_EXPLICIT=false
STATE_DIR_EXPLICIT=false
MODE=update
REMOTE_INSTALL=false

log() { printf '[openflare-dns] %s\n' "$*"; }
die() { printf '[openflare-dns] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
OpenFlare SmartDNS Updater

Usage:
  update-openflare-dns.sh [canary] [OPTIONS]

Updates only the installed openflare-dns binary while preserving identity state,
offline snapshots, GeoIP databases, and systemd configuration.

Options:
  canary              Update to the most recently published SmartDNS canary prerelease
  --canary            Same as canary
  --channel CHANNEL   Release channel: stable or canary (default: stable)
  --version TAG       Pin vX.Y.Z[.N] or a legacy dns-v* tag (requires jq)
  --repo OWNER/NAME   Release repository (default: XiaoLong-Taiwan/longshang-openflare)
  --install-dir DIR   Override install directory (auto-detected from systemd)
  --state-dir DIR     Override state directory (auto-detected from systemd)
  --enable-remote     Configure the systemd updater without replacing the service binary
  -h, --help          Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    canary|--canary) CHANNEL=canary; shift ;;
    --channel) CHANNEL="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --install-dir) INSTALL_DIR="$2"; INSTALL_DIR_EXPLICIT=true; shift 2 ;;
    --state-dir) STATE_DIR="$2"; STATE_DIR_EXPLICIT=true; shift 2 ;;
    --enable-remote) MODE=enable; shift ;;
    --remote-worker) MODE=worker; shift ;;
    --remote-install) REMOTE_INSTALL=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

[[ "$REPO" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "invalid release repository"
[[ "$CHANNEL" == "stable" || "$CHANNEL" == "canary" ]] || die "--channel must be stable or canary"
[[ "$CHANNEL" != "canary" || -z "$VERSION" ]] || die "canary and --version are mutually exclusive"

enable_remote_update() {
  local directory
  for directory in "$INSTALL_DIR" "$STATE_DIR"; do
    [[ "$directory" =~ ^/[A-Za-z0-9_./-]+$ ]] || die "unsupported systemd directory: $directory"
  done
  [[ "$EUID" == 0 ]] || die "run --enable-remote as root"
  [[ "$(stat -c %u -- "$INSTALL_DIR")" == 0 ]] || die "install directory must be owned by root"
  local mode
  mode="$(stat -c %a -- "$INSTALL_DIR")"
  (( (8#$mode & 022) == 0 )) || die "install directory must be writable only by root"
  command -v runuser >/dev/null 2>&1 || die "runuser is required for remote updates"
  command -v timeout >/dev/null 2>&1 || die "timeout is required for remote updates"

  install -m 0755 -- "${BASH_SOURCE[0]}" "$INSTALL_DIR/.update-openflare-dns.sh.new"
  mv -Tf -- "$INSTALL_DIR/.update-openflare-dns.sh.new" "$INSTALL_DIR/update-openflare-dns.sh"

  install -d -m 0755 "${SERVICE_PATH}.d"
  cat > "${SERVICE_PATH}.d/remote-update.conf" <<EOF_ENV
[Service]
Environment=OPENFLARE_DNS_UPDATE_STATUS=$INSTALL_DIR/update.status
EOF_ENV
  cat > /etc/systemd/system/openflare-dns-update.path <<EOF_PATH
[Unit]
Description=Watch for an OpenFlare SmartDNS update request
[Path]
PathExists=$STATE_DIR/remote-update.request
[Install]
WantedBy=multi-user.target
EOF_PATH
  cat > /etc/systemd/system/openflare-dns-update.service <<EOF_SERVICE
[Unit]
Description=Apply an OpenFlare SmartDNS release update
[Service]
Type=oneshot
UMask=0022
PrivateTmp=true
ExecStart=$INSTALL_DIR/update-openflare-dns.sh --remote-worker --repo $REPO --install-dir $INSTALL_DIR --state-dir $STATE_DIR
TimeoutStartSec=15min
EOF_SERVICE

  systemctl daemon-reload 9>&-
  systemctl enable openflare-dns-update.path 9>&-
  systemctl restart openflare-dns-update.path 9>&-
}

write_update_status() {
  local tmp
  tmp="$(mktemp "$INSTALL_DIR/.update.status.XXXXXX")"
  printf '%s %s\n' "$1" "$2" > "$tmp"
  chmod 0644 "$tmp"
  mv -Tf -- "$tmp" "$INSTALL_DIR/update.status"
}

run_remote_update() {
  local request="$STATE_DIR/remote-update.request"
  local data id channel service_user
  service_user="$(systemctl show "$SERVICE_NAME" -p User --value)"
  [[ -n "$service_user" && "$(id -u "$service_user")" != 0 ]] || die "SmartDNS must use an unprivileged service account"
  # Only the unprivileged service account reads files from the service's state directory.
  data="$(timeout 5s runuser -u "$service_user" -- head -c 128 -- "$request" || true)"
  rm -f -- "$request"
  if [[ ! "$data" =~ ^([A-Z2-7]{26})[[:blank:]](stable|canary)$ ]]; then
    log "discarded invalid remote update request"
    return
  fi
  id="${BASH_REMATCH[1]}"
  channel="${BASH_REMATCH[2]}"
  if [[ -r "$INSTALL_DIR/update.status" ]] && grep -q "^$id " "$INSTALL_DIR/update.status"; then
    return
  fi
  write_update_status "$id" running
  if timeout --kill-after=30s 12m "$INSTALL_DIR/update-openflare-dns.sh" --remote-install \
      --channel "$channel" --repo "$REPO" --install-dir "$INSTALL_DIR" --state-dir "$STATE_DIR"; then
    write_update_status "$id" succeeded
  else
    write_update_status "$id" failed
  fi
}

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported architecture: $ARCH" ;;
esac
[[ "$OS" == "linux" ]] || die "this updater supports Linux only"

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"
command -v sha256sum >/dev/null 2>&1 || die "sha256sum is required"
command -v install >/dev/null 2>&1 || die "install is required"
command -v flock >/dev/null 2>&1 || die "flock is required"

if [[ -f "$SERVICE_PATH" ]]; then
  exec_start="$(sed -nE 's/^ExecStart=//p' "$SERVICE_PATH" | head -n1)"
  exec_bin="${exec_start%% *}"
  if [[ "$INSTALL_DIR_EXPLICIT" != true && "$exec_bin" == */current ]]; then
    INSTALL_DIR="${exec_bin%/current}"
  fi
  if [[ "$STATE_DIR_EXPLICIT" != true && "$exec_start" =~ [[:space:]]--cache-dir[[:space:]]([^[:space:]]+) ]]; then
    STATE_DIR="${BASH_REMATCH[1]}"
  fi
fi

BIN="$INSTALL_DIR/current"
[[ -e "$BIN" || -L "$BIN" ]] ||
  die "openflare-dns is not installed in ${INSTALL_DIR}; run install-openflare-dns.sh first"

HAS_SYSTEMD_SERVICE=false
if [[ -f "$SERVICE_PATH" ]] && command -v systemctl >/dev/null 2>&1; then
  HAS_SYSTEMD_SERVICE=true
fi

case "$MODE" in
  enable)
    [[ "$HAS_SYSTEMD_SERVICE" == true ]] || die "remote updates require the installed systemd service"
    enable_remote_update
    exit 0
    ;;
  worker)
    run_remote_update
    exit 0
    ;;
esac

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

TMP_DIR="$(mktemp -d "/tmp/openflare-dns-update.XXXXXX")"
STAGED_BIN=""
ROLLBACK_DIR=""
ROLLBACK_REQUIRED=false
cleanup() {
  if [[ "$ROLLBACK_REQUIRED" == true ]]; then
    log "restoring the previous SmartDNS executable"
    if mv -Tf -- "$ROLLBACK_DIR/current" "$BIN"; then
      systemctl restart "$SERVICE_NAME" 9>&- || log "could not restart restored service"
    else
      log "could not restore the previous executable from $ROLLBACK_DIR/current"
      ROLLBACK_DIR=""
    fi
  fi
  if [[ -n "$ROLLBACK_DIR" ]]; then rm -rf -- "$ROLLBACK_DIR"; fi
  if [[ -n "$STAGED_BIN" ]]; then rm -f -- "$STAGED_BIN"; fi
  rm -rf -- "$TMP_DIR"
}
trap cleanup EXIT
trap 'exit 1' TERM INT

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

service_ready() {
  local pid deadline
  deadline=$((SECONDS + 30))
  while (( SECONDS < deadline )); do
    if [[ -r "$STATE_DIR/ready.json" ]] && systemctl is-active --quiet "$SERVICE_NAME"; then
      pid="$(systemctl show -p MainPID --value "$SERVICE_NAME" 2>/dev/null || true)"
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

exec 9>"$INSTALL_DIR/.install.lock"
flock -n 9 || die "another SmartDNS installation or update holds $INSTALL_DIR/.install.lock"
STAGED_BIN="$INSTALL_DIR/.openflare-dns.new"
install -m 0755 "$PACKAGE_DIR/openflare-dns" "$STAGED_BIN"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  updater="$PACKAGE_DIR/scripts/update-openflare-dns.sh"
  if [[ "$REMOTE_INSTALL" != true && -f "$updater" ]] && grep -q -- '--enable-remote)' "$updater"; then
    bash "$updater" --enable-remote --repo "$REPO" --install-dir "$INSTALL_DIR" --state-dir "$STATE_DIR" 9>&-
  fi
  ROLLBACK_DIR="$(mktemp -d "$INSTALL_DIR/.rollback.XXXXXX")"
  cp -a -- "$BIN" "$ROLLBACK_DIR/current"
  ROLLBACK_REQUIRED=true
  log "stopping ${SERVICE_NAME}"
  systemctl stop "$SERVICE_NAME" 9>&- || die "could not stop ${SERVICE_NAME}"
fi

log "replacing ${BIN} with ${VERSION}"
mv -Tf -- "$STAGED_BIN" "$BIN"
rm -f -- "$STATE_DIR/ready.json"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  log "starting ${SERVICE_NAME}"
  if ! systemctl start "$SERVICE_NAME" 9>&- || ! service_ready; then
    journalctl -u "$SERVICE_NAME" -n 50 --no-pager 9>&- || true
    die "${SERVICE_NAME} did not become ready with ${VERSION}"
  fi
else
  log "restart your openflare-dns process manually"
fi

ROLLBACK_REQUIRED=false
log "updated to ${VERSION} at ${BIN}"
