#!/usr/bin/env bash

path_within() {
    [[ "$1" == "$2" || "$1" == "$2/"* ]]
}

resolve_branch_policy() {
    local repository_paths
    local repository_root
    local configured_paths
    local setting
    local configured_path

    BRANCH_POLICY=none
    if ! repository_paths="$(git rev-parse --path-format=absolute --git-common-dir --show-toplevel)"; then
        return
    fi
    REPOSITORY_COMMON_DIR="$(cd "${repository_paths%%$'\n'*}" && pwd -P)"
    repository_root="$(cd "${repository_paths#*$'\n'}" && pwd -P)"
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
                BRANCH_POLICY=direct
                return
            fi
        elif path_within "$repository_root" "$configured_path"; then
            BRANCH_POLICY=protected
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
