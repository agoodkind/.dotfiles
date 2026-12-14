# shellcheck shell=bash
###############################################################################
# Secrets loader: export each ~/.secrets/<name> as an env var
###############################################################################
function _dotfiles_load_secrets() {
    local secrets_dir="$HOME/.secrets"
    if [[ ! -d $secrets_dir ]]; then
        return 0
    fi

    setopt local_options null_glob

    local secret_file base
    for secret_file in "$secrets_dir"/*; do
        if [[ ! -f $secret_file ]]; then
            continue
        fi

        base="${secret_file##*/}"
        # File-based secrets keep an extension and are referenced by path.
        if [[ $base == *.* ]]; then
            continue
        fi

        export "${base:u}=$(<"$secret_file")"
    done
}

# Mirror GH_TOKEN onto GITHUB_TOKEN for tools that accept either name.
function _dotfiles_mirror_gh_token() {
    if [[ -n ${GH_TOKEN:-} ]]; then
        export GITHUB_TOKEN="$GH_TOKEN"
    fi
}

# Waits for the lookup that _dotfiles_load_gh_token started and exports its token.
function _dotfiles_receive_gh_token() {
    preexec_functions=(${preexec_functions:#_dotfiles_receive_gh_token})

    local token
    IFS= read -r -u "$_DOTFILES_GH_TOKEN_FD" token
    exec {_DOTFILES_GH_TOKEN_FD}<&-
    unset _DOTFILES_GH_TOKEN_FD

    if [[ -z $token ]]; then
        print -u2 "secrets.zsh: gh auth token failed; GH_TOKEN and GITHUB_TOKEN are unset (run gh auth status)"
        return 0
    fi
    export GH_TOKEN="$token"
    _dotfiles_mirror_gh_token
}

# Each shell reads the gh keyring login again because `gh auth login` and
# `gh auth refresh` can change it. A ~/.secrets/gh_token file takes priority.
function _dotfiles_load_gh_token() {
    if [[ -f "$HOME/.secrets/gh_token" ]]; then
        return 0
    fi
    if ! command -v gh >/dev/null 2>&1; then
        return 0
    fi

    # gh prints an inherited GH_TOKEN instead of the keyring login.
    unset GH_TOKEN GITHUB_TOKEN
    exec {_DOTFILES_GH_TOKEN_FD}< <(gh auth token --hostname github.com 2>/dev/null)

    # Agent shells and `zsh -c` can run commands without preexec hooks.
    if ((! DOTFILES_INTERACTIVE || ${+ZSH_EXECUTION_STRING})); then
        _dotfiles_receive_gh_token
        return 0
    fi

    # The lookup takes about 40 ms and finishes while the prompt loads.
    typeset -gaU preexec_functions
    preexec_functions+=(_dotfiles_receive_gh_token)
}

_dotfiles_load_secrets
_dotfiles_load_gh_token
_dotfiles_mirror_gh_token
