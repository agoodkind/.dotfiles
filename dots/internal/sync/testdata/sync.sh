#!/usr/bin/env bash
set -euo pipefail
exec "$TEST_SYNC_BINARY" -test.run '^TestRestartSync$' -- "$@"
