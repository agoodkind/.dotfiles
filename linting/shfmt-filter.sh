#!/usr/bin/env bash
# Filter shell file paths on stdin to exclude build caches and shfmt incompatibilities.

set -euo pipefail

usage() {
    printf 'Usage: %s < path-list\n' "$0" >&2
}

should_skip_path() {
    local file_path="$1"

    case "${file_path}" in
        # Skip downloaded go-makefile build caches.
        dots/.make/* | */dots/.make/*)
            return 0
            ;;
        # Skip zsh-shims.zsh because it uses zsh parameter flags that shfmt rejects.
        *zsh-shims.zsh)
            return 0
            ;;
        # Skip zoxide.zsh because shfmt strips '#' from "$#" in zsh mode and breaks
        # argument-count checks in __zoxide_z().
        # Remove this exclusion once upstream shfmt preserves "$#" in zsh dialect.
        *zoxide.zsh)
            return 0
            ;;
        *)
            return 1
            ;;
    esac
}

main() {
    if [[ $# -ne 0 ]]; then
        usage
        exit 2
    fi

    local file_path

    while IFS= read -r file_path || [[ -n "${file_path}" ]]; do
        if [[ -z "${file_path}" ]]; then
            continue
        fi
        if should_skip_path "${file_path}"; then
            continue
        fi
        printf '%s\n' "${file_path}"
    done
}

main "$@"
