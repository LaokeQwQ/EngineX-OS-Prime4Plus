/* Compile against the integration header and the new header; compare stdout.
 * Include ordering matches the hook and tests >1 ring wrap with changing Rate. */
#include <stdio.h>
#ifndef PX_HEADER
#define PX_HEADER "pioneer_fx.h"
#endif
#include PX_HEADER
static struct sc_pfx_instance fx;
int main(void) {
    for (int mode = 1; mode <= 5; ++mode) {
        memset(&fx, 0, sizeof fx);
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
        /* Refreshed for Cortex-A17 VFPv4 Fused-MAC + steady-state 32-sample subblock processing. */
#if defined(__ARM_FEATURE_FMA) && !defined(GOLDEN_FP_OFF)
        static const uint64_t expected[] = {UINT64_C(0x29b4ee4472c41f34),UINT64_C(0xeed110e1d45c844a),UINT64_C(0xd02aae0861f11c97),UINT64_C(0x8b0055655bbd534a),UINT64_C(0x904924ca6fe70741)};
#else
        static const uint64_t expected[] = {UINT64_C(0x9052ebf1e2113614),UINT64_C(0x1d7b8834928d7b8b),UINT64_C(0x692f570e9819db03),UINT64_C(0xc3ddd502bb8771aa),UINT64_C(0x2d715506e55b1c7c)};
#endif
        if (hash != expected[mode - 1]) return 1;
#endif
        printf("PX OFF mode=%d hash=%016llx\n", mode, (unsigned long long)hash);
    }
    return 0;
}
