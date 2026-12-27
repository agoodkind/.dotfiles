#!/usr/bin/env bash
# A Go program for tests. It records each command and builds a fake dots.
set -euo pipefail

echo "$1" >>"$RECORDED_GO_COMMANDS"

case "$1" in
    version)
        echo "go version go1.27.5 test/test"
        ;;
    list)
        echo "$DOTDOTFILES/dots/main.go"
        ;;
    build)
        ln -sf "$SAVED_DOTS_PROGRAM" "$DOTS_BINARY"
        ;;
    *)
        exit 1
        ;;
esac
