#!/bin/sh
# Static ARMv7 binary for gen-1 decks (PRIME GO, JP11). Needs only Go, no other packages.
set -e
cd "$(dirname "$0")"
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -buildvcs=false -ldflags="-s -w" -o amdb .
sha256sum amdb
