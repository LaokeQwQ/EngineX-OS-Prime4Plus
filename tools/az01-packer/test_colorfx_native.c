/* Color FX on the channel filter knobs, sandbox only, never shipped or preloaded on a deck.
 * Run as FX_DRIVER=tools/az01-packer/test_colorfx_native.c FX_DRIVER_TAG=CFXNATIVE with
 * FX_PRODUCT=JC11|JC16|JP11|NH08|JP07 (Engine 5.3.0) or JP21|JP20|JC11S|NH08S|NH10 (Gen-2,
 * Engine 5.3.0-sclive4) (test_fx_selector_sandbox.sh). Every address below belongs to the build
 * picked by its BuildID. On Gen-2 the sandbox also needs Engine's SoC identity predicate stubbed,
 * as sclive-aux-hardware-fixture.c does: without the eFuse device Engine exits to "TestApp".
 *
 * Offline (the sandbox has no audio device): turns Engine's real SweepFxControl::setValue,
 * which the hook wraps, and renders noise through the real ChannelSweepFx nodes. Channel 1 is
 * rendered through the hooked process; channel 2 gets the same knob and input but is rendered
 * through a copy of stock's own entry, so the two are bit-identical exactly where the hook
 * leaves stock alone. Players (JP07) must have no Sweep FX control and no ready marker. */
#define _GNU_SOURCE
#include <elf.h>
#include <fcntl.h>
#include <link.h>
#include <math.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <time.h>
#include <unistd.h>

enum { BLOCK = 128 };
static const struct build { unsigned char id[20]; uintptr_t ctrl_vt, node_vt, set_value, process, identity; } builds[] = {
    {"\xbe\x53\x7e\x90\x81\x21\xe7\x61\x64\xdd\xbb\xf9\x73\x0d\x47\x2b\xa0\xb8\xf9\xd4", 0x2b1e478, 0x2b22f5c, 0xd8ba3c, 0xec127c, 0},
    {"\xb9\x46\xc3\xb8\xd9\x9d\x32\x99\x8c\x81\x97\xd5\xdc\x90\x5a\x6b\xdd\xaa\x5d\x2f", 0x2b9e0a0, 0x2ba23c8, 0xd9619c, 0xecdbd4, 0x3a6794},
    /* Engine 5.4.0 profiles used by the current release lane.  The node vtable is
     * discovered from the control's node pointer, so it is deliberately 0 here. */
    {"\xcc\x22\x3c\x87\x41\xb4\x65\xa4\x9a\x98\x36\x19\xba\xe9\xfa\xb0\xbc\x13\x29\x58", 0x2c8920c, 0, 0xe53d64, 0xfa87e8, 0},
    {"\x1e\x67\x2e\x73\x5d\xea\xef\x5f\x96\xf6\x6a\x89\xbd\x0c\x22\xfc\x79\x42\xf4\x7a", 0x2d0a96c, 0, 0xe632dc, 0xfb83a4, 0},
};
static const struct build *eng;
#define CTRL_VT (eng->ctrl_vt)
#define NODE_VT (eng->node_vt)
#define SET_VALUE (eng->set_value)
#define PROCESS (eng->process)
typedef void (*value_fn)(void *, float);
typedef void (*process_fn)(void *, int, float **, int, float **, int, void *, void *);

static void *allocs[65536];
static unsigned count;
static uintptr_t base;
/* SweepFxControl lives in a 108-byte shared_ptr block (object at +12), one per mixer channel. */
void *_Znwj(size_t n) {
    void *p = malloc(n);
    if (n == 108) {
        unsigned i = __atomic_fetch_add(&count, 1, __ATOMIC_RELAXED);
        if (i < 65536) __atomic_store_n(&allocs[i], p, __ATOMIC_RELEASE);
    }
    return p;
}
/* The main program (first object): its base and, from its GNU build-id note, its build. */
static int main_base(struct dl_phdr_info *info, size_t n, void *arg) {
    (void)n; (void)arg;
    base = info->dlpi_addr;
    for (unsigned p = 0; p < info->dlpi_phnum; ++p) {
        const ElfW(Phdr) *h = info->dlpi_phdr + p;
        const unsigned char *note = (const void *)(base + h->p_vaddr), *end = note + h->p_memsz;
        while (h->p_type == PT_NOTE && note + sizeof(ElfW(Nhdr)) <= end) {
            const ElfW(Nhdr) *nh = (const void *)note;
            size_t name = (nh->n_namesz + 3u) & ~3u, desc = (nh->n_descsz + 3u) & ~3u;
            note += sizeof *nh;
            if (nh->n_type == NT_GNU_BUILD_ID && nh->n_descsz == 20)
                for (unsigned i = 0; i < sizeof builds / sizeof *builds; ++i)
                    if (!memcmp(note + name, builds[i].id, 20)) eng = &builds[i];
            note += name + desc;
        }
    }
    return 1;
}

static int failures;
#define CHECK(ok, ...) do { int pass_ = (ok); if (!pass_) ++failures; \
    fprintf(stderr, "CFXNATIVE %s|", pass_ ? "PASS" : "FAIL"); fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); } while (0)

static char *controls[8];
static unsigned ncontrols;
static void find_controls(void) {
    unsigned limit = __atomic_load_n(&count, __ATOMIC_ACQUIRE);
    if (limit > 65536) limit = 65536;
    int fd = open("/proc/self/mem", O_RDONLY);
    for (unsigned i = 0; i < limit && ncontrols < 8; ++i) {
        uint32_t w[16], vt = 0;
        char *p = __atomic_load_n(&allocs[i], __ATOMIC_ACQUIRE);
        if (pread64(fd, w, sizeof w, (off64_t)(uintptr_t)(p + 12)) != sizeof w || w[0] != base + CTRL_VT) continue;
        if (pread64(fd, &vt, 4, (off64_t)w[14]) != 4 || (NODE_VT && vt != base + NODE_VT)) continue;
        controls[ncontrols++] = p + 12;
    }
    close(fd);
}
static void *node_of(unsigned k, int spare) { return *(void **)(controls[k] + (spare ? 0x3c : 0x38)); }
static process_fn stock;
static void knob(unsigned k, float v) { ((value_fn)(base + SET_VALUE))(controls[k], v); }

static unsigned lcg = 7;
static float noise(void) { lcg = lcg * 1664525u + 1013904223u; return 0.25f * (float)((int)(lcg >> 8) % 65536 - 32768) / 65536.0f; }
struct pair { int same, exact_dry, hook_exact_dry, finite; double ratio_hook, ratio_stock, diff_rms; };
/* The same noise through channel `a` (hooked) and channel `b` (stock's own entry). */
static struct pair render(unsigned a, unsigned b, unsigned blocks) {
    struct pair r = {1, 1, 1, 1, 0, 0, 0};
    double in2 = 0, h2 = 0, s2 = 0, d2 = 0;
    for (unsigned n = 0; n < blocks; ++n) {
        float il[BLOCK], ir[BLOCK], jl[BLOCK], jr[BLOCK], hl[BLOCK], hr[BLOCK], sl[BLOCK], sr[BLOCK];
        float *hin[2] = {il, ir}, *hout[2] = {hl, hr}, *sin_[2] = {jl, jr}, *sout[2] = {sl, sr};
        for (unsigned i = 0; i < BLOCK; ++i) { il[i] = jl[i] = noise(); ir[i] = jr[i] = noise(); }
        uint32_t ctx[64] = {0};
        ((process_fn)(base + PROCESS))(node_of(a, 0), 2, hin, 2, hout, BLOCK, ctx, ctx);
        if (b < ncontrols) stock(node_of(b, 0), 2, sin_, 2, sout, BLOCK, ctx, ctx);
        if (b < ncontrols && (memcmp(hl, sl, sizeof hl) || memcmp(hr, sr, sizeof hr))) r.same = 0;
        if (memcmp(hl, jl, sizeof hl) || memcmp(hr, jr, sizeof hr)) r.exact_dry = 0;
        if (memcmp(hl, jl, sizeof hl) || memcmp(hr, jr, sizeof hr)) r.hook_exact_dry = 0;
        for (unsigned i = 0; i < BLOCK; ++i) {
            if (!isfinite(hl[i]) || !isfinite(hr[i]) || fabsf(hl[i]) > 4) r.finite = 0;
            double dleft = (double)hl[i] - sl[i], dright = (double)hr[i] - sr[i];
            in2 += (double)jl[i] * jl[i]; h2 += (double)hl[i] * hl[i]; s2 += (double)sl[i] * sl[i]; d2 += dleft * dleft + dright * dright;
        }
    }
    r.ratio_hook = sqrt(h2 / in2); r.ratio_stock = sqrt(s2 / in2); r.diff_rms = sqrt(d2 / (2.0 * (double)BLOCK * (double)blocks));
    return r;
}

static double mono_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec * 1000.0 + (double)ts.tv_nsec / 1000000.0;
}
static void write_style_now(const char *conf) {
    FILE *f = fopen("/data/enginex/ui/settings.conf", "w");
    if (f) { fputs(conf, f); fclose(f); }
}

/* ---- Timing traces (5404): the new engine's start, measured on the audio timeline ----
 * The blocks are rendered at the audio rate (one 128-frame block every 2.667 ms on the monotonic clock), so the hook's worker,
 * which waits on the wall clock, is as far behind the audio as on a deck. What the hook does in each block is read from its own
 * state: `cfxn` (static) is found in the .symtab of an unstripped scratch build of the hook; without it the traces are skipped.
 * The fields read here (bank states, live, xf, g, xt, warm) sit at the same offsets in 1e4926e27 and the 5404 lane. */
struct cfxn_head { struct { unsigned state; int effect; unsigned rate; } bank[2]; unsigned fail; int live, xf, post; float g, xt; unsigned warm; };
static const char *hook_cfxn;
static size_t hook_cfxn_stride;
static uintptr_t hook_base;
static char hook_path[256];
static int find_hook(struct dl_phdr_info *info, size_t n, void *arg) {
    (void)n; (void)arg;
    const char *name = info->dlpi_name ? info->dlpi_name : "";
    size_t len = strlen(name);
    if (len >= 20 && !strcmp(name + len - 20, "libengine-ui-hook.so") && len < sizeof hook_path) {
        hook_base = info->dlpi_addr;
        memcpy(hook_path, name, len + 1);
        return 1;
    }
    return 0;
}
/* The run-time address and size of a static object in the hook's .symtab, or NULL. */
static const char *hook_sym(int fd, const char *want, size_t *size) {
    Elf32_Ehdr eh;
    const char *at = NULL;
    if (pread(fd, &eh, sizeof eh, 0) != sizeof eh || eh.e_shentsize != sizeof(Elf32_Shdr) || eh.e_shnum >= 256) return NULL;
    Elf32_Shdr sh[256];
    if (pread(fd, sh, eh.e_shnum * sizeof *sh, eh.e_shoff) != (ssize_t)(eh.e_shnum * sizeof *sh)) return NULL;
    for (unsigned i = 0; i < eh.e_shnum && !at; ++i) {
        if (sh[i].sh_type != SHT_SYMTAB || sh[i].sh_link >= eh.e_shnum) continue;
        const Elf32_Shdr *st = &sh[sh[i].sh_link];
        char *names = malloc(st->sh_size);
        Elf32_Sym *syms = malloc(sh[i].sh_size);
        if (names && syms && pread(fd, names, st->sh_size, st->sh_offset) == (ssize_t)st->sh_size &&
            pread(fd, syms, sh[i].sh_size, sh[i].sh_offset) == (ssize_t)sh[i].sh_size)
            for (unsigned k = 0; k < sh[i].sh_size / sizeof *syms; ++k)
                if (syms[k].st_name < st->sh_size && !strcmp(names + syms[k].st_name, want) && ELF32_ST_TYPE(syms[k].st_info) == STT_OBJECT) {
                    at = (const char *)(hook_base + syms[k].st_value);
                    *size = syms[k].st_size;
                    break;
                }
        free(names);
        free(syms);
    }
    return at;
}
static const char *hook_channels;
static size_t hook_channel_stride;
static int load_hook_state(void) {
    dl_iterate_phdr(find_hook, NULL);
    if (!hook_path[0]) return 0;
    int fd = open(hook_path, O_RDONLY);
    if (fd < 0) return 0;
    size_t n1 = 0, n2 = 0;
    hook_cfxn = hook_sym(fd, "cfxn", &n1);
    hook_channels = hook_sym(fd, "cfx_channels", &n2);
    close(fd);
    if (!hook_cfxn || !hook_channels || n1 % 4u || n2 % 4u) return 0;
    hook_cfxn_stride = n1 / 4u; /* CFX_CHANNELS */
    hook_channel_stride = n2 / 4u;
    return 1;
}
/* The hook's slot of control k: struct cfx_channel starts with the main node pointer, claimed in the order knobs first moved. */
static int slot_of_control(unsigned k) {
    void *node = node_of(k, 0);
    for (unsigned i = 0; i < 4; ++i) {
        void *claimed;
        memcpy(&claimed, hook_channels + i * hook_channel_stride, sizeof claimed);
        if (claimed == node) return (int)i;
    }
    return -1;
}
static struct cfxn_head chan(unsigned slot) {
    struct cfxn_head h;
    memcpy(&h, hook_cfxn + slot * hook_cfxn_stride, sizeof h);
    return h;
}

enum { RATE = 48000 };
static const double BLOCK_MS = 1000.0 * (double)BLOCK / (double)RATE;
static struct timespec pace_at;
static void pace_reset(void) { clock_gettime(CLOCK_MONOTONIC, &pace_at); }
static void pace(void) {
    pace_at.tv_nsec += (long)(BLOCK_MS * 1e6);
    if (pace_at.tv_nsec >= 1000000000L) { pace_at.tv_nsec -= 1000000000L; ++pace_at.tv_sec; }
    clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &pace_at, NULL);
}
/* One paced block of noise through control a's hooked node; 1 if the output is the dry input bit for bit. */
static int block_dry(unsigned a) {
    pace();
    float il[BLOCK], ir[BLOCK], ol[BLOCK], orr[BLOCK], *in[2] = {il, ir}, *out[2] = {ol, orr};
    for (unsigned i = 0; i < BLOCK; ++i) { il[i] = noise(); ir[i] = noise(); }
    uint32_t ctx[64] = {0};
    ((process_fn)(base + PROCESS))(node_of(a, 0), 2, in, 2, out, BLOCK, ctx, ctx);
    return !memcmp(ol, il, sizeof ol) && !memcmp(orr, ir, sizeof orr);
}
static void paced(unsigned a, unsigned blocks) { for (unsigned i = 0; i < blocks; ++i) (void)block_dry(a); }
/* 0..30 blocks (0..80 ms, one worker wake of a configured style at rest), from a fixed sequence: the trials do not stay in
 * one phase of the worker's wake. */
static unsigned jitter_blocks(void) { static unsigned j = 12345u; j = j * 1103515245u + 12345u; return (j >> 16) % 31u; }
/* Centre: until the slot has handed its bank back (live 0), at most `limit` blocks; the blocks it took, or -1. */
static int until_back(unsigned a, unsigned slot, unsigned limit) {
    for (unsigned b = 0; b < limit; ++b) { if (!chan(slot).live) return (int)b; (void)block_dry(a); }
    return chan(slot).live ? -1 : (int)limit;
}
struct onset { int stock_blocks, dry_blocks, onset_block; double onset_ms, audible_ms, full_ms; };
/* After the knob left the centre band (before block 0): what the channel played block by block. Until a bank is live the hook
 * plays either stock's own Sweep FX or the dry input (told apart by the output); from the take on, the fade's own gain g. */
static struct onset trace_onset(unsigned a, unsigned slot, unsigned blocks) {
    struct onset o = {0, 0, -1, -1.0, -1.0, -1.0};
    float g_prev = 0.0f;
    for (unsigned b = 0; b < blocks; ++b) {
        const int dry = block_dry(a);
        const struct cfxn_head h = chan(slot);
        if (!h.live) {
            if (o.onset_block < 0) { if (dry) ++o.dry_blocks; else ++o.stock_blocks; }
            g_prev = 0.0f;
            continue;
        }
        if (o.onset_block < 0) {
            o.onset_block = (int)b;
            o.onset_ms = b * BLOCK_MS; /* the bank was taken at the start of this block (Filter and Crush have no latency) */
        }
        /* the fade is linear, 1/(30 ms) per sample: the sample within this block where g crossed 0.1 and 1.0 */
        const double per = 1.0 / (0.030 * RATE);
        if (o.audible_ms < 0 && h.g >= 0.1f) o.audible_ms = b * BLOCK_MS + 1000.0 * ((0.1 - g_prev) / per) / RATE;
        if (o.full_ms < 0 && h.g >= 1.0f) o.full_ms = b * BLOCK_MS + 1000.0 * ((1.0 - g_prev) / per) / RATE;
        g_prev = h.g;
        if (o.full_ms >= 0) break;
    }
    return o;
}
static void print_onset(const char *what, unsigned trial, double extra_ms, struct onset o, double handback_ms) {
    fprintf(stderr, "CFXNATIVE TRACE|case=%s|trial=%u|delay_after_handback_ms=%.1f|handback_ms=%.1f|stock_ms=%.3f|dry_ms=%.3f|onset_ms=%.3f|audible_ms=%.3f|full_ms=%.3f|\n",
            what, trial, extra_ms, handback_ms, o.stock_blocks * BLOCK_MS, o.dry_blocks * BLOCK_MS, o.onset_ms, o.audible_ms, o.full_ms);
}
static void summary(const char *what, const double *v, unsigned n, const char *field) {
    double s[64];
    unsigned m = n < 64 ? n : 64;
    memcpy(s, v, m * sizeof *s);
    for (unsigned i = 1; i < m; ++i) for (unsigned j = i; j > 0 && s[j - 1] > s[j]; --j) { double t = s[j]; s[j] = s[j - 1]; s[j - 1] = t; }
    fprintf(stderr, "CFXNATIVE SUMMARY|case=%s|%s|n=%u|min=%.3f|median=%.3f|max=%.3f|\n", what, field, m, m ? s[0] : -1.0,
            m ? (m % 2 ? s[m / 2] : 0.5 * (s[m / 2 - 1] + s[m / 2])) : -1.0, m ? s[m - 1] : -1.0);
}

/* A: the first engage after the style is set (the worker made the bank on the settings change). B: the re-engage right after the
 * bank was handed back (it is DIRTY: the standby, or the worker's next wake). C: the same 100 ms after the hand-back. */
static void trace_engage(const char *style_name, unsigned trials) {
    const unsigned a = 0;
    const int found = slot_of_control(0);
    if (found < 0) { fprintf(stderr, "CFXNATIVE FAIL|control 0 has no Color FX slot in the hook\n"); ++failures; return; }
    const unsigned slot = (unsigned)found;
    char conf[96], name[64];
    snprintf(conf, sizeof conf, "lang=en\npioneer_fx=%s\n", style_name);
    knob(0, 0.5f);
    write_style_now(conf);
    pace_reset();
    paced(a, 120); /* 320 ms at centre: the settings change reached the worker through inotify */
    knob(0, 0.85f);
    struct onset first = trace_onset(a, slot, 120);
    snprintf(name, sizeof name, "first_engage_%s", style_name);
    print_onset(name, 0, 0.0, first, -1.0);
    double stock[32] = {0}, full[32] = {0}, onset[32] = {0};
    for (unsigned t = 0; t < trials && t < 32; ++t) {
        paced(a, 120 + jitter_blocks()); /* played */
        knob(0, 0.5f);
        const int back = until_back(a, slot, 2000);
        const double handback_ms = back < 0 ? -1.0 : back * BLOCK_MS;
        knob(0, 0.85f); /* at once: the bank that just went back is DIRTY */
        struct onset o = trace_onset(a, slot, 120);
        snprintf(name, sizeof name, "dirty_reengage_%s", style_name);
        print_onset(name, t + 1, 0.0, o, handback_ms);
        stock[t] = o.stock_blocks * BLOCK_MS; full[t] = o.full_ms; onset[t] = o.onset_ms;
    }
    snprintf(name, sizeof name, "dirty_reengage_%s", style_name);
    summary(name, stock, trials, "stock_ms");
    summary(name, onset, trials, "onset_ms");
    summary(name, full, trials, "full_ms");
    for (unsigned t = 0; t < 3; ++t) {
        paced(a, 120);
        knob(0, 0.5f);
        const int back = until_back(a, slot, 2000);
        paced(a, 38); /* 101 ms after the hand-back */
        knob(0, 0.85f);
        struct onset o = trace_onset(a, slot, 120);
        snprintf(name, sizeof name, "reengage_100ms_%s", style_name);
        print_onset(name, t + 1, 38 * BLOCK_MS, o, back < 0 ? -1.0 : back * BLOCK_MS);
    }
    knob(0, 0.5f);
    (void)until_back(a, slot, 2000);
    write_style_now("lang=en\n");
    paced(a, 120);
}

/* The Sweep FX button the knob is on, as SweepFxControl::setType leaves it: its effect name (a libstdc++ string at +0x20 on
 * armhf) and then setValue. Only the name is written here; stock's node keeps its effect, which the hooked channel does not run
 * while Color FX plays it. 0 when the name is not a short in-place string. */
static int set_button(unsigned k, const char *type) {
    char *ctl = controls[k];
    char **ptr = (char **)(ctl + 0x20);
    uint32_t *len = (uint32_t *)(ctl + 0x24);
    size_t n = strlen(type);
    if (*ptr != ctl + 0x28 || n > 15) return 0;
    memcpy(ctl + 0x28, type, n + 1);
    *len = (uint32_t)n;
    return 1;
}
struct swap { int start_block, done_block; double start_ms, done_ms; };
/* The knob is held off centre on a live bank; the style it should play changes before block 0. Block by block: when the
 * crossfade to a bank of `effect` starts and when it is over. */
static struct swap trace_swap(unsigned a, unsigned slot, int effect, unsigned blocks) {
    struct swap w = {-1, -1, -1.0, -1.0};
    for (unsigned b = 0; b < blocks; ++b) {
        (void)block_dry(a);
        const struct cfxn_head h = chan(slot);
        const int live_effect = h.live ? h.bank[h.live - 1].effect : -1;
        if (w.start_block < 0 && live_effect == effect) { w.start_block = (int)b; w.start_ms = b * BLOCK_MS; }
        if (w.start_block >= 0 && live_effect == effect && !h.xf) { w.done_block = (int)b; w.done_ms = (b + 1) * BLOCK_MS; break; }
    }
    return w;
}
static void trace_button_and_style(unsigned trials) {
    const unsigned a = 0;
    const int found = slot_of_control(0);
    if (found < 0) { fprintf(stderr, "CFXNATIVE FAIL|control 0 has no Color FX slot in the hook\n"); ++failures; return; }
    const unsigned slot = (unsigned)found;
    enum { E_FILTER = 0, E_CRUSH = 1 }; /* colorfx/cfx_all.h: CFX_FILTER 0, CFX_CRUSH 1 */
    knob(0, 0.5f);
    if (!set_button(0, "Filter")) { fprintf(stderr, "CFXNATIVE WARN|button trace skipped: the effect name is not an in-place string\n"); return; }
    knob(0, 0.5f);
    write_style_now("lang=en\ncolor_fx_slot=per_sweep\npioneer_fx_filter=filter\npioneer_fx_noise=crush\n");
    pace_reset();
    paced(a, 120);
    knob(0, 0.85f);
    paced(a, 120);
    double done[32];
    unsigned n = 0;
    for (unsigned t = 0; t < trials && n < 32; ++t) {
        const int to_noise = !(t & 1);
        set_button(0, to_noise ? "Noise" : "Filter");
        knob(0, 0.85f); /* setType ends in setValue: the hook sees the button the knob is on now */
        struct swap w = trace_swap(a, slot, to_noise ? E_CRUSH : E_FILTER, 200);
        fprintf(stderr, "CFXNATIVE TRACE|case=button_change_held|trial=%u|to=%s|crossfade_start_ms=%.3f|crossfade_done_ms=%.3f|\n",
                t + 1, to_noise ? "Noise(crush)" : "Filter(filter)", w.start_ms, w.done_ms);
        done[n++] = w.done_ms;
        paced(a, 60 + jitter_blocks());
    }
    summary("button_change_held", done, n, "crossfade_done_ms");
    /* the same through a settings change (the Web Console or the deck's settings): inotify wakes the worker */
    set_button(0, "Filter");
    knob(0, 0.85f);
    paced(a, 120);
    n = 0;
    for (unsigned t = 0; t < 3; ++t) {
        const int to_crush = !(t & 1);
        write_style_now(to_crush ? "lang=en\ncolor_fx_slot=per_sweep\npioneer_fx_filter=crush\npioneer_fx_noise=crush\n"
                                 : "lang=en\ncolor_fx_slot=per_sweep\npioneer_fx_filter=filter\npioneer_fx_noise=crush\n");
        struct swap w = trace_swap(a, slot, to_crush ? E_CRUSH : E_FILTER, 200);
        fprintf(stderr, "CFXNATIVE TRACE|case=style_change_held|trial=%u|to=%s|crossfade_start_ms=%.3f|crossfade_done_ms=%.3f|\n",
                t + 1, to_crush ? "crush" : "filter", w.start_ms, w.done_ms);
        done[n++] = w.done_ms;
        paced(a, 60);
    }
    summary("style_change_held", done, n, "crossfade_done_ms");
    knob(0, 0.5f);
    (void)until_back(a, slot, 2000);
    set_button(0, "Filter");
    knob(0, 0.5f);
    write_style_now("lang=en\n");
    paced(a, 120);
}
static void timing_traces(void) {
    if (!load_hook_state()) {
        fprintf(stderr, "CFXNATIVE WARN|timing traces skipped: no .symtab in %s (an unstripped scratch build of the hook is needed)\n",
                hook_path[0] ? hook_path : "the preloaded hook");
        return;
    }
    fprintf(stderr, "CFXNATIVE INFO|hook state at %p, %zu bytes per channel (%s)\n", (const void *)hook_cfxn, hook_cfxn_stride, hook_path);
    const double t0 = mono_ms();
    trace_engage("filter", 16);
    trace_engage("crush", 16);
    trace_button_and_style(10);
    fprintf(stderr, "CFXNATIVE INFO|timing traces took %.0f ms of wall time\n", mono_ms() - t0);
}
static void style(const char *conf) {
    FILE *f = fopen("/data/enginex/ui/settings.conf", "w");
    if (f) { fputs(conf, f); fclose(f); }
    usleep(400000); /* the hook polls settings.conf every 80 ms */
}

static void *test(void *unused) {
    (void)unused;
    sleep(12);
    char product[8] = "";
    FILE *f = fopen("/sys/firmware/devicetree/base/inmusic,product-code", "r");
    if (f) { if (!fgets(product, sizeof product, f)) product[0] = 0; fclose(f); }
    find_controls();
    char marker[32] = "";
    f = fopen("/run/enginex-colorfx.ready", "r");
    if (f) { if (!fgets(marker, sizeof marker, f)) marker[0] = 0; fclose(f); }
    if (!strncmp(product, "JP07", 4)) {
        CHECK(ncontrols == 0 && !marker[0], "player %s: no Sweep FX control (%u) and no Color FX marker", product, ncontrols);
        fprintf(stderr, "CFXNATIVE done|%s\n", failures ? "FAIL" : "PASS");
        return NULL;
    }
    CHECK(ncontrols >= 2, "%s: %u mixer channels with a Sweep FX control", product, ncontrols);
    CHECK(!strcmp(marker, "armhf-cfx-v1\n"), "ready marker for the UI pack and pkg/webui");
    CHECK(*(uint32_t *)(base + PROCESS) == 0xe51ff004 && *(uint32_t *)(base + SET_VALUE) == 0xe51ff004, "hook installed on setValue and ChannelSweepFx::process");
    if (ncontrols < 2) { fprintf(stderr, "CFXNATIVE done|FAIL\n"); return NULL; }
    static const uint32_t entry[] = {0xe16d42f4, 0xe1cd60f8, 0xe51ff004, 0};
    uint32_t *code = mmap(NULL, 4096, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    memcpy(code, entry, sizeof entry);
    code[3] = (uint32_t)(base + PROCESS + 8);
    mprotect(code, 4096, PROT_READ | PROT_EXEC);
    __builtin___clear_cache((char *)code, (char *)code + sizeof entry);
    stock = (process_fn)code;

    /* 1. Style Off: channel 1 through the hook equals stock at every knob position. */
    style("lang=en\n");
    static const float sweep[] = {0.5f, 0.05f, 0.95f, 0.3f, 0.5f};
    int off_same = 1;
    for (unsigned i = 0; i < 5; ++i) {
        knob(0, sweep[i]); knob(1, sweep[i]);
        struct pair p = render(0, 1, 60);
        off_same &= p.same && p.finite;
        if (i == 1) CHECK(p.ratio_stock < 0.6, "stock low-pass at 0.05 (ratio %.3f)", p.ratio_stock);
    }
    CHECK(off_same, "style Off: hooked channel bit-identical to stock at 0.5, 0.05, 0.95, 0.3, 0.5");

    timing_traces();

    /* 2. A style picked, knob in the centre band: still stock, bit for bit. */
    style("lang=en\npioneer_fx=spiral\n");
    static const float centre[] = {0.5f, 0.497f, 0.503f};
    int centre_same = 1;
    for (unsigned i = 0; i < 3; ++i) {
        knob(0, centre[i]); knob(1, centre[i]);
        struct pair p = render(0, 1, 40);
        centre_same &= p.same;
    }
    CHECK(centre_same, "spiral, knob centred: bit-identical to stock");

    /* 3. Either way off centre: stock's filter is skipped and the style plays. */
    knob(0, 0.05f); knob(1, 0.05f);
    struct pair left = render(0, 1, 120);
    CHECK(!left.same && !left.exact_dry && left.finite && left.ratio_stock < 0.6,
          "spiral, knob left: style instead of stock's low-pass (ratio %.3f, stock %.3f)", left.ratio_hook, left.ratio_stock);
    knob(0, 0.95f); knob(1, 0.95f);
    struct pair right = render(0, 1, 120);
    CHECK(!right.same && !right.exact_dry && right.finite, "spiral, knob right: style instead of stock's high-pass (ratio %.3f, stock %.3f)", right.ratio_hook, right.ratio_stock);

    /* 4. Channels are independent: channel 2 back at centre settles to stock (an exact copy)
     * block by block alongside channel 1, which keeps playing the style. */
    knob(1, 0.5f);
    int other_exact = 1, still_playing = 1;
    for (unsigned n = 0; n < 240; ++n) {
        struct pair one = render(0, ncontrols, 1), two = render(1, ncontrols, 1);
        if (n >= 200) other_exact &= two.exact_dry, still_playing &= !one.exact_dry;
    }
    CHECK(other_exact && still_playing, "channel 2 centred while channel 1 plays: channel 2 stock, channel 1 still the style");

    /* 5. The second node of a playing channel is left alone, in place, as stock leaves it at centre. */
    float l[BLOCK], r[BLOCK], kl[BLOCK], kr[BLOCK], *io[2] = {l, r};
    for (unsigned i = 0; i < BLOCK; ++i) l[i] = kl[i] = r[i] = kr[i] = noise();
    uint32_t ctx[64] = {0};
    ((process_fn)(base + PROCESS))(node_of(0, 1), 2, io, 2, io, BLOCK, ctx, ctx);
    CHECK(!memcmp(l, kl, sizeof l) && !memcmp(r, kr, sizeof r), "second node untouched while the style plays");

    /* 6. Back to centre: the style rings down, then the channel is stock (an exact copy) again. */
    knob(0, 0.5f);
    render(0, ncontrols, 40);
    struct pair back = render(0, ncontrols, 40);
    CHECK(back.exact_dry, "back to centre: stock again after the ring-down");

    /* 7. Style Off with the knob left turned: stock's filter at once. */
    knob(0, 0.05f);
    render(0, ncontrols, 20);
    style("lang=en\n");
    render(0, ncontrols, 40);
    struct pair off = render(0, ncontrols, 80);
    CHECK(off.ratio_hook < 0.6 && off.finite, "style Off, knob left: stock low-pass (ratio %.3f)", off.ratio_hook);
    knob(0, 0.5f);
    if (getenv("CFXN_IDLE")) {
        /* Leave a configured style idle at centre so an external strace/CPU
         * sample measures the worker's quiet-state wake budget. */
        write_style_now("lang=en\npioneer_fx=spiral\n");
        knob(0, 0.5f); knob(1, 0.5f);
        sleep(15);
    }
    fprintf(stderr, "CFXNATIVE done|%s\n", failures ? "FAIL" : "PASS");
    return NULL;
}
__attribute__((constructor)) static void start(void) {
    char exe[64];
    ssize_t n = readlink("/proc/self/exe", exe, sizeof exe - 1);
    if (n <= 0 || (exe[n] = 0, strcmp(exe, "/usr/Engine/Engine"))) return; /* Engine's helpers inherit the preload */
    dl_iterate_phdr(main_base, NULL);
    if (!eng) { fprintf(stderr, "CFXNATIVE FAIL|unknown Engine build\nCFXNATIVE done|FAIL\n"); return; }
    if (eng->identity) { /* sandbox only: the Gen-2 SoC identity predicate returns true */
        static const uint32_t expected[] = {0xe16d42f4, 0xe3031e54}, stub[] = {0xe3a00001, 0xe12fff1e};
        uint32_t *at = (uint32_t *)(base + eng->identity);
        void *page = (void *)((uintptr_t)at & ~(uintptr_t)4095);
        if (memcmp(at, expected, sizeof expected) || mprotect(page, 4096, PROT_READ | PROT_WRITE)) _exit(127);
        memcpy(at, stub, sizeof stub);
        if (mprotect(page, 4096, PROT_READ | PROT_EXEC)) _exit(127);
        __builtin___clear_cache((char *)at, (char *)at + sizeof stub);
    }
    pthread_t t;
    pthread_create(&t, NULL, test, NULL);
    pthread_detach(t);
}
