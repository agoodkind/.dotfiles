#!/usr/bin/env bash
# Run shell linting, auto-fixing, and formatting tasks for this repository.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR

REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
readonly REPO_ROOT

readonly SHELL_DIRS=(
    bash/
    zshrc/
    git-global-hooks/
    lib/motd/
    dots/
    linting/
)

readonly SHELL_FILES=(
    install.sh
    sync.sh
    uninstall.sh
)

readonly AUTOFIX_SCRIPT="${REPO_ROOT}/linting/shell-autofix.py"
readonly SHFMT_FILTER="${REPO_ROOT}/linting/shfmt-filter.sh"

# Use 4-space indentation to match .editorconfig and indent case arms.
# Omit -ln zsh because bash scripts use indirect expansion that shfmt rejects in zsh
# mode; shfmt detects the dialect from each file extension instead.
readonly SHFMT_FLAGS=(-i 4 -ci)

STAGED_SHELL_FILES=()
SHFMT_TARGETS=()

usage() {
    local actions="lint|lint-staged|fix|fix-dry|fix-staged|fmt|fmt-check|fmt-staged"
    printf 'Usage: %s <%s>\n' "$0" "${actions}" >&2
}

collect_staged_shell_files() {
    local staged_output
    local file

    STAGED_SHELL_FILES=()
    staged_output="$(
        git -C "${REPO_ROOT}" diff --cached --name-only --diff-filter=ACMR
    )"
    if [[ -z "${staged_output}" ]]; then
        return 0
    fi

    while IFS= read -r file; do
        case "${file}" in
            *.sh | *.bash | *.zsh)
                STAGED_SHELL_FILES+=("${file}")
                ;;
        esac
    done <<<"${staged_output}"
}

filter_shfmt_paths() {
    local input_lines
    local filtered_output
    local file

    SHFMT_TARGETS=()
    if [[ $# -eq 0 ]]; then
        return 0
    fi

    input_lines="$(printf '%s\n' "$@")"
    filtered_output="$("${SHFMT_FILTER}" <<<"${input_lines}")"
    if [[ -z "${filtered_output}" ]]; then
        return 0
    fi

    while IFS= read -r file; do
        if [[ -n "${file}" ]]; then
            SHFMT_TARGETS+=("${file}")
        fi
    done <<<"${filtered_output}"
}

collect_all_shfmt_targets() {
    local raw_output
    local filtered_output
    local file

    SHFMT_TARGETS=()
    raw_output="$(shfmt -f "${SHELL_DIRS[@]}" "${SHELL_FILES[@]}")"
    if [[ -z "${raw_output}" ]]; then
        return 0
    fi

    filtered_output="$("${SHFMT_FILTER}" <<<"${raw_output}")"
    if [[ -z "${filtered_output}" ]]; then
        return 0
    fi

    while IFS= read -r file; do
        if [[ -n "${file}" ]]; then
            SHFMT_TARGETS+=("${file}")
        fi
    done <<<"${filtered_output}"
}

run_lint() {
    ast-grep scan "${SHELL_DIRS[@]}" "${SHELL_FILES[@]}"
}

run_lint_staged() {
    collect_staged_shell_files
    if [[ ${#STAGED_SHELL_FILES[@]} -eq 0 ]]; then
        printf '%s\n' "The Git index does not contain any staged shell files to lint."
        return 0
    fi

    printf 'Linting: %s\n' "${STAGED_SHELL_FILES[*]}"
    ast-grep scan "${STAGED_SHELL_FILES[@]}"
}

run_fix() {
    python3 "${AUTOFIX_SCRIPT}"
}

run_fix_dry() {
    python3 "${AUTOFIX_SCRIPT}" --dry-run
}

run_fix_staged() {
    collect_staged_shell_files
    if [[ ${#STAGED_SHELL_FILES[@]} -eq 0 ]]; then
        printf '%s\n' "The Git index does not contain any staged shell files to fix."
        return 0
    fi

    python3 "${AUTOFIX_SCRIPT}" "${STAGED_SHELL_FILES[@]}"
}

run_fmt() {
    local mode_flag="$1"

    collect_all_shfmt_targets
    if [[ ${#SHFMT_TARGETS[@]} -eq 0 ]]; then
        printf '%s\n' "The repository does not contain any shell files for shfmt."
        return 0
    fi

    shfmt "${SHFMT_FLAGS[@]}" "${mode_flag}" "${SHFMT_TARGETS[@]}"
}

run_fmt_staged() {
    collect_staged_shell_files
    if [[ ${#STAGED_SHELL_FILES[@]} -eq 0 ]]; then
        printf '%s\n' "The Git index does not contain any staged shell files to format."
        return 0
    fi

    filter_shfmt_paths "${STAGED_SHELL_FILES[@]}"
    if [[ ${#SHFMT_TARGETS[@]} -eq 0 ]]; then
        printf '%s\n' "The staged shell files do not include any files for shfmt."
        return 0
    fi

    shfmt "${SHFMT_FLAGS[@]}" -w "${SHFMT_TARGETS[@]}"
}

main() {
    if [[ $# -ne 1 ]]; then
        usage
        exit 2
    fi

    local action="$1"

    cd "${REPO_ROOT}"

    case "${action}" in
        lint)
            run_lint
            ;;
        lint-staged)
            run_lint_staged
            ;;
        fix)
            run_fix
            ;;
        fix-dry)
            run_fix_dry
            ;;
        fix-staged)
            run_fix_staged
            ;;
        fmt)
            run_fmt -w
            ;;
        fmt-check)
            run_fmt -d
            ;;
        fmt-staged)
            run_fmt_staged
            ;;
        *)
            printf 'error: unknown action "%s"\n' "${action}" >&2
            usage
            exit 2
            ;;
    esac
}

main "$@"
