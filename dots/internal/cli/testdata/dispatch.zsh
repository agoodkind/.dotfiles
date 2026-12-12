#!/usr/bin/env zsh
source "$DOTDOTFILES/zshrc/core/startup.zsh"
if [[ $1 == bootstrap ]]; then
    source "$DOTDOTFILES/zshrc/core/perf.zsh"
    DOTDOTFILES="$HOME/missing"
    if dots_dispatch; then
        exit 1
    fi
fi
_dotfiles_show_notifications
