# RMX LPD8 provenance

The current safe subset contains no Mixxx-derived audio DSP and no Engine audio hook.
The files below are retained from PR #437 (`39961a072`) and are attributed to Javi Saenz / JaviLabarumDJ under GPL-3.0-or-later, with the repository's existing exception where applicable.

| File | Version / source | Attribution |
| --- | --- | --- |
| `enginex_rmxd.c` | EngineX PR #437 head `39961a072` | Javi Saenz / JaviLabarumDJ |
| `enginex_rmxd_core.h` | EngineX PR #437 head `39961a072` | Javi Saenz / JaviLabarumDJ |
| `mixxx_ui.h` | EngineX PR #437 head `39961a072`; UI text and layout only | Javi Saenz / JaviLabarumDJ |
| `docs/mods/src/rmx-lpd8/Panel.qml` | EngineX PR #437 head `39961a072`; safe control UI | Javi Saenz / JaviLabarumDJ |
| `docs/mods/src/rmx-lpd8/start.sh` | EngineX PR #437 head `39961a072` | Javi Saenz / JaviLabarumDJ |
| `tools/ui-mod/rmx_shm.h` | EngineX PR #437 head `39961a072`; shared state ABI only | Javi Saenz / JaviLabarumDJ |

The PR's Mixxx-derived synthesis and RMX audio DSP files are intentionally excluded from this branch because their provenance and real-time publication safety were not complete. PCM samples are not published to shared memory; the daemon starts with audio disabled and forces it off after loading configuration.
