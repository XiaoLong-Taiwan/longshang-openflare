#!/usr/bin/env bash
set -Eeuo pipefail
export LC_ALL=C

readonly -a images=(longshang-openflare openflare-edge openflare-dns longshang-openflare-relay longshang-openflared)
readonly -a arches=(amd64 arm64)
readonly digest_pattern='^sha256:[0-9a-f]{64}$'
readonly version_pattern='^v[0-9]+(\.[0-9]+){2,3}(-[0-9A-Za-z][0-9A-Za-z.-]*)?$'
readonly legacy_server_ref='ghcr.io/xiaolong-taiwan/longshang-openflare:v4.2.2'
readonly legacy_server_digest='sha256:fbbc57338baabecb1a29a71b738419cf81e762df9f346a469797150666f2ad76'

fail() {
  printf '錯誤：%s\n' "$*" >&2
  exit 1
}

inspect_manifest() {
  local ref=$1 destination=$2 status
  if docker buildx imagetools inspect --raw "$ref" > "$destination" 2> "$scratch/inspect.err"; then
    return 0
  else
    status=$?
  fi
  # 僅將 Buildx 對該完整標籤的精確 404 視為不存在；digest 或其他錯誤一律中止。
  if [[ "$ref" != *@* && "$status" == 1 && ! -s "$destination" ]] &&
    cmp -s "$scratch/inspect.err" <(printf 'ERROR: %s: not found\n' "$ref"); then
    return 1
  fi
  fail "無法檢查 $ref：$(<"$scratch/inspect.err")"
}

file_digest() {
  local hash
  hash=$(sha256sum < "$1") || fail "無法計算 digest：$1"
  printf 'sha256:%s\n' "${hash%% *}"
}

verify_index() {
  local file=$1 ref=$2 platforms=$3 require_oci=$4
  jq -es --arg platforms "$platforms" --arg require_oci "$require_oci" --arg digest "$digest_pattern" '
    def attestation: .annotations["vnd.docker.reference.type"] == "attestation-manifest";
    length == 1 and (.[0] |
      .schemaVersion == 2 and
      (.mediaType == "application/vnd.oci.image.index.v1+json" or
        ($require_oci == "false" and .mediaType == "application/vnd.docker.distribution.manifest.list.v2+json")) and
      (.manifests | type == "array") and
      ([.manifests[] | select(attestation | not)] as $runnable |
        ([$runnable[] | [.platform.os, .platform.architecture]] | sort == ($platforms | split(" ") | map(["linux", .]))) and
        ([.manifests[].digest] | length == (unique | length)) and
        all(.manifests[];
          (.mediaType == "application/vnd.oci.image.manifest.v1+json" or
            .mediaType == "application/vnd.docker.distribution.manifest.v2+json") and
          (.digest | type == "string" and test($digest)) and
          (if attestation then
            .platform.os == "unknown" and .platform.architecture == "unknown" and
            (.annotations["vnd.docker.reference.digest"] as $subject | any($runnable[]; .digest == $subject))
          else true end)))
    )
  ' "$file" > /dev/null || fail "$ref 不是含有預期平台的有效映像索引（Linux：$platforms）"
}

platform_digest() {
  jq -er --arg arch "$2" '
    .manifests[] | select(.platform.os == "linux" and .platform.architecture == $arch) | .digest
  ' "$1"
}

resolve_manifest() {
  local ref=$1 arch=$2 manifest="$scratch/source.json" media_type digest
  inspect_manifest "$ref" "$manifest" || fail "找不到 $ref"
  digest=$(file_digest "$manifest")
  [[ "$ref" == *@"$digest" ]] || fail "$ref 的原始 manifest digest 不符"
  media_type=$(jq -esr 'select(length == 1 and .[0].schemaVersion == 2) | .[0].mediaType | strings' "$manifest") ||
    fail "$ref 沒有有效的映像 manifest"
  case "$media_type" in
    application/vnd.oci.image.manifest.v1+json|application/vnd.docker.distribution.manifest.v2+json)
      printf '%s\n' "$digest" ;;
    application/vnd.oci.image.index.v1+json|application/vnd.docker.distribution.manifest.list.v2+json)
      # 單架構建置也可能由帶有 attestation 的索引包裝。
      verify_index "$manifest" "$ref" "$arch" false
      platform_digest "$manifest" "$arch" ;;
    *) fail "$ref 的 media type 不受支援：$media_type" ;;
  esac
}

verify_config() {
  local ref=$1 arch=$2 config
  config=$(docker buildx imagetools inspect --format '{"manifest": {{json .Manifest}}, "image": {{json .Image}}}' "$ref") ||
    fail "無法讀取 $ref 的映像資訊"
  jq -es --arg digest "${ref##*@}" --arg arch "$arch" --arg sha "$source_sha" --arg version "$version" '
    length == 1 and (.[0] |
      .manifest.digest == $digest and
      (.manifest.mediaType == "application/vnd.oci.image.manifest.v1+json" or
        .manifest.mediaType == "application/vnd.docker.distribution.manifest.v2+json") and
      (.image | .os == "linux" and .architecture == $arch and
        .config.Labels["org.opencontainers.image.revision"] == $sha and
        .config.Labels["org.opencontainers.image.version"] == $version))
  ' <<< "$config" > /dev/null || fail "$ref 的 manifest、架構或 OCI 版本／revision 不符（預期 linux/$arch、$version、$source_sha）"
}

verify_version() {
  local file=$1 ref=$2 arch digest
  verify_index "$file" "$ref" 'amd64 arm64' false
  # 只豁免已發布且沒有 OCI 版本與 revision label 的確切 server 索引。
  if [[ "$ref" == "$legacy_server_ref" && $(file_digest "$file") == "$legacy_server_digest" ]]; then
    return 0
  fi
  for arch in "${arches[@]}"; do
    digest=$(platform_digest "$file" "$arch")
    verify_config "${ref%:*}@$digest" "$arch"
  done
}

verify_candidate() {
  local file=$1 ref=$2
  verify_index "$file" "$ref" 'amd64 arm64' true
  [[ $(platform_digest "$file" amd64) == "$3" && $(platform_digest "$file" arm64) == "$4" ]] ||
    fail "$ref 的平台 digest 與已驗證的來源不符"
}

publish() {
  local image arch file digest repo ref index source
  local -A digests=() manifests=() candidates=()

  # 先驗證全部 artifact；read 遇到 NUL 會成功，否則讀至 EOF，保留原始換行供檢查。
  for image in "${images[@]}"; do
    for arch in "${arches[@]}"; do
      file="$digest_dir/$image-$arch.digest"
      [[ -f "$file" && -r "$file" && ! -L "$file" ]] || fail "無法讀取 digest 檔：$file"
      if IFS= read -r -d '' digest < "$file"; then
        fail "digest 檔含有 NUL：$file"
      fi
      digest=${digest%$'\n'}
      [[ "$digest" =~ $digest_pattern ]] || fail "digest 檔格式不符：$file"
      digests[$image-$arch]=$digest
    done
  done

  # 先驗證來源與每個版本索引，避免因輸入或既有標籤有誤而部分寫入。
  for image in "${images[@]}"; do
    repo="ghcr.io/$owner/$image"
    ref="$repo:$version"
    index="$scratch/$image.index"
    for arch in "${arches[@]}"; do
      source="$repo@${digests[$image-$arch]}"
      manifests[$image-$arch]=$(resolve_manifest "$source" "$arch")
      verify_config "$repo@${manifests[$image-$arch]}" "$arch"
    done
    if inspect_manifest "$ref" "$index"; then
      verify_version "$index" "$ref"
      printf '保留既有標籤：%s\n' "$ref"
    else
      # 使用原始 artifact digest 合併，保留索引裡的 attestation。
      docker buildx imagetools create --dry-run "$repo@${digests[$image-amd64]}" "$repo@${digests[$image-arm64]}" > "$index"
      verify_candidate "$index" "$ref" "${manifests[$image-amd64]}" "${manifests[$image-arm64]}"
      candidates[$image]=1
    fi
  done

  for image in "${images[@]}"; do
    [[ -v 'candidates[$image]' ]] || continue
    repo="ghcr.io/$owner/$image"
    ref="$repo:$version"
    index="$scratch/$image.published"
    if inspect_manifest "$ref" "$index"; then
      fail "$ref 在預檢後已出現，請重新執行以驗證既有標籤"
    fi
    docker buildx imagetools create --tag "$ref" "$repo@${digests[$image-amd64]}" "$repo@${digests[$image-arm64]}"
    inspect_manifest "$ref" "$index" || fail "發布後找不到 $ref"
    verify_candidate "$index" "$ref" "${manifests[$image-amd64]}" "${manifests[$image-arm64]}"
  done
}

promote() {
  local image repo ref index digest
  local -A pinned=()
  # 先核對全部精確標籤，再依索引的 digest 複製，避免分別重新解析可變標籤。
  for image in "${images[@]}"; do
    repo="ghcr.io/$owner/$image"
    ref="$repo:$version"
    index="$scratch/$image.index"
    inspect_manifest "$ref" "$index" || fail "找不到精確標籤 $ref"
    verify_version "$index" "$ref"
    digest=$(file_digest "$index")
    pinned[$image]="$repo@$digest"
  done
  for image in "${images[@]}"; do
    docker buildx imagetools create --tag "ghcr.io/$owner/$image:$alias" "${pinned[$image]}"
  done
}

case "${1:-}" in
  publish) [[ $# == 5 ]] || fail '用法：release-images.sh publish OWNER VERSION SOURCE_SHA DIGEST_DIR' ;;
  promote) [[ $# == 3 || $# == 4 ]] || fail '用法：SOURCE_SHA=... release-images.sh promote OWNER VERSION [latest|beta|canary]' ;;
  *) fail '請指定 publish 或 promote' ;;
esac
command=$1
owner=${2,,}
version=$3
[[ "$owner" =~ ^[a-z0-9]+(-[a-z0-9]+)*$ ]] || fail 'OWNER 不是有效的 GitHub owner'
[[ "$version" =~ $version_pattern && ${#version} -le 128 ]] || fail 'VERSION 不是有效的發版標籤'
if [[ "$command" == publish ]]; then
  source_sha=$4
  digest_dir=$5
else
  source_sha=${SOURCE_SHA:-}
  alias=${4-latest}
  [[ "$alias" == latest || "$alias" == beta || "$alias" == canary ]] || fail '浮動標籤僅支援 latest、beta、canary'
fi
[[ "$source_sha" =~ ^[0-9a-f]{40}$ ]] || fail 'SOURCE_SHA 必須是完整 commit SHA'

for tool in docker jq sha256sum cmp; do
  command -v "$tool" > /dev/null || fail "缺少必要工具：$tool"
done
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
"$command"
