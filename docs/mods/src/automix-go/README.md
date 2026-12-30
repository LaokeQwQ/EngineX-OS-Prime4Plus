# Automix DJ (PRIME GO)

Community Mod by LoxlC, GPL-3.0-or-later, for the PRIME GO (JP11).

`docs/mods/packages/automix-go-3.3.6.tar.gz` is the author's own archive (`automix-dj-simple-3.3.6.tar.gz`), byte for byte. Its panel (`TimeIndicator.qml`), its script (`start.sh`) and its description are in it as sources.

`amdb/` is the source of the one program in it, as the author published it (`amdb-source-3.3.4.tar.gz`; the program has not changed since). It reads Engine's library and never writes to it. Built with Go 1.24.7, `amdb/build.sh` gives exactly the program in the archive.

Older versions are not offered any more. The list built into units with `v5.4.0.5-r4` to `v5.4.0.6` still names them: their Web Console then says that the download is not available, and the current version comes from the website (enginexdj.com/#mods).
