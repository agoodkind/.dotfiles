#!/usr/bin/env zsh

typeset -gA ZINIT
ZINIT[PLUGINS_DIR]="$XDG_DATA_HOME/zinit/plugins"

zinit() {
    print -r -- "$*" >>"$HOME/calls"
    case "$*" in
        "update --all --quiet")
            print -r -- "temporary dump" >"${ZINIT[ZCOMPDUMP_PATH]:-$HOME/.zcompdump}"
            return "$UPDATE_EXIT"
            ;;
        "compile --all")
            return "$COMPILE_EXIT"
            ;;
        *)
            print -u2 -- "Unexpected Zinit arguments: $*"
            return 2
            ;;
    esac
}
