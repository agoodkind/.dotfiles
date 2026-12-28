#!/usr/bin/env bash
set -euo pipefail

DOTS_BINARY_DIR="${DOTS_BINARY_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/dots/bin}"

install_dots_release() (
    local staging
    mkdir -p "$DOTS_BINARY_DIR"
    staging="$(mktemp -d "$DOTS_BINARY_DIR/.install.XXXXXXXX")"
    trap 'rm -rf "$staging"' EXIT

    curl -fsSL --retry 2 --connect-timeout "${DOTS_DOWNLOAD_CONNECT_TIMEOUT:-20}" \
        --max-time "${DOTS_DOWNLOAD_MAX_TIME:-600}" -o "$staging/install.sh" \
        https://raw.githubusercontent.com/agoodkind/go-makefile/main/install.sh
    bash "$staging/install.sh" --repo agoodkind/.dotfiles --binary dots --bin-dir "$staging" >&2
    if [[ "$OSTYPE" == darwin* ]]; then
        codesign --verify --strict "$staging/dots"
    fi
    "$staging/dots" version >&2
    mv -f "$staging/dots" "$DOTS_BINARY_DIR/dots"
    touch "$DOTS_BINARY_DIR/.dots.release"
)

run_dots_go_command() {
    local binary="${DOTS_BINARY:-$DOTS_BINARY_DIR/dots}"
    if [[ -z "${DOTS_BINARY:-}" && (! -x "$binary" || ! -f "$DOTS_BINARY_DIR/.dots.release") ]]; then
        case " $* " in
            " git-hook "* | " refresh-shell-caches "* | " uninstall "* | *" --skip-network "* | *" --dry-run "*)
                if [[ ! -x "$binary" ]]; then
                    echo "Run install.sh online to install dots before running $1." >&2
                    return 1
                fi
                ;;
            *) install_dots_release ;;
        esac
    fi
    "$binary" "$@"
}

bootstrap_and_run() {
    run_dots_go_command "$@"
}
