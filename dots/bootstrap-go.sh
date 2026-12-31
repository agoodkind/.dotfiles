#!/usr/bin/env bash
set -euo pipefail

DOTS_BINARY_DIR="${DOTS_BINARY_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/dots/bin}"

check_dots_installation() {
    local binary="$1" target="$2" output kind=unknown
    local tag='[0-9]{12}-[0-9a-f]+-[0-9a-f]+'
    if [[ ! -e "$binary" && ! -L "$binary" ]]; then
        return
    fi
    if [[ -f "$binary" && -x "$binary" ]] && output=$("$binary" version </dev/null); then
        if [[ "$output" =~ ^dots\ $tag$ ]]; then
            kind=release
        elif [[ "$output" =~ ^dots\ (dev(-[^[:space:]]+)?|$tag(-[0-9]+-g[0-9a-f]+(-dirty)?|-dirty))$ ]]; then
            kind=development
        fi
    fi
    if [[ "$kind" == "$target" ]]; then
        return
    fi
    printf 'Refusing to replace the %s build at %s with a %s build.\n' "$kind" "$binary" "$target" >&2
    if [[ "$target" == development ]]; then
        printf '%s\n' 'Use ./sync.sh to update the release or make -C dots build for local testing.' \
            'To switch intentionally, pass SWITCH_TO_DEVELOPMENT=1 to make.' >&2
    else
        printf '%s\n' 'Run ./install.sh --switch-to-release only to switch intentionally.' >&2
    fi
    return 1
}

if [[ "${BASH_SOURCE[0]}" == "$0" && "${1:-}" == --check-development ]]; then
    if [[ "${3:-}" != "command line" || "${4:-}" != 1 ]]; then
        check_dots_installation "${2:?provide the installation path}" development
    fi
    printf 'allowed\n'
    exit 0
fi

install_dots_release() (
    if [[ "${1:-}" != --switch-to-release ]]; then
        check_dots_installation "$DOTS_BINARY_DIR/dots" release
    fi
    local staging
    mkdir -p "$DOTS_BINARY_DIR"
    staging="$(mktemp -d "$DOTS_BINARY_DIR/.install.XXXXXXXX")"
    trap 'rm -rf "$staging"' EXIT

    curl -fsSL --retry 2 --connect-timeout "${DOTS_DOWNLOAD_CONNECT_TIMEOUT:-20}" \
        --max-time "${DOTS_DOWNLOAD_MAX_TIME:-600}" -o "$staging/install.sh" \
        https://raw.githubusercontent.com/agoodkind/go-makefile/main/install.sh
    bash "$staging/install.sh" --repo agoodkind/.dotfiles --binary dots \
        --darwin-image dots --bin-dir "$staging" >&2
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
