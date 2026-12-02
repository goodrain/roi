#!/usr/bin/env bash
# Run from a systemd timer on the packaging host: build and upload the offline
# image packages for the latest Rainbond release if any are missing. Tells the
# progress group when they are up, when a failure has lasted an hour, and when
# it recovers. See package-scripts/systemd/README.md.
set -uo pipefail
ENV_FILE=${ENV_FILE:-/etc/rainbond-offline/env}
# shellcheck disable=SC1090
[ -r "$ENV_FILE" ] && . "$ENV_FILE"
RAINBOND_REPO=${RAINBOND_REPO:-goodrain/rainbond}
ROI_REPO=${ROI_REPO:-goodrain/roi}
PUBLIC_BASE=${PUBLIC_BASE:-https://rainbond-pkg.tos-cn-beijing.volces.com/roi}
STATE=${STATE_DIR:-/var/lib/rainbond-offline}
GITHUB_API=${GITHUB_API:-https://api.github.com}
export CTR_BIN=${CTR_BIN:-ctr}
export CONTAINERD_ADDRESS=${CONTAINERD_ADDRESS:-/run/containerd/containerd.sock}
export TOS_ENDPOINT=${TOS_ENDPOINT:-tos-cn-beijing.ivolces.com}
export TOSUTIL_BIN=${TOSUTIL_BIN:-/usr/local/bin/tosutil}
mkdir -p "$STATE"
TMP=$(mktemp -d -p "$STATE")
trap 'rm -rf "$TMP"' EXIT

notify() { command -v rbd-notify >/dev/null && rbd-notify "$1" >/dev/null 2>&1; }

github() {
  curl -fsSL -m 120 -H "Authorization: Bearer ${GH_TOKEN:-}" -H "Accept: $2" "$GITHUB_API/$1"
}

# A registry or network blip clears up on the next run, so a single failure is
# not worth telling anyone about.
fail() {
  msg=$(echo "$1" | tail -1 | cut -c1-120)
  echo "$(date -Is) FAILED: $msg" >&2
  [ -e "$STATE/failing-since" ] || touch "$STATE/failing-since"
  if [ -n "$(find "$STATE/failing-since" -mmin +60)" ] && [ ! -e "$STATE/failure-notified" ]; then
    touch "$STATE/failure-notified"
    notify "[离线包] 已连续失败超过 1 小时：$msg"
  fi
  exit 1
}

recovered() {
  [ -e "$STATE/failure-notified" ] && notify "[离线包] 已恢复"
  rm -f "$STATE/failing-since" "$STATE/failure-notified"
}

# The bucket answers 200 for a missing object too, but only a real object has a size.
published_size() {
  curl -sI -m 30 "$PUBLIC_BASE/$1" | tr -d '\r' | awk 'tolower($1)=="content-length:"{s=$2} END{print s+0}'
}

package_name() {
  case "$2" in
    all) echo "rainbond-images-$1-multiarch.tar.zst" ;;
    *) echo "rainbond-images-$1-$2.tar.zst" ;;
  esac
}

tag=$(github "repos/$RAINBOND_REPO/releases/latest" application/vnd.github+json 2>"$TMP/err" | jq -r .tag_name) \
  || fail "$(cat "$TMP/err")"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-release$ ]] || fail "unexpected release tag"
short=${tag#v}
short=${short%-release}

# Resolve ROI packaging code once so all scripts in this run come from the
# same immutable commit rather than reading mutable main independently.
roi_sha=$(github "repos/$ROI_REPO/commits/main" application/vnd.github+json 2>"$TMP/err" | jq -er .sha) \
  || fail "could not resolve ROI packaging commit"
[[ "$roi_sha" =~ ^[0-9a-f]{40}$ ]] || fail "invalid ROI packaging commit"
raw=application/vnd.github.raw
github "repos/$ROI_REPO/contents/scripts/download-cnb-release.py?ref=$roi_sha" "$raw" >"$TMP/download-cnb-release.py" 2>"$TMP/err" \
  || fail "could not load fixed CNB availability checker"
# This check runs even when all platform image archives already exist. The
# installer still downloads the exact URLs and checks every byte with SHA256.
GH_TOKEN= python3 "$TMP/download-cnb-release.py" --release "$tag" --architecture all --check-availability >"$TMP/cnb.log" 2>&1 \
  || fail "CNB release attachments or immutable packages are unavailable"

missing=()
for arch in amd64 arm64 all; do
  [ "$(published_size "$(package_name "$short" "$arch")")" -gt 0 ] || missing+=("$arch")
done
if [ "${#missing[@]}" -eq 0 ]; then
  recovered
  exit 0
fi

raw=application/vnd.github.raw
github "repos/$ROI_REPO/contents/package-scripts/package-rainbond-images-multiarch.sh?ref=$roi_sha" "$raw" >"$TMP/package.sh" 2>"$TMP/err" \
  || fail "$(cat "$TMP/err")"
github "repos/$ROI_REPO/contents/package-scripts/offline-release-watch.sh?ref=$roi_sha" "$raw" >"$TMP/watch.sh" 2>"$TMP/err" \
  || fail "$(cat "$TMP/err")"

echo "$(date -Is) $tag: building ${missing[*]}"
summary=""
for arch in "${missing[@]}"; do
  name=$(package_name "$short" "$arch")
  start=$(date +%s)
  VERSION=$tag OUTPUT_DIR="$TMP/out" bash "$TMP/package.sh" "$arch" >"$TMP/$arch.log" 2>&1 \
    || fail "$arch: $(tail -1 "$TMP/$arch.log")"
  size=$(wc -c <"$TMP/out/$name" | tr -d " ")
  [ "$(published_size "$name")" = "$size" ] || fail "$arch: uploaded size does not match $size bytes"
  rm -f "$TMP/out/$name"
  echo "$(date -Is) $name: $size bytes in $(($(date +%s) - start))s"
  summary="$summary $name"
done
recovered
cp "$TMP/watch.sh" "$STATE/watch.new" && chmod 755 "$STATE/watch.new" && mv "$STATE/watch.new" "$0"
notify "[离线包] $tag 已上传：$summary"
