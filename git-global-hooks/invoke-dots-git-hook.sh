#!/usr/bin/env bash
set -euo pipefail

source "$(dirname "$0")/protected-branch-policy.sh"
source "$(dirname "$0")/new-worktree-branch.sh"

resolve_branch_policy
if [[ "$BRANCH_POLICY" == none ]]; then
    exit 0
fi

transaction_prepared=false
if [[ "${1:-}" == "reference-transaction" && "${2:-}" == "prepared" ]]; then
    transaction_prepared=true
    record_new_worktree_branch <"$CHAIN_HOOK_STDIN_FILE"
fi

if [[ "$BRANCH_POLICY" == direct ]]; then
    if [[ "$transaction_prepared" == false ]] || ! worktree_creation_active; then
        exit 0
    fi
fi

HOOK_DIR="$(cd "$(dirname "$0")" && pwd)"
export DOTDOTFILES="$(cd "$HOOK_DIR/.." && pwd)"
source "$DOTDOTFILES/dots/bootstrap-go.sh"
run_dots_go_command git-hook "$@"
