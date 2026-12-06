#!/usr/bin/env bash
set -euo pipefail

VERSION=""
CHANNEL=stable
REPO="XiaoLong-Taiwan/longshang-openflare"
INSTALL_DIR="/opt/openflare-edge"
STATE_DIR="/var/lib/openflare-edge"
SERVICE_NAME="openflare-edge"
SERVICE_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
INSTALL_DIR_EXPLICIT=false
STATE_DIR_EXPLICIT=false

log() { printf '[openflare-edge] %s\n' "$*"; }
die() { printf '[openflare-edge] ERROR: %s\n' "$*" >&2; exit 1; }
is_legacy_release_tag() { [[ "$1" =~ ^edge-v[0-9]+(\.[0-9]+){2}(-[0-9A-Za-z.-]+)?$ ]]; }

usage() {
  cat <<'EOF'
OpenFlare Edge Updater

Usage:
  update-openflare-edge.sh [canary] [OPTIONS]

Updates the installed openflare-edge binary and refreshes its managed systemd unit.
Existing startup arguments, tokens, snapshots, and GeoIP databases are preserved.
No arguments are required for standard installations.

Options:
  canary              Update to the most recently published Edge prerelease
  --version TAG       Pin vX.Y.Z[.N] or a legacy edge-v* tag (requires jq)
  --repo OWNER/NAME   Release repository (default: XiaoLong-Taiwan/longshang-openflare)
  --install-dir DIR   Override install directory (auto-detected from systemd)
  --state-dir DIR     Override state directory (auto-detected from systemd)
  -h, --help          Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    canary) CHANNEL=canary; shift ;;
    --version) VERSION="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --install-dir) INSTALL_DIR="$2"; INSTALL_DIR_EXPLICIT=true; shift 2 ;;
    --state-dir) STATE_DIR="$2"; STATE_DIR_EXPLICIT=true; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done
[[ "$CHANNEL" != canary || -z "$VERSION" ]] || die "canary and --version are mutually exclusive"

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
  if [[ "$STATE_DIR_EXPLICIT" != true && "$exec_start" =~ [[:space:]]--state-dir[[:space:]]([^[:space:]]+) ]]; then
    STATE_DIR="${BASH_REMATCH[1]}"
  fi
fi

BIN="$INSTALL_DIR/current"
[[ -e "$BIN" || -L "$BIN" ]] ||
  die "openflare-edge is not installed in ${INSTALL_DIR}; run install-openflare-edge.sh first"

HAS_SYSTEMD_SERVICE=false
if [[ -f "$SERVICE_PATH" ]] && command -v systemctl >/dev/null 2>&1; then
  HAS_SYSTEMD_SERVICE=true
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
resolve_release edge openflare-edge

TMP_DIR="$(mktemp -d "/tmp/openflare-edge-update.XXXXXX")"
STAGED_BIN=""
ROLLBACK_DIR=""
ROLLBACK_REQUIRED=false
RESTORE_SERVICE=false
cleanup() {
  if [[ "$ROLLBACK_REQUIRED" == true && -n "$ROLLBACK_DIR" && -e "$ROLLBACK_DIR/current" ]]; then
    log "restoring the previous Edge executable"
    mv -Tf -- "$ROLLBACK_DIR/current" "$BIN" || log "could not restore the previous executable from $ROLLBACK_DIR/current"
  fi
  if [[ "$RESTORE_SERVICE" == true ]]; then
    log "restoring ${SERVICE_NAME}.service"
    if [[ -f "$TMP_DIR/service-owned-files" ]]; then
      xargs -0 -r chown -h -- "$old_uid" < "$TMP_DIR/service-owned-files" || log "could not restore service file ownership"
    fi
    if cp -a --remove-destination "$TMP_DIR/previous.service" "$SERVICE_PATH" && systemctl daemon-reload 9>&-; then
      systemctl start "$SERVICE_NAME" 9>&- || log "could not restart the restored service"
    else
      log "could not restore ${SERVICE_NAME}.service; backup retained at $TMP_DIR/previous.service"
      return
    fi
  elif [[ "$ROLLBACK_REQUIRED" == true && "$HAS_SYSTEMD_SERVICE" == true ]]; then
    systemctl restart "$SERVICE_NAME" 9>&- || log "could not restart restored service"
  fi
  if [[ -n "$ROLLBACK_DIR" ]]; then rm -rf -- "$ROLLBACK_DIR"; fi
  if [[ -n "$STAGED_BIN" ]]; then rm -f -- "$STAGED_BIN"; fi
  rm -rf -- "$TMP_DIR"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

log "downloading ${ASSET}"
curl -fsSL -o "$TMP_DIR/$ASSET" "$DOWNLOAD_URL"
tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR"
PACKAGE_DIR="$(find "$TMP_DIR" -mindepth 1 -maxdepth 1 -type d -name "openflare-edge_${VERSION}_linux_${ARCH}" | head -n1)"
[[ -n "$PACKAGE_DIR" ]] || die "release archive layout is invalid"
[[ -x "$PACKAGE_DIR/openflare-edge" ]] || die "release binary is not executable"
(cd "$PACKAGE_DIR" && sha256sum -c SHA256SUMS)
VER_OUT="$("$PACKAGE_DIR/openflare-edge" --version 2>/dev/null)" && [[ "$VER_OUT" == "openflare-edge $BARE_VERSION" ]] ||
  die "unexpected openflare-edge --version output: $VER_OUT"
[[ "$("$PACKAGE_DIR/openflare-edge" config-sync-version 2>/dev/null || true)" == 1 ]] ||
  die "${VERSION} does not support configuration sync protocol v1"

exec 9>"$INSTALL_DIR/.install.lock"
flock -n 9 || die "another Edge installation or update holds $INSTALL_DIR/.install.lock"
STAGED_BIN="$INSTALL_DIR/.openflare-edge.new"
install -m 0755 "$PACKAGE_DIR/openflare-edge" "$STAGED_BIN"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  [[ "$EUID" == 0 ]] || die "run the systemd update as root"
  [[ "$STATE_DIR" == /* && "$STATE_DIR" != / && -d "$STATE_DIR" && ! -L "$STATE_DIR" ]] || die "invalid Edge state directory"
  mapfile -t exec_starts < <(sed -n 's/^ExecStart=//p' "$SERVICE_PATH")
  [[ ${#exec_starts[@]} == 1 && -n "${exec_starts[0]}" && "${exec_starts[0]}" != *\\ ]] || die "expected one ExecStart line in $SERVICE_PATH"
  installer="$PACKAGE_DIR/scripts/install-openflare-edge.sh"
  if ! grep -Eq '^[[:xdigit:]]{64}[[:space:]]+\*?scripts/install-openflare-edge\.sh$' "$PACKAGE_DIR/SHA256SUMS"; then
    installer="$TMP_DIR/install-openflare-edge.sh"
    curl -fsSL -o "$installer" "https://raw.githubusercontent.com/${REPO}/main/scripts/install-openflare-edge.sh"
  fi
  bash "$installer" --render-systemd-unit "$STATE_DIR" "${exec_starts[0]}" > "$TMP_DIR/openflare-edge.service" 9>&-
  old_user="$(systemctl show "$SERVICE_NAME" -p User --value)"
  old_uid="$(id -u "${old_user:-root}")"
  if ! id openflare >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --shell /usr/sbin/nologin openflare 9>&-
  fi
  service_uid="$(id -u openflare)"
  [[ "$service_uid" != 0 && "$old_uid" != 0 ]] || die "Edge requires an unprivileged service account"
  cp -a -- "$SERVICE_PATH" "$TMP_DIR/previous.service"
  ROLLBACK_DIR="$(mktemp -d "$INSTALL_DIR/.rollback.XXXXXX")"
  cp -a -- "$BIN" "$ROLLBACK_DIR/current"
  ROLLBACK_REQUIRED=true
  log "stopping ${SERVICE_NAME}"
  systemctl stop "$SERVICE_NAME" 9>&- || die "could not stop ${SERVICE_NAME}"
  RESTORE_SERVICE=true
  install -m 0644 "$TMP_DIR/openflare-edge.service" "${SERVICE_PATH}.tmp"
  mv -Tf -- "${SERVICE_PATH}.tmp" "$SERVICE_PATH"
  systemctl daemon-reload 9>&-
  [[ "$(systemctl show "$SERVICE_NAME" -p User --value)" == openflare &&
    "$(systemctl show "$SERVICE_NAME" -p Group --value)" == openflare ]] ||
    die "a systemd override sets a different Edge service account"
  if [[ "$old_uid" != "$service_uid" ]]; then
    find -P "$STATE_DIR" -xdev -uid "$old_uid" -print0 > "$TMP_DIR/service-owned-files"
    xargs -0 -r chown -h -- openflare < "$TMP_DIR/service-owned-files"
  fi
fi

log "replacing ${BIN} with ${VERSION}"
mv -Tf -- "$STAGED_BIN" "$BIN"
rm -f -- "$STATE_DIR/edge-update-next" "$STATE_DIR/edge-update-trial" "$STATE_DIR/edge-update-active"

# Migrate installations that stored each release in its own directory.
if [[ -d "$INSTALL_DIR/releases" && ! -L "$INSTALL_DIR/releases" ]]; then
  for release in "$INSTALL_DIR"/releases/edge-v*; do
    [[ -d "$release" && ! -L "$release" ]] && is_legacy_release_tag "${release##*/}" || continue
    rm -rf -- "$release"
  done
  rmdir -- "$INSTALL_DIR/releases" 2>/dev/null || true
fi
rm -f -- "$INSTALL_DIR/verified-releases" "$INSTALL_DIR/verified-releases.tmp" "$INSTALL_DIR/.current.tmp"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  log "starting ${SERVICE_NAME}"
  if ! systemctl start "$SERVICE_NAME" 9>&- || ! systemctl is-active --quiet "$SERVICE_NAME"; then
    journalctl -u "$SERVICE_NAME" -n 50 --no-pager 9>&- || true
    die "${SERVICE_NAME} did not start cleanly with ${VERSION}; rolled back"
  fi
  RESTORE_SERVICE=false
  ROLLBACK_REQUIRED=false
else
  log "restart your openflare-edge process manually"
fi

log "updated to ${VERSION} at ${BIN}"
