# Third-party attribution: xwax / Mixxx timecoder

The files in this directory are vendored from Mixxx's `lib/xwax` (originally
from Mark Hills' `xwax`, https://xwax.org/, with Mixxx's Kalman pitch
estimator, Traktor MK2 110-bit decoder, Pioneer Rekordbox vinyl, and
Algoriddim definitions, https://github.com/mixxxdj/mixxx/tree/main/lib/xwax).

- **Upstream copyright**: Copyright (C) 2021 Mark Hills <mark@xwax.org> and Mixxx contributors
- **Licence**: GNU General Public License, version 3 (GPL-3.0), compatible with EngineX OS (GPL-3.0-or-later)

## Upstream revision provenance

The table below was reconstructed by SHA-1 Git blob matching against a
`--filter=blob:none --no-checkout` clone of Mixxx. Exact rows identify the
historical path, earliest and latest matching commit, and release tags returned
by `git tag --contains`; when no release tag contains the commit, `git describe`
is recorded instead. Derived rows identify the closest upstream blob and the
local modification summary.

| Vendored file | Local blob | Upstream path | Provenance |
| --- | --- | --- | --- |
| `complex.h` | `841c0e61b8bf443e38dbaf18b6f39a2c19ef8d85` | `lib/xwax/complex.h` | exact: `lib/xwax/complex.h`, earliest `267efb92a9af618d521f537ceff4ed8aeb6c0582` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2598-g267efb92a9` |
| `debug.h` | `9d1022e163a54593acecf4da9a7237b1fb510353` | `lib/xwax/debug.h` | exact: `lib/xwax/debug.h`, earliest `e85ee336301a62dbde179f78b2e284c3e3418fe2` (2022-01-03), latest `bbebce740809e3e1cb1911653db1c05cb29225c8` (2025-02-12); 2.4-beta, 2.4.0, 2.4.1, 2.4.2 … |
| `filters.c` | `bc9ad03ca3683eb817894135659a61e8b6dc42a6` | `lib/xwax/filters.c` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 6; local modifications: portable M_PI and M_SQRT1_2 fallback definitions, saturation of the rumble filter and the difference near full scale |
| `filters.h` | `94f8546a2735e0fbcdff715f8448e709569d753f` | `lib/xwax/filters.h` | exact: `lib/xwax/filters.h`, earliest `be93a35f21dde2dcc6fee3e3359a317578a8e3ba` (2026-10-24), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-3786-gbe93a35f21` |
| `fmatrix.c` | `3ca2f8806d342169ea7861a3fa8259b07cba1db9` | `lib/xwax/fmatrix.c` | exact: `lib/xwax/fmatrix.c`, earliest `897ee289d80257d1edb78cd88d97beeda94d67a2` (2026-11-10), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-3815-g897ee289d8` |
| `fmatrix.h` | `3eb8d881740c65176cc649d8e9e607f9fddfb050` | `lib/xwax/fmatrix.h` | exact: `lib/xwax/fmatrix.h`, earliest `56b75fe5f388f5ebdf04d1b874ef0647056fd628` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2608-g56b75fe5f3` |
| `lut.c` | `ce7345f466fcffc072c80165b539c93db654bf6e` | `lib/xwax/lut.c` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 16; local modifications: OOM/NULL cleanup and Linux munlock of LUT allocations |
| `lut.h` | `da98f56b2754448371452d4662d9f811c8c9fd77` | `lib/xwax/lut.h` | exact: `lib/xwax/lut.h`, earliest `31c7174a7967d774d4db4bff38f22a14f324c9c6` (2025-08-08), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-523-g31c7174a79` |
| `lut_mk2.c` | `fd37433aea2cb65b57ea4c530d142a4c1cdbdab6` | `lib/xwax/lut_mk2.c` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 30; local modifications: OOM/NULL cleanup and Linux munlock of MK2 LUT allocations |
| `lut_mk2.h` | `3785eb4a8889b15fd357726904cff672856acedc` | `lib/xwax/lut_mk2.h` | exact: `lib/xwax/lut_mk2.h`, earliest `9246de9a5694080bff99568b473265c16a050e17` (2026-02-24), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-1763-g9246de9a56` |
| `pitch.h` | `cb84f0fcd49a25400697f25759bd443ad320df24` | `lib/xwax/pitch.h` | exact: `lib/xwax/pitch.h`, earliest `c3648bf957cb7b8005d1c564a02f6b97a969e9e6` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2603-gc3648bf957` |
| `pitch_kalman.c` | `7d15be0396ae5d6d6a098093dcc9804f7f021bb6` | `lib/xwax/pitch_kalman.c` | exact: `lib/xwax/pitch_kalman.c`, earliest `229d37c08fd95d9b229b1e2ec58f6776027fa392` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2604-g229d37c08f` |
| `pitch_kalman.h` | `267f6a06d51a3a16647f97ca8f758c5151efc93d` | `lib/xwax/pitch_kalman.h` | exact: `lib/xwax/pitch_kalman.h`, earliest `229d37c08fd95d9b229b1e2ec58f6776027fa392` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2604-g229d37c08f` |
| `ringbuffer.c` | `eb39ef29ef10b8c53c7b1dbe544f010351eb66ea` | `lib/xwax/ringbuffer.c` | exact: `lib/xwax/ringbuffer.c`, earliest `1bab6f1afa0b6d2b9107839d0f73cb8829234bf5` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2616-g1bab6f1afa` |
| `ringbuffer.h` | `0499b43bb03430bc8cabfe2b511d789edd74eb5a` | `lib/xwax/ringbuffer.h` | exact: `lib/xwax/ringbuffer.h`, earliest `c37b5529be42c1353c61831a6611e23ed6e4b0ad` (2026-02-13), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-1533-gc37b5529be` |
| `timecoder.c` | `e4270f8626d2b4509e7cce37d71467aacd0f9ae0` | `lib/xwax/timecoder.c` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 90; local modifications: Pioneer/VirtualDJ CD definitions, Algoriddim threshold, NULL LUT path, definition enumeration/freeing, signed-shift and log10(0) guards, zero-crossing distance in 64 bits |
| `timecoder.h` | `17b44334efe60e947d490433814015fb97ced238` | `lib/xwax/timecoder.h` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 9; local modifications: DVS flag constants plus definition enumeration and lookup-free APIs |
| `timecoder_mk2.c` | `4bde97f62b411a2188290f2bb605e9be4ff3ac44` | `lib/xwax/timecoder_mk2.c` | derived from `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09, describe `2.6-beta-4406-g2b84d11de7`, no release tag contains it); closest diff units 24; local modifications: quoted includes, non-inline linkage, size_t cast, fclose cleanup, ignored-parameter casts, and signed-difference saturation |
| `timecoder_mk2.h` | `5a2f99293dac7ad2a237afd3a25a4f92acb76c70` | `lib/xwax/timecoder_mk2.h` | exact: `lib/xwax/timecoder_mk2.h`, earliest `0d05a016286534621362ddc709b5b9dc05c97f71` (2026-06-01), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-2600-g0d05a01628` |
| `types.h` | `3fe87e1cd81ba21b734fdadc505f45bdaae5a1e3` | `lib/xwax/types.h` | exact: `lib/xwax/types.h`, earliest `3d542dcb1691501b34e90ad53d60b3aee12f88e8` (2025-08-08), latest `2b84d11de7cf77d4090e913b42bfa81d591fd661` (2026-12-09); no release tag contains it; describe `2.6-beta-521-g3d542dcb16` |

## EngineX OS modifications

1. `timecoder.c`:
   - Added `pioneer_cd` (`seed=0x08d02`, `taps=0x2e89a`, `length=1020000`, `safe=1015000`) verified against Pioneer DJ's official `rekordbox_Control_Signal.wav`.
   - Added `virtualdj_cd` (`seed=0x39017`, `taps=0x3fffe`, `length=1048575`, `safe=1045000`) verified against Atomix VirtualDJ's official `timecode_vdj8cd.flac`.
   - Set `.threshold = (128 << 16)` on `algoriddim_a` / `algoriddim_b` for parity with the other 1000 Hz profiles.
   - Allowed `lut_dir_path == NULL` in `timecoder_find_definition()` to build Traktor MK2 LUTs in memory.
   - Added `timecoder_definition_count()`, `timecoder_definition_at()`, and `timecoder_free_definition_lookup()`, and fixed `timecoder_free_lookup()` to clear `def->lookup = false`.
   - Fixed undefined left-shift on negative `int16_t` samples in `timecoder_submit()` and `log10(0)` guard on digital silence.
2. `lut.c` and `lut_mk2.c`:
   - Free partial allocations on OOM and NULL pointers in `lut_clear*()`.
   - Call `munlock()` on LUT allocations under `#ifdef __linux__` so LUT memory is not pinned when loaded inside an `mlockall()` audio host.
3. `timecoder_mk2.c`:
   - Quoted local includes (`"debug.h"`, `"lut_mk2.h"`), removed non-static `inline` on `fwd_mk2`/`rev_mk2` for `-O0` linkage, and fixed `fclose(fp)` leak on `lut_load_mk2()` success path.
4. `timecoder.c` and `filters.c`:
   - A signal near full scale no longer overflows: the distance to the running zero is taken in 64 bits, the rumble filter's output and the difference of two samples saturate. Below full scale every result is the same as before.
