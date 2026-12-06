#!/usr/bin/env bash
set -euo pipefail

VERSION=""
CHANNEL=stable
REPO="XiaoLong-Taiwan/longshang-openflare"
INSTALL_DIR="/opt/openflared"
STATE_DIR="/var/lib/openflared"
SERVICE_NAME="openflared"
SERVICE_PATH="/etc/systemd/system/${SERVICE_NAME}.service"
INSTALL_DIR_EXPLICIT=false
STATE_DIR_EXPLICIT=false

log() { printf '[openflared] %s\n' "$*"; }
die() { printf '[openflared] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
OpenFlared Connector Updater

Usage:
  update-openflared.sh [canary] [OPTIONS]

Updates only the installed openflared binary without modifying service
configuration, tokens, or identity state.

Options:
  canary              Update to the most recently published Tunnel prerelease
  --version TAG       Pin vX.Y.Z[.N] or a legacy tunnel-v* tag (requires jq)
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
  die "openflared is not installed in ${INSTALL_DIR}; run install-openflared.sh first"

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
resolve_release tunnel "openflare-tunnel openflared"

TMP_DIR="$(mktemp -d "/tmp/openflared-update.XXXXXX")"
STAGED_BIN=""
ROLLBACK_DIR=""
ROLLBACK_REQUIRED=false
cleanup() {
  if [[ "$ROLLBACK_REQUIRED" == true && -n "$ROLLBACK_DIR" && -e "$ROLLBACK_DIR/current" ]]; then
    log "restoring the previous openflared executable"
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
trap 'exit 1' INT TERM

log "downloading ${ASSET}"
curl -fsSL -o "$TMP_DIR/$ASSET" "$DOWNLOAD_URL"
tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR"
PACKAGE_DIR="$(find "$TMP_DIR" -mindepth 1 -maxdepth 1 -type d -name "${ASSET%.tar.gz}" | head -n1)"
[[ -n "$PACKAGE_DIR" ]] || die "release archive layout is invalid"
[[ -x "$PACKAGE_DIR/openflared" ]] || die "release binary is not executable"
[[ -r "$PACKAGE_DIR/SHA256SUMS" ]] || die "release archive missing SHA256SUMS"
CHECKSUM_LINE="$(grep -E "^[0-9a-fA-F]{64}[[:space:]]+\*?openflared$" "$PACKAGE_DIR/SHA256SUMS" | head -n1 || true)"
[[ -n "$CHECKSUM_LINE" ]] || die "SHA256SUMS missing entry for openflared"
(cd "$PACKAGE_DIR" && printf '%s\n' "$CHECKSUM_LINE" | sha256sum -c -)
VER_OUT="$("$PACKAGE_DIR/openflared" --version 2>/dev/null)" && [[ "$VER_OUT" == "openflared $BARE_VERSION" ]] ||
  die "unexpected openflared --version output: $VER_OUT"

exec 9>"$INSTALL_DIR/.install.lock"
flock -n 9 || die "another OpenFlared installation or update holds $INSTALL_DIR/.install.lock"
STAGED_BIN="$INSTALL_DIR/.openflared.new"
install -m 0755 "$PACKAGE_DIR/openflared" "$STAGED_BIN"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  ROLLBACK_DIR="$(mktemp -d "$INSTALL_DIR/.rollback.XXXXXX")"
  cp -a -- "$BIN" "$ROLLBACK_DIR/current"
  ROLLBACK_REQUIRED=true
  log "stopping ${SERVICE_NAME}"
  systemctl stop "$SERVICE_NAME" 9>&- || die "could not stop ${SERVICE_NAME}"
fi

log "replacing ${BIN} with ${VERSION}"
mv -Tf -- "$STAGED_BIN" "$BIN"
rm -f -- "$STATE_DIR/openflared-next" "$STATE_DIR/openflared-trial" "$STATE_DIR/openflared-active"

if [[ "$HAS_SYSTEMD_SERVICE" == true ]]; then
  log "starting ${SERVICE_NAME}"
  if ! systemctl start "$SERVICE_NAME" 9>&- || ! systemctl is-active --quiet "$SERVICE_NAME"; then
    journalctl -u "$SERVICE_NAME" -n 50 --no-pager 9>&- || true
    die "${SERVICE_NAME} did not start cleanly with ${VERSION}; rolled back"
  fi
  ROLLBACK_REQUIRED=false
else
  log "restart your openflared process manually"
fi

log "updated to ${VERSION} at ${BIN}"
