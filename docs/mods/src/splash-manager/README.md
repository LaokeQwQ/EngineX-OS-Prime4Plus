# Splash Manager (`v1.0.3`)

Community Mod for EngineX OS (`#170`) originally created by **DJ MR. BROWN (`@Frequenzbetrieb`)**, hardened and ported to a zero-dependency static Go binary for the Official EngineX Mod Hub.

## Features
- **LAN Web UI (`http://<deck-ip>:8081`)**: Dark-theme drag-and-drop interface to preview, upload, and restore the Engine QML startup splash screen (`/data/enginex/ui/packs/<lang>/Skins/Embedded/img/SplashScreen*.png`) — does not touch the eMMC hardware bootloader splash.
- **All 16 Models & 3 Screen Geometries**: Automatically updates `SplashScreen.png` (`1280×800` 16:10), `SplashScreen_16x9.png` (`1366×768` 16:9), and `SplashScreen_portrait.png` (`800×1280` portrait for Rane SYSTEM ONE `RMZ2`).
- **Dynamic Language Pack Discovery**: Discovers all installed packs under `/data/enginex/ui/packs/` (`en`, `zh-Hans`, `zh-Hant`, `es`, and future packs) without hardcoding.
- **Clean Restore & Missing-Original Cleanup**: Tracks whether each variant originally existed on disk (`state.json`) so disabling or uninstalling removes newly created `_16x9` / `_portrait` overrides and restores stock files byte-for-byte.
- **Firmware Update Survival**: Persists your custom PNG in `$ENGINEX_MOD_STATE/splash-manager/custom.png`. On boot/start (`reapply`), detects updated stock pack files, refreshes the stock backup, and re-applies your custom splash.
- **Disable vs. Reboot Semantics**:
  - `SIGTERM` / `SIGINT` (deck shutdown/reboot): closes `:8081` immediately without an extra HTTP request and **keeps** your custom splash active.
  - `start.sh stop` (Mod disabled/uninstalled/quarantined) or clicking **Restore Default** in the Web UI: restores the original stock splashes.
- **Security Hardened**: Strict `Host` (`localhost`, `*.local`, IPv4/IPv6 literals), `Origin` CSRF validation on `POST`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, strict PNG chunk + CRC32 + dimension (`<= 4096×4096`, `<= 4 MiB`) validation, symlink-safe atomic writes, and `/proc/<pid>/cmdline` verification before signaling.

## Manual Build (Go stdlib only, `CGO_ENABLED=0`)
```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bin/splash-server-armv7 ./docs/mods/src/splash-manager
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bin/splash-server-arm64 ./docs/mods/src/splash-manager
```

## Attribution
- Original concept and UI: **DJ MR. BROWN (`@Frequenzbetrieb`)** — GitHub Issue `#170`
- License: MIT
