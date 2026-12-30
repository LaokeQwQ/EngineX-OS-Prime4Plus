/* #237: the hook's own audio-thread functions call nothing that allocates, locks, waits or
 * does I/O, and each block stays inside its real-time duration with everything switched on:
 * the four-deck pad, auto gain, the limiter, PHONO RIAA, the live tap, a Bluetooth speaker,
 * and the DSP guards and event hooks around them
 * (armhf also: an FX unit playing the selector's Jet Flanger, #195, and a channel filter knob
 * playing a Color FX style, switching styles and coming back to centre).
 *
 * test_rt_budget.c bans those calls in the DSP headers at build time. engine_ui_hook.c uses
 * them outside the audio path, so here the linker wraps them and a wrapper reached while an
 * audio function runs fails the test. What this does not see: calls made inside libc, and
 * the file calls the hook interposes itself (open, stat, access); their first use is caught
 * through dlsym. clock_gettime is allowed: one read a master block measures its rate.
 *
 *   W=-Wl,--wrap=malloc,--wrap=calloc,--wrap=realloc,--wrap=free,--wrap=pthread_mutex_lock
 *   W=$W,--wrap=pthread_cond_wait,--wrap=read,--wrap=write,--wrap=close,--wrap=usleep
 *   W=$W,--wrap=nanosleep,--wrap=poll,--wrap=fwrite,--wrap=fputs,--wrap=puts,--wrap=fprintf
 *   W=$W,--wrap=vfprintf,--wrap=printf,--wrap=fopen,--wrap=readlink,--wrap=dlsym
 *   W=$W,--wrap=memset,--wrap=memcpy,--wrap=memmove,--wrap=sched_yield,--wrap=clock_nanosleep
 *   W=$W,--wrap=sem_wait,--wrap=pthread_cond_timedwait,--wrap=pthread_spin_lock
 *   gcc -std=gnu11 -O2 -U_FORTIFY_SOURCE tools/ui-mod/test_rt_callback.c $W -ldl -lpthread -lm -o rt-callback
 *   ./rt-callback && ./rt-callback selftest
 * Also armhf: arm-linux-gnueabihf-gcc -mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard.
 * "selftest" sleeps inside an audio block on purpose and passes only when the guard saw it.
 * Host-side like test_rt_budget.c: the budget is the block's duration at 96 kHz, on the
 * build host's CPU, and a block's time is the least it took in three identical passes (a
 * shared host preempts a block now and then; a wait in the code costs every pass). The
 * least only filters the host out: a banned call fails the test however quick it is.
 * No Engine, rootfs or device is needed.
 * armhf also runs the selector's control hooks (Mix, Parameter, Type change/switch, Enable, Turn
 * on/off) while another thread's Flanger block holds the selector gate, on a SCHED_FIFO thread
 * (Engine runs them on its SCHED_RR 49 render threads; #502 round 9): no banned call, no wait,
 * and the next block applies what they left before it renders.
 * And a sound that rings out into silence calculates with no number too small to be normal (#506, flush_zero.h). */
#define _GNU_SOURCE
#include <sys/syscall.h>
#include <unistd.h>
static void seen(const char *name);
#define syscall(...) (seen("syscall"), (syscall)(__VA_ARGS__))
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include "test_alsa_playback.h"
#include "test_fx_memory.h"
#include <assert.h>
#include <math.h>
#include <poll.h>
#include <semaphore.h>

static __thread int in_audio; /* an audio function of the hook is on the stack */
static unsigned banned;
static const char *banned_name = "";
static size_t rt_copy_bytes;
static size_t rt_copy_max;
static void seen(const char *name) {
    if (in_audio) { banned++; banned_name = name; }
}

#define WRAP(ret, name, params, args) \
    ret __real_##name params;         \
    ret __wrap_##name params { seen(#name); return __real_##name args; }
WRAP(void *, malloc, (size_t n), (n))
WRAP(void *, calloc, (size_t n, size_t m), (n, m))
WRAP(void *, realloc, (void *p, size_t n), (p, n))
WRAP(void, free, (void *p), (p))
WRAP(int, pthread_mutex_lock, (pthread_mutex_t *m), (m))
WRAP(int, pthread_cond_wait, (pthread_cond_t *c, pthread_mutex_t *m), (c, m))
WRAP(ssize_t, read, (int fd, void *b, size_t n), (fd, b, n))
WRAP(ssize_t, write, (int fd, const void *b, size_t n), (fd, b, n))
WRAP(int, close, (int fd), (fd))
WRAP(int, usleep, (useconds_t u), (u))
WRAP(int, nanosleep, (const struct timespec *a, struct timespec *b), (a, b))
WRAP(int, poll, (struct pollfd *f, nfds_t n, int t), (f, n, t))
WRAP(size_t, fwrite, (const void *p, size_t s, size_t n, FILE *f), (p, s, n, f))
WRAP(int, fputs, (const char *s, FILE *f), (s, f))
WRAP(int, puts, (const char *s), (s))
WRAP(int, vfprintf, (FILE *f, const char *fmt, va_list ap), (f, fmt, ap))
WRAP(FILE *, fopen, (const char *p, const char *m), (p, m))
WRAP(ssize_t, readlink, (const char *p, char *b, size_t n), (p, b, n))
WRAP(void *, dlsym, (void *h, const char *n), (h, n))
WRAP(int, sched_yield, (void), ())
WRAP(int, clock_nanosleep, (clockid_t c, int f, const struct timespec *a, struct timespec *b), (c, f, a, b))
WRAP(int, sem_wait, (sem_t *s), (s))
WRAP(int, pthread_cond_timedwait, (pthread_cond_t *c, pthread_mutex_t *m, const struct timespec *t), (c, m, t))
WRAP(int, pthread_spin_lock, (pthread_spinlock_t *l), (l))
void *__real_memset(void *, int, size_t);
void *__real_memcpy(void *, const void *, size_t);
void *__real_memmove(void *, const void *, size_t);
/* Ignore scalar bit-casts in cfx_prim.h. The bound is for bulk state clears and copies. */
void *__wrap_memset(void *p, int c, size_t n) { if (in_audio && n >= 64u) { rt_copy_bytes += n; if (n > rt_copy_max) rt_copy_max = n; if (rt_copy_bytes > 65536u) seen("memset>64k"); } return __real_memset(p, c, n); }
void *__wrap_memcpy(void *d, const void *s, size_t n) { if (in_audio && n >= 64u) { rt_copy_bytes += n; if (n > rt_copy_max) rt_copy_max = n; if (rt_copy_bytes > 65536u) seen("memcpy>64k"); } return __real_memcpy(d, s, n); }
void *__wrap_memmove(void *d, const void *s, size_t n) { if (in_audio && n >= 64u) { rt_copy_bytes += n; if (n > rt_copy_max) rt_copy_max = n; if (rt_copy_bytes > 65536u) seen("memmove>64k"); } return __real_memmove(d, s, n); }
int __wrap_fprintf(FILE *f, const char *fmt, ...) {
    seen("fprintf");
    va_list ap;
    va_start(ap, fmt);
    int rc = __real_vfprintf(f, fmt, ap);
    va_end(ap);
    return rc;
}
int __wrap_printf(const char *fmt, ...) {
    seen("printf");
    va_list ap;
    va_start(ap, fmt);
    int rc = __real_vfprintf(stdout, fmt, ap);
    va_end(ap);
    return rc;
}

enum { MAX_FRAMES = 1024, WAVE = 1024 };
static float wave[WAVE], buffers[8][MAX_FRAMES];
static float *out[8], *pair[2] = {buffers[0], buffers[1]};
static unsigned char sender_self[128], owner[0x400], handler[64], event[64];
static uintptr_t rt_dual_filter[400 / sizeof(uintptr_t)];

static void rt_filter_target(void *smoother, float target) {
    unsigned char *df = (unsigned char *)smoother - filter_endstop_layout.out_smoother;
    memcpy(df + filter_endstop_layout.out_target, &target, sizeof target);
}
static unsigned long long clock_ns = 1;
static unsigned phase;
/* The qemu-arm CI lane checks the same paths and forbidden calls. Its guest
 * clock includes the emulator and JIT, so only wall-clock limits require a
 * native runner. Never infer emulation from the target architecture alone. */
#if defined(__arm__) && defined(ENGINEX_RT_EMULATED) && ENGINEX_RT_EMULATED
enum { RT_NATIVE_TIMING = 0 };
#else
enum { RT_NATIVE_TIMING = 1 };
#endif
static int trip; /* selftest: make one banned call inside an audio block */
/* BH-O55-6: a ChannelDJFx whose effects the FX event hooks can name (their mapping walks them). */
static _Alignas(16) unsigned char fx_channel[0x400], fx_lane[0x40], fx_effect[3][0x400], fx_handler[64], fx_event[64];
static struct { void *vtable; void **begin, **end; } fx_collection;
static void *fx_list[3];
static void fx_channel_init(void) {
    static const char *const names[3] = {"Phaser", "Flanger", "Echo"};
    for (int i = 0; i < 3; i++) {
        const struct fx_name name = {names[i], strlen(names[i])};
        memcpy(fx_effect[i] + FX_EFFECT_NAME, &name, sizeof name);
        fx_list[i] = fx_effect[i];
    }
    fx_collection.begin = fx_list;
    fx_collection.end = fx_list + 3;
    const void *p = &fx_collection;
    memcpy(fx_lane + FX_LANE_EFFECTS, &p, sizeof p);
    p = fx_lane;
    memcpy(fx_channel + FX_LANE, &p, sizeof p);
    const struct fx_name selected = {"Echo", 4}, next = {"Flanger", 7};
    memcpy(fx_channel + FX_CUR_NAME, &selected, sizeof selected);
    memcpy(fx_event + FX_EVENT_NAME, &next, sizeof next);
    p = fx_channel;
    memcpy(fx_handler + (sizeof(void *) == 8 ? 24 : 0x0c), &p, sizeof p);
}
#if !defined(__aarch64__)
static int px_owner, px_effect; /* #195: an FX unit whose selector plays the Jet Flanger */
static int px_effect2;          /* #502: the carrier of `owner`, the event hooks' bound object */
#endif
static struct { char head[sizeof(void *) == 8 ? 0x60 : 0x38]; void *node, *spare; } cfx_control; /* a SweepFxControl and its two nodes */
static char cfx_nodes[2];
static float cfx_peak;
static unsigned char ls_rt_sas[0x400];
static uint32_t ls_rt_pb[16];
enum { LS_RT_MAX_FRAMES = 2048, LS_RT_STRIDE = (40 + 2 * 2 * 4 * LS_RT_MAX_FRAMES + 7) & ~7 };
static unsigned char ls_rt_shm_bytes[64 + 4 * LS_RT_STRIDE] __attribute__((aligned(8)));
static int fake_ls_stem_read(void *self, float *const *ch, uint32_t nc, int64_t start, uint32_t frames) {
    (void)self; (void)start;
    for (uint32_t c = 0; c < nc && c < 2; c++)
        for (uint32_t i = 0; i < frames; i++)
            ch[c][i] = 0.4f * wave[(phase + i * (c + 3)) & (WAVE - 1)];
    return 1;
}
/* The Sweep FX button the control has active: its std::string at +0x20/+0x24 (armhf) or +0x40/+0x48 (aarch64). */
static void cfx_control_type(const char *name) {
    size_t at = sizeof(void *) == 8 ? 0x40 : 0x20, len = name ? strlen(name) : 0;
    memcpy(cfx_control.head + at, &name, sizeof name);
    if (sizeof(void *) == 8) memcpy(cfx_control.head + at + 8, &len, sizeof len);
    else { uint32_t n = (uint32_t)len; memcpy(cfx_control.head + at + 4, &n, sizeof n); }
}
static void fake_cfx_value(void *c, float v) { (void)c; (void)v; }
static void fake_cfx_process(void *node, int ins, float **in, int outs, float **o, int frames, void *a, void *b) {
    (void)node; (void)ins; (void)in; (void)outs; (void)o; (void)frames; (void)a; (void)b;
}

static unsigned event_calls;
static int rt_alsa_pcm;
static int rt_capture_handle;
static int rt_capture_enabled;
static struct alsa_pcm_info rt_capture_info;
static int32_t rt_phono_pcm[MAX_FRAMES * 4];
static int32_t rt_capture_pcm[MAX_FRAMES * 8];
static int32_t rt_dvs_pcm[MAX_FRAMES * 8];
static unsigned rt_dvs_blocks;
static long rt_alsa_writei_ok(void *p, const void *b, unsigned long n) { (void)p; (void)b; return (long)n; }
static long rt_alsa_writei_epipe(void *p, const void *b, unsigned long n) { (void)p; (void)b; (void)n; return -EPIPE; }
static int rt_alsa_state(void *p) { (void)p; return 3; }
static unsigned long long fake_clock(void) { return clock_ns; }
static void fake_sender(void *self, const float *const *in, int frames) { (void)self; (void)in; (void)frames; }
static void fake_event(void *h, const void *e) { (void)h; (void)e; event_calls++; }
static void fake_process(void *self, float *const *in, float *const *o, uint32_t frames) {
    (void)self; (void)in; (void)o; (void)frames;
}

/* JogWheelScratchControl of each deck, held by its record: hook_scratch_fill runs in the audio callback. */
static int32_t rt_dvs_tone[48][2];
static unsigned rt_dvs_at;
static unsigned char rt_control[4][0x4200] __attribute__((aligned(16))), rt_owner[4][0x100] __attribute__((aligned(16))),
    rt_deck[4][0x100] __attribute__((aligned(16)));
static void rt_scratch_stock(void *self, uint32_t frames) { (void)self; (void)frames; }
/* Key Lock on a deck that a record drives (dvs_run.h): Engine's player with its time stretcher, and the three handlers. */
static unsigned char rt_player[4][0x1000] __attribute__((aligned(16))), rt_plays[4][2][0x100] __attribute__((aligned(16)));
static unsigned rt_keys_held, rt_keys_told;
static void rt_ts_start(void *ts, const void *event) { (void)event; ((unsigned char *)ts)[DVS_TS_HELD] = 1; }
static void rt_ts_stop(void *ts, const void *event) { (void)event; ((unsigned char *)ts)[DVS_TS_HELD] = 0; rt_keys_held++; }
static void rt_ts_nudge(void *ts, const void *event) { (void)ts; rt_keys_told += ((const double *)event)[DVS_EV_RATIO] > 0.9; }
/* And the reader of its sound (dvs_read.h): two blocks for eight channels, a place that is counted anew at every new speed, as in Engine. */
static struct rt_dvs_reader { _Alignas(16) char is[512], sound[2][256]; double at; } rt_dvs_readers[4];
static float rt_dvs_sound[1024];
static const void *rt_dvs_chain[4][2][8];
static unsigned rt_dvs_read, rt_dvs_not;
#define RT_DVS(r, off, type) (*(type *)(void *)((char *)(r) + (off)))
static double rt_whole(double x) { return (double)(int64_t)x; }
static void rt_dvs_one(double at, void *reader, int channels, float *out) {
    char *now = RT_DVS(reader, READER_NOW, char *), *other = RT_DVS(reader, READER_OTHER, char *);
    const double last = RT_DVS(reader, READER_LAST, double) = at * RT_DVS(reader, READER_STRETCH, double), end = rt_whole(RT_DVS(now, SOUND_LABEL, double)) + 1024;
    if (last + 1 >= end) {
        RT_DVS(reader, READER_NOW, char *) = other;
        RT_DVS(reader, READER_OTHER, char *) = now;
    } else if (last + 100 >= end) RT_DVS(other, SOUND_LABEL, double) = end; /* it is there a little before it is needed */
    for (int c = 0; c < channels; c++) out[c] = 9.0f;
}
static int rt_dvs_tempo(double speed, void *reader) {
    if ((struct rt_dvs_reader *)reader < rt_dvs_readers || (struct rt_dvs_reader *)reader >= rt_dvs_readers + 4) return 0;
    const double last = RT_DVS(reader, READER_LAST, double), to = last / speed / RT_DVS(reader, READER_STRETCH, double);
    RT_DVS(reader, READER_STRETCH, double) = RT_DVS(reader, READER_STRETCH + 8, double) = 1 / speed;
    RT_DVS(reader, READER_LAST, double) = to;
    for (unsigned b = 0; b < 2; b++) {
        char *sound = RT_DVS(reader, b ? READER_OTHER : READER_NOW, char *);
        RT_DVS(sound, SOUND_LABEL, double) = rt_whole(RT_DVS(sound, SOUND_LABEL, double) + to - last) + to - rt_whole(to);
    }
    return 1;
}
static void rt_dvs_init(void) {
    keylock_read = rt_dvs_one;
    dvs_reader_class = (uintptr_t)rt_dvs_chain;
    for (unsigned i = 0; i < 1024; i++) rt_dvs_sound[i] = 0.25f;
    for (unsigned d = 0; d < 4; d++) {
        struct rt_dvs_reader *r = &rt_dvs_readers[d];
        RT_DVS(r, 0, uintptr_t) = dvs_reader_class;
        RT_DVS(r, READER_NOW, char *) = r->sound[0];
        RT_DVS(r, READER_OTHER, char *) = r->sound[1];
        RT_DVS(r, READER_STRETCH, double) = 1;
        RT_DVS(r, READER_LAST, double) = r->at = 1e5;
        for (unsigned b = 0; b < 2; b++) {
            RT_DVS(r->sound[b], SOUND_LABEL, double) = 1e5 - 1024.0 * b;
            RT_DVS(r->sound[b], SOUND_COUNT, int) = 1024;
            for (unsigned c = 0; c < 8; c++) RT_DVS(r->sound[b], SOUND_DATA + 3 * sizeof(void *) * c, const float *) = rt_dvs_sound;
        }
        rt_dvs_chain[d][0][4] = rt_dvs_chain[d][1];
        rt_dvs_chain[d][1][1] = r;
        RT_DVS(rt_player[d] + DVS_IN_TS, DVS_TS_STRETCHER, const void *) = rt_dvs_chain[d][0];
    }
}
static void rt_dvs_deck(unsigned d, int frames, int channels) { /* its Stems, and a record that swings: Engine is told another speed for every block */
    struct rt_dvs_reader *r = &rt_dvs_readers[d];
    const double speed = 1.0 + 0.0004 * (rt_dvs_read / 256 % 16);
    float out[8];
    for (int i = 0; i < frames; i++, rt_dvs_read++) {
        r->at += speed;
        hook_keylock_tempo(speed, r);
        hook_keylock_read(r->at, r, channels, out);
        if (out[0] == 9.0f) rt_dvs_not++;
        else if (!(fabsf(out[0] - 0.25f) < 1e-3f && fabsf(out[channels - 1] - 0.25f) < 1e-3f)) rt_dvs_not += 1000000;
    }
}
static void rt_control_event(void *deck, const void *event) { (void)deck; (void)event; }
/* And its second position for SLIP and loop rolls (dvs_slip.h): told the record's speed in every block, and the rest once. */
static _Alignas(16) unsigned char rt_slip_part[4][512];
static const void *rt_slip_table[24];
static unsigned rt_slip_speeds, rt_slip_others;
static void rt_slip_speed(void *sl, const void *e) { (void)sl; if (((const double *)e)[DVS_EV_RATIO] > 0.5) rt_slip_speeds++; }
static void rt_slip_plays(void *sl, const void *e) { ((unsigned char *)sl)[DVS_SL_PLAYS] = *(const unsigned char *)e; rt_slip_others++; }
static void rt_slip_scratch(void *sl, const void *e) { ((unsigned char *)sl)[DVS_SL_SCRATCH] = *(const unsigned char *)e; rt_slip_others++; }
static void rt_slip_switch(void *sl, const void *e) { (void)sl; (void)e; rt_slip_others++; }
static void rt_slip_init(void) {
    rt_slip_table[SLIP_SPEED] = (const void *)(uintptr_t)rt_slip_speed; rt_slip_table[SLIP_PLAYS] = (const void *)(uintptr_t)rt_slip_plays;
    rt_slip_table[SLIP_SCRATCH] = (const void *)(uintptr_t)rt_slip_scratch; rt_slip_table[SLIP_SWITCH] = (const void *)(uintptr_t)rt_slip_switch;
    dvs_slip_class = (uintptr_t)rt_slip_table;
    for (unsigned d = 0; d < 4; d++) {
        *(const void **)(void *)rt_slip_part[d] = rt_slip_table;
        *(double *)(void *)(rt_slip_part[d] + DVS_SL_BPM) = *(double *)(void *)(rt_slip_part[d] + DVS_SL_NUDGE) = 1.0;
        *(void **)(void *)(rt_player[d] + DVS_IN_SLIP) = rt_slip_part[d];
    }
}
static void rt_scratch_decks(int frames) {
    for (uint32_t d = 0u; d < 4u; d++) {
        *(unsigned char **)(void *)(rt_control[d] + DVS_SC_OWNER) = rt_owner[d];
        *(unsigned char **)(void *)(rt_owner[d] + DVS_SC_DECK) = rt_deck[d];
        *(uint32_t *)(void *)(rt_deck[d] + DVS_SC_INDEX) = d;
        *(float *)(void *)(rt_control[d] + DVS_SC_RATE) = 48000.0f;
        *(int *)(void *)(rt_control[d] + DVS_SC_MODE) = DVS_SCRATCH_HELD;
        unsigned char *ts = rt_player[d] + DVS_IN_TS;
        *(unsigned char **)(void *)(rt_owner[d] + DVS_OW_DECK) = rt_plays[d][0];
        *(unsigned char **)(void *)(rt_plays[d][0] + DVS_DE_PLAYS) = rt_plays[d][1];
        *(unsigned char **)(void *)(rt_plays[d][1] + DVS_DE_PLAYER) = rt_player[d];
        *(double *)(void *)(ts + DVS_TS_TEMPO) = *(double *)(void *)(ts + DVS_TS_TRIM) = 1.0;
        if (!dvs_ts_stop || !(dvs_keys & (1u << d))) ts[DVS_TS_HELD] = 1;
        ts[DVS_TS_LOCK] = 1;
        dvs_ts_start = rt_ts_start; dvs_ts_nudge = rt_ts_nudge; dvs_ts_stop = rt_ts_stop;
        dvs_ring.carrier[d] = 1000;
        hook_scratch_fill(rt_control[d], (uint32_t)frames);
        if (dvs_keys >> d & 1u) rt_dvs_deck(d, frames, 8);
    }
}

/* The synced decks' beat clock (sync_phase.h): two decks ask for a reset, the clock is told both, one of them waits for the next step. */
static _Alignas(16) char rt_sync_deck[2][256], rt_sync_stack[2][1024], rt_sync_source[2][256], rt_sync_clock[160], rt_sync_record[64];
static void rt_sync_step(void *clock, void *record) { (void)record; ((char *)clock)[sp_at.clock_waits] = 0; }
static void rt_sync_told(void *clock, const double *beats) { memcpy((char *)clock + sp_at.clock_place, beats, sizeof *beats); ((char *)clock)[sp_at.clock_waits] = 1; }
static void rt_sync_phase(int frames) {
    static double beat = 100;
    const double tempo = 128, rate = 48000, length = frames;
    const char *record = rt_sync_record;
    memcpy(rt_sync_clock + sp_at.clock_record, &record, sizeof record);
    memcpy(rt_sync_record + sp_at.record_tempo, &tempo, 8);
    memcpy(rt_sync_clock + sp_at.clock_rate, &rate, 8);
    memcpy(rt_sync_clock + sp_at.clock_frames, &length, 8);
    sync_step_original = rt_sync_step; sync_reset_original = rt_sync_told; sync_ask_original = sync_ask_own_original = rt_control_event;
    hook_sync_step(rt_sync_clock, NULL);
    for (int d = 0; d < 2; d++) {
        const char *stack = rt_sync_stack[d], *source = rt_sync_source[d];
        memcpy(rt_sync_deck[d] + sp_at.deck_stack, &stack, sizeof stack);
        memcpy(rt_sync_deck[d] + sp_at.deck_source, &source, sizeof source);
        const double named = beat + d * 31;
        memcpy(rt_sync_source[d] + sp_at.source_place, &named, 8);
        memcpy(rt_sync_stack[d] + sp_at.stack_beats, &named, 8);
        if (d) hook_sync_ask_own(rt_sync_deck[d], NULL); else hook_sync_ask(rt_sync_deck[d], NULL);
        hook_sync_reset(rt_sync_clock, (const double *)(const void *)(rt_sync_source[d] + sp_at.source_place));
    }
    beat += tempo * length / (rate * 60);
}

/* PRIME 4 / PRIME 4+ (mixer_inputs.h): a captured block through the hook's snd_pcm_readi and Engine's through its snd_pcm_writei, in every state of the
 * hardware's change to CH3 + CH4 and back, and with a device that takes a block in two parts. */
static int rt_mi_out, rt_mi_in;
static int32_t rt_mi_play[MAX_FRAMES * MI_CH], rt_mi_take[MAX_FRAMES * MI_CH];
static long rt_mi_readi(void *p, void *b, unsigned long n) { (void)p; (void)b; return (long)n; } /* rt_mi_take, filled before the block */
static unsigned rt_mi_parts;
static long rt_mi_writei(void *p, const void *b, unsigned long n) { (void)p; (void)b; return rt_mi_parts++ & 1u && n > 1u ? (long)(n / 2u) : (long)n; }
static void rt_mixer_inputs(int frames) {
    static unsigned at;
    const unsigned k = at++ % 8u;
    MI_SET(mi.want, k >= 2u && k < 7u);
    MI_SET(mi.sound, k != 1u && k != 6u);
    MI_SET(mi.anew, k == 4u);
    MI_SET(mi.still, k == 0u || k == 7u); /* and 3/4 counted for the journal (#506), */
    if (k == 7u) { MI_SET(mi.armed, 0); } /* heard while nothing is asked of the hardware */
    if (at == 1u || k == 0u) { mi.rise = MI_LOW; MI_SET(mi.rising, 1); } /* and on the slow way up after it */
    assert(snd_pcm_readi(&rt_mi_in, rt_mi_take, (unsigned long)frames) == frames);
    for (long done = 0; done < frames;) {
        const long n = snd_pcm_writei(&rt_mi_out, rt_mi_play + done * MI_CH, (unsigned long)(frames - done));
        assert(n > 0);
        done += n;
    }
    MI_SET(mi.armed, 1);
}

static void test_dvs_pair_gate(const char *product_path) {
    FILE *product = fopen(product_path, "w");
    assert(product && fputs("RMZ2\n", product) >= 0 && !fclose(product));
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    for (unsigned d = 2u; d < 4u; d++) { /* AUX is Deck 1's, the two microphones Deck 2's */
        dvs_requested_modes[d] = 3;
        dvs_refresh_deck_bindings("RMZ2", 3u);
        assert(__atomic_load_n(&dvs_ring.active_mask, __ATOMIC_ACQUIRE) == 0u);
        assert(dvs_deck_modes[d] == 0 && dvs_deck_refusal[d][0]);
        dvs_requested_modes[d] = 0;
    }
    dvs_requested_modes[0] = 3;
    dvs_refresh_deck_bindings("RMZ2", 3u);
    assert(__atomic_load_n(&dvs_ring.active_mask, __ATOMIC_ACQUIRE) == 1u);
    dvs_requested_modes[0] = 0;
    dvs_refresh_deck_bindings("RMZ2", 3u);
    product = fopen(product_path, "w");
    assert(product && fputs("JC11\n", product) >= 0 && !fclose(product));
    memset(dvs_requested_modes, 0, sizeof dvs_requested_modes);
    dvs_refresh_deck_bindings("JC11", 4u);
    memset(dvs_ring.pair, 0, sizeof dvs_ring.pair); /* the tap below: deck N on pair N, all four at once */
    for (int i = 0; i < 48; i++) {
        rt_dvs_tone[i][0] = (int32_t)(2.5e8 * sin(6.283185307179586 * i / 48.0));
        rt_dvs_tone[i][1] = (int32_t)(2.5e8 * cos(6.283185307179586 * i / 48.0));
    }
    dvs_scratch_fill_orig = rt_scratch_stock;
}
/* Engine fills every output and calls its Bluetooth sender inside the callback. */
static uint32_t fake_master(void *host, void *context, int ic, const float *const *in, int oc, float *const *o, int frames) {
    (void)host; (void)context; (void)ic; (void)in;
    for (int ch = 0; ch < oc; ch++)
        for (int i = 0; i < frames; i++) o[ch][i] = 0.4f * wave[(phase + (unsigned)i * (unsigned)(ch + 3)) & (WAVE - 1)];
    hook_bt_send(sender_self, NULL, frames);
    return (uint32_t)oc;
}

/* #506, flush_zero.h: a filter inside Engine's callback that rings out into silence. The threads begin as the system starts a program, with the bit clear. */
enum { FZ_FRAMES = 256, FZ_BLOCKS = 200 };
static unsigned fz_tiny; /* calculations with a number too small to be normal; told by its bits, so that looking calculates nothing */
static volatile float fz_state, fz_keep = 0.97f;
static int fz_is_tiny(float v) { uint32_t u; memcpy(&u, &v, sizeof u); return !(u & 0x7f800000u) && (u & 0x007fffffu); }
static uint32_t fz_ring_out(void *host, void *context, int ic, const float *const *in, int oc, float *const *o, int frames) {
    (void)host; (void)context; (void)ic; (void)in;
    for (int i = 0; i < frames; i++) {
        fz_tiny += (unsigned)fz_is_tiny(fz_state);
        fz_state = fz_state * fz_keep;
        for (int ch = 0; ch < oc; ch++) o[ch][i] = fz_state;
    }
    return (uint32_t)oc;
}
static void fz_clear(void) { sc_fz_write(sc_fz_read() & ~(uint32_t)SC_FZ_BITS); }
static int fz_on(void) { return (sc_fz_read() & SC_FZ_BITS) == SC_FZ_BITS; }
static void *fz_child(void *on) { *(int *)on = fz_on(); return NULL; }
static void *fz_output(void *arg) { /* a library has switched it off in the output's thread */
    (void)arg;
    fz_clear();
    fz_tiny = 0;
    fz_state = 0.5f;
    for (int n = 0; n < FZ_BLOCKS; n++) hook_master_output(NULL, NULL, 0, NULL, 4, out, FZ_FRAMES);
    return NULL;
}
static void *fz_named(void *name) { /* a sound thread of Engine that passes no other hook of ours, "AudioRenderer2" */
    fz_clear();
    pthread_setname_np(pthread_self(), name);
    int on = fz_on(), child = 0;
    pthread_t t;
    assert(!pthread_create(&t, NULL, fz_child, &child) && !pthread_join(t, NULL));
    return (void *)(intptr_t)(on | child << 1);
}
static long fz_readi(void *pcm, void *buffer, unsigned long size) { (void)pcm; (void)buffer; (void)size; return 0; }
static int fz_mmap(void *pcm, const void *areas, unsigned long *offset, unsigned long *frames) { (void)pcm; (void)areas; *offset = 0; *frames = FZ_FRAMES; return 0; }
static void *fz_input(void *mapped) { /* the input's thread, a block by either way: read into Engine's buffer, or the card's own memory */
    static int32_t block[FZ_FRAMES * 8];
    const void *areas = NULL;
    unsigned long offset = 0, frames = FZ_FRAMES;
    fz_clear();
    if (mapped) snd_pcm_mmap_begin(block, &areas, &offset, &frames);
    else snd_pcm_readi(block, block, FZ_FRAMES);
    return (void *)(intptr_t)fz_on();
}
static void test_flush_zero(void) {
    if (!SC_FZ_BITS) return;
    const uint32_t mine = sc_fz_read();
    void *const master = dsp_originals[DSP_MASTER], *r;
    pthread_t t;
    dsp_originals[DSP_MASTER] = (void *)fz_ring_out;
    assert(!pthread_create(&t, NULL, fz_output, NULL) && !pthread_join(t, NULL));
    printf("rt-callback silence after a sound: %u of %u calculations with a number too small to be normal, the filter ends at %a\n", fz_tiny, FZ_FRAMES * FZ_BLOCKS, (double)fz_state);
    fflush(stdout);
    float end = fz_state;
    assert(fz_tiny == 0 && !fz_is_tiny(end) && end == 0.0f);
    __atomic_or_fetch(&hf_mask, UINT64_C(1) << HF_FLUSH_ZERO, __ATOMIC_RELEASE); /* the switch flush-zero off: as the official software, and so the filter above does ring for ever */
    assert(!pthread_create(&t, NULL, fz_output, NULL) && !pthread_join(t, NULL));
    printf("rt-callback with the switch off, as the official software: %u of %u, the filter ends at %a\n", fz_tiny, FZ_FRAMES * FZ_BLOCKS, (double)fz_state);
    fflush(stdout);
    end = fz_state;
    assert(fz_tiny > FZ_FRAMES * FZ_BLOCKS / 2 && fz_is_tiny(end)); /* by its bits: in a thread that flushes it is equal to zero */
    assert(!pthread_create(&t, NULL, fz_named, (void *)"AudioRenderer2") && !pthread_join(t, &r) && r == NULL);
    __atomic_and_fetch(&hf_mask, ~(UINT64_C(1) << HF_FLUSH_ZERO), __ATOMIC_RELEASE);
    assert(!pthread_create(&t, NULL, fz_named, (void *)"AudioRenderer2") && !pthread_join(t, &r) && r == (void *)3); /* and the threads it starts have it too */
    void *const readi = alsa_readi_cache, *const mapped = alsa_mmap_begin_cache;
    alsa_readi_cache = (void *)fz_readi;
    alsa_mmap_begin_cache = (void *)fz_mmap;
    assert(!pthread_create(&t, NULL, fz_input, NULL) && !pthread_join(t, &r) && r == (void *)1);
    assert(!pthread_create(&t, NULL, fz_input, (void *)"mapped") && !pthread_join(t, &r) && r == (void *)1);
    alsa_readi_cache = readi;
    alsa_mmap_begin_cache = mapped;
    assert(((sc_fz_read() ^ mine) & SC_FZ_BITS) == 0);
    dsp_originals[DSP_MASTER] = master;
}

/* Everything the hook runs on Engine's audio and render threads for one block. */
/* #493 Mic FX: the Mixer::process wrapper, with a stand-in mixer that counts the blocks it got our effect buffers for. */
static float rt_mic[4][MAX_FRAMES];
static float *rt_mic_io[0x60];
static unsigned rt_mic_wet;
static void rt_mixer(void *mixer, void *buffers) {
    float **io = buffers;
    (void)mixer;
    for (int i = 0; i < 4; i++) rt_mic_wet += io[0x2c + i] != rt_mic[i];
}
static void rt_mic_block(int frames) {
    *(unsigned *)((char *)rt_mic_io + 0x140) = (unsigned)frames;
    mic_fx_process(NULL, rt_mic_io);
}

#if defined(__aarch64__)
/* #547: the official microphone echo on the beat, with a stand-in for Engine's echo. The part of a beat, the tempo and the official speed change as it runs. */
static struct rt_echo { uintptr_t class; char body[MEB_LIST + 64]; } rt_echo_inner;
static struct { float beats; char name[MEB_LIST_ROW - 4]; } rt_echo_rows[3] = {{2, ""}, {1, ""}, {0.5f, ""}};
static char rt_echo_list[0xf0] __attribute__((aligned(16))), rt_echo_self[0xe0] __attribute__((aligned(16)));
static struct sc_meb_ring rt_echo_ring = {192100};
static unsigned rt_echo_calls;
static void rt_echo_engine(void *self, void *in, void *to, size_t frames) {
    assert(self == rt_echo_self && in == pair && to == pair && frames);
    rt_echo_calls++;
}
static void rt_mic_echo_block(int frames) {
    static struct rt_echo *parts[1] = {&rt_echo_inner};
    static unsigned blocks;
    struct sc_meb_delay *d = (struct sc_meb_delay *)((char *)&rt_echo_inner + MEB_DELAY);
    if (!blocks) {
        *(void **)(rt_echo_self + MEB_PARTS) = parts;
        *(void **)(rt_echo_self + MEB_PARTS + 8) = parts + 1;
        *(const void **)(rt_echo_list + MEB_LIST_ROWS) = rt_echo_rows;
        *(const void **)(rt_echo_list + MEB_LIST_ROWS + 8) = rt_echo_rows + 3;
        *(void **)((char *)&rt_echo_inner + MEB_LIST) = rt_echo_list;
        *(uintptr_t *)rt_echo_list = mic_echo_list_class = 2;
        rt_echo_inner.class = mic_echo_inner_class = 1;
        *d = (struct sc_meb_delay){.ring = &rt_echo_ring, .rate = 44100, .bpm = 120, .beats = 1};
        mic_echo_on = mic_echo_off = rt_echo_engine;
    }
    const float beats = blocks % 7 == 6 ? 0 : 0.25f * (float)(1 + blocks % 4), bpm = 90 + (float)(blocks % 60);
    __atomic_store_n((uint64_t *)(rt_echo_list + MEB_LIST_AT), blocks % 3, __ATOMIC_RELEASE);
    memcpy(&meb_beats_bits, &beats, sizeof beats);
    memcpy(&meb_bpm_bits, &bpm, sizeof bpm);
    const unsigned before = rt_echo_calls;
    (blocks & 1 ? hook_mic_echo_on : hook_mic_echo_off)(rt_echo_self, pair, pair, (size_t)frames);
    assert(rt_echo_calls == before + 1 && d->beats == (beats > 0 ? beats : rt_echo_rows[blocks % 3].beats) && d->bpm == (beats > 0 ? bpm : 120));
    blocks++;
}
#endif

static uint32_t rt_one_read(double at, void *self, uint32_t channels, float *o) {
    (void)self; (void)channels;
    o[0] = o[1] = 0.1f * wave[(uint32_t)at & (WAVE - 1)];
    return 1;
}
/* Deck 1 plays Live Stems with a part out: one block with key lock, the next one frame at a time, faster, as Engine reads without key lock.
 * Not in the blocks of MAX_FRAMES, which are longer than any Engine asks for: deck 4 is read that way too, and the clears of both decks' echo
 * pieces, 9 KB each there, would not fit under the 64 KB for everything together. */
static struct sc_am_feed rt_am_feed;
static void rt_live_deck(int frames) {
    static unsigned blocks;
    static double at;
    if (blocks % 40 == 0) /* #578: Auto Mix fades every deck in and out all the time, every other time by its EQ */
        for (unsigned d = 0; d < SC_AM_DECKS; d++) {
            rt_am_feed.want[d] = (struct sc_am_want){.seq = 2, .serial = blocks / 40 + 1, .kind = 1 + (blocks / 40 + d) % 3, .ms = 150, .keep_ms = 60, .apart = d % 2, .posted_ns = UINT64_MAX};
            rt_am_feed.eq[d] = (struct sc_am_eq_want){.serial = blocks / 40 + 1, .rate = (blocks / 40) & 1 ? 44100 : 0, .swap = (uint32_t)at + 4000};
        }
    if (blocks++ & 1 || frames == MAX_FRAMES) {
#if defined(__aarch64__)
        assert(hook_ls_stem_read(ls_rt_sas, pair, 2u, 0, (uint32_t)frames) == 1);
#else
        assert(hook_sfx_read(ls_rt_sas, pair, 2u, 0, (uint32_t)frames) == 1); /* and the echo of their parts */
#endif
        return;
    }
    for (int i = 0; i < frames; i++) {
        float two[2];
        assert(hook_ls_single(at, ls_rt_sas, 2, two) == 1);
        at = at > LS_RT_MAX_FRAMES - 8 ? 0 : at + 1.0884;
    }
}

/* #541: the four gains of a deck whose EQ knobs are on its Stems, one past 12 o'clock, on their way to its render thread. */
static unsigned rt_solo_events;
static void rt_solo_engine(void *h, void *e) { (void)h; (void)e; rt_solo_events++; }
static void rt_solo_init(void) {
    solo_base = (uintptr_t)rt_solo_engine - build->solo_update_fn; /* where Engine's own handler is, for this build */
    solo_on = 1;
}
static void rt_solo_block(void) {
    static float turn;
    static _Alignas(8) unsigned char solo_handler[0x40], solo_event[0x40];
    const float db[SC_SOLO_PARTS] = {turn, -3.0f, 0.0f, 0.0f}, one = 1.0f;
    const void *owner = ls_rt_sas;
    float left[SC_SOLO_PARTS];
    turn = turn >= SC_SOLO_TOP ? 0.0f : turn + 0.25f;
    memcpy(ls_rt_sas + SFX_LEVELS, db, sizeof db);
    memcpy(solo_handler + SOLO_OWNER, &owner, sizeof owner);
    for (unsigned k = 0; k < SC_SOLO_PARTS; k++) memcpy(solo_event + SOLO_AMOUNTS + 4 * k, &one, sizeof one);
    hook_solo_update(solo_handler, solo_event);
    memcpy(left, solo_event + SOLO_AMOUNTS, sizeof left);
    assert(left[0] == 1.0f && left[2] == sc_solo_rest(db[0]) && left[3] == left[2]);
}

#if !defined(__aarch64__)
/* #511 Stems FX: four decks, every part of each taken out in the same block again and again, so 16 echoes start, ring and end; one deck
 * reads its Stems in short stretches (a tiny loop). The stand-in for Engine's Stems reader hands over eight channels, as the real one does. */
static _Alignas(8) unsigned char rt_sfx_sas[4][0x400], rt_sfx_deck[4][0x2000];
static float rt_sfx_out[2][MAX_FRAMES];
static unsigned rt_sfx_blocks, rt_sfx_reads, rt_sfx_rang, rt_sfx_as_one;
static int rt_sfx_read(void *self, float *const *ch, uint32_t channels, int64_t at, uint32_t n) {
    (void)self;
    rt_sfx_reads++;
    for (uint32_t c = 0; c < channels; c++) for (uint32_t i = 0; i < n; i++) ch[c][i] = 0.1f * wave[((uint32_t)at + i * (c + 1)) & (WAVE - 1)];
    return 1;
}
static int rt_sfx_blocks_read(void *self, float *const *ch, uint32_t channels, int64_t at, uint32_t n) { /* Engine's own block and one-frame reads */
    (void)self; (void)channels;
    for (uint32_t i = 0; i < n; i++) ch[0][i] = ch[1][i] = 0.1f * wave[((uint32_t)at + i) & (WAVE - 1)];
    return 1;
}
static void rt_sfx_init(void) {
    static _Alignas(4096) void *vtable[1024] = {[2] = (void *)rt_sfx_read};
    static void *cache[2] = {NULL, cache}, *stream[0x98 / sizeof(void *)];
    static _Alignas(8) void *stems[4][8];
    sfx_reader_vtable = (uintptr_t)vtable;
    stream[0x94 / sizeof(void *)] = cache; /* as DirectAccessSource: its stream, the cache in that, and in it the loaded source */
    for (unsigned d = 0; d < 4; d++) {
        const void *source = stems[d], *playback = ls_rt_pb;
        stems[d][0] = vtable;
        stems[d][4] = stream;
        const double bpm = 118.0 + d, rate = 48000.0;
        memcpy(rt_sfx_sas[d] + build->ls_sas_playback_state_off, &playback, sizeof playback);
        memcpy(rt_sfx_sas[d] + build->ls_sas_active_src_off + 12, &source, sizeof source);
        memcpy(&stems[d][6], &rate, sizeof rate); /* its source's sample rate */
        memcpy((d ? rt_sfx_sas[d] : ls_rt_sas) + build->ls_sas_active_src_off + 8, &source, sizeof source); /* the reader of the track itself */
        static _Alignas(8) unsigned char tempo[4][0x100];
        const void *tempo_at = tempo[d], *tempo_vtable = tempo;
        sfx_tempo_vtable = (uintptr_t)tempo_vtable;
        memcpy(tempo[d], &tempo_vtable, sizeof tempo_vtable);
        memcpy(tempo[d] + 0xe0, &bpm, sizeof bpm);
        memcpy(rt_sfx_deck[d] + 0x48, &tempo_at, sizeof tempo_at);
        ls_hook_decks[d].deck = rt_sfx_deck[d];
        if (d) ls_hook_decks[d].sas = rt_sfx_sas[d]; /* deck 1's belongs to the Live Stems below: its echoes come from shared memory */
    }
    static _Alignas(4096) uintptr_t table[4096 / sizeof(uintptr_t)];
    const uint32_t playing_parts = 1;
    for (unsigned d = 0; d < 4; d++) memcpy(rt_sfx_sas[d] + build->ls_sas_active_src_off, &playing_parts, sizeof playing_parts);
    ls_single_slot = table + 4;
    sfx_sas_slots = table;
    sfx_page = 4096;
    stem_fx_settings(1);
    assert(sfx_ready);
}
static void rt_sfx_press(void) { /* the pad thread's part, outside the callback */
    if (rt_sfx_blocks % 48 == 0)
        for (unsigned d = 0; d < 4; d++) {
            __atomic_store_n(&sfx_decks[d].want_tick, sfx_ticks, __ATOMIC_RELAXED);
            __atomic_store_n(&sfx_decks[d].want, ((const unsigned[]){0xffu, 15u, 0xf0fu})[rt_sfx_blocks / 48 % 3], __ATOMIC_RELEASE); /* by the EQ knobs, by the pads, by an arrow: one echo of all */
        }
    if (rt_sfx_blocks % 48 == 40) for (unsigned d = 0; d < 4; d++) __atomic_fetch_add(&sfx_decks[d].cuts, 1, __ATOMIC_ACQ_REL);
}
static void rt_sfx_block(int frames) { /* decks 2 and 3 with key lock (deck 2 in a tiny loop), deck 4 without, and faster */
    static int64_t at[4];
    static double single;
    float *o[2] = {rt_sfx_out[0], rt_sfx_out[1]};
    rt_sfx_blocks++;
    ls_stem_read_fn engine = ls_stem_read_original;
    ls_stem_read_original = rt_sfx_blocks_read;
    for (unsigned d = 1; d < 3; d++) {
        assert(hook_sfx_read(rt_sfx_sas[d], o, 2, at[d], (uint32_t)frames) == 1);
        at[d] = d == 1 ? at[d] % 4096 + 7 : at[d] + frames;
    }
    ls_stem_read_original = engine;
    for (int i = 0; i < frames; i++) {
        float two[2];
        assert(hook_ls_single(single, rt_sfx_sas[3], 2, two) == 1);
        single += 1.0884;
    }
    for (unsigned d = 0; d < 4; d++) for (unsigned k = 0; k < 4; k++) rt_sfx_rang += sfx_decks[d].part[k].beat != 0;
    for (unsigned d = 0; d < 4; d++) rt_sfx_as_one += sfx_decks[d].sum.beat != 0;
}
#endif

/* #464: four decks without key lock, each with its song and its Stems, through song_reader.h: at a tempo, scratched, in reverse, over a load and with
 * a source that is busy now and then. */
static float rt_song[1 << 14][SR_CHANNELS];
static _Alignas(16) unsigned char rt_song_reader[8][64], rt_song_source[256], rt_song_spots[2][64];
static unsigned rt_song_missed, rt_song_own;
static double rt_song_place(const void *spot, double at) { return spot == rt_song_spots[1] ? 5e6 - at : at; }
static uint32_t rt_song_ask(double at, void *self, uint32_t channels, float *out) { /* one frame, as Engine gives it at a whole place */
    static unsigned tries;
    if (++tries % 1900 == 0) return 0;
    const double place = rt_song_place(SONG_FIELD(self, SONG_SPOT, const void *), at);
    for (uint32_t c = 0; c < channels; c++) out[c] = rt_song[(unsigned)place & ((1 << 14) - 1)][c];
    return 1;
}
static uint32_t rt_song_frame(double at, void *self, uint32_t channels, float *out) {
    (void)self;
    rt_song_own++;
    for (uint32_t c = 0; c < channels; c++) out[c] = rt_song[(unsigned)at & ((1 << 14) - 1)][c];
    return 1;
}
static void rt_song_init(void) {
    for (unsigned i = 0; i < 1 << 14; i++) for (unsigned c = 0; c < SR_CHANNELS; c++) rt_song[i][c] = 0.3f * sinf((float)(i % 8192) * 0.1f + (float)c);
    song_ask = rt_song_ask;
    song_frame_original = rt_song_frame;
    for (unsigned k = 0; k < 8; k++) {
        const void *spot = rt_song_spots[k / 2 == 3], *source = rt_song_source;
        const int64_t length = 10000000;
        memcpy(rt_song_reader[k] + SONG_SPOT, &spot, sizeof spot);
        memcpy(rt_song_reader[k] + SONG_SOURCE, &source, sizeof source);
        memcpy(rt_song_reader[k] + SONG_FRAMES, &length, sizeof length);
    }
    for (unsigned b = 0; b < 2; b++) {
        const uintptr_t place = (uintptr_t)rt_song_place;
        memcpy(rt_song_spots[b] + SPOT_FN, &place, sizeof place);
    }
    static uintptr_t slots[16];
    slots[4] = (uintptr_t)hook_song_frame; /* as after the patch */
    song_slots = slots;
    song_sound_settings(1);
    song_asked = 1;
    song_sound_poll();
    assert(song_plays);
}
static void rt_song_decks(int frames) {
    static double at[4] = {1000.3, 2000.7, 3e6, 4e6};
    static unsigned blocks;
    blocks++;
    if (blocks % 50 == 0) __atomic_fetch_add(&song_loads, 1, __ATOMIC_ACQ_REL);
    song_step = blocks / 100 % 4 == 3 ? 1 : 0; /* the short filter as well, and the way there */
    for (unsigned d = 0; d < 4; d++) {
        const double speed = d == 0 ? 1.0088 : d == 1 ? 5.0 * ((int)(blocks % 16) - 8) / 8.0 : d == 2 ? 2.1768 : 0.92;
        for (int i = 0; i < frames; i++) {
            float two[2], eight[8];
            assert(hook_song_frame(at[d], rt_song_reader[2 * d], 2, two) == 1 && hook_song_frame(at[d], rt_song_reader[2 * d + 1], 8, eight) == 1);
            if (!(fabsf(two[0]) < 1.0f && fabsf(eight[7]) < 1.0f)) rt_song_missed++;
            at[d] += speed;
            if (at[d] > 4.9e6 || at[d] < 100) at[d] = 1e6;
        }
    }
    assert(!rt_song_missed);
}

/* Four decks with key lock (keylock_curve.h, keylock_grid.h): a reader and a stretcher each that calls its curve as the library does, while the tempo moves,
 * the song jumps, the key is shifted, the choice is changed, and with one that is made and deleted all the time. */
static float rt_kl_block[2][2 * 1200], rt_kl_song[2][3000];
static struct rt_reader { _Alignas(16) char is[512], sound[256]; const uintptr_t *source; } rt_readers[5];
static uintptr_t rt_kl_source[6];
static struct rt_stretcher { const void *vtable, *inner; int64_t in; struct { const void *vtable; int channels; const void *core; } within; struct { const void *vtable; double at; } core; int length; } rt_stretchers[5];
static uintptr_t rt_kl_table[17];
static unsigned rt_keylock_blocks;
static int rt_kl_start(void *self) { ((struct rt_stretcher *)self)->core.at = 0; return 0; }
static int rt_kl_front(void *self, float *const *in, int n, float *const *out, int how) {
    (void)in, (void)n, (void)how;
    return hook_keylock_curve_efficient(0.998f, &((struct rt_stretcher *)self)->core, out, 256, out);
}
static int rt_kl_first(void *self) { (void)self; return 2048; }
static int rt_kl_give(void *self, float *const *in, int n) { (void)self, (void)in, (void)n; return 0; }
static double rt_kl_rate(void *source) { (void)source; return 44100; }
#define RT_READER(r, off, type) (*(type *)((r)->is + (off)))
static void rt_kl_begin(void *reader) {
    struct rt_reader *r = reader;
    struct rt_stretcher *t = RT_READER(r, READER_STRETCHER, struct rt_stretcher *);
    float pitch = 1.0f, *const in[2] = {rt_kl_song[0], rt_kl_song[1]}, *const to[2] = {rt_kl_block[0], rt_kl_block[1]};
    hook_keylock_start(t);
    hook_keylock_stretch((float)RT_READER(r, READER_STRETCH, double), t, &pitch, 1);
    const int n = hook_keylock_first(t), given = hook_keylock_front(t, in, n, to, 0);
    assert(n >= 2048 && n < 2048 + 512 + 161 && given > 200 && given < 1200);
    for (int i = 0; i < given; i++) assert(rt_kl_block[0][i] > 0.2f && rt_kl_block[0][i] < 0.3f);
    *(double *)(r->sound + SOUND_LABEL) = RT_READER(r, READER_START, double) * RT_READER(r, READER_STRETCH, double);
    *(int *)(r->sound + SOUND_COUNT) = given;
}
static int rt_kl_stretch(float stretch, void *self, float *pitch, int sync) { /* the library's own length of the next block, rounded down as it does it */
    (void)sync;
    ((struct rt_stretcher *)self)->length = (int)(512 * (double)stretch * (double)*pitch);
    return 0;
}
static int rt_kl_need(void *self) { (void)self; return 512; }
static unsigned rt_kl_shorter, rt_kl_longer, rt_kl_turned; /* blocks of each of the two lengths, and those the hook read as a turn (keylock_turns.h) */
static int64_t rt_kl_place(void *self) { return ((struct rt_stretcher *)self)->in; }
static void rt_kl_gone(void *self) { (void)self; }
static int rt_kl_curve(float step, void *core, float *const *in, int n, float *const *out) {
    double *at = &((struct { const void *vtable; double at; } *)core)->at;
    int given = 0;
    (void)in;
    for (; (int)*at < n; *at += (double)step) out[0][given] = out[1][given] = 0.25f, given++;
    *at -= n;
    return given;
}
/* Engine names the speed before every sample (hook_keylock_tempo); its own function drops a change below a hundred-thousandth. */
static unsigned rt_kl_named, rt_kl_missed, rt_kl_looked, rt_kl_stood[4]; /* samples since the step, with Clean */
static void rt_kl_tempo(double speed, void *reader) {
    if (rt_dvs_tempo(speed, reader)) return;
    struct rt_reader *r = reader;
    const double exact = 1 / speed, beside = RT_READER(r, READER_STRETCH + 8, double) * speed - 1;
    if (beside > 1e-5 || beside < -1e-5) RT_READER(r, READER_STRETCH, double) = RT_READER(r, READER_STRETCH + 8, double) = exact, rt_kl_named++;
}
static void rt_keylock_tempo(int frames, unsigned now) { /* four decks: the tempo takes a step too small for it every 64 blocks */
    for (unsigned d = 0; d < 4; d++) {
        struct rt_reader *r = &rt_readers[d];
        const double speed = (1.015 + 0.01 * d) * (1 + 0.000006 * (now / 64 % 2));
        for (int i = 0; i < frames; i++) {
            hook_keylock_tempo(speed, r);
            RT_READER(r, READER_LAST, double) += 1;
        }
        const double beside = RT_READER(r, READER_STRETCH + 8, double) * speed - 1;
        rt_kl_stood[d] = song_on && now % 64 ? rt_kl_stood[d] + (unsigned)frames : 0;
        if (rt_kl_stood[d] < 128 * 42) continue;
        rt_kl_looked++;
        if (beside > 1e-9 || beside < -1e-9) rt_kl_missed++;
    }
}
static void rt_keylock_init(void) {
    keylock_tempo = rt_kl_tempo;
    keylock_start = rt_kl_start, keylock_front = rt_kl_front, keylock_stretch = rt_kl_stretch, keylock_place = rt_kl_place, keylock_gone = rt_kl_gone;
    keylock_curve[0] = keylock_curve[1] = rt_kl_curve;
    keylock_cores[0] = (uintptr_t)rt_kl_table;
    keylock_first = rt_kl_first, keylock_give = rt_kl_give, keylock_begin = rt_kl_begin, keylock_need = rt_kl_need;
    rt_kl_source[5] = (uintptr_t)rt_kl_rate;
    for (unsigned c = 0; c < 2; c++) for (int i = 0; i < 3000; i++) rt_kl_song[c][i] = 0.25f;
    for (unsigned d = 0; d < 5; d++) {
        struct rt_reader *r = &rt_readers[d];
        r->source = rt_kl_source;
        RT_READER(r, READER_STRETCHER, void *) = &rt_stretchers[d];
        RT_READER(r, READER_SOURCE, void *) = &r->source;
        RT_READER(r, READER_NOW, void *) = r->sound;
        RT_READER(r, READER_ROOM, int) = 50000;
        RT_READER(r, READER_RATE, double) = d & 1 ? 48000 : 44100;
        RT_READER(r, READER_BEFORE, int) = 40;
        RT_READER(r, READER_RESAMPLER, void *) = d & 1 ? r : NULL;
        rt_stretchers[d].inner = &rt_stretchers[d].within;
        rt_stretchers[d].within.channels = 2;
        rt_stretchers[d].within.core = &rt_stretchers[d].core;
        rt_stretchers[d].core.vtable = rt_kl_table;
    }
}
static void rt_keylock_decks(int frames) {
    const unsigned now = rt_keylock_blocks++;
    const int was = song_on;
    float *const out[2] = {rt_kl_block[0], rt_kl_block[1]};
    song_on = now % 97 < 80;
    for (unsigned d = 0; d < 5; d++) {
        struct rt_stretcher *t = &rt_stretchers[d];
        const float stretch = 1.0f / (0.92f + 0.05f * (float)d + 0.0001f * (float)(now / 8 % 100));
        float pitch = d == 3 && now % 64 < 16 ? 1.059463f : 1.0f; /* a shifted key now and then */
        if (d == 4 && now % 40 == 39) hook_keylock_gone(t);
        if (now % (300 + d) == 0 || (d == 4 && now % 40 == 0)) {
            RT_READER(&rt_readers[d], READER_STRETCH, double) = RT_READER(&rt_readers[d], READER_STRETCH + 8, double) = (double)stretch;
            RT_READER(&rt_readers[d], READER_START, double) = 777.7 * now - 2;
            hook_keylock_begin(&rt_readers[d]);
        }
        const struct sc_curve *had = keylock_of(&t->core);
        assert(hook_keylock_place(t) <= t->in + (had && had->turns.length ? 16 : 0)); /* with turns the place is reckoned by each block's own length */
        hook_keylock_stretch(stretch, t, &pitch, 1);
        RT_READER(&rt_readers[d], READER_STRETCH, double) = (double)stretch;
        assert(hook_keylock_need(t) == 512); /* the block that comes takes its turn here */
        hook_keylock_give(t, NULL, 512);
        const int whole = t->length, shortest = (int)(512 * (double)stretch * (double)pitch);
        if (whole == shortest) rt_kl_shorter++;
        if (whole == shortest + 1) rt_kl_longer++;
        for (unsigned c = 0; c < 2; c++) for (int i = 0; i < whole; i++) rt_kl_block[c][i] = 0.25f;
        const float step = (float)((double)whole / (512 * (double)stretch));
        const int given = hook_keylock_curve_efficient(step, &t->core, out, whole, out);
        assert(whole >= shortest && whole <= shortest + 1 && given > 0 && given < 600);
        for (int i = 0; i < given; i++) assert(rt_kl_block[0][i] > -0.1f && rt_kl_block[0][i] < 0.4f);
        const struct sc_curve *k = keylock_of(&t->core);
        if (k && k->turns.length == whole && k->known) rt_kl_turned++;
        t->in += 512;
    }
    rt_keylock_tempo(frames, now);
    song_on = was;
}

/* #534: four Mods at full level in the headphone pair, with everything that can happen to one: it runs dry, is switched off and on, has to rest. */
static struct ms_sound rt_sound;
static unsigned rt_mods_played;
static void rt_mods_init(void) {
    const float loud = 1.0f, full = 1.603f;
    ms_init(&rt_sound);
    for (int i = 0; i < MS_MODS; i++) {
        memcpy(&rt_sound.mod[i].level, &loud, sizeof loud);
        for (unsigned k = 0; k < MS_RING; k++) rt_sound.mod[i].ring[0][k] = rt_sound.mod[i].ring[1][k] = wave[(k * (unsigned)(i + 2)) & (WAVE - 1)];
        rt_sound.mod[i].order = 1;
    }
    memcpy(&mod_sound_full_bits, &full, sizeof full);
    mod_sound_pair = 1;
    mod_sound = &rt_sound;
}
static void rt_mods_reader(void) { /* what the reader's thread does in between */
    static unsigned at;
    at++;
    for (unsigned i = 0; i < MS_MODS; i++) {
        struct ms_mod *m = &rt_sound.mod[i];
        if ((at + 40 * i) % 160 == 0) MS_SET(m->order, m->order + 1u);
        if (m->order & 1) MS_SET(m->head, m->tail + ((at + 7 * i) % 48 ? 6000u : 100u));
        rt_mods_played += m->playing;
    }
}

#if !defined(__aarch64__)
/* lean_mix.h: the main bus of a mixer with 23 senders, three of them with sound; stock is what it falls back to */
static struct sc_send_room rt_room[23][2];
static struct sc_send rt_send[23], *rt_send_list[23];
static float rt_send_data[23][2][MAX_FRAMES], *rt_send_channel[23][2];
static struct sc_sends rt_sends = {.list = rt_send_list, .list_end = rt_send_list + 23, .list_cap = rt_send_list + 23, .count = 23};
static unsigned rt_sends_stock;
static void rt_sends_official(struct sc_sends *s, unsigned ic, const float *const *in, unsigned oc, float *const *o, int frames) {
    (void)s; (void)ic; (void)in; (void)oc; (void)o; (void)frames;
    rt_sends_stock++;
}
static void rt_sends_init(void) {
    for (int k = 0; k < 23; k++) {
        for (int c = 0; c < 2; c++) rt_room[k][c].data = rt_send_channel[k][c] = rt_send_data[k][c];
        rt_send[k] = (struct sc_send){.room = rt_room[k], .room_end = rt_room[k] + 2, .channel = rt_send_channel[k], .frames = MAX_FRAMES};
        rt_send_list[k] = &rt_send[k];
    }
    sends_original = rt_sends_official;
}
#endif

static void rt_stock_delay_gains(void *delay) {
    float wet = 0.7f;
    memcpy((char *)delay + hold_echo_layout.wet, &wet, sizeof wet);
}

static void audio_block(int channels, int frames) {
    rt_mods_reader();
    rt_copy_bytes = 0;
    rt_copy_max = 0;
    djdelay_mix_gains_orig = rt_stock_delay_gains;
    uint32_t delay[200] = {0};
    in_audio = 1;
    hook_djdelay_mix_gains(delay);
    rt_mic_block(frames);
#if defined(__aarch64__)
    rt_mic_echo_block(frames);
#endif
    const int armed = mi.armed; /* this unit's CH3 is handed over all the time, and then a Mod rests: here only now and then */
    static unsigned rests;
    mi.armed = ++rests % 64 < 8;
    assert(hook_master_output(NULL, NULL, 0, NULL, channels, out, frames) == (uint32_t)(four_deck_pad_on && channels == 4 ? 8 : channels));
    mi.armed = armed;
    hook_autogate_process(owner, pair, pair, (uint32_t)frames);
#if !defined(__aarch64__)
    for (int k = 2; k < 20; k += 7) for (int c = 0; c < 2; c++) for (int i = 0; i < frames; i++) rt_send_data[k][c][i] = 0.1f * wave[(unsigned)(i + k) & (WAVE - 1)];
    const size_t copied = rt_copy_bytes;
    hook_sends(&rt_sends, 2, (const float *const *)pair, 2, pair, frames);
    assert(rt_copy_bytes == copied); /* the sum builds up in the first sender's own buffer */
#endif
    hook_dub_echo(owner, pair, pair, (uint32_t)frames);
    hook_wash(owner, pair, pair, (uint32_t)frames);
    hook_flanger(owner, pair, pair, (uint32_t)frames);
#if !defined(__aarch64__)
    hook_flanger(&px_effect, pair, (float *const *)2, (uint32_t)frames);
#endif
    hook_cfx_process(cfx_nodes, 2, pair, 2, pair, frames, NULL, NULL);
    hook_cfx_process(cfx_nodes + 1, 2, pair, 2, pair, frames, NULL, NULL);
    rt_live_deck(frames);
#if !defined(__aarch64__)
    rt_sfx_block(frames);
#endif
    hook_fx_common_chain(owner, pair, pair, (uint32_t)frames);
    unsigned char *df = (unsigned char *)rt_dual_filter;
    const float mute = 0.0f;
    memcpy(df + filter_endstop_layout.out_target, &mute, sizeof mute);
    df[filter_endstop_layout.bypass] = df[filter_endstop_layout.wet_settled] = 1;
    hook_fx_common_chain(df, pair, pair, (uint32_t)frames);
    assert(df[filter_endstop_layout.bypass] && sc_filter_endstop_float(df, filter_endstop_layout.out_target) == 1.0f);
    hook_fx_turn_off(handler, event); hook_fx_turn_on(handler, event); hook_fx_switch(handler, event);
    hook_fx_change(handler, event); hook_fx_enable(handler, event);
    dsp_fx_mapped = 1; /* BH-O55-6: an event that names its chains, then one of them renders */
    hook_fx_switch(fx_handler, fx_event); hook_fx_turn_on(fx_handler, fx_event);
    hook_fx_common_chain(fx_effect[1] + FX_COMMON, pair, pair, (uint32_t)frames);
    dsp_fx_mapped = 0;
    hook_fx_mix(handler, event); hook_fx_parameter(handler, event);
    hook_playback_nudge(handler, event); hook_playback_tempo(handler, event); hook_time_stretch_jump(handler, event);
#if !defined(__aarch64__)
    assert(sc_jog_wheel_eval_hook(180.0, 1.0) > 1.0);
    assert(sc_jog_motor_off_eval_hook(1.10) > 1.0);
#endif
    rt_solo_block();
    hook_ramp_time(handler, event); hook_motor_ramp_time(handler, event);
    hook_sampler_immediate(handler, event); hook_sampler_stop(handler, event); hook_sampler_play(handler, event);
    assert(alsa_writei_recover(&rt_alsa_pcm, out[0], (unsigned long)frames, rt_alsa_writei_ok, NULL, NULL) == frames);
    assert(alsa_writei_recover(&rt_alsa_pcm, out[0], (unsigned long)frames, rt_alsa_writei_epipe, NULL, NULL) == -EPIPE);
    assert(phono_writei_dispatch(&rt_alsa_pcm, rt_phono_pcm, (unsigned long)frames, rt_alsa_writei_ok, NULL, NULL) == frames);
    /* Exercise the same RT DVS tap with two and four active physical pairs.
     * The alternating masks model decks switching independently without any
     * allocation, lock, syscall, or wait on this callback. */
    dvs_ring.tail = dvs_ring.head;
    dvs_ring.active_mask = four_deck_pad_on || (rt_dvs_blocks++ & 1u) ? UINT32_C(0xf) : UINT32_C(0x3);
    dvs_ring.packed_aux_mic = 0;
    for (int i = 0; i < frames * 8; i++) rt_dvs_pcm[i] = rt_dvs_tone[(rt_dvs_at + (unsigned)i / 8u) % 48u][i & 1];
    rt_dvs_at += (unsigned)frames;
    assert(dvs_rt_capture_tap_and_mute(&dvs_ring, rt_dvs_pcm, (uint32_t)frames,
                                       DVS_ALSA_FMT_S32_LE, 8u, 32u, 48000u) == 1);
    for (int i = 0; i < frames; i++) {
        for (unsigned p = 0u; p < 4u; p++) {
            if (dvs_ring.active_mask & (UINT32_C(1) << p)) {
                assert(rt_dvs_pcm[i * 8 + p * 2] == 0 && rt_dvs_pcm[i * 8 + p * 2 + 1] == 0);
            }
        }
    }
    { /* SC LIVE 4 with two turntables: four channels in two words, both decks read, all of it silent for Engine */
        static struct dvs_rt_ring both;
        both.slots = dvs_ring.slots;
        both.packed_aux_mic = 1;
        both.active_mask = both.hush = 3u;
        both.mics = 2u; /* Deck 2's record comes straight from the cartridge, and now and then the missing curve begins anew */
        static unsigned anew;
        both.curve = ++anew % 50u ? 2u : 0u;
        both.tail = both.head;
        static int32_t words[MAX_FRAMES * 2];
        for (int i = 0; i < frames * 2; i++) words[i] = (int32_t)((uint32_t)rt_dvs_tone[(rt_dvs_at + (unsigned)i / 2u) % 48u][i & 1] & 0xffff0000u) | ((rt_dvs_tone[(rt_dvs_at + (unsigned)i / 2u) % 48u][i & 1] >> 16) & 0xffff);
        assert(dvs_rt_capture_tap_and_mute(&both, words, (uint32_t)frames, DVS_ALSA_FMT_S32_LE, 2u, 8u, 44100u) == 1);
        for (int i = 0; i < frames * 2; i++) assert(words[i] == 0);
    }
    /* This is a second input: tapped as well, it would come in between the record's tone. In the four-deck layout the decks hear their record alone, and all four
     * keep the key, with their Stems. */
    const uint32_t records = dvs_ring.active_mask;
    if (four_deck_pad_on) dvs_ring.active_mask = 0u;
    rt_mixer_inputs(frames);
    dvs_ring.active_mask = records;
    rt_scratch_decks(frames);
    rt_song_decks(frames);
    const size_t others = rt_copy_bytes; /* the key lock part has a limit of its own, so that the one for all the rest stays as it was */
    rt_copy_bytes = 0;
    rt_keylock_decks(frames);
    assert(rt_copy_bytes <= 57344u); /* five stretchers at once: 6 KB for a block of each, and all of them just started */
    rt_copy_bytes = others;
    rt_sync_phase(frames);
    if (rt_capture_enabled) live_capture_push(rt_capture_pcm, (uint32_t)frames, &rt_capture_info);
    if (trip) usleep(0);
    in_audio = 0;
    assert(rt_copy_bytes <= 65536u);
}

static unsigned long long now_ns(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (unsigned long long)t.tv_sec * 1000000000ull + (unsigned long long)t.tv_nsec;
}

#if !defined(__aarch64__)
/* #502 round 9: `owner` has a live PX route holding its stock Mix at unity, and another thread's
 * Flanger block holds the selector gate. The control hooks run with the trap armed: they record what
 * they cannot do, give the stock Mix back at a Type change at once, and return; the next block takes
 * the gate, applies what was left and renders. */
enum { RT_CTL_ROUNDS = 400 };
static unsigned rt_ctl_calls, rt_ctl_left, rt_ctl_applied, rt_ctl_restored, rt_ctl_mix_calls;
static void rt_ctl_mix_event(void *h, const void *e) { (void)h; (void)e; rt_ctl_mix_calls++; }
static unsigned long long rt_ctl_worst;
static void *rt_contended_controls(void *unused) {
    (void)unused;
    struct sc_pfx_route *r = &sc_pfx_routes[1];
    void *mix_original = dsp_originals[DSP_MIX];
    dsp_originals[DSP_MIX] = (void *)rt_ctl_mix_event; /* count every stock Mix call */
    for (unsigned round = 0; round < RT_CTL_ROUNDS; ++round) {
        sc_pfx_select(1, SC_PFX_FLANGER);
        assert(sc_pfx_bind(1, owner, &px_effect2));
        __atomic_store_n(&r->native_owner, (void *)owner, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix_handler, (void *)handler, __ATOMIC_RELEASE);
        __atomic_store_n(&r->mix, sc_pfx_bits(0.5f), __ATOMIC_RELEASE);
        __atomic_store_n(&r->native_override, 1, __ATOMIC_RELEASE);
        __atomic_store_n(&sc_pfx_gate, SC_PFX_AUDIO, __ATOMIC_SEQ_CST); /* another thread's block holds it */
        in_audio = 1;
        unsigned long long start = now_ns();
        hook_fx_mix(handler, event);       /* recorded (the gate is busy), not forwarded */
        hook_fx_parameter(handler, event);
        hook_fx_change(handler, event);    /* the stock Mix goes back now, lock-free; the rest is recorded */
        hook_fx_switch(handler, event); hook_fx_enable(handler, event);
        hook_fx_turn_on(handler, event); hook_fx_turn_off(handler, event);
        unsigned long long elapsed = now_ns() - start;
        in_audio = 0;
        rt_ctl_calls += 7;
        if (elapsed > rt_ctl_worst) rt_ctl_worst = elapsed;
        rt_ctl_left += __atomic_load_n(&sc_pfx_pending, __ATOMIC_SEQ_CST) != 0;
        rt_ctl_restored += !__atomic_load_n(&r->native_override, __ATOMIC_SEQ_CST);
        __atomic_store_n(&sc_pfx_gate, SC_PFX_FREE, __ATOMIC_SEQ_CST); /* that block ends */
        in_audio = 1;
        hook_flanger(&px_effect, pair, (float *const *)2, 225u); /* the next block applies it, then renders */
        in_audio = 0;
        rt_ctl_applied += !__atomic_load_n(&sc_pfx_pending, __ATOMIC_SEQ_CST) &&
                          __atomic_load_n(&r->owner, __ATOMIC_SEQ_CST) == NULL;
    }
    dsp_originals[DSP_MIX] = mix_original;
    return NULL;
}
#endif

int main(int argc, char **argv) {
    rt_keylock_init();
    rt_dvs_init();
    rt_slip_init();
    rt_song_init();
    trip = argc > 1 && !strcmp(argv[1], "selftest");
    for (int i = 0; i < WAVE; i++) wave[i] = sinf((float)i * 6.2831853f / WAVE);
    for (unsigned i = 0; i < MAX_FRAMES * 8u; i++) rt_capture_pcm[i] = (i & 1u) ? -100000000 : 100000000;
    for (int ch = 0; ch < 8; ch++) out[ch] = buffers[ch];
    for (int slot = 0; slot < DSP_HOOK_COUNT; slot++) dsp_originals[slot] = (void *)fake_event;
    dsp_originals[DSP_AUTOGATE] = dsp_originals[DSP_COMMON] = dsp_originals[DSP_DUB_ECHO] = (void *)fake_process;
    rt_dual_filter[0] = filter_endstop_vtable = (uintptr_t)rt_dual_filter;
    filter_endstop_set_target = rt_filter_target;
    dsp_originals[DSP_WASH] = dsp_originals[DSP_FLANGER] = (void *)fake_process;
    dsp_originals[DSP_MASTER] = (void *)fake_master;
    fx_channel_init();
    /* A MemberFunctionHandler bound to `owner` (dsp_bound_owner), and a finite event for every hook. */
    void *bound = owner;
    memcpy(handler + (sizeof(void *) == 8 ? 24 : 0x0c), &bound, sizeof bound);
    const double one = 1.0;
    const float half = 0.5f;
#if defined(__aarch64__)
    memcpy(event + 0x10, &one, sizeof one);
    memcpy(event + 0x18, &half, sizeof half);
    memcpy(event + 0x30, &half, sizeof half);
#else
    memcpy(event + 0x08, &one, sizeof one);
    memcpy(event + 0x20, &half, sizeof half);
#endif
    hook_test_clock = fake_clock;
    bt_send_orig = fake_sender;
    am_feed = &rt_am_feed;
    am_ready = 1;
    stream_rate = 44100;
    gain_enabled = lim_enabled = 1;
    oeq_pairs = 2; /* #511 Output EQ on Main and Booth, every band turned */
    for (int b = 0; b < SC_OEQ_BANDS; b++) { float g = sc_oeq_db(b == 1 ? -6 : 9); memcpy(&oeq_gain_bits[b], &g, sizeof g); }
    rt_mods_init();
    hp_pair = 2; /* #540 Headphone Gain on the third pair, +10 dB */
    { const float loud = sc_oeq_db(10); memcpy(&hp_gain_bits, &loud, sizeof loud); }
    micfx_next = rt_mixer;
    mfx_memory = calloc(2, sc_mfx_bytes());
    assert(mfx_memory);
    for (int c = 0; c < 4; c++) {
        for (int i = 0; i < MAX_FRAMES; i++) rt_mic[c][i] = 0.3f * wave[(unsigned)(i + c) & (WAVE - 1)];
        rt_mic_io[0x2c + c] = rt_mic[c];
    }
    assert(sc_tap_memory(&live_tap));
    live_tap.on = 1;
    static struct sc_tap4_shm rt_tap4;
    rt_tap4.armed = 1;
    live_tap4 = &rt_tap4;
    hook_test_engine = 1;
    static char product_path[] = "/tmp/enginex-test-rt-product";
    FILE *product = fopen(product_path, "w");
    assert(product && fputs("JC11\n", product) >= 0 && !fclose(product));
    product_code_path = product_path;
    test_dvs_pair_gate(product_path);
    alsa_pcm_record_capture(&rt_capture_handle, "hw:JC11", 48000u, 8u,
                            SC_PHONO_FMT_S32_LE, 32u, 3, 0);
    rt_capture_info = (struct alsa_pcm_info){
        .pcm = &rt_capture_handle, .rate = 48000u, .channels = 8u,
        .frame_bytes = 32u, .format = SC_PHONO_FMT_S32_LE, .is_playback = 0, .access_ok = 1
    };
    rt_capture_enabled = __atomic_load_n(&alsa_capture_pcm, __ATOMIC_ACQUIRE) == (uintptr_t)&rt_capture_handle;
    assert(hf_on(HF_DSP_GUARDS)); /* reads hook-disable.conf once, in snd_pcm_hw_params, before there is any audio */
    test_flush_zero();
    alsa_readi_cache = (void *)rt_mi_readi; alsa_writei_cache = (void *)rt_mi_writei;
    alsa_state_cache = (void *)rt_alsa_state; alsa_prepare_cache = (void *)rt_alsa_state;
    dvs_pcm_record_capture(&rt_mi_in, "hw:0", 48000u, MI_CH, DVS_ALSA_FMT_S32_LE, 32u, 3, 0);
    assert(test_playback_setup(&rt_mi_out, 48000u, MI_CH) == 0);
    assert(__atomic_load_n(&alsa_writei_guards_on, __ATOMIC_ACQUIRE) && mi_out_rate == 48000u);
    assert(mi_out == (uintptr_t)&rt_mi_out && dvs_capture_pcm == (uintptr_t)&rt_mi_in);
    memset(dvs_ring.pair, 0, sizeof dvs_ring.pair); /* deck N on pair N again, see test_dvs_pair_gate */
    for (int i = 0; i < MAX_FRAMES * MI_CH; i++) rt_mi_play[i] = (int32_t)(0.4f * wave[(unsigned)(i * 3) & (WAVE - 1)] * 2147483647.5);
    mi.armed = 1;
    phono_is_player = 1;
    jog_nudge_curve_mode = SC_JOG_CURVE_CDJ;
    jog_nudge_max_mode = SC_JOG_MAX_150;
    alsa_pcm_record_dac(&rt_alsa_pcm, "hw:0", 96000u, 4u, SC_PHONO_FMT_S32_LE, 32u, 3, 1);
    for (int i = 0; i < MAX_FRAMES * 4; i++)
        rt_phono_pcm[i] = ((int32_t)(0.4f * wave[(unsigned)i & (WAVE - 1)] * 2147483647.5)) | 1;
#if !defined(__aarch64__)
    fx_selector_supported = 1;
    sc_pfx_select(0, SC_PFX_FLANGER);
    assert(sc_pfx_bind(0, &px_owner, &px_effect));
    sc_pfx_control(&px_owner, 0, 1.0f); sc_pfx_control(&px_owner, 1, 1.0f); sc_pfx_control(&px_owner, 2, 0.0f);
    sc_pfx_routes[0].input_a = pair;
    sc_pfx_activate(&sc_pfx_routes[0]);
    /* Unbound/null handlers must not clear an active route's native_override. */
    static unsigned char zero_handler[64];
    hook_fx_switch(zero_handler, event);
    hook_fx_switch(NULL, event);
    assert(__atomic_load_n(&sc_pfx_routes[0].native_override, __ATOMIC_ACQUIRE) == 1);
    sc_pfx_instance_prepare(&sc_pfx_routes[0].dsp); /* the worker's part as well */
#endif
    cfx_value_original = (void *)fake_cfx_value;
    cfx_process_original = (void *)fake_cfx_process;
    cfx_control.node = cfx_nodes; cfx_control.spare = cfx_nodes + 1;
    __atomic_store_n(&cfx_engine_new, 1, __ATOMIC_RELEASE);
    __atomic_store_n(&cfx_render_rate, 48000u, __ATOMIC_RELEASE);
    unsigned cfx_overrides_mix = 0;
    cfx_overrides_mix = cfx_override_line(cfx_overrides_mix, "pioneer_fx_filter=filter");
    cfx_overrides_mix = cfx_override_line(cfx_overrides_mix, "pioneer_fx_echo=dub_echo");
    cfx_overrides_mix = cfx_override_line(cfx_overrides_mix, "pioneer_fx_wash=slip_roll");
    cfx_overrides_mix = cfx_override_line(cfx_overrides_mix, "pioneer_fx_noise=off");

    for (size_t i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++)
        if (!strcmp(engine_builds[i].name, sizeof(void *) == 8 ? "5.4.0-az04" : "5.4.0"))
            build = &engine_builds[i];
    assert(build && build->ls_stem_read_fn);
    ls_stem_read_original = fake_ls_stem_read;
    ls_single_original = rt_one_read;
    memset(ls_rt_pb, 0, sizeof ls_rt_pb);
    memset(ls_rt_sas, 0, sizeof ls_rt_sas);
    void *pb_ptr = ls_rt_pb;
    memcpy(ls_rt_sas + build->ls_sas_playback_state_off, &pb_ptr, sizeof pb_ptr);
    const float ls_gains[4] = {0.8f, 0.5f, 0.0f, 1.0f};
    for (unsigned k = 0; k < 4; k++)
        memcpy(ls_rt_sas + build->ls_sas_gain_off[k], &ls_gains[k], sizeof(float));
    struct ls_shm_header ls_hdr = {
        .magic = LS_MAGIC, .version = 1, .num_slots = 4,
        .max_slot_frames = LS_RT_MAX_FRAMES, .sample_rate = 48000,
        .channels = 2, .packed_stems = 4, .generation = 1,
        .active = 1, .total_frames = 1000000
    };
    memcpy(ls_rt_shm_bytes, &ls_hdr, sizeof ls_hdr);
    struct ls_shm_slot *ls_slot0 = (struct ls_shm_slot *)(ls_rt_shm_bytes + 64);
    ls_slot0->seq = 2;
    ls_slot0->generation = 1;
    ls_slot0->start_frame = 0;
    ls_slot0->frame_count = LS_RT_MAX_FRAMES;
    ls_slot0->packed_stems = 4;
    ls_slot0->sample_rate = 48000;
    ls_slot0->channels_flags = 2u | (1u << 16);
    ls_hook_decks[0].sas = ls_rt_sas;
    ls_hook_decks[0].slots[0].shm = (const struct ls_shm_region *)ls_rt_shm_bytes;
    ls_hook_decks[0].slots[0].bytes = sizeof ls_rt_shm_bytes;
    assert(ls_deck_memory(&ls_hook_decks[0]));
    ls_hook_decks[0].published_slot = 1;
    rt_solo_init();
#if !defined(__aarch64__)
    rt_sends_init();
    rt_sfx_init();
#endif

    static const int sizes[] = {64, 225, 256, MAX_FRAMES};
    enum { SIZES = sizeof sizes / sizeof *sizes, LAYOUTS = 3, BLOCKS = 700, PASSES = 4 };
    static unsigned long long best[SIZES][LAYOUTS][BLOCKS];
    unsigned misses = 0, blocks = 0, bt_rates_seen = 0;
    unsigned long long worst = 0, worst_budget = 1;
    event_calls = 0;
    /* Pass 0 makes the state resident, as Engine's locked memory is on a deck; the others are timed. */
    memset(&tg, 0, sizeof tg);
    memset(tg_player_smooth, 0, sizeof tg_player_smooth);
    tg.installed = 1;
    tg.player_mode = 1;
    __atomic_store_n(&tg_level, 0, __ATOMIC_RELAXED);
    for (int pass = 0; pass < PASSES; pass++)
        for (unsigned n = 0; n < SIZES; n++)
            for (int layout = 0; layout < LAYOUTS; layout++) { /* a player, a player in the four-deck layout, eight outputs */
                int frames = sizes[n], channels = layout == 2 ? 8 : 4;
                four_deck_pad_on = layout == 1;
                unsigned long long budget = (unsigned long long)frames * 1000000000ull / 96000ull;
                for (unsigned block = 0; block < BLOCKS; block++) { /* over 1 s at 48 kHz: the Bluetooth rate is measured */
                    static const float tg_gains[] = {0.5f, 0.8f, 1.2f, 1.0f};
                    uint32_t tg_bits;
                    memcpy(&tg_bits, &tg_gains[(block >> 5) & 3u], sizeof tg_bits);
                    __atomic_store_n(&tg_player_target_bits[block & 3u], tg_bits, __ATOMIC_RELAXED);
                    __atomic_store_n(&tg_level, (block & 1u) ? 0 : SC_TG_OFF, __ATOMIC_RELAXED);
                    __atomic_store_n(&pfx_time_ms, block / 48 % 2 ? 10u : 0u, __ATOMIC_RELEASE);
                    __atomic_store_n(&phono_mode[0], (int)((block / 32) % SC_PHONO_MODE_COUNT), __ATOMIC_RELAXED);
                    __atomic_store_n(&phono_mode[1], (int)(((block / 64) + 2u) % SC_PHONO_MODE_COUNT), __ATOMIC_RELAXED);
                    static const unsigned rates[] = {44100, 16000, 32000};
                    unsigned rate = rates[block / 64 % 3];
                    __atomic_store_n(&stream_rate, rate, __ATOMIC_RELAXED);
                    __atomic_add_fetch(&bt_encodes, 1, __ATOMIC_RELEASE); /* the speaker's encoder ran */
                    clock_ns += (unsigned long long)frames * 1000000000ull / 48000ull;
                    phase += (unsigned)frames;
                    /* Engine's thread turns the knob; the worker clears handed-back banks. */
                    /* and switches its Sweep FX button; Color FX Button = Per Sweep FX half the time (pioneer_fx_<type>=) */
                    static const int cfx_styles[] = {SC_PFX_FILTER, SC_PFX_DUB_ECHO, SC_PFX_SPACE, SC_PFX_FLANGER,
                                                     SC_PFX_CRUSH, SC_PFX_ECHO, SC_PFX_NOISE, SC_PFX_PITCH,
                                                     SC_PFX_REVERB, SC_PFX_SWEEP, SC_PFX_GATE_COMP, SC_PFX_AUTO_TUNE, SC_PFX_LOW_CUT_ECHO, SC_PFX_MOBIUS_SAW};
                    static const unsigned cfx_rates[] = {48000u, 96000u, 44100u};
                    cfx_control_type("Filter");
                    hook_cfx_value(&cfx_control, block / 16 % 3 ? 0.95f : 0.5f);
                    __atomic_store_n(&cfx_style, cfx_styles[block / 32 % (sizeof cfx_styles / sizeof *cfx_styles)], __ATOMIC_RELAXED);
                    __atomic_store_n(&cfx_overrides, block / 256 % 2 ? cfx_overrides_mix : 0u, __ATOMIC_RELAXED);
                    __atomic_store_n(&cfx_slot, CFX_SLOT_ALL, __ATOMIC_RELAXED);
                    __atomic_store_n(&cfx_render_rate, cfx_rates[block / 64 % (sizeof cfx_rates / sizeof *cfx_rates)], __ATOMIC_RELAXED);
                    sc_pfx_instance_prepare(&cfx_channels[0].dsp);
                    cfx_new_service(1, __atomic_load_n(&cfx_style, __ATOMIC_RELAXED), CFX_SLOT_ALL, 0);
                    { /* Mic FX: Reverb, Echo and off in turn on each microphone, in every pairing; Mic 2 over to AUX now and then */
                        static const int types[] = {SC_MFX_REVERB, SC_MFX_ECHO, SC_MFX_OFF};
                        const float amount = block / 32 % 2 ? 1.0f : 0.4f, seconds = block / 64 % 2 ? 0.5f : 0.25f;
                        uint32_t bits;
                        memcpy(&bits, &amount, sizeof bits);
                        __atomic_store_n(&mfx_amount_bits[0], bits, __ATOMIC_RELAXED);
                        const float amount2 = block / 48 % 2 ? 0.7f : 0.2f;
                        memcpy(&bits, &amount2, sizeof bits);
                        __atomic_store_n(&mfx_amount_bits[1], bits, __ATOMIC_RELAXED);
                        memcpy(&bits, &seconds, sizeof bits);
                        __atomic_store_n(&mfx_seconds_bits, bits, __ATOMIC_RELAXED);
                        __atomic_store_n(&mfx_type[0], types[block / 160 % 3], __ATOMIC_RELAXED);
                        __atomic_store_n(&mfx_type[1], types[block / 96 % 3], __ATOMIC_RELAXED);
                        __atomic_store_n(&aux_input_select, block / 256 % 2, __ATOMIC_RELEASE);
                    }
#if !defined(__aarch64__)
                    rt_sfx_press();
#endif
                    unsigned long long start = now_ns();
                    audio_block(channels, frames);
                    unsigned long long elapsed = now_ns() - start, *least = &best[n][layout][block];
                    if (bt_rate == rate) bt_rates_seen |= 1u << (block / 64 % 3);
                    if (cfx_channels[0].dsp.wet > cfx_peak) cfx_peak = cfx_channels[0].dsp.wet;
                    if (cfxn[0].g > cfx_peak) cfx_peak = cfxn[0].g;
                    if (pass && (pass == 1 || elapsed < *least)) *least = elapsed;
                    if (pass < PASSES - 1) continue;
                    blocks++;
                    if (*least > budget) misses++;
                    if (*least * worst_budget > worst * budget) { worst = *least; worst_budget = budget; }
                }
            }
    assert(bt_render == 48000 && bt_idle < BT_IDLE && bt_rates_seen == 7); /* all three Bluetooth paths ran */
    assert(rt_mic_wet); /* and so did the Mic FX */
    assert(rt_mods_played > blocks && rt_sound.mod[0].starved > 10 && rt_sound.lim.rate == 48000); /* and the Mods */
#if !defined(__aarch64__)
    assert(rt_sfx_reads && rt_sfx_rang > rt_sfx_blocks && rt_sfx_as_one > rt_sfx_blocks / 4); /* and the Stems FX */
    stem_fx_settings(0);
#endif
    assert(event_calls == (unsigned)(PASSES * SIZES * LAYOUTS * BLOCKS * 17));
    assert(rt_solo_events == (unsigned)(PASSES * SIZES * LAYOUTS * BLOCKS));
#if !defined(__aarch64__)
    assert(rt_sends_stock == PASSES * SIZES && sends_lean == PASSES * SIZES * LAYOUTS * BLOCKS - rt_sends_stock); /* the mixer's sends: only the first block of each length goes the official way */
    assert(sc_pfx_routes[0].dsp.mode == SC_PFX_FLANGER && sc_pfx_routes[0].dsp.wet > 0.99f); /* and so did the Jet Flanger */
    {
        pthread_attr_t attr;
        pthread_t ctl;
        struct sched_param sp = { .sched_priority = 49 };
        int fifo = !pthread_attr_init(&attr) && !pthread_attr_setinheritsched(&attr, PTHREAD_EXPLICIT_SCHED) &&
                   !pthread_attr_setschedpolicy(&attr, SCHED_FIFO) && !pthread_attr_setschedparam(&attr, &sp) &&
                   !pthread_create(&ctl, &attr, rt_contended_controls, NULL);
        if (!fifo) assert(!pthread_create(&ctl, NULL, rt_contended_controls, NULL));
        assert(!pthread_join(ctl, NULL));
        pthread_attr_destroy(&attr);
        assert(rt_ctl_left == RT_CTL_ROUNDS && rt_ctl_restored == RT_CTL_ROUNDS && rt_ctl_applied == RT_CTL_ROUNDS);
        assert(rt_ctl_mix_calls == RT_CTL_ROUNDS); /* one stock Mix call per round: the give-back at the Type change */
        printf("rt-callback contended control hooks: thread=%s rounds=%u calls=%u left_for_next_block=%u stock_mix_back_at_type=%u "
               "applied_by_next_block=%u stock_mix_calls=%u worst_ns=%llu banned=%u %s\n", fifo ? "SCHED_FIFO-49" : "default(no privilege)",
               (unsigned)RT_CTL_ROUNDS, rt_ctl_calls, rt_ctl_left, rt_ctl_restored, rt_ctl_applied, rt_ctl_mix_calls, rt_ctl_worst, banned, banned_name);
    }
#endif
    assert(cfx_peak > 0.85f); /* and a channel knob's Color FX */
    assert(tg_player_smooth[0].init == 1);
    tg.installed = 0;
    tg.player_mode = 0;
    __atomic_store_n(&tg_level, SC_TG_OFF, __ATOMIC_RELAXED);
    /* A Color FX render-rate change (round-2 review, P2): the banks are emptied in steps of SC_PFX_CLEAR_BUDGET floats per callback while
     * the wet path is silent, so no block of a rate sequence 96 -> 44.1 -> 48 -> 96 -> 0 kHz does more than the usual work (a one-shot
     * clear wrote 786 KB in one block). Same rules as above: nothing banned in the callback, every block inside its budget (least of
     * three passes), and the banks do take the last rate. test_color_fx_work.c counts the bytes. */
    {
        enum { RC_FRAMES = 225, RC_BLOCKS = 1800, RC_PASSES = 3 };
        static const unsigned rc_rates[] = {96000, 44100, 48000, 96000, 0};
        static unsigned long long rc_best[RC_BLOCKS];
        unsigned long long rc_budget = (unsigned long long)RC_FRAMES * 1000000000ull / 96000ull, rc_worst = 0;
        unsigned rc_misses = 0;
        const int saved_engine = __atomic_load_n(&cfx_engine_new, __ATOMIC_ACQUIRE);

        /* Round-2 coverage runs with the classic engine. The merged lane also exercises the new
         * engine above, so this stage must keep its original classic-bank assertions. */
        __atomic_store_n(&cfx_engine_new, 0, __ATOMIC_RELEASE);
        for (int pass = 0; pass < RC_PASSES; pass++) {
            fresh_cfxn();
            fresh_instance(&cfx_channels[0].dsp);
            __atomic_store_n(&cfx_style, SC_PFX_SPACE, __ATOMIC_RELAXED);
            __atomic_store_n(&cfx_overrides, 0u, __ATOMIC_RELAXED);
            __atomic_store_n(&cfx_slot, CFX_SLOT_ALL, __ATOMIC_RELAXED);
            cfx_channels[0].dsp_post = 0;
            cfx_channels[0].dsp_time = 0.5f;
            cfx_control_type("Filter");
            hook_cfx_value(&cfx_control, 0.95f);
            for (unsigned block = 0; block < RC_BLOCKS; block++) {
                __atomic_store_n(&cfx_render_rate, rc_rates[block / 360 % 5], __ATOMIC_RELAXED);
                for (int ch = 0; ch < 2; ch++)
                    for (int i = 0; i < RC_FRAMES; i++) buffers[ch][i] = 0.3f * wave[(phase + (unsigned)i * (unsigned)(ch + 3)) & (WAVE - 1)];
                phase += RC_FRAMES;
                sc_pfx_instance_prepare(&cfx_channels[0].dsp);
                unsigned long long start = now_ns();
                rt_copy_bytes = 0;
                rt_copy_max = 0;
                in_audio = 1;
                hook_cfx_process(cfx_nodes, 2, pair, 2, pair, RC_FRAMES, NULL, NULL);
                hook_cfx_process(cfx_nodes + 1, 2, pair, 2, pair, RC_FRAMES, NULL, NULL); /* Space plays after the fader */
                in_audio = 0;
                assert(rt_copy_bytes <= 65536u);
                unsigned long long elapsed = now_ns() - start;
                if (!pass || elapsed < rc_best[block]) rc_best[block] = elapsed;
            }
        }
        for (unsigned block = 0; block < RC_BLOCKS; block++) {
            if (rc_best[block] > rc_budget) rc_misses++;
            if (rc_best[block] > rc_worst) rc_worst = rc_best[block];
        }
        if (RT_NATIVE_TIMING) assert(rc_misses == 0);
        assert(cfx_channels[0].dsp.current && cfx_channels[0].dsp.mode == SC_PFX_SPACE && cfx_channels[0].dsp.wet > 0.5f); /* it really played */
        assert(cfx_channels[0].dsp.rate == 0 && cfx_channels[0].dsp.rate_use == 0 && cfx_channels[0].dsp.duck == 0.0f);
        printf("rt-callback classic Color FX rate changes: blocks=%u misses=%u worst_ns=%llu of budget_ns=%llu\n", (unsigned)RC_BLOCKS, rc_misses, rc_worst, rc_budget);
        misses += rc_misses;

        /* New-engine coverage uses the same rate sequence and bulk-copy guard. The worker prepares
         * each requested bank off the audio thread, while the callback only fades between banks. */
        __atomic_store_n(&cfx_engine_new, 1, __ATOMIC_RELEASE);
        rc_misses = 0;
        rc_worst = 0;
        fresh_cfxn();
        fresh_instance(&cfx_channels[0].dsp);
        __atomic_store_n(&cfx_style, SC_PFX_SPACE, __ATOMIC_RELAXED);
        __atomic_store_n(&cfx_overrides, 0u, __ATOMIC_RELAXED);
        __atomic_store_n(&cfx_slot, CFX_SLOT_ALL, __ATOMIC_RELAXED);
        cfx_control_type("Filter");
        hook_cfx_value(&cfx_control, 0.95f);
        for (int pass = 0; pass < RC_PASSES; pass++) {
            fresh_cfxn();
            fresh_instance(&cfx_channels[0].dsp);
            hook_cfx_value(&cfx_control, 0.95f);
            for (unsigned block = 0; block < RC_BLOCKS; block++) {
                const unsigned rate = block < 360 ? 0u : (block < 720 ? 48000u : (block < 1080 ? 96000u : 44100u));
                __atomic_store_n(&cfx_render_rate, rate, __ATOMIC_RELAXED);
                cfx_new_service(1, SC_PFX_SPACE, CFX_SLOT_ALL, 0);
                for (int ch = 0; ch < 2; ch++)
                    for (int i = 0; i < RC_FRAMES; i++) buffers[ch][i] = 0.3f * wave[(phase + (unsigned)i * (unsigned)(ch + 3)) & (WAVE - 1)];
                phase += RC_FRAMES;
                unsigned long long start = now_ns();
                rt_copy_bytes = 0;
                rt_copy_max = 0;
                in_audio = 1;
                hook_cfx_process(cfx_nodes, 2, pair, 2, pair, RC_FRAMES, NULL, NULL);
                hook_cfx_process(cfx_nodes + 1, 2, pair, 2, pair, RC_FRAMES, NULL, NULL);
                in_audio = 0;
                assert(rt_copy_bytes <= 65536u);
                unsigned long long elapsed = now_ns() - start;
                if (!pass || elapsed < rc_best[block]) rc_best[block] = elapsed;
            }
        }
        for (unsigned block = 0; block < RC_BLOCKS; block++) {
            if (rc_best[block] > rc_budget) rc_misses++;
            if (rc_best[block] > rc_worst) rc_worst = rc_best[block];
        }
        if (RT_NATIVE_TIMING) assert(rc_misses == 0);
        assert(cfxn[0].live && cfxn[0].bank[cfxn[0].live - 1].effect == CFX_SPACE);
        assert(cfxn[0].bank[cfxn[0].live - 1].rate == 44100u);
        assert(!cfx_channels[0].dsp.current);
        printf("rt-callback new Color FX rate changes: blocks=%u misses=%u worst_ns=%llu of budget_ns=%llu\n", (unsigned)RC_BLOCKS, rc_misses, rc_worst, rc_budget);
        misses += rc_misses;
        __atomic_store_n(&cfx_engine_new, saved_engine, __ATOMIC_RELEASE);
    }
    alsa_pcm_forget_capture(&rt_capture_handle);
    unlink(product_path);
    assert(rt_kl_named > 100 && rt_kl_looked > 1000 && !rt_kl_missed); /* the speed that stands is the one the reader has */
    fprintf(stderr, "rt-callback key lock turns: %u shorter blocks, %u longer, %u read as a turn\n", rt_kl_shorter, rt_kl_longer, rt_kl_turned);
    if (!trip) assert(rt_kl_shorter > 1000 && rt_kl_longer > 1000 && rt_kl_turned > 1000); /* both lengths came, in the hook */
    if (!trip) assert(rt_keys_held >= 4u * SIZES && rt_keys_held <= 4u * SIZES * PASSES && rt_keys_told > 100u * rt_keys_held); /* once each time, and told in every block */
    fprintf(stderr, "rt-callback second positions: told the speed %u times, anything else %u times\n", rt_slip_speeds, rt_slip_others);
    if (!trip) assert(rt_slip_speeds > 100000 / 64 && rt_slip_others >= 4 && rt_slip_others < 2 * rt_slip_speeds); /* the four decks' second positions go with their records, two of which come and go */
    if (!trip) assert(rt_dvs_read > 100000 && rt_dvs_not < rt_dvs_read / 50); /* the clean reading is what they get */
    if (!trip) { /* what that reading costs by itself: four decks on records with Key Lock, a block of 225 frames, the best of a few hundred */
        enum { FRAMES = 225 };
        dvs_keys = 15u;
        for (unsigned d = 0; d < 4; d++) dvs_readers[d] = &rt_dvs_readers[d];
        for (int channels = 2; channels <= 8; channels += 6) {
            unsigned long long best_ns = ~0ull, engine_ns = ~0ull;
            for (int i = 0; i < 400; i++) {
                const unsigned long long t0 = now_ns();
                for (unsigned d = 0; d < 4; d++) rt_dvs_deck(d, FRAMES, channels);
                const unsigned long long t1 = now_ns();
                song_on = 0;
                for (unsigned d = 0; d < 4; d++) rt_dvs_deck(d, FRAMES, channels);
                song_on = 1;
                const unsigned long long t2 = now_ns();
                if (t1 - t0 < best_ns) best_ns = t1 - t0;
                if (t2 - t1 < engine_ns) engine_ns = t2 - t1;
            }
            printf("rt-callback key lock on four records, %d channels each: %llu ns of a block of %llu ns (%.2f %%), without the filter %llu ns\n", channels, best_ns, FRAMES * 1000000000ull / 44100ull,
                   100.0 * (double)best_ns / (FRAMES * 1e9 / 44100.0), engine_ns);
            if (RT_NATIVE_TIMING) assert(best_ns * 12 < FRAMES * 1000000000ull / 44100ull); /* a unit's core is 3.2 times slower: a quarter of a block there at the most */
        }
        dvs_keys = 0;
    }
    printf("rt-callback blocks=%u misses=%u worst_ns=%llu of budget_ns=%llu banned=%u %s\n", blocks, misses, worst, worst_budget, banned, banned_name);
    if (trip) return banned && !strcmp(banned_name, "usleep") ? EXIT_SUCCESS : EXIT_FAILURE;
    return banned || (RT_NATIVE_TIMING && misses) ? EXIT_FAILURE : EXIT_SUCCESS;
}
