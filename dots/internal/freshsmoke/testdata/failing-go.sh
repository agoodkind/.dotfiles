#!/bin/sh
if [ "$1" = version ]; then
    echo "go version go1.27.5 test/test"
    exit 0
fi
echo "fake go failure: $1" >&2
exit 1
