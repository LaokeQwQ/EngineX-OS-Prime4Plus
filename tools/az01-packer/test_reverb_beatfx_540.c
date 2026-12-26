/* #509 (and #207 / #369), sandbox only, never shipped or preloaded on a deck: drives Engine 5.4.0's own
 * Beat FX Reverb (Classic) through the FX unit's per-block process function, offline, and compares the
 * hook's code at the decay formula with the original two instructions put back (stock), on the output.
 *   bash tools/az01-packer/test_reverb_beatfx_sandbox.sh <new-private-dir>
 *
 * Engine 5.4.0 armhf, PRIME 4 (JC11) only: every address below belongs to that build (BuildID cc223c87...).
 * As in test_reverb_native.c (5.3.0), the unit and its event handlers are found through operator new. The
 * effect switch completes only once its fades have run in process(), so blocks run between the CHANGE
 * events: an offline replay that sends CHANGE, TURN_ON, MIX and PARAMETER back to back stays dry.
 *
 * #509: held over music at the top of the Time knob, the #207 decay (0.99) settled 7 dB above stock's top
 * (0.90) and drove the output past full scale. The hook now scales the DSP's input send above stock's top
 * decay, so the held level stays at stock's while the tail keeps its length. Round 4: Classic is the only type
 * that reaches the formula and the only one scaled; the other five effects are checked to stay stock. */
#define _GNU_SOURCE
#include <fcntl.h>
#include <link.h>
#include <math.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>
#include "reverb_time.h"

enum { UNIT_PROCESS = 0xf49c2c, UNIT_VTABLE = 0x2c8cf74,
       TURN_OFF = 0xf315ec, TURN_ON = 0xf31618, MIX = 0xf31644, PARAMETER = 0xf3169c, CHANGE = 0xf316f4,
       REVERB_SITE = 0x1825ac8, BLOCK = 128, MAX_ALLOCS = 262144 };
static const unsigned char BUILD_ID[20] = "\xcc\x22\x3c\x87\x41\xb4\x65\xa4\x9a\x98\x36\x19\xba\xe9\xfa\xb0\xbc\x13\x29\x58";

static void *allocs[MAX_ALLOCS];
static unsigned count;
static uintptr_t base;
static int build_ok;
void *_Znwj(size_t n) {
    void *p = malloc(n);
    unsigned i = __atomic_fetch_add(&count, 1, __ATOMIC_RELAXED);
    if (i < MAX_ALLOCS) __atomic_store_n(&allocs[i], p, __ATOMIC_RELEASE);
    return p;
}
static int main_image(struct dl_phdr_info *info, size_t n, void *arg) {
    (void)n; (void)arg;
    base = info->dlpi_addr;
    for (int i = 0; i < info->dlpi_phnum; ++i) {
        const ElfW(Phdr) *ph = &info->dlpi_phdr[i];
        if (ph->p_type != PT_NOTE) continue;
        const char *p = (const char *)(base + ph->p_vaddr), *end = p + ph->p_memsz;
        while (p + 12 <= end) {
            uint32_t nsz, dsz, type;
            memcpy(&nsz, p, 4); memcpy(&dsz, p + 4, 4); memcpy(&type, p + 8, 4);
            const char *name = p + 12, *desc = name + ((nsz + 3) & ~3u);
            if (type == 3 && nsz == 4 && !memcmp(name, "GNU", 4) && dsz == 20 && !memcmp(desc, BUILD_ID, 20)) build_ok = 1;
            p = desc + ((dsz + 3) & ~3u);
        }
    }
    return 1;
}

typedef void (*event_fn)(void *, const void *);
typedef void (*unit_fn)(void *, int, float **, int, float **, int);
static char *unit, *dsp;
static struct { void *object; uintptr_t dispatcher; } handlers[32];
static unsigned handler_count;
static int failures;
static const double rate_hz = 44100;
#define CHECK(ok, ...) do { int pass_ = (ok); if (!pass_) ++failures; \
    fprintf(stderr, "BFXREVERB %s|", pass_ ? "PASS" : "FAIL"); fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); } while (0)

static int readw(int fd, uintptr_t at, uint32_t *out) { return pread(fd, out, 4, (off_t)at) == 4; }
static int named_reverb(int fd, uint32_t e) {
    uint32_t vt = 0, name = 0, len = 0; char text[6];
    if (!readw(fd, e, &vt) || !vt || !readw(fd, e + 0x2c, &len) || len != 6 || !readw(fd, e + 0x28, &name) || !name) return 0;
    return pread(fd, text, 6, (off_t)name) == 6 && !memcmp(text, "Reverb", 6);
}
/* The FX unit whose effect collection holds Reverb, and its event handlers by dispatcher. */
static int find_unit(void) {
    unsigned limit = __atomic_load_n(&count, __ATOMIC_ACQUIRE);
    if (limit > MAX_ALLOCS) limit = MAX_ALLOCS;
    int fd = open("/proc/self/mem", O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    for (unsigned i = 0; i < limit && !unit; ++i) {
        uintptr_t p = (uintptr_t)__atomic_load_n(&allocs[i], __ATOMIC_ACQUIRE);
        uint32_t vt = 0, col = 0, b = 0, e = 0, x = 0;
        if (!p || !readw(fd, p, &vt) || vt != base + UNIT_VTABLE || !readw(fd, p + 0x28, &col) || !col ||
            !readw(fd, col + 4, &b) || !readw(fd, col + 8, &e) || !b || e < b || e - b > 512) continue;
        for (uint32_t q = b; q < e && !unit; q += 4)
            if (readw(fd, q, &x) && x && named_reverb(fd, x)) unit = (char *)p;
    }
    for (unsigned i = 0; unit && i < limit && handler_count < 32; ++i) {
        uintptr_t p = (uintptr_t)__atomic_load_n(&allocs[i], __ATOMIC_ACQUIRE);
        uint32_t owner = 0, vt = 0, fn = 0;
        if (!p || !readw(fd, p + 0x0c, &owner) || owner != (uintptr_t)unit || !readw(fd, p, &vt) ||
            vt < base + 0x2c00000 || vt > base + 0x2d00000 || !readw(fd, vt + 8, &fn)) continue;
        handlers[handler_count].object = (void *)p;
        handlers[handler_count++].dispatcher = fn - base;
    }
    close(fd);
    return unit != NULL;
}
static const char *fx_name = "Reverb"; /* the effect the events name */
static void send(uintptr_t dispatcher, float value) {
    const char *np = fx_name;
    unsigned char e[64] = {0};
    unsigned length = (unsigned)strlen(fx_name);
    memcpy(e + 8, &np, 4);
    if (dispatcher == MIX) memcpy(e + 0x0c, &value, 4); else memcpy(e + 12, &length, 4);
    memcpy(e + 0x20, &value, 4);
    for (unsigned i = 0; i < handler_count; ++i)
        if (handlers[i].dispatcher == dispatcher) { ((event_fn)(base + dispatcher))(handlers[i].object, e); return; }
    CHECK(0, "no handler for dispatcher %#lx", (unsigned long)dispatcher);
}

static unsigned lcg = 12345;
static float amp = 0.5f; /* uniform noise, peaks at -6 dBFS: loud music */
static float noise(void) { lcg = lcg * 1664525u + 1013904223u; return amp * (float)((int)(lcg >> 8) % 65536 - 32768) / 32768.0f; }
struct level { double peak, power, pl, pr, edge, interior; unsigned over, n; int finite; };
/* `blocks` blocks of noise (loud) or silence. Second differences at block edges against the interior: a parameter
 * step that the DSP does not ramp shows at the first samples after the event's edge (`events` marks those blocks). */
static float prev[2][2];
static struct level run_blocks(unsigned blocks, int loud, const unsigned char *events) {
    struct level v = {0, 0, 0, 0, 0, 0, 0, 0, 1};
    double edge_n = 0, int_n = 0;
    for (unsigned k = 0; k < blocks; ++k) {
        float il[BLOCK], ir[BLOCK], ol[BLOCK], orr[BLOCK]; float *in[2] = {il, ir}, *out[2] = {ol, orr};
        for (unsigned i = 0; i < BLOCK; ++i) { il[i] = loud ? noise() : 0.0f; ir[i] = loud ? noise() : 0.0f; }
        ((unit_fn)(base + UNIT_PROCESS))(unit, 2, in, 2, out, BLOCK);
        for (unsigned i = 0; i < BLOCK; ++i) {
            const float *o[2] = {ol, orr};
            for (int c = 0; c < 2; ++c) {
                float x = o[c][i];
                if (!isfinite(x)) v.finite = 0;
                if (fabsf(x) > v.peak) v.peak = fabsf(x);
                if (fabsf(x) > 1.0f) v.over++;
                v.power += (double)x * x;
                if (c) v.pr += (double)x * x; else v.pl += (double)x * x;
                double d2 = (double)x - 2.0 * prev[c][1] + prev[c][0];
                prev[c][0] = prev[c][1]; prev[c][1] = x;
                if (i < 2) { if (events && events[k]) { v.edge += d2 * d2; edge_n++; } }
                else { v.interior += d2 * d2; int_n++; }
            }
        }
        v.n += BLOCK;
    }
    v.power /= 2.0 * (v.n ? v.n : 1);
    v.pl /= v.n ? v.n : 1;
    v.pr /= v.n ? v.n : 1;
    v.edge = edge_n ? v.edge / edge_n : 0;
    v.interior = int_n ? v.interior / int_n : 0;
    return v;
}
static unsigned secs(double s) { return (unsigned)(s * rate_hz / BLOCK + 0.5); }
static struct level run(double seconds, int loud) { return run_blocks(secs(seconds), loud, NULL); }
static double db(double p) { return 10 * log10(p > 1e-30 ? p : 1e-30); }
static double loud_ch(struct level v) { return db(v.pl > v.pr ? v.pl : v.pr); } /* the louder channel */

static char *current_effect(void) { return *(char **)(*(char **)(unit + 0x290) + 0x18); }
static int is_named(char *e, const char *name) {
    return e && *(unsigned *)(e + 0x2c) == strlen(name) && !memcmp(*(char **)(e + 0x28), name, strlen(name));
}
static int select_effect(const char *name) {
    fx_name = name;
    for (int tries = 0; tries < 16; ++tries) {
        if (is_named(current_effect(), name) && tries) return 1;
        send(CHANGE, 0);
        run(0.5, 0);
    }
    return 0;
}
static int select_reverb(void) { return select_effect("Reverb"); }
static float decay_now(void) { return *(float *)(dsp + 0x194); }
static float send_target(void) { return *(float *)(dsp + 0x610); }
static void turn_on(void) { send(TURN_ON, 0); send(MIX, 1.0f); }
/* Quiet between measurements: the shortest decay, FX off, then on at mix 1.0 with the knob given. */
static void flush(float knob) {
    send(PARAMETER, 0.0f);
    send(TURN_OFF, 0);
    run(1.5, 0);
    turn_on();
    send(PARAMETER, knob);
    run(0.3, 0);
}

static uint32_t patched[2];
static const uint32_t stock_words[2] = {0xee377a67, 0xed9f8a5f};
static volatile uint32_t *mode_word;
static void write_site(const uint32_t words[2]) {
    uintptr_t at = base + REVERB_SITE;
    mprotect((void *)(at & ~4095ul), 4096, PROT_READ | PROT_WRITE | PROT_EXEC);
    memcpy((void *)at, words, 8);
    mprotect((void *)(at & ~4095ul), 4096, PROT_READ | PROT_EXEC);
    __builtin___clear_cache((char *)at, (char *)at + 8);
}
/* The level a Reverb held on over loud music settles at: 20 s to settle, 10 s measured (mix 1.0 is all wet). */
static struct level held(float knob) {
    flush(knob);
    lcg = 777;
    run(20, 1);
    return run(10, 1);
}
/* Half a second of noise, then silence: seconds until the output stays 60 dB below the burst. */
static double rt60(float knob, double seconds) {
    flush(knob);
    lcg = 12345;
    struct level burst = run(0.5, 1);
    double last = 0;
    for (double t = 0; t < seconds; t += 0.05)
        if (run(0.05, 0).power > burst.power * 1e-6) last = t + 0.05;
    return last;
}
/* An encoder sweep over a ringing tail with input running: one 8-bit code per 4 ms from a to b. */
static double sweep_edges(float a, float b) {
    flush(a);
    lcg = 4242;
    run(1.0, 1);
    int ca = (int)lrintf(a * 255), cb = (int)lrintf(b * 255), dir = cb > ca ? 1 : -1, c = ca;
    double edge = 0, interior = 0, next = 0, t = 0; unsigned n = 0, blocks = 0;
    while (c != cb) {
        unsigned char ev = 0;
        if (t >= next) { c += dir; send(PARAMETER, (float)c / 255.0f); ev = 1; next += 0.004; }
        struct level v = run_blocks(1, 1, &ev);
        if (ev) { edge += v.edge; n++; }
        interior += v.interior;
        blocks++;
        t += BLOCK / rate_hz;
    }
    return db((edge / n) / (interior / blocks));
}

static void *test(void *unused) {
    (void)unused;
    sleep(12);
    if (!build_ok) { CHECK(0, "Engine 5.4.0 Gen-1 (BuildID cc223c87...)"); goto out; }
    if (!find_unit()) { CHECK(0, "the FX unit that owns Reverb"); goto out; }
    memcpy(patched, (void *)(base + REVERB_SITE), 8);
    CHECK(patched[0] == 0xe51ff004, "the hook's jump is at the formula (%#x)", patched[0]);
    if (patched[0] != 0xe51ff004) goto out;
    {
        const uint32_t *code = (const uint32_t *)(uintptr_t)patched[1];
        unsigned at = 0;
        for (unsigned i = 0; i < SC_REVERB_CODE_WORDS && !at; ++i) if (code[i] == 0xe51ff004u) at = i + 2;
        CHECK(at, "the code's resume jump");
        if (!at) goto out;
        mode_word = (volatile uint32_t *)(uintptr_t)code[at];
    }
    unit[0x2ad] = 1; /* the unit is assigned to a channel */
    CHECK(select_reverb(), "Reverb selected");
    dsp = *(char **)(current_effect() + 0x68);
    turn_on();
    run(0.3, 0);
    CHECK(((int *)dsp)[0xe] == 0 && ((int *)dsp)[0xf] == 0 && send_target() == 1.0f, "Reverb on (send %g) and the Classic type", send_target());

    /* 1. The formula: stock's top 0.90; the hook's 0.99 (the hooked path runs), and the send target it writes. */
    write_site(stock_words);
    send(PARAMETER, 1.0f); run(0.05, 0);
    float stock_top = decay_now(), stock_send = send_target();
    write_site(patched);
    send(PARAMETER, 1.0f); run(0.05, 0);
    float top = decay_now(), top_send = send_target();
    send(PARAMETER, 0.86f); run(0.05, 0);
    float knee_send = send_target();
    CHECK(fabsf(stock_top - 0.90f) < 1e-5f && stock_send == 1.0f, "stock: decay at 100%% %.4f, send %.4f", stock_top, stock_send);
    CHECK(fabsf(top - SC_REVERB_TIME_MAX) < 1e-5f && fabsf(top_send - sc_reverb_send_gain(top)) < 1e-6f && knee_send == 1.0f,
          "hooked: decay at 100%% %.4f, send %.4f (%.2f dB), at 86%% send %.4f", top, top_send, 20 * log10(top_send), knee_send);

    /* 2. Wet: a burst, then silence. */
    flush(1.0f);
    run(0.5, 1);
    struct level tail = run(1.0, 0);
    CHECK(tail.power > 1e-6, "wet: the tail after a burst %.1f dBFS", db(tail.power));

    /* 3. #509: held over loud input, never above stock's top level; with input 2 dB lower (where stock's top
     * peaks below full scale) no sample past full scale. */
    write_site(stock_words);
    struct level s100 = held(1.0f), s80 = held(0.80f);
    amp = 0.4f;
    struct level s100q = held(1.0f);
    amp = 0.5f;
    write_site(patched);
    struct level p100 = held(1.0f), p95 = held(0.95f), p80 = held(0.80f);
    amp = 0.4f;
    struct level p100q = held(1.0f);
    amp = 0.5f;
    CHECK(s100.finite && p100.finite && p95.finite && p100q.finite, "finite");
    CHECK(db(p100.power) <= db(s100.power) + 0.3 && db(p95.power) <= db(s100.power) + 0.3 &&
          loud_ch(p100) <= loud_ch(s100) + 0.3 && loud_ch(p95) <= loud_ch(s100) + 0.3,
          "held at 100%%: %.2f dB, at 95%%: %.2f dB (stock's top %.2f dB); louder channel %.2f / %.2f dB (stock %.2f dB)",
          db(p100.power), db(p95.power), db(s100.power), loud_ch(p100), loud_ch(p95), loud_ch(s100));
    CHECK(20 * log10(p100q.peak) <= 20 * log10(s100q.peak) + 0.5 && p100q.over == 0 && s100q.over == 0,
          "held peak at 100%%, input peaks -8 dBFS: %.2f dBFS, %u samples over full scale (stock %.2f dBFS, %u); at -6 dBFS %.2f (stock %.2f)",
          20 * log10(p100q.peak), p100q.over, 20 * log10(s100q.peak), s100q.over, 20 * log10(p100.peak), 20 * log10(s100.peak));
    CHECK(fabs(db(p80.power) - db(s80.power)) < 0.05, "held at 80%% (below the knee) as stock: %.3f / %.3f dB",
          db(p80.power), db(s80.power));

    /* 4. #207: the tail keeps its length (a level, not a decay, change). */
    double t100 = rt60(1.0f, 45);
    CHECK(t100 >= 20 && t100 <= 40, "100%% tail %.1f s", t100);

    /* 5. #369: every FX-OFF tail mode keeps its decay, the send is muted while off and back on after. */
    static const float off_decay[] = {0.90f, 0.942f, 0.963f, 0.975f};
    for (uint32_t m = 0; m < 4; ++m) {
        __atomic_store_n(mode_word, m, __ATOMIC_RELEASE);
        flush(1.0f);
        run(0.5, 1);
        send(TURN_OFF, 0); run(0.05, 0);
        float d_off = decay_now(), s_off = send_target();
        turn_on(); run(0.05, 0);
        float s_on = send_target();
        CHECK(fabsf(d_off - off_decay[m]) < 1e-4f && s_off == 0.0f && fabsf(s_on - top_send) < 1e-6f,
              "tail mode %u: off decay %.4f, send off %.4f, on again %.4f", m, d_off, s_off, s_on);
    }
    __atomic_store_n(mode_word, SC_REVERB_OFF_STOCK, __ATOMIC_RELEASE);

    /* 6. Knob moves add no edge clicks beyond stock's own (the send moves through Engine's per-block ramp). */
    write_site(stock_words);
    double s_up = sweep_edges(0.80f, 1.0f), s_down = sweep_edges(1.0f, 0.80f);
    write_site(patched);
    double p_up = sweep_edges(0.80f, 1.0f), p_down = sweep_edges(1.0f, 0.80f);
    CHECK(p_up <= s_up + 2.0 && p_down <= s_down + 2.0, "knob-step edges over the interior: up %+.1f dB, down %+.1f dB (stock %+.1f, %+.1f)",
          p_up, p_down, s_up, s_down);

    /* 7. #509 round 4: the other five effects of this DSP (Swell 1, LFO 4, Reverse 5, Drop 7, Rise 8). In 5.4.0 only
     * Classic reaches the decay formula, and the send gain is calibrated and gated for Classic alone: with the hook,
     * each of them must keep stock's send (1.0), settle no louder than stock (louder channel, 0.5 dB for LFO Verb's
     * modulation phase) and keep stock's FX-OFF decay in every #369 mode. Drop and Rise stay silent offline. */
    static const char *const others[] = {"Swell Verb", "LFO Verb", "Reverse Verb", "Reverb Drop", "Reverb Rise"};
    static const float knobs[] = {1.0f, 0.95f, 0.92f};
    for (unsigned i = 0; i < sizeof others / sizeof *others; ++i) {
        if (!select_effect(others[i])) { CHECK(0, "%s selected", others[i]); continue; }
        dsp = *(char **)(current_effect() + 0x68);
        turn_on(); run(0.3, 0);
        int type = ((int *)dsp)[0xe];
        float sends[3]; double over_db = -1e9, s_db[3], p_db[3];
        for (unsigned k = 0; k < 3; ++k) {
            write_site(stock_words);
            struct level st = held(knobs[k]);
            write_site(patched);
            flush(knobs[k]);
            sends[k] = send_target();
            lcg = 777;
            run(20, 1);
            struct level hk = run(10, 1);
            s_db[k] = loud_ch(st); p_db[k] = loud_ch(hk);
            if (p_db[k] - s_db[k] > over_db) over_db = p_db[k] - s_db[k];
        }
        float off_stock, off_hook[4];
        write_site(stock_words);
        flush(1.0f); send(TURN_OFF, 0); run(0.05, 0); off_stock = decay_now();
        write_site(patched);
        int off_same = 1;
        for (uint32_t m = 0; m < 4; ++m) {
            __atomic_store_n(mode_word, m, __ATOMIC_RELEASE);
            flush(1.0f); send(TURN_OFF, 0); run(0.05, 0); off_hook[m] = decay_now();
            if (off_hook[m] != off_stock) off_same = 0;
        }
        __atomic_store_n(mode_word, SC_REVERB_OFF_STOCK, __ATOMIC_RELEASE);
        CHECK(type != 0 && sends[0] == 1.0f && sends[1] == 1.0f && sends[2] == 1.0f && over_db <= 0.5 && off_same,
              "%s (type %d): send %.4f/%.4f/%.4f at 100/95/92%%, held %.2f/%.2f/%.2f dB (stock %.2f/%.2f/%.2f), OFF decay %.4f in all modes (stock %.4f)",
              others[i], type, sends[0], sends[1], sends[2], p_db[0], p_db[1], p_db[2], s_db[0], s_db[1], s_db[2], off_hook[3], off_stock);
    }
out:
    fprintf(stderr, "BFXREVERB done|%s\n", failures ? "FAIL" : "PASS");
    fflush(stderr);
    _exit(0);
}
__attribute__((constructor)) static void start(void) {
    char exe[128] = {0}; ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1);
    if (n <= 0 || !strstr(exe, "/Engine/Engine")) return;
    dl_iterate_phdr(main_image, NULL);
    pthread_t t; if (!pthread_create(&t, NULL, test, NULL)) pthread_detach(t);
}
