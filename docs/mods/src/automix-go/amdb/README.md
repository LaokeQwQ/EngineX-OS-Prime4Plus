# amdb

Helper of the EngineX Mod "Automix DJ" (automix-go). It reads Engine's library database `m.db` and writes the structure of each analysed track (BPM, beat 0, drop, breaks, outro, end of sound) to a small QML file that the panel loads.

- Go, standard library only, with its own read-only SQLite page reader (`sqlite.go`). It takes no locks and never writes to the library.
- `scan.go`: beat grid + overview waveform -> structure. `main.go`: `amdb probe` prints what is in a library, for looking at.
- The only files it writes are `amstructs-<time>.qml` in the folder given on the command line.

## Build

    ./build.sh

Static ARMv7 binary (`CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7`) for PRIME GO (JP11). With Go 1.24.7 the result is byte for byte the `amdb` in automix-dj-simple 3.3.4:

    SHA-256 be97f222c8d53b7065b8d16d7fa57e2cb3db7e1300bc82f891780e45fa929348

## License

GPL-3.0-or-later, see LICENSE.
