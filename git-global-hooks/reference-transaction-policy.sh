#!/usr/bin/env bash
set -euo pipefail

updates_file="$(mktemp "${TMPDIR:-/tmp}/reference-transaction.XXXXXX")"
cleanup() {
    rm -f "$updates_file"
}
trap cleanup EXIT
cat >"$updates_file"

if [[ "${1:-}" == "preparing" || "${1:-}" == "prepared" ]]; then
    export DOTS_GIT_HOOK_CALLER_PID="$PPID"
    export DOTS_REFERENCE_UPDATES_FILE="$updates_file"
    "$(dirname "$0")/invoke-dots-git-hook.sh" reference-transaction "$@" <"$updates_file"
fi
