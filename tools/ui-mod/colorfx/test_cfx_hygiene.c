/* The module must not allocate, lock, wait, do I/O or call libm. Poisoning the names makes any use a compile error in
 * cfx_all.h and every effect header; the test also links without -lm (see run_tests.sh), so a compiler-generated libm call
 * fails the link. Own replacements live in cfx_prim.h (cfx_sqrtf, cfx_exp2f, cfx_sin_turns, ...). */
#include <stddef.h>
#include <stdint.h>
#include <string.h>
#pragma GCC poison malloc calloc realloc free alloca posix_memalign aligned_alloc strdup
#pragma GCC poison printf fprintf sprintf snprintf vsnprintf puts fputs fwrite fread fopen fclose fflush perror
#pragma GCC poison pthread_mutex_lock pthread_mutex_trylock pthread_cond_wait pthread_create sem_wait sleep usleep nanosleep poll select
#pragma GCC poison sqrtf sinf cosf tanf expf exp2f logf log2f powf floorf ceilf roundf truncf fabsf fmodf tanhf atan2f atanf hypotf
#pragma GCC poison sqrt sin cos tan exp exp2 log log2 pow floor ceil round fabs fmod tanh atan2 atan hypot
#include "cfx_all.h"

int main(void) {
    static union cfx_any slot;
    for (int e = 0; e < CFX_EFFECT_COUNT; ++e) {
        struct cfx_processor *p = cfx_create(e, &slot, sizeof slot);
        if (!p || cfx_prepare(p, 48000u, 512u, 2u) != 0) return 1;
        float l[64] = {0}, r[64] = {0};
        float *io[2] = {l, r};
        cfx_process(p, (const float *const *)io, io, 64u);
    }
    return 0;
}
