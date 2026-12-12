#!/usr/bin/env bash
set -e
set -u
set -o pipefail

DOTDOTFILES="${DOTDOTFILES:-$HOME/.dotfiles}"

# Let dots update the repository after acquiring the sync lock.
export DOTDOTFILES
source "$DOTDOTFILES/dots/bootstrap-go.sh"
bootstrap_and_run sync "$@"
