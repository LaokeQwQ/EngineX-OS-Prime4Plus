# Automix DJ (PRIME GO)

Community Mod by Loris Linic ([#517](https://github.com/Cd1s/EngineX-OS/issues/517)), GPL-3.0-or-later, for the PRIME GO (JP11).

`docs/mods/packages/automix-go-3.3.2.tar.gz` is the author's own archive (`automix-dj-simple-3.3.2.tar.gz`), byte for byte. Its panel (`TimeIndicator.qml`), its script (`start.sh`) and its description are in it as sources.

`amdb/` is the source of the one program in it, as the author published it (`amdb-source-3.0.2.tar.gz`; 3.3.2 ships the same program as 3.0.2). It reads Engine's library and never writes to it. Built with Go 1.24.7, `amdb/build.sh` gives exactly the program in the archive.

`automix-go-3.0.2.tar.gz` stays beside it: units with `v5.4.0.5-r4` to `-r10` list that file and fetch it from the website.
