#!/usr/bin/env bash
set -e
set -u
set -o pipefail

bootstrap_script="$1"
func_name="$2"
shift 2

# shellcheck disable=SC1090
source "$bootstrap_script"

if [ "${BOOTSTRAP_TEST_DOWNLOAD_STATUS:-}" = "fail" ]; then
    download_file() {
        return 1
    }
elif [ -n "${BOOTSTRAP_TEST_DOWNLOAD_FIXTURE:-}" ]; then
    download_file() {
        cp "$BOOTSTRAP_TEST_DOWNLOAD_FIXTURE" "$2"
    }
fi

"$func_name" "$@"
