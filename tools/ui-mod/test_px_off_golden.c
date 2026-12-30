/* Compile against the integration header and the new header; compare stdout.
 * Include ordering matches the hook and tests >1 ring wrap with changing Rate. */
#include <stdio.h>
#ifndef PX_HEADER
#define PX_HEADER "pioneer_fx.h"
#endif
#include PX_HEADER
#ifndef PX_HEADER_BASELINE
#include "test_fx_memory.h"
#endif
static struct sc_pfx_instance fx;
int main(void) {
    for (int mode = 1; mode <= 5; ++mode) {
#ifdef PX_HEADER_BASELINE
        memset(&fx, 0, sizeof fx);
#else
        fresh_instance(&fx);
#endif
        uint32_t random = 1234567;
        uint64_t hash = UINT64_C(14695981039346656037);
        for (unsigned n = 0; n < 8 * 96000; n += 128) {
            float l[128], r[128];
            for (unsigned i = 0; i < 128; ++i) {
                random = random * 1664525u + 1013904223u;
                l[i] = (float)((int)(random >> 20) - 2048) / 8192.0f;
                r[i] = (float)((int)((n + i) % 4096) - 2048) / 8192.0f;
            }
            sc_pfx_instance_prepare(&fx);
            sc_pfx_process(&fx, l, r, 128, mode, (float)((n / 48000) % 11) / 10.0f, 0.4f, 0.7f);
            for (unsigned i = 0; i < 128; ++i) {
                uint32_t a, b; memcpy(&a, &l[i], 4); memcpy(&b, &r[i], 4);
                hash ^= a; hash *= UINT64_C(1099511628211); hash ^= b; hash *= UINT64_C(1099511628211);
            }
        }
#ifndef PX_HEADER_BASELINE
        /* Refreshed for Color FX / PX club-level soft-clip voicing (Spiral, Pitch Echo, Dub Echo, Space);
         * Slip Roll (mode 3) again when its first round came to be faded in over the track. The gcc < 14 AArch64 row needs a refresh on such a host. */
        /* The x86_64 sanitizer host's baseline ISA has no FMA, even with
         * -ffp-contract=fast. Use the non-contracted reference there too. */
#if defined(__arm__) || defined(GOLDEN_FP_OFF) || (defined(__x86_64__) && !defined(__FMA__))
        static const uint64_t expected[] = {UINT64_C(0x3b23bbae06c9f7e9),UINT64_C(0x1c30e3f936a4e885),UINT64_C(0xdf59650191d70cf4),UINT64_C(0xc66c2842e30f814a),UINT64_C(0x7f3df92b104fc992)};
#elif defined(PX_UBUNTU_GCC_14_2_AARCH64)
# if !defined(__aarch64__) || __GNUC__ != 14 || __GNUC_MINOR__ != 2 || __GNUC_PATCHLEVEL__ != 0
#  error "The Ubuntu reference is for native AArch64 GCC 14.2.0 only"
# endif
        /* Ubuntu 24.04 GCC 14.2.0 contracts Dub Echo differently. Measured on
         * the original upstream header, not on the fork. The CI
         * launcher also requires a byte-for-byte match to that build. */
        static const uint64_t expected[] = {UINT64_C(0x01e9793add78ef9c),UINT64_C(0xa442fe20aa2e5ecb),UINT64_C(0x0e1d62a59cf07289),UINT64_C(0x2bf06b55e34885b2),UINT64_C(0xca87457ed034fb5b)};
#elif defined(__GNUC__) && __GNUC__ < 14
        static const uint64_t expected[] = {UINT64_C(0xc95f7fdf087972c7),UINT64_C(0x15950e3e846bebaf),UINT64_C(0x0e1d62a59cf07289),UINT64_C(0xc69631c12bc70f9a),UINT64_C(0x493828d77ea34974)};
#else
        static const uint64_t expected[] = {UINT64_C(0x01e9793add78ef9c),UINT64_C(0xa442fe20aa2e5ecb),UINT64_C(0x0e1d62a59cf07289),UINT64_C(0xc5fbc58bbf302e3c),UINT64_C(0xca87457ed034fb5b)};
#endif
        if (hash != expected[mode - 1]) {
            fprintf(stderr, "PX OFF mode=%d hash=%016llx expected=%016llx\n", mode,
                    (unsigned long long)hash, (unsigned long long)expected[mode - 1]);
            return 1;
        }
#endif
        printf("PX OFF mode=%d hash=%016llx\n", mode, (unsigned long long)hash);
    }
    return 0;
}
