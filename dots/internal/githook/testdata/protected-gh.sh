#!/bin/sh
case "$1" in
    repo) echo '{"defaultBranchRef":{"name":"main"}}' ;;
    api) echo '[[{"type":"pull_request"}]]' ;;
    *) exit 1 ;;
esac
