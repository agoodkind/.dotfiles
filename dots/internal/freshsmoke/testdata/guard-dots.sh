#!/usr/bin/env bash
set -euo pipefail

if [[ "$1" == version ]]; then
    printf 'dots %s\n' "${TEST_VERSION:?provide a test version}"
else
    printf 'ran %s\n' "$*"
fi
