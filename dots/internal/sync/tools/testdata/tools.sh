#!/usr/bin/env bash
set -eu

case "${0##*/} $*" in
    "example --version")
        printf 'example %s\n' "$(<"$HOME/version")"
        ;;
    "cargo install missing --locked")
        exit 0
        ;;
    "cargo install example@2.0.0 --locked")
        if [[ ! -e "$HOME/example" ]]; then
            /bin/ln -s "$HOME/cargo" "$HOME/example"
        fi
        printf '2.0.0\n' >"$HOME/version"
        ;;
    "gh extension list")
        printf 'gh demo\texample/gh-demo\tv1.0.0\n'
        ;;
    "gh extension upgrade demo" | "gh skill update demo --all --dir $HOME/skills")
        printf '%s\n' "$*" >>"$HOME/checks"
        ;;
    "gh demo --help")
        printf 'Help for demo\n'
        ;;
    *)
        printf 'Unexpected command: %s %s\n' "${0##*/}" "$*" >&2
        exit 1
        ;;
esac
