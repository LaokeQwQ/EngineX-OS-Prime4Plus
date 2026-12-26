/* On which cores enginex-dvsd runs (#506).
 *
 * Every Engine 5.4.0 ties its sound output to core 3: AudioOut, or AudioDuplex on SC LIVE 4, SYSTEM ONE and PRIME 4 G2, whatever number of cores it finds. It
 * takes up to two thirds of that core, and stream-sync, which starts this service, lives there too. With two records on it as well, one of them not
 * recognised, real-time work fills it. Since Linux 6.12 the kernel then takes the core away from every real-time thread, 50 ms in a second (fair_server),
 * for the ordinary tasks that wait. The sound output among them, and the sound has a hole.
 *  - Four cores (32-bit Engine): 0 and 2 have the room. Core 1 has the decoders of all decks, which may run nowhere else.
 *  - Eight (PRIME 4 G2, SYSTEM ONE): the four fast ones, 4 to 7. Engine asks for none of them. Their kernel has cpusets, so the group this service lives in
 *    has to allow them: enginex-background.slice in build-data-bundle.py.
 *  - Any other number: where it was started.
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 */
#ifndef ENGINEX_DVS_CORES_H
#define ENGINEX_DVS_CORES_H

static inline unsigned dvs_cores(long processors) { return processors == 4 ? 0x05u : processors == 8 ? 0xf0u : 0u; }

#endif
