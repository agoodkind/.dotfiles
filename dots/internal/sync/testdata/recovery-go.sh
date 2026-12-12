#!/usr/bin/env bash
set -euo pipefail

case "$1" in
    version)
        echo "go version go1.27.5 linux/amd64"
        ;;
    list)
        echo "$DOTDOTFILES/README.md"
        ;;
    build)
        if [[ ! -f "$DOTDOTFILES/fixed" ]]; then
            echo "The checkout cannot build." >&2
            exit 1
        fi
        ln -sf "$GO_BINARY" "$DOTS_BINARY"
        ;;
    dispatch)
        echo "Rebuilt command: $*"
        ;;
    *)
        exit 1
        ;;
esac
