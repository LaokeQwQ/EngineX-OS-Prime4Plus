#!/bin/sh
# Reproducible helper builds for both EngineX OS CPU families.
set -eu
cd -- "$(dirname -- "$0")"
mkdir -p bin
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bin/open-decks-helper-armv7 ./src/helper
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bin/open-decks-helper-arm64 ./src/helper
