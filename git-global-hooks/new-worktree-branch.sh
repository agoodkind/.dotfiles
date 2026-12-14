#!/usr/bin/env bash

record_new_worktree_branch() {
    local old_oid
    local new_oid
    local ref_name
    local adder_pid
    local adder_command
    local record_dir="$REPOSITORY_COMMON_DIR/dots-new-worktree-branches"

    while read -r old_oid new_oid ref_name; do
        if [[ ! "$old_oid" =~ ^0+$ || "$new_oid" =~ ^0+$ || "$ref_name" != refs/heads/* ]]; then
            continue
        fi
        if ! adder_pid="$(ps -o ppid= -p "$DOTS_GIT_HOOK_CALLER_PID")"; then
            echo "warning: cannot find the process that created $ref_name" >&2
            return
        fi
        adder_pid="${adder_pid//[[:space:]]/}"
        if ! adder_command="$(ps -ww -o args= -p "$adder_pid")"; then
            echo "warning: cannot read the command that created $ref_name" >&2
            return
        fi
        if [[ ! "$adder_command" =~ ^([^[:space:]]*/)?git[[:space:]](.*[[:space:]])?worktree[[:space:]]+add([[:space:]]|$) ]]; then
            return
        fi
        if ! git rev-parse --verify --quiet "$ref_name" >/dev/null; then
            mkdir -p "$record_dir"
            printf '%s %s\n' "$new_oid" "$ref_name" >"$record_dir/$adder_pid"
        fi
        return
    done
}
