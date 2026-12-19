# Pro DJ Link interoperability bench

This bench runs EngineX's standalone exporter beside independent protocol peers on an isolated Linux bridge. It does not contain binaries, Pioneer firmware, Pioneer media, keys or captures.

Peers used for the 2026-12-06 study were freedj-3000 at `253690eddbe78b878867563a8b3899406fb18ad6`, python-prodj-link at `b08921e91a72f0f170916f425ad79e8ed4bd153b`, and OpenProLink at `e3db9cb3e7858eaa7c4f46f2ddf713e287228df4`. The freedj run used its SDL renderer with `SDL_VIDEODRIVER=dummy`. Python ran headless as virtual player 5.

Build freedj on an ARM build host under the exclusive build lock. Install Rust with rustup under `/root` if needed, then run the following from the freedj checkout.

```sh
. /root/.cargo/env
CARGO_TARGET_DIR=/root/build/freedj-target enginex-run exclusive -- \
  cargo build --release -p opendeck-app --features renderer-sdl --bin opendeck
```

Build the standalone EngineX exporter from a small test helper or the EngineX test harness. Run the bench with a real rekordbox-style test stick containing `PIONEER/rekordbox/export.pdb`, ANLZ files, audio and artwork.

```sh
ENGINEX_EXPORT_BIN=/path/to/enginex-prolink-export \
FREEDJ_BIN=/root/build/freedj-target/release/opendeck \
MEDIA_ROOT=/path/to/test-stick \
FREEDJ_TRACK=/path/to/test-stick/Music/track.wav \
PY_ROOT=/path/to/python-prodj-link \
RUN=/path/to/results \
  ./tools/prolink-interop/run-live.sh
```

`lab-net.sh` creates `brpl-interop` and the `prolink-interop-engine`, `prolink-interop-sim`, and `prolink-interop-py` namespaces. The run script captures UDP 50000-50002, TCP dbserver traffic and UDP portmapper traffic. Always run `lab-net.sh down` after an interrupted run. `pcap-summary.py` counts Pro DJ Link packet types and decodes sync-control commands.

The bench intentionally leaves freedj, Python and OpenProLink outside the Engine process. Do not add peer code, firmware, binaries or Pioneer material to EngineX runtime, hooks or QML paths.
