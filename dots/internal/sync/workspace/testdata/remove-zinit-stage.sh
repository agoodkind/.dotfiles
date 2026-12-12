#!/usr/bin/env bash
set -eu

# Simulate losing the staged checkout after the syntax check.
if [[ $1 != -fn || $2 != "$XDG_DATA_HOME"/zinit/zinit-install-*/zinit.zsh ]]; then
    echo "Expected a syntax check inside the staging directory." >&2
    exit 1
fi

mv "${2%/*}" "$XDG_DATA_HOME/zinit/interrupted"
