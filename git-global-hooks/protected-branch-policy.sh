#!/usr/bin/env bash

path_within() {
    [[ "$1" == "$2" || "$1" == "$2/"* ]]
}

resolve_branch_policy() {
    local repository_paths
    local hooks_dir
    local repository_root
    local configured_paths
    local setting
    local configured_path

    DOTS_BRANCH_POLICY=none
    REPOSITORY_COMMON_DIR=""
    repository_paths="$(git rev-parse --path-format=absolute --git-common-dir --git-path hooks --show-toplevel || true)"
    {
        IFS= read -r REPOSITORY_COMMON_DIR || true
        IFS= read -r hooks_dir || true
        IFS= read -r repository_root || true
    } <<<"$repository_paths"
    if [[ -z "$REPOSITORY_COMMON_DIR" ]]; then
        return
    fi
    REPOSITORY_COMMON_DIR="$(cd "$REPOSITORY_COMMON_DIR" && pwd -P)"
    if [[ -z "$repository_root" || ! -d "$hooks_dir" ]]; then
        return
    fi
    if [[ "$(cd "$hooks_dir" && pwd -P)" != "$HOOK_DIR" ]]; then
        return
    fi
    repository_root="$(cd "$repository_root" && pwd -P)"
    if ! configured_paths="$(git config --type=path --get-regexp '^goodkind\.(directworkpath|protectedbranchenforcepath)$')"; then
        return
    fi

    while read -r setting configured_path; do
        if [[ ! -d "$configured_path" ]]; then
            continue
        fi
        configured_path="$(cd "$configured_path" && pwd -P)"
        if [[ "$setting" == goodkind.directworkpath ]]; then
            if path_within "$REPOSITORY_COMMON_DIR" "$configured_path"; then
                DOTS_BRANCH_POLICY=none
                return
            fi
        elif path_within "$repository_root" "$configured_path"; then
            DOTS_BRANCH_POLICY=protected
        fi
    done <<<"$configured_paths"
}

worktree_creation_active() {
    local worktree_dir

    for worktree_dir in "$REPOSITORY_COMMON_DIR"/worktrees/*/; do
        if [[ -e "${worktree_dir}HEAD.lock" && ! -e "${worktree_dir}HEAD" ]]; then
            return 0
        fi
    done

    return 1
}
