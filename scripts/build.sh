#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="${DIST_DIR:-"${ROOT_DIR}/dist"}"
APP_NAME="webhook-ainotify"
PACKAGE="./cmd/webhook-ainotify"

usage() {
  cat <<'USAGE'
Usage:
  scripts/build.sh [target...]

Targets:
  current       Build for the current GOOS/GOARCH.
  all           Build common desktop/server targets.
  GOOS/GOARCH   Build a specific target, such as darwin/arm64 or linux/amd64.

Examples:
  scripts/build.sh
  scripts/build.sh darwin/arm64 linux/amd64
  scripts/build.sh all

Environment:
  DIST_DIR      Output directory. Defaults to ./dist.
USAGE
}

expand_targets() {
  if [[ "$#" -eq 0 ]]; then
    echo "$(go env GOOS)/$(go env GOARCH)"
    return
  fi

  local target
  for target in "$@"; do
    case "${target}" in
      current)
        echo "$(go env GOOS)/$(go env GOARCH)"
        ;;
      all)
        echo "darwin/amd64"
        echo "darwin/arm64"
        echo "linux/amd64"
        echo "linux/arm64"
        echo "windows/amd64"
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      */*)
        echo "${target}"
        ;;
      *)
        echo "unsupported target: ${target}" >&2
        usage >&2
        exit 1
        ;;
    esac
  done
}

mkdir -p "${DIST_DIR}"

while IFS= read -r target; do
  [[ -n "${target}" ]] || continue

  GOOS_VALUE="${target%%/*}"
  GOARCH_VALUE="${target##*/}"
  if [[ -z "${GOOS_VALUE}" || -z "${GOARCH_VALUE}" || "${GOOS_VALUE}" == "${GOARCH_VALUE}" ]]; then
    echo "invalid target: ${target}" >&2
    exit 1
  fi

  suffix=""
  if [[ "${GOOS_VALUE}" == "windows" ]]; then
    suffix=".exe"
  fi

  output="${DIST_DIR}/${APP_NAME}-${GOOS_VALUE}-${GOARCH_VALUE}${suffix}"
  echo "build ${target} -> ${output}"
  (
    cd "${ROOT_DIR}"
    CGO_ENABLED=0 GOOS="${GOOS_VALUE}" GOARCH="${GOARCH_VALUE}" \
      go build -trimpath -ldflags="-s -w" -o "${output}" "${PACKAGE}"
  )
done < <(expand_targets "$@")
