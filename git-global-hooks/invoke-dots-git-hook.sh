#!/usr/bin/env bash
set -euo pipefail

HOOK_DIR="$(cd "$(dirname "$0")" && pwd -P)"
source "$HOOK_DIR/protected-branch-policy.sh"
source "$HOOK_DIR/new-worktree-branch.sh"

resolve_branch_policy
if [[ -z "$REPOSITORY_COMMON_DIR" ]]; then
    exit 0
fi

transaction_prepared=false
if [[ "${1:-}" == "reference-transaction" && "${2:-}" == "prepared" ]]; then
    transaction_prepared=true
    record_new_worktree_branch <"$DOTS_REFERENCE_UPDATES_FILE"
fi

if [[ "$DOTS_BRANCH_POLICY" != protected ]]; then
    if [[ "$transaction_prepared" == false ]] || ! worktree_creation_active; then
        exit 0
    fi
fi

export DOTS_BRANCH_POLICY
export DOTDOTFILES="$(dirname "$HOOK_DIR")"
source "$DOTDOTFILES/dots/bootstrap-go.sh"
run_dots_go_command git-hook "$@"
