/* Numbers too small to be normal count as zero ("flush to zero"; feature flush-zero, #506).
 *
 * A filter, an echo or a gain that rings out into silence sinks below 1.2e-38. There a processor has a second, slower way to calculate, and with rounding such a value never
 * reaches zero: it stays, block after block, for as long as the silence lasts. Counted in the official 5.4.0 Engine (PRIME 4 software): none with music, 24,000 to 50,000 such
 * calculations a block on the thread of a deck that has stopped or whose record is held, 60 to 95 % of all it calculates one value at a time.
 *
 * Engine wants them flushed. It tests for it as it starts, and where the test fails it writes "Flush to zero not applied. This may lead to audio dropouts and/or freezes." It fails
 * on every unit: no instruction in the program sets the bit (5.0.4, 5.3.0 and 5.4.0, 32 and 64 bit), and the system starts a program with it clear. So the hook sets it in the
 * thread that starts Engine, before Engine's own test; the kernel gives it to every thread that thread starts, and to theirs.
 *
 * On 32 bit it is for calculations with one value at a time; four at a time (NEON) always flush there. On 64 bit it is for both. Nothing above 1.2e-38 changes (2.2e-308 in
 * double precision): a sound that small is 750 dB below full scale. Numbers are only flushed where something is calculated with them; loading, storing and copying leaves every bit. */
#ifndef ENGINEX_FLUSH_ZERO_H
#define ENGINEX_FLUSH_ZERO_H
#include <stdint.h>

#if defined(__aarch64__)
enum { SC_FZ_BITS = 1 << 24 };
static inline uint32_t sc_fz_read(void) { uint64_t v; __asm__ volatile("mrs %0, fpcr" : "=r"(v)); return (uint32_t)v; }
static inline void sc_fz_write(uint32_t v) { __asm__ volatile("msr fpcr, %0" : : "r"((uint64_t)v)); }
#elif defined(__arm__)
enum { SC_FZ_BITS = 1 << 24 };
static inline uint32_t sc_fz_read(void) { uint32_t v; __asm__ volatile("vmrs %0, fpscr" : "=r"(v)); return v; }
static inline void sc_fz_write(uint32_t v) { __asm__ volatile("vmsr fpscr, %0" : : "r"(v)); }
#elif defined(__x86_64__) /* where the tests run too */
enum { SC_FZ_BITS = 0x8040 }; /* results, and operands */
static inline uint32_t sc_fz_read(void) { return __builtin_ia32_stmxcsr(); }
static inline void sc_fz_write(uint32_t v) { __builtin_ia32_ldmxcsr(v); }
#else
enum { SC_FZ_BITS = 0 };
static inline uint32_t sc_fz_read(void) { return 0; }
static inline void sc_fz_write(uint32_t v) { (void)v; }
#endif

/* This thread flushes from now on. It is written only where it is off; 1: it was. */
static inline int sc_flush_zero(void) {
    const uint32_t v = sc_fz_read();
    if ((v & SC_FZ_BITS) == SC_FZ_BITS) return 0;
    sc_fz_write(v | SC_FZ_BITS);
    return 1;
}
#endif
