#!/usr/bin/env zsh
set -e

export HOME="${1:?Pass a temporary home directory}"
unset ZSH_PERF
cache_dir="$HOME/.cache/zsh_startup"
mkdir -p "$cache_dir"
print -r -- 'export PATH="/cached:/usr/bin:/bin"' >"$cache_dir/path_cache.zsh"

export PATH="/Rex Server/bin:/usr/bin:/tools:/bin"
source ../../../home/.zshenv
print -r -- "$PATH"
