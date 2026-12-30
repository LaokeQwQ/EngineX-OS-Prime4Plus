# Licensing

EngineX OS is licensed under the GNU General Public License, version 3 or any later version (GPL-3.0-or-later). `LICENSE-EXCEPTION` adds a GNU GPL section 7 permission for the listed Engine-side hooks, generated QML resources, and their shipped hook libraries when they are loaded into or run alongside stock inMusic Engine OS programs and independent third-party modules.

The `NOTICE` file preserves the former MIT notice. Contributions made through commit `866204bc`, including releases through `v5.4.0.1`, remain available under the MIT licence described there.

## Building and installing a modified image

GPL-3.0 section 6 includes installation-information requirements when a covered work is conveyed in a user product. To build and install a modified EngineX image, follow the build and installer instructions in `CONTRIBUTING.md`, `tools/az01-packer/`, and the release documentation. Build your image and installer from your own checkout, then install it with the matching installer flow or a USB update as documented. The release signing key is used only for official online updates. It is not needed to install a self-built image with the installer or a USB update.

## Components with their own licences

The following components keep their own licences and are not relicensed by the project licence:

- `kernel-modules/`, including the `hfsplusx` patch and any Linux APFS or other kernel module, is GPL-2.0-only. These are independent kernel modules and are not linked with user-space code.
- `tools/apfs-fuse/` and its patches are GPL-2.0 from `sgan81/apfs-fuse`. They are built and run as a separate process.
- `fsck.hfsplus` and HFS tools built by `kernel-modules/` keep Apple's APSL-2.0 terms, as documented in `kernel-modules/README.md`.
- `third_party/installer/` keeps the licences of xz, purego, and Go-derived code. See its `LICENSE`, `GO-LICENSE`, and `README.md` files.
- `third_party/xwax/` is GPL-3.0 from Mixxx/xwax (see `third_party/xwax/ATTRIBUTION.md`). It is compiled only into the standalone `enginex-dvsd` process (`tools/dvs/`) and is never linked into `libengine-ui-hook.so` or any `LICENSE-EXCEPTION` path.
- Mods under `docs/mods/` keep the licence stated in each Mod's own README or package metadata.
- `tools/ui-mod/unicode_like.h` holds a table of capital and small letters from the Unicode Character Database (Unicode License v3, its notice stands in the file) and a comparison adapted from SQLite, which is in the public domain. It is compiled into the UI hook.
- Any other vendored or third-party file that carries its own `LICENSE`, `COPYING`, SPDX identifier, or equivalent notice keeps those terms.
