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

# Display queued notifications from background processes. Notifications with the
# same level, log file, and message share one entry that lists each run.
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

    local created_at level logfile runid msg rest line
    local group_key minute display_msg
    local -a group_keys
    local -A counts last_minutes run_lists
    while IFS= read -r line; do
        created_at="${line%%|*}"
        rest="${line#*|}"
        level="${rest%%|*}"
        rest="${rest#*|}"
        logfile="${rest%%|*}"
        rest="${rest#*|}"
        runid="${rest%%|*}"
        msg="${rest#*|}"

        group_key="${level}|${logfile}|${msg}"
        if [[ -z "${counts[$group_key]}" ]]; then
            group_keys+=("$group_key")
        fi
        counts[$group_key]=$((${counts[$group_key]:-0} + 1))

        # Runs from the same minute share one bullet.
        minute="${created_at[1,16]}"
        if [[ "$minute" != "${last_minutes[$group_key]}" ]]; then
            last_minutes[$group_key]="$minute"
            run_lists[$group_key]+=$'\n'"  • ${minute}${runid:+ }"
        fi
        if [[ -n "$runid" ]]; then
            run_lists[$group_key]+=" #${runid[1,12]}"
        fi
    done <"$notify_staged"
    rm -f "$notify_staged"

    for group_key in "${group_keys[@]}"; do
        level="${group_key%%|*}"
        rest="${group_key#*|}"
        logfile="${rest%%|*}"
        msg="${rest#*|}"
        display_msg="${msg//\%/%%}"
        if ((${counts[$group_key]} > 1)); then
            display_msg+=" (${counts[$group_key]} runs)"
        fi
        case "$level" in
            success) print -P "%F{green}✓ ${display_msg}%f" ;;
            info) print -P "%F{blue}↻ ${display_msg}%f" ;;
            warn) print -P "%F{yellow}⚠  ${display_msg}%f" ;;
            error) print -P "%F{red}✗ ${display_msg}%f" ;;
        esac
        print -P "%F{242}${${run_lists[$group_key]#$'\n'}//\%/%%}%f"
        if [[ -n "$logfile" && -f "$logfile" ]]; then
            print -P "  %F{242}log: ${logfile//\%/%%}%f"
        fi
    done
}
