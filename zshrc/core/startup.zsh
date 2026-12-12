# Interactive-only startup helpers. Sourced from incl.zsh after the agent and
# non-TTY early return, so agent shells never pay for install-lock, banner, or
# notification display.

function _dotfiles_lock_busy() {
    local cache_dir="${XDG_CACHE_HOME:-$HOME/.cache}"
    local bin_dir="${DOTS_BINARY_DIR:-$cache_dir/dots/bin}"
    local dots="${DOTS_BINARY:-$bin_dir/dots}"
    if [[ ! -x "$dots" ]]; then
        print -u2 -r -- "Cannot check the $1 lock without $dots"
        return 2
    fi
    "$dots" lock-busy "$1"
}

# Only the installer removes its status directory.
function _dotfiles_install_in_progress() {
    if [[ ! -d ~/.cache/dotfiles_install.lock ]]; then
        return 1
    fi
    if _dotfiles_lock_busy install; then
        print -P "%F{blue}↻ Another terminal is installing dotfiles. This shell uses minimal startup.%f"
    elif (($? == 1)); then
        return 1
    fi
    return 0
}

# Show transient "running now" state from background dispatch.
function _dotfiles_show_dispatch_banner() {
    local cache_dir="${XDG_CACHE_HOME:-$HOME/.cache}/dotfiles"
    local status_file="$cache_dir/dispatch.lock/status"
    if [[ ! -f "$status_file" ]]; then
        return 0
    fi
    if ! _dotfiles_lock_busy dispatch; then
        return 0
    fi
    local update_type
    if ! update_type=$(<"$status_file"); then
        return 0
    fi
    if [[ "$update_type" == "weekly" ]]; then
        print -P "%F{blue}↻ weekly update running in background%f"
    elif [[ "$update_type" == "sync" ]]; then
        print -P "%F{blue}↻ dotfiles sync running in background%f"
    fi
}

# Display all queued notifications from background processes, one per line.
# Go and Zsh both write timestamp|level|logfile|runid|message.
# The message is the final field and may itself contain '|'.
function _dotfiles_show_notifications() {
    local notify_file="$HOME/.cache/dotfiles/notifications"
    if [[ ! -f "$notify_file" ]]; then
        return 0
    fi

    # Move the file aside before reading, so a concurrent writer's new lines land
    # in a fresh file instead of being dropped by the rm below.
    local notify_staged="${notify_file}.$$"
    if ! mv "$notify_file" "$notify_staged" 2>/dev/null; then
        return 0
    fi

    local created_at level logfile runid msg rest line idtag display_msg
    while IFS= read -r line; do
        created_at="${line%%|*}"
        rest="${line#*|}"
        level="${rest%%|*}"
        rest="${rest#*|}"
        logfile="${rest%%|*}"
        rest="${rest#*|}"
        runid="${rest%%|*}"
        msg="${rest#*|}"
        msg="${msg//\%/%%}"
        idtag=""
        if [[ -n "$runid" ]]; then
            idtag="%F{242}[#${runid[1,12]}]%f "
        fi
        display_msg="%F{242}${created_at}%f ${idtag}${msg}"
        case "$level" in
            success) print -P "%F{green}✓ ${display_msg}%f" ;;
            info) print -P "%F{blue}↻ ${display_msg}%f" ;;
            warn) print -P "%F{yellow}⚠  ${display_msg}%f" ;;
            error) print -P "%F{red}✗ ${display_msg}%f" ;;
        esac
        if [[ -n "$logfile" && -f "$logfile" ]]; then
            print -P "  %F{242}log: ${logfile//\%/%%}%f"
        fi
    done <"$notify_staged"
    rm -f "$notify_staged"
}
