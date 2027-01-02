/* EngineX's Stems FX (#511) in the hook: a stand-in for Engine reads a track with four known parts the way the real one does (the plain mix
 * while every part is on; the parts, one gain ramp and a sum when one is out; ahead of the sound, and part of it again after a jump), and the
 * hook's functions are called where Engine calls them.
 *   arm-linux-gnueabihf-gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_stem_fx_hook.c -ldl -lpthread -lm -o t && ./t [5.4.0 Engine ...]
 * With 32-bit Engine files it also installs the hook on their code and checks the sites. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <math.h>

#if defined(__aarch64__)
int main(void) { puts("32-bit only: the 64-bit models have Engine's own Stems FX"); return 0; }
#else
#define CHECK(c, ...) do { if (!(c)) { printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); puts(""); failed++; } } while (0)
static int failed;
#include "test_stem_native_meter.h"

enum { BEAT = 24000, READ = 558, LONG = 48000 * 16, AHEAD = 5643, BEFORE = 512, /* measured in both 32-bit Engines */ VOCAL = 0, BASS, DRUMS, MELODY, ARM, END };

/* ---- the track and Engine ---- */
static float loud[4] = {1, 1, 1, 1}; /* a part can be made silent */
enum { TRACK = 48000 * 24 };
static float wave[4][TRACK];
static const double part_hz[4] = {1403.0, 97.0, 5011.0, 523.7};
static void make_track(void) { /* a different steady wave each, no period that fits a beat */
    for (unsigned k = 0; k < 4; k++) for (int t = 0; t < TRACK; t++) wave[k][t] = (float)sin(2 * M_PI * fmod(part_hz[k] * t / 48000.0, 1.0));
}
static void make_noise(void) { /* the vocal, where it matters which moment of it is heard: it is like itself nowhere else */
    uint32_t r = 1;
    float a = 0, b = 0;
    for (int t = 0; t < TRACK; t++) {
        r = r * 1664525u + 1013904223u;
        a += 0.08f * ((float)(int32_t)r / 2147483648.0f - a);
        b += 0.08f * (a - b);
        wave[0][t] = 6.0f * b;
    }
}
static float part(unsigned k, unsigned ch, int64_t t) {
    assert(t < TRACK);
    return t < 0 ? 0.0f : loud[k] * (ch ? 0.09f : 0.17f) * wave[k][t];
}
/* A deck's two readers, for the track and for its Stems. Engine keeps them; a load only gives them another source, deep inside. */
static struct stems { void **vtable, *between[3]; unsigned char *stream; double rate; int refuse, reads, back; int64_t next; unsigned char state[0x98]; const void *cache[2]; } readers[4][2];
#define track_a readers[1][0]
#define stems_a readers[1][1]
static int stems_read(void *self, float *const *ch, uint32_t channels, int64_t at, uint32_t n) {
    struct stems *s = self;
    assert(channels == 8 && n && n <= SC_SFX_PIECE && at >= 0);
    s->reads++;
    s->back += at < s->next; /* the real one drops what comes next when it is sent back */
    s->next = at + n;
    if (s->refuse) return 0;
    for (unsigned c = 0; c < 8; c++) for (uint32_t i = 0; i < n; i++) ch[c][i] = part(c / 2, c & 1, at + i);
    return 1;
}
static _Alignas(4096) void *stems_vtable[1024] = {[2] = (void *)stems_read};
enum { MIX = 1024 }; /* the most frames Engine mixes at once */

static double reverse_pivot;
static double reverse_track_place(const void *spot, double at) { (void)spot; return 2.0 * reverse_pivot - at; }
static _Alignas(8) unsigned char sas[4][1024], deck[4][0x2000], qobj[4][16], playback[4][64], pads[4][64], cb[16];
static uint32_t parts_on[4];  /* StemsPadController's four booleans */
static float gain[4][4];      /* where each part's ramp is */
static int64_t track_at = 0, stems_at = 0; /* StemAccessSource's two starts */
static int licensed[2];       /* what reached Engine's own Acapella / Instrumental */

#define PUT(p, off, type, v) (*(type *)((unsigned char *)(p) + (off)) = (v))
static float target(unsigned d, unsigned k) { return *(float *)(sas[d] + build->ls_sas_gain_off[k]); }

static void engine_mix(void *self, float **in, float **o, int frames) {
    unsigned d = (unsigned)(((unsigned char *)self - sas[0]) / sizeof sas[0]);
    for (int i = 0; i < frames; i++) {
        float l = 0, r = 0;
        for (unsigned k = 0; k < 4; k++) {
            float g = gain[d][k], t = target(d, k);
            gain[d][k] = g = fabsf(t - g) <= 0.01f ? t : g + (t > g ? 0.01f : -0.01f);
            l += g * in[2 * k][i];
            r += g * in[2 * k + 1][i];
        }
        o[0][i] = l;
        o[1][i] = r;
    }
}
static int plain_mix(unsigned d) { /* every part is on: Engine plays the track itself */
    int all = 1;
    for (unsigned k = 0; k < 4; k++) all &= target(d, k) == 1.0f && gain[d][k] == 1.0f;
    all |= !*(void **)(sas[d] + build->ls_sas_active_src_off + 12);
    PUT(sas[d], build->ls_sas_active_src_off, uint32_t, !all);
    return all;
}
static void fx_pad(unsigned d, unsigned k);
static int press_inside; /* set: the FX pad comes while Engine reads the next block, and the other sound device has counted one of its own just before */
static int engine_read(void *self, float *const *ch, uint32_t channels, int64_t start, uint32_t n) {
    unsigned d = (unsigned)(((unsigned char *)self - sas[0]) / sizeof sas[0]);
    (void)channels;
    if (press_inside) { press_inside = 0; sfx_ticks++; fx_pad(d, VOCAL); }
    static float in[8][MIX];
    int64_t pos = start - track_at;
    if (plain_mix(d)) {
        for (uint32_t i = 0; i < n; i++) for (unsigned c = 0; c < 2; c++) {
            ch[c][i] = 0;
            for (unsigned k = 0; k < 4; k++) ch[c][i] += part(k, c, pos + i);
        }
        return 1;
    }
    for (uint32_t off = 0; off < n; off += MIX) {
        uint32_t m = n - off < MIX ? n - off : MIX;
        float *pin[8], *o[2] = {ch[0] + off, ch[1] + off};
        for (unsigned c = 0; c < 8; c++) {
            pin[c] = in[c];
            for (uint32_t i = 0; i < m; i++) in[c][i] = part(c / 2, c & 1, pos + off + i);
        }
        engine_mix(self, pin, o, (int)m);
    }
    return 1;
}
/* A deck without key lock: one output frame, between two frames of the track. */
static uint32_t engine_single(double at, void *self, uint32_t channels, float *out) {
    unsigned d = (unsigned)(((unsigned char *)self - sas[0]) / sizeof sas[0]);
    const int64_t pos = (int64_t)floor(at) - track_at;
    const float t = (float)(at - floor(at));
    float in[8], *pin[8], *o[2] = {out, out + 1};
    assert(channels == 2);
    for (unsigned c = 0; c < 8; c++) { in[c] = part(c / 2, c & 1, pos) * (1 - t) + part(c / 2, c & 1, pos + 1) * t; pin[c] = &in[c]; }
    if (plain_mix(d)) { out[0] = in[0] + in[2] + in[4] + in[6]; out[1] = in[1] + in[3] + in[5] + in[7]; }
    else engine_mix(self, pin, o, 1);
    return 1;
}
enum { LEVELS = 0x18 }; /* in StemAccessSource: the four levels in dB. Engine keeps them and the four switches together */
static void pad(void *self, unsigned k) {
    unsigned d = (unsigned)(((unsigned char *)self - pads[0]) / sizeof pads[0]);
    parts_on[d] ^= 1u << (8 * k);
    PUT(sas[d], build->ls_sas_gain_off[k], float, parts_on[d] >> (8 * k) & 1 ? 1.0f : 0.0f);
    PUT(sas[d], LEVELS + 4 * k, float, parts_on[d] >> (8 * k) & 1 ? 0.0f : -40.0f);
}
static void engine_levels(void *self, float vocal, float bass, float drums, float melody) { /* its slot 15 */
    const unsigned d = (unsigned)(((unsigned char *)self - sas[0]) / sizeof sas[0]);
    const float to[4] = {vocal, bass, drums, melody};
    for (unsigned k = 0; k < 4; k++) {
        if (*(float *)(sas[d] + LEVELS + 4 * k) == to[k]) continue;
        const uint32_t on = to[k] > -40.0f;
        PUT(sas[d], LEVELS + 4 * k, float, to[k]);
        parts_on[d] = (parts_on[d] & ~(0xffu << (8 * k))) | on << (8 * k);
        PUT(sas[d], build->ls_sas_gain_off[k], float, on ? powf(10.0f, to[k] / 20.0f) : 0.0f);
    }
}
static void pad0(void *s, int fx) { (void)fx; pad(s, 0); }
static void pad1(void *s, int fx) { (void)fx; pad(s, 1); }
static void pad2(void *s, int fx) { (void)fx; pad(s, 2); }
static void pad3(void *s, int fx) { (void)fx; pad(s, 3); }
/* Acapella and Instrumental: their own parts alone, or all four when it is that already. */
static void arrow_does(void *self, uint32_t mine) {
    const unsigned d = (unsigned)(((unsigned char *)self - pads[0]) / sizeof pads[0]);
    const uint32_t want = parts_on[d] == mine ? 0x01010101u : mine;
    for (unsigned k = 0; k < 4; k++) if ((parts_on[d] ^ want) >> (8 * k) & 1u) pad(self, k);
}
static void acapella(void *s, int fx) { licensed[0] += 1 + fx; if (!fx) arrow_does(s, 0x00000001u); }
static void instrumental(void *s, int fx) { licensed[1] += 1 + fx; if (!fx) arrow_does(s, 0x01010100u); }
static uint32_t pad_state(void *s) { return parts_on[((unsigned char *)s - pads[0]) / sizeof pads[0]]; }

static void *slots_of_pads[6] = {(void *)hook_sfx_vocal, (void *)hook_sfx_bass, (void *)hook_sfx_drums, (void *)hook_sfx_melody, (void *)hook_sfx_arm, (void *)hook_sfx_end};
static void press(unsigned d, unsigned slot, int with_fx) { ((sfx_pad_fn)slots_of_pads[slot])(pads[d], with_fx); }
static int hooked = 1; /* 0: the same Engine without the hook, for comparison */
/* An EQ knob on the Stems: one call for each of its parts (a bit each), with the others' levels as they are. */
static void knob(unsigned d, unsigned parts, float db) {
    for (unsigned k = 0; k < 4; k++) if (parts >> k & 1u) {
        float v[4];
        memcpy(v, sas[d] + LEVELS, sizeof v);
        v[k] = db;
        (hooked ? hook_sfx_levels : engine_levels)(sas[d], v[0], v[1], v[2], v[3]);
    }
}
static int by_knob; /* set: what an FX pad does in a session, a knob does that goes to its bottom, or back, at once */
static void fx_pad(unsigned d, unsigned k) {
    if (by_knob) {
        const int on = parts_on[d] >> (8 * k) & 1;
        knob(d, 1u << k, -9.0f);
        knob(d, 1u << k, on ? -40.0f : 0.0f);
        return;
    }
    press(d, ARM, 1); /* as the controller QML does */
    press(d, k, 0);
}

static const char sources[3][2]; /* objects to have addresses of */
static int64_t swapped_at;      /* what deck 2 had heard when its new source was there */
static struct song *meanwhile; /* set: deck 2 plays on while the next load is under way */
static void plays_on(void);
static double song_rate = 48000.0;
static struct { void *vtable; unsigned char before[0xe0 - sizeof(void *)]; double own, now; } tempos[4]; /* PositionModifierStack */
static const char tempo_vtable[4];
static void *attach(void *self, void *source) { /* Engine's own: slot 11 */
    if (meanwhile) plays_on();
    swapped_at = sfx_decks[1].tape.total;
    ((struct stems *)self)->cache[1] = source;
    ((struct stems *)self)->rate = song_rate;
    return self;
}
static struct { int n; void *sas; int32_t place, entry; } kept; /* what Engine was told to keep in memory: slot 21 of StemAccessSource */
static void keep(void *self, int32_t place, int32_t entry) { kept.n++; kept.sas = self; kept.place = place; kept.entry = entry; }
static void give(struct stems *reader, const void *source) {
    reader->vtable = stems_vtable;
    reader->stream = reader->state;
    PUT(reader->state, 0x94, void *, reader->cache);
    CHECK((hooked ? hook_sfx_attach : attach)(reader, (void *)(uintptr_t)source) == reader && reader->cache[1] == source, "a load does not reach Engine");
}
static void load(unsigned d, int track) {
    PUT(sas[d], build->ls_sas_active_src_off + 8, void *, &readers[d][0]);
    PUT(sas[d], build->ls_sas_active_src_off + 12, void *, &readers[d][1]);
    give(&readers[d][0], &sources[track][0]);
    give(&readers[d][1], &sources[track][1]);
    PUT(sas[d], build->ls_sas_start_sample_off, int64_t, track_at);
    PUT(sas[d], build->ls_sas_start_sample_off + 8, int64_t, stems_at);
    parts_on[d] = 0x01010101;
    for (unsigned k = 0; k < 4; k++) { PUT(sas[d], build->ls_sas_gain_off[k], float, 1.0f); PUT(sas[d], LEVELS + 4 * k, float, 0.0f); gain[d][k] = 1.0f; }
}
static void engine_starts(void) {
    memset(ls_hook_decks, 0, sizeof ls_hook_decks);
    memset(ls_singles, 0, sizeof ls_singles);
    memset(licensed, 0, sizeof licensed);
    for (unsigned d = 0; d < 4; d++) {
        /* test_watch leaves a native Stems load pending. A fresh Engine has
         * neither an active nor a pending one; otherwise ls_hold correctly
         * refuses Live Stems for every subsequent session on that deck. */
        PUT(sas[d], build->ls_sas_active_src_off, uint32_t, 0);
        PUT(sas[d], build->ls_sas_pending_src_off, uint32_t, 0);
        PUT(sas[d], build->ls_sas_playback_state_off, void *, playback[d]);
        PUT(playback[d], build->ls_sas_direction_off, uint32_t, 0);
        tempos[d].vtable = (void *)tempo_vtable;
        tempos[d].own = 120.0;
        tempos[d].now = 135.0;
        PUT(deck[d], 0x48, void *, &tempos[d]);
        /* Behind the deck and behind StemAccessSource lies whatever the heap has there: in most sessions the same tempo and rate, in others not. */
        PUT(deck[d], 0x370, double, d & 1 ? 90.0 : 0.0);
        PUT(sas[d], 0x300, double, d & 1 ? 44100.0 : 0.0);
        PUT(pads[d], build->ls_can_use_stems_cb_off, void *, cb);
        PUT(pads[d], build->ls_can_use_stems_qobj_off, void *, qobj[d]);
        ls_hook_decks[d].deck = deck[d];
        ls_hook_decks[d].sas = sas[d];
        ls_hook_decks[d].stemmed_qobj = qobj[d];
        load(d, 0);
    }
    ls_stem_read_original = engine_read;
    ls_single_original = engine_single;
    static const sfx_pad_fn own[6] = {pad0, pad1, pad2, pad3, acapella, instrumental};
    memcpy(sfx_pad_original, own, sizeof own);
    sfx_state = pad_state;
    sfx_levels_original = engine_levels;
    stems_keep = keep;
}

/* ---- playing ---- */
struct song { float *x; int64_t *pos; double *at; uint32_t n; }; /* interleaved, and the place in the track */
static int64_t head[4], line[4]; /* the playhead, and how far the deck has read */
static int64_t loop_in, loop_out = INT64_MAX;
static int ahead;  /* 0: the deck reads exactly what it plays; 1: as Engine does with key lock */
static double single; /* not 0: as Engine does without it, so many frames of the track for one output frame */
static double at_now[4];
static uint32_t since_read[4];
static float buffer[4][2][TRACK + 65536];
static void deck_reads(unsigned d, uint32_t n) {
    float *ch[2] = {buffer[d][0] + line[d] + 32768, buffer[d][1] + line[d] + 32768};
    assert((hooked ? hook_sfx_read : hook_ls_stem_read)(sas[d], ch, 2, line[d], n) == 1);
    line[d] += n;
    since_read[d] = 0;
}
static void go(unsigned d, int64_t to) { /* a seek, or a loop's seam: what was read ahead is thrown away, and the time stretcher filled anew */
    head[d] = to;
    at_now[d] = (double)to;
    if (single) return;
    if (!ahead) { line[d] = to; return; }
    line[d] = to - BEFORE;
    deck_reads(d, 17);
    while (line[d] < to + AHEAD) deck_reads(d, READ);
}
static unsigned ticks_a_block = 2; /* output blocks are longer on some models than on others */
static void play(unsigned d, struct song *s, uint32_t frames, uint32_t block) { /* appends */
    for (uint32_t n; frames; frames -= n) {
        n = frames < block ? frames : block;
        sfx_ticks += ticks_a_block;
        if (!ahead && !single) deck_reads(d, n);
        for (uint32_t i = 0; i < n; i++) {
            float out[2];
            if (single) {
                if (at_now[d] >= (double)loop_out) at_now[d] -= (double)(loop_out - loop_in);
                assert((hooked ? hook_ls_single : engine_single)(at_now[d], sas[d], 2, out) == 1);
                head[d] = (int64_t)floor(at_now[d]);
                s->at[s->n] = at_now[d];
                at_now[d] += single;
            } else {
                if (head[d] == loop_out) go(d, loop_in);
                if (ahead && since_read[d] == READ) deck_reads(d, READ); /* one block for one block, counted from the last refill */
                since_read[d]++;
                out[0] = buffer[d][0][head[d] + 32768];
                out[1] = buffer[d][1][head[d] + 32768];
            }
            s->x[2 * s->n] = out[0];
            s->x[2 * s->n + 1] = out[1];
            s->pos[s->n++] = head[d];
            if (!single) at_now[d] = (double)++head[d];
        }
    }
}
static struct song song(void) { return (struct song){calloc(LONG, 2 * sizeof(float)), calloc(LONG, sizeof(int64_t)), calloc(LONG, sizeof(double)), 0}; }

static void plays_on(void) { struct song *s = meanwhile; meanwhile = NULL; play(1, s, 3 * READ, READ); }

/* One session twice, with the hook and without it; the difference is what the hook adds. */
typedef void (*session)(unsigned d, struct song *s);
static struct song heard, stock;
static void both(session f) {
    free(heard.x); free(stock.x); free(heard.pos); free(stock.pos); free(heard.at); free(stock.at);
    heard = song(); stock = song();
    for (hooked = 0; hooked < 2; hooked++) {
        engine_starts();
        stems_a.refuse = stems_a.reads = stems_a.back = 0;
        stems_a.next = 0;
        sfx_ticks += 1000;
        memset(sfx_decks[1].tape.side[0], 0x40, sc_sfx_bytes()); /* what an earlier track left there, 3.0 in every frame, must never be heard */
        sfx_decks[1].again = 0; /* nothing learned on this deck yet */
        memset(sfx_decks[1].ready, 0, sizeof sfx_decks[1].ready); /* the last session ended in the middle of a piece */
        loop_out = INT64_MAX;
        go(1, track_at + 3 * BEAT);
        f(1, hooked ? &heard : &stock);
    }
    hooked = 1;
    assert(heard.n == stock.n);
}
static float added(uint32_t i) { return heard.x[2 * i] - stock.x[2 * i]; }
static float most(uint32_t from, uint32_t to) { float m = 0; for (uint32_t i = 2 * from; i < 2 * to; i++) m = fmaxf(m, fabsf(heard.x[i] - stock.x[i])); return m; }
static int same(uint32_t from, uint32_t to) { return !memcmp(heard.x + 2 * from, stock.x + 2 * from, (to - from) * 2 * sizeof(float)); }
static float jump_in(uint32_t from, uint32_t to) { float m = 0; for (uint32_t i = from ? from : 1; i < to; i++) m = fmaxf(m, fabsf(added(i) - added(i - 1))); return m; }
/* how well the added sound is part k, played `lag` frames late: level, and what is left over */
static float match(unsigned k, uint32_t from, uint32_t n, int64_t first, float *rest) {
    double xy = 0, yy = 0, xx = 0;
    for (uint32_t i = from; i < from + n; i++) { double x = added(i), y = part(k, 0, first + i); xy += x * y; yy += y * y; xx += x * x; }
    double g = yy > 0 ? xy / yy : 0;
    *rest = xx > 0 ? (float)sqrt(fmax(0, xx - g * xy) / xx) : 0;
    return (float)g;
}

#define AT (3 * BEAT) /* where every session starts in the track */
enum { P = 50 * READ }; /* and where in it the pad is pressed */
static unsigned the_part = VOCAL;
static void s_press(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, the_part); play(d, s, 14 * BEAT, READ); }
static void s_press_inside(unsigned d, struct song *s) { play(d, s, P, READ); press_inside = 1; play(d, s, 3 * BEAT, READ); }
static void s_plain(unsigned d, struct song *s) { play(d, s, P, READ); press(d, the_part, 0); play(d, s, 3 * BEAT, READ); press(d, the_part, 0); play(d, s, BEAT, READ); }
static void s_back(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); fx_pad(d, 0); play(d, s, BEAT, READ); press(d, BASS, 0); play(d, s, BEAT, READ); }
static void s_back_plain_pad(unsigned d, struct song *s) { play(d, s, P, READ); press(d, DRUMS, 0); fx_pad(d, 0); play(d, s, 40 * READ, READ); press(d, 0, 0); play(d, s, BEAT, READ); }
static void s_mode(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); press(d, END, 1); play(d, s, BEAT, READ); }
static void s_switch_off(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); stem_fx_settings(0); play(d, s, BEAT, READ); stem_fx_settings(1); play(d, s, BEAT, READ); }
static void s_stop(unsigned d, struct song *s) {
    play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ);
    if (single) { /* Engine asks for the same frame over and over */
        float out[2];
        for (int i = 0; i < 9000; i++) (hooked ? hook_ls_single : engine_single)(at_now[d], sas[d], 2, out);
    } else sfx_ticks += 90;
    play(d, s, 2 * BEAT, READ);
}
static void s_load(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); load(d, 1); press(d, 0, 0); play(d, s, 2 * BEAT, READ); }
static void s_load_early(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); give(&track_a, &sources[2][0]); play(d, s, 2 * BEAT, READ); } /* the track is there, its Stems are still the last one's */
static void s_load_same(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); load(d, 0); press(d, 0, 0); play(d, s, 2 * BEAT, READ); } /* Engine freed the last track, and the next one got its addresses */
static void s_load_elsewhere(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); load(2, 1); play(d, s, 14 * BEAT, READ); }
static void s_load_without(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 40 * READ, READ); give(&stems_a, NULL); play(d, s, 2 * BEAT, READ); }
static uint32_t pressed_at;
static void s_jump(unsigned d, struct song *s) { play(d, s, P, READ); go(d, head[d] + 100000); play(d, s, 8000, READ); pressed_at = s->n; fx_pad(d, 0); play(d, s, 13 * BEAT, READ); }
static uint32_t loop_len = 2 * BEAT, loop_before = 5 * BEAT;
static void s_loop(unsigned d, struct song *s) { /* a loop, some rounds of it before the press and after */
    play(d, s, P, READ);
    loop_in = head[d] + 100;
    loop_out = loop_in + loop_len;
    play(d, s, loop_before, READ);
    pressed_at = s->n;
    fx_pad(d, 0);
    play(d, s, 13 * BEAT, READ);
}
static void s_later_loop(unsigned d, struct song *s) { /* the echo is there first, then the DJ sets the loop, and leaves it again */
    play(d, s, P, READ);
    pressed_at = s->n;
    fx_pad(d, 0);
    play(d, s, BEAT, READ);
    loop_in = head[d] - BEAT;
    loop_out = head[d] + BEAT;
    play(d, s, 6 * BEAT, READ);
    loop_out = INT64_MAX;
    play(d, s, 7 * BEAT, READ);
}
static void s_beat_jump(unsigned d, struct song *s) { /* back four beats and on eight while it rings */
    play(d, s, P, READ);
    pressed_at = s->n;
    fx_pad(d, 0);
    play(d, s, BEAT + 5000, READ);
    go(d, head[d] - 4 * BEAT);
    play(d, s, BEAT, READ);
    go(d, head[d] + 8 * BEAT);
    play(d, s, 11 * BEAT, READ);
}
static void s_start(unsigned d, struct song *s) { play(d, s, 6000, READ); fx_pad(d, 0); play(d, s, 3 * BEAT, READ); } /* pressed a quarter beat after the deck started */
static void s_backwards(unsigned d, struct song *s) { play(d, s, 2 * BEAT, READ); PUT(playback[d], build->ls_sas_direction_off, uint32_t, 1); play(d, s, 6000, READ); PUT(playback[d], build->ls_sas_direction_off, uint32_t, 0); fx_pad(d, 0); play(d, s, BEAT, READ); }
static void s_refused(unsigned d, struct song *s) { stems_a.refuse = 1; play(d, s, P, READ); fx_pad(d, 0); play(d, s, BEAT, READ); stems_a.refuse = 0; play(d, s, BEAT, READ); }
static void s_lost(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 3 * READ, READ); stems_a.refuse = 1; play(d, s, 11 * BEAT, READ); stems_a.refuse = 0; play(d, s, 3 * BEAT, READ); }
static void s_hole(unsigned d, struct song *s) { play(d, s, P - 20 * READ, READ); stems_a.refuse = 1; play(d, s, 2 * READ, READ); stems_a.refuse = 0; play(d, s, 18 * READ, READ); fx_pad(d, 0); play(d, s, 13 * BEAT, READ); }
static void s_late(unsigned d, struct song *s) { play(d, s, P, READ); press(d, ARM, 1); if (sfx_decks[d].armed_ms) sfx_decks[d].armed_ms -= 400; press(d, 0, 0); play(d, s, BEAT, READ); }
static void s_no_tempo(unsigned d, struct song *s) { tempos[d].own = 0.0; play(d, s, P, READ); fx_pad(d, 0); play(d, s, BEAT, READ); }
static void s_no_rate(unsigned d, struct song *s) { readers[d][0].rate = 0.0; play(d, s, P, READ); fx_pad(d, 0); play(d, s, BEAT, READ); }
static void s_two(unsigned d, struct song *s) { play(d, s, P, READ); fx_pad(d, 0); play(d, s, 30 * READ, READ); fx_pad(d, BASS); play(d, s, 14 * BEAT, READ); }

static void only(int k) { for (int i = 0; i < 4; i++) loud[i] = k < 0 || i == k ? 1.0f : 0.0f; }

static void test_press(void) {
    float rest;
    for (the_part = 0; the_part < 4; the_part++) {
        both(s_press);
        CHECK(same(0, P), "part %u: something changed before the pad", the_part);
        float g = match(the_part, P + 1000, BEAT - 1000, AT - BEAT, &rest);
        CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "part %u: first repeat %.4f of the part one beat ago, %.4f left over", the_part, g, rest);
        double before = 0;
        for (int b = 0; b < (int)SC_SFX_PASSES; b++) {
            double e = 0;
            for (uint32_t i = P + b * BEAT + 1000; i < (uint32_t)P + (b + 1) * BEAT - 1000; i++) e += added(i) * added(i);
            e = sqrt(e / (BEAT - 2000));
            CHECK(e > 0 && (!b || e < 0.62 * before), "part %u: repeat %d is not quieter (%.6f after %.6f)", the_part, b, e, before);
            before = e;
        }
        CHECK(same(P + SC_SFX_PASSES * BEAT, heard.n), "part %u: something rings after ten beats", the_part);
        /* The three others: with the part itself silent there is nothing to repeat, and not one bit may differ. */
        only(-1); loud[the_part] = 0;
        both(s_press);
        CHECK(same(0, heard.n), "part %u: the other three changed", the_part);
        only(-1);
        /* And alone, once Engine's own ramp is over, what is left of the part is its echo. */
        only((int)the_part);
        both(s_press);
        float dry = 0;
        for (uint32_t i = P + 200; i < stock.n; i++) dry = fmaxf(dry, fabsf(stock.x[2 * i]));
        CHECK(dry == 0, "the stand-in Engine did not silence part %u", the_part);
        float own = jump_in(P + 2000, P + BEAT - 2000), fade = 2 * 0.17f / SC_SFX_FADE; /* what the part itself does, and a 5 ms fade */
        CHECK(jump_in(P - 10, P + 2000) <= own + fade && jump_in(P + BEAT - 2000, heard.n) <= own + fade, "part %u: a step of %.5f / %.5f where the part itself has %.5f",
              the_part, jump_in(P - 10, P + 2000), jump_in(P + BEAT - 2000, heard.n), own);
        only(-1);
    }
    the_part = VOCAL;
    both(s_press_inside);
    float g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "a press while the deck reads a block, after another block was counted: first repeat %.4f, %.4f left over", g, rest);
    puts("press: ten repeats one beat apart, the others bit for bit the same, no step at the edges");
}

/* One repeat is one beat of the track, counted at the track's own sample rate, whatever the sound card runs at. */
static void test_rate(void) {
    const uint32_t beat = 22050; /* 120 BPM at 44.1 kHz */
    float rest;
    song_rate = 44100.0;
    the_part = VOCAL;
    both(s_press);
    const float g = match(VOCAL, P + 1000, beat - 1000, AT - (int64_t)beat, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "a track at 44.1 kHz: first repeat %.4f of the part one beat ago, %.4f left over", g, rest);
    song_rate = 48000.0;
}

static void test_ends(void) {
    const uint32_t Q = P + 40 * READ, F = SC_SFX_FADE + (single ? 2 * SFX_SINGLE : 0); /* without key lock it is rendered a little ahead */
    both(s_back);
    CHECK(most(P, Q) > 0.05f, "no echo before the second press");
    CHECK(same(Q + F, heard.n), "second press: the echo goes on");
    both(s_back_plain_pad);
    CHECK(most(P, Q) > 0.05f && same(Q + F, heard.n), "the part's normal pad does not end the echo");
    both(s_mode);
    CHECK(most(Q - READ, Q) > 0.05f && most(Q, Q + F) > 0 && same(Q + F, heard.n), "leaving the pad mode does not end the echo");
    CHECK(jump_in(Q - 10, Q + F + 10) <= jump_in(P + 2000, Q) * 1.05f, "ending the echo clicks");
    CHECK(!licensed[0] && !licensed[1], "Engine's own effect was asked for");
    both(s_switch_off);
    CHECK(most(Q - READ, Q) > 0.05f && same(Q + F, heard.n), "switching the setting off does not end the echo");
    both(s_stop);
    CHECK(most(P, Q) > 0.05f && same(Q, heard.n), "a stopped deck starts again with an old echo");
    both(s_load);
    /* without key lock 64 frames, 1.4 ms, are rendered ahead */
    CHECK(most(P, Q) > 0.05f && same(Q + (single ? 2 * SFX_SINGLE : 0), heard.n), "a new track starts with an old echo");
    both(s_load_early);
    CHECK(most(P, Q) > 0.05f && same(Q + (single ? 2 * SFX_SINGLE : 0), heard.n), "a new track, its Stems not there yet, starts with an old echo");
    both(s_load_same);
    CHECK(most(P, Q) > 0.05f && same(Q + (single ? 2 * SFX_SINGLE : 0), heard.n), "a new track at the address of the last one starts with an old echo");
    both(s_load_elsewhere);
    CHECK(most(Q, Q + 1000) > 0.05f && most(P + (SC_SFX_PASSES - 1) * BEAT, P + SC_SFX_PASSES * BEAT) > 0, "a load on another deck ends the echo");
    both(s_load_without);
    CHECK(most(P, Q) > 0.05f && same(Q + (single ? 2 * SFX_SINGLE : 0), heard.n), "a new track without Stems starts with an old echo");
    /* the deck still played the old track when the load began: none of that is on the tape of the new one */
    engine_starts();
    sfx_ticks += 1000;
    go(1, AT);
    struct song s = song();
    play(1, &s, P, READ);
    meanwhile = &s;
    give(&stems_a, &sources[0][1]);
    play(1, &s, 2 * READ, READ);
    CHECK(sfx_decks[1].tape.since[0] >= swapped_at && sfx_decks[1].tape.total > swapped_at, "the tape goes back %d frames into the track before", (int)(swapped_at - sfx_decks[1].tape.since[0]));
    free(s.x); free(s.pos); free(s.at);
    puts("second press, normal pad, pad mode, setting off, stop, load: nothing goes on ringing");
}

/* What the hook adds from heard frame `from` on, against the vocal as it was heard `beats` before each moment. Between two jumps, there or
 * `beats` ago, it must be one and the same piece: gives the lowest and the highest level, and the most frames beside the beat. */
struct beat_check { float low, high; int beside, pieces; };
static struct beat_check on_the_beat(uint32_t from, uint32_t n, int beats) {
    struct beat_check c = {9, 0, 0, 0};
    const uint32_t back = (uint32_t)beats * BEAT;
    enum { REACH = 1500 };
    for (uint32_t a = from, b; a < from + n; a = b) {
        for (b = a + 1; b < from + n && heard.pos[b] == heard.pos[b - 1] + 1 && heard.pos[b - back] == heard.pos[b - back - 1] + 1;) b++;
        if (b - a < 2 * SC_SFX_FADE + 2 * REACH + 1500) continue; /* too short to tell */
        float best = -1, level = 0;
        int lag = 0;
        for (int off = -REACH; off <= REACH; off += 2) {
            double xy = 0, xx = 0, yy = 0;
            for (uint32_t i = a + REACH + SC_SFX_FADE; i < b - REACH - SC_SFX_FADE; i += 5) {
                double x = added(i), y = part(0, 0, heard.pos[i - back + (uint32_t)off]);
                xy += x * y; xx += x * x; yy += y * y;
            }
            const float r = xx > 0 && yy > 0 ? (float)(xy / sqrt(xx * yy)) : 0;
            if (r > best) { best = r; lag = off; level = (float)(xy / yy); }
        }
        if (best < 0.9f) level = 0; /* that is something else */
        c.pieces++;
        if (level < c.low) c.low = level;
        if (level > c.high) c.high = level;
        if (abs(lag) > abs(c.beside)) c.beside = lag;
    }
    return c;
}

static void test_place(void) {
    float rest, g;
    both(s_start);
    CHECK(most(0, 6000 + BEAT - 6000 - 100) < 1e-3f, "pressed right after the start: something is repeated that nobody heard");
    g = match(VOCAL, BEAT + 600, 5000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "pressed right after the start: %.4f, %.4f left over", g, rest);
    both(s_backwards);
    CHECK(isfinite(most(0, heard.n)) && most(0, heard.n) < 1.0f, "a deck that ran backwards");
    both(s_two);
    CHECK(same(P + 30 * READ + SC_SFX_PASSES * BEAT, heard.n) && most(P + SC_SFX_PASSES * BEAT, P + 30 * READ + SC_SFX_PASSES * BEAT) > 0, "two parts out: each has its own ten beats");
    /* a track that does not start at the deck's zero, and Stems that start somewhere else in their file */
    track_at = 5000;
    stems_at = 0;
    both(s_press);
    g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "with an offset: %.4f, %.4f left over", g, rest);
    track_at = 0;
    puts("right after the start, backwards, two parts, offsets: what was heard one beat ago is repeated");
    /* As Engine reads: ahead of the sound, and part of it again after every jump. The echo has to be on the beat of what is heard. */
    ahead = 1;
    make_noise();
    enum { Q = AHEAD + 2 * READ }; /* the press is heard this much later */
    const struct { const char *name; session f; uint32_t len, before; int passes, jumps; } c[] = {
        {"no jump", s_press, 0, 0, 3, 0}, {"a four beat loop", s_loop, 4 * BEAT, 9 * BEAT, 3, 0}, {"a two beat loop", s_loop, 2 * BEAT, 5 * BEAT, 3, 0},
        {"a loop of 1.37 beats", s_loop, 32880, 100000, 3, 3}, {"a loop of one beat", s_loop, BEAT, 3 * BEAT, 3, 0},
        {"a loop of half a beat", s_loop, BEAT / 2, 3 * BEAT, 3, 0},
        {"a jump before the press", s_jump, 0, 0, 3, 1}, {"a loop set later", s_later_loop, 0, 0, 3, 0},
        {"a beat jump", s_beat_jump, 0, 0, 4, 0}};
    for (unsigned i = 0; i < sizeof c / sizeof *c; i++) {
        loop_len = c[i].len;
        loop_before = c[i].before;
        pressed_at = P;
        both(c[i].f);
        CHECK(same(0, pressed_at), "%s: something changed before the pad", c[i].name);
        for (int b = 1; b <= c[i].passes; b++) {
            const struct beat_check k = on_the_beat(pressed_at + (uint32_t)(b - 1) * BEAT + Q, BEAT - Q, b);
            const float want = SC_SFX_FIRST * powf(SC_SFX_FEEDBACK, (float)(b - 1));
            /* loops and jumps by the beat are counted exactly, others to within half a read: 279 frames, under 6 ms */
            CHECK(k.pieces && k.low > 0.8f * want && k.high < 1.1f * want && abs(k.beside) <= 4 + 280 * c[i].jumps, "%s: repeat %d has level %.3f to %.3f (not %.3f), %d frames beside the beat",
                  c[i].name, b, k.low, k.high, want, k.beside);
            printf("  %s, repeat %d: level %.3f to %.3f, %+.1f ms\n", c[i].name, b, k.low, k.high, k.beside / 48.0);
        }
        CHECK(same(pressed_at + SC_SFX_PASSES * BEAT + Q + 280 * 13, heard.n), "%s: it rings on after ten beats of what is heard", c[i].name);
        CHECK(most(pressed_at + (SC_SFX_PASSES - 1) * BEAT, pressed_at + SC_SFX_PASSES * BEAT - 4000) > 0, "%s: it is over too soon", c[i].name);
    }
    ahead = 0;
    make_track();
    puts("loops and jumps, read ahead and again as Engine does: the echo is on the beat of what is heard");
}

static void s_key_lock(unsigned d, struct song *s) { /* off, on and off again while it rings */
    single = 1.0;
    play(d, s, P, READ);
    pressed_at = s->n;
    fx_pad(d, 0);
    play(d, s, BEAT, READ);
    single = 0;
    go(d, head[d] + 1);
    play(d, s, BEAT + 333, READ);
    single = 1.0;
    play(d, s, 11 * BEAT, READ);
    single = 0;
}
static void test_without_key_lock(void) {
    const double speeds[] = {1.0, 48000.0 / 44100.0, 0.92, 1.5};
    for (unsigned i = 0; i < sizeof speeds / sizeof *speeds; i++) {
        single = speeds[i];
        both(s_press);
        CHECK(same(0, P), "speed %.3f: something changed before the pad", single);
        /* against the vocal one beat of the track before every output frame */
        for (int b = 0; b < 3; b++) {
            const uint32_t from = P + (uint32_t)((b * BEAT + 1500) / single), n = (uint32_t)((BEAT - 3000) / single);
            double xy = 0, yy = 0, xx = 0;
            for (uint32_t k = from; k < from + n; k++) {
                const double at = heard.at[k] - (b + 1) * BEAT, f = floor(at);
                const float t = (float)(at - f), y = part(0, 0, (int64_t)f) * (1 - t) + part(0, 0, (int64_t)f + 1) * t, x = added(k);
                xy += x * y; yy += y * y; xx += x * x;
            }
            const double g = xy / yy, rest = sqrt(fmax(0, xx - g * xy) / xx), want = SC_SFX_FIRST * pow(SC_SFX_FEEDBACK, b);
            CHECK(g > 0.93 * want && g < 1.01 * want && rest < (b ? 0.2 : 0.01), "speed %.3f, repeat %d: level %.3f (not %.3f), %.3f left over", single, b + 1, g, want, rest);
        }
        const uint32_t end = P + (uint32_t)(SC_SFX_PASSES * BEAT / single) + 200;
        CHECK(most(end - (uint32_t)(5000 / single), end - 600) > 0 && same(end, heard.n), "speed %.3f: not over after ten beats of the track", single);
        const float own = jump_in(P + 2000, P + 9000);
        CHECK(jump_in(P - 10, P + 2000) <= own * 1.05f && jump_in(P + 9000, heard.n) <= own * 1.05f, "speed %.3f: a step", single);
    }
    single = 1.0;
    test_ends();
    for (the_part = 0; the_part < 4; the_part++) {
        both(s_plain);
        CHECK(same(0, heard.n), "without key lock the normal pad of part %u changed the sound", the_part);
        loud[the_part] = 0;
        both(s_press);
        CHECK(same(0, heard.n), "without key lock part %u: the other three changed", the_part);
        only(-1);
    }
    the_part = VOCAL;
    make_noise();
    const struct { const char *name; session f; uint32_t len; } c[] = {{"a loop of one beat", s_loop, BEAT}, {"a loop of 1.37 beats", s_loop, 32880}, {"a beat jump", s_beat_jump, 0}, {"a loop set later", s_later_loop, 0}};
    for (unsigned i = 0; i < sizeof c / sizeof *c; i++) {
        loop_len = c[i].len;
        loop_before = 3 * BEAT;
        both(c[i].f);
        for (int b = 1; b <= 3; b++) {
            const struct beat_check k = on_the_beat(pressed_at + (uint32_t)(b - 1) * BEAT + 400, BEAT - 400, b);
            const float want = SC_SFX_FIRST * powf(SC_SFX_FEEDBACK, (float)(b - 1));
            CHECK(k.pieces && k.low > 0.8f * want && k.high < 1.1f * want && abs(k.beside) <= 4, "without key lock, %s: repeat %d has level %.3f to %.3f (not %.3f), %d frames beside the beat",
                  c[i].name, b, k.low, k.high, want, k.beside);
        }
    }
    /* what is on the tape is what was heard, frame by frame, with the dip on either side of a jump */
    single = 1.0;
    engine_starts();
    sfx_ticks += 1000;
    go(1, AT);
    struct song s = song();
    play(1, &s, P + 11, READ);
    go(1, head[1] + 100000);
    play(1, &s, 4 * READ, READ);
    const struct sfx_deck *d = &sfx_decks[1];
    for (uint32_t i = P - 4 * READ; i < s.n - d->pending; i++) {
        const int64_t beside = (int64_t)i - (P + 11);
        const float dip = beside >= 0 ? (float)beside / SC_SFX_JOIN : (float)(-1 - beside) / SC_SFX_JOIN;
        const float want = part(0, 0, s.pos[i]) * (dip < 1 ? dip : 1), got = d->tape.side[0][(uint32_t)(d->tape.total + d->pending - s.n + i) % SC_SFX_RING];
        if (fabsf(got - want) > 1e-5f) { CHECK(0, "without key lock the tape has %.5f %d frames from the jump, and the deck played %.5f", got, (int)beside, want); break; }
    }
    free(s.x); free(s.pos); free(s.at);
    single = 0;
    ahead = 1;
    both(s_key_lock);
    for (int b = 1; b <= 4; b++) {
        const struct beat_check k = on_the_beat(pressed_at + (uint32_t)(b - 1) * BEAT + 1200, BEAT - 1200, b);
        const float want = SC_SFX_FIRST * powf(SC_SFX_FEEDBACK, (float)(b - 1));
        CHECK(k.pieces && k.low > 0.8f * want && k.high < 1.1f * want && abs(k.beside) <= 10, "key lock switched while it rings: repeat %d has level %.3f to %.3f (not %.3f), %d frames beside the beat",
              b, k.low, k.high, want, k.beside);
    }
    ahead = 0;
    single = 0;
    make_track();
    puts("without key lock, at any speed, and key lock switched while it rings: the same echo");
}

/* ---- the EQ knobs ---- */
static float cc_db(int cc) { /* what a step of the knob is in dB: scTransformStemKnob in build_packs.py, on Engine's 0 .. 0.5 = -40 .. 0 dB */
    return cc <= 0 ? -40.0f : cc >= 64 ? 0.0f : fminf(20.0f * log10f(0.01f + 0.99f * powf((float)cc * 2.0f / 127.0f, 1.163f)), -0.08f);
}
static int cc_now;
static unsigned turned = 1u << VOCAL;
static void turn(unsigned d, struct song *s, int to, uint32_t blocks) {
    const int from = cc_now;
    for (uint32_t b = 1; b <= blocks; b++) {
        play(d, s, READ, READ);
        const int cc = from + (to - from) * (int)b / (int)blocks;
        if (cc != cc_now) knob(d, turned, cc_db(cc_now = cc));
    }
}
static uint32_t turn_blocks = 20; /* a quarter of a second */
static void down(unsigned d, struct song *s) { cc_now = 64; play(d, s, P, READ); turn(d, s, 0, turn_blocks); pressed_at = s->n; }
static void s_turn(unsigned d, struct song *s) { down(d, s); play(d, s, 14 * BEAT, READ); }
static void s_tremble(unsigned d, struct song *s) { /* at its end for three beats, and once more when the echo is over; it does not come to rest on the last step */
    static const int at[] = {1, 0, 2, 0, 0, 1, 3, 0, 1, 1, 2, 1};
    down(d, s);
    knob(d, turned, cc_db(1)); /* before the deck was read again */
    const uint32_t end = s->n + 14 * BEAT;
    for (unsigned b = 0; b < 3 * BEAT / READ; b++) { play(d, s, READ, READ); knob(d, turned, cc_db(at[b % 12])); }
    play(d, s, 9 * BEAT + 3000, READ);
    for (unsigned b = 0; b < BEAT / READ; b++) { play(d, s, READ, READ); knob(d, turned, cc_db(at[b % 12])); }
    play(d, s, end - s->n, READ);
}
static void s_up(unsigned d, struct song *s) { down(d, s); play(d, s, 40 * READ, READ); turn(d, s, 64, 10); play(d, s, 3 * BEAT, READ); turn(d, s, 0, 20); pressed_at = s->n; play(d, s, BEAT, READ); }
static void s_little_up(unsigned d, struct song *s) { down(d, s); play(d, s, 40 * READ, READ); knob(d, turned, cc_db(5)); play(d, s, BEAT, READ); }
static void s_knob_off(unsigned d, struct song *s) { stem_fx_settings(0); s_turn(d, s); turn(d, s, 64, 20); stem_fx_settings(1); }
static void s_other_out(unsigned d, struct song *s) { cc_now = 64; play(d, s, P, READ); turn(d, s, 40, 10); turn(d, s, 64, 10); press(d, BASS, 0); play(d, s, 30 * READ, READ); turn(d, s, 0, 20); play(d, s, 3 * BEAT, READ); turn(d, s, 64, 20); play(d, s, BEAT, READ); }
static void s_load_low(unsigned d, struct song *s) { down(d, s); play(d, s, 40 * READ, READ); load(d, 1); play(d, s, 2 * BEAT, READ); }
static uint32_t set_after; /* Engine puts every level back, and sets the knob's again so many blocks later, where the knob still stands */
static void s_load_and_down(unsigned d, struct song *s) { down(d, s); play(d, s, 40 * READ, READ); load(d, 1); play(d, s, set_after * READ, READ); knob(d, turned, -40.0f); play(d, s, 2 * BEAT, READ); }
static void s_down_standing(unsigned d, struct song *s) { play(d, s, P, READ); sfx_ticks += 90; cc_now = 64; for (int cc = 63; cc >= 0; cc -= 7) knob(d, turned, cc_db(cc)); sfx_ticks += 900; play(d, s, 3 * BEAT, READ); }
static void s_pause_low(unsigned d, struct song *s) { /* full before the pause, turned down in it, and after a moment of Play to the bottom */
    play(d, s, P, READ);
    if (single) for (int i = 0; i < 9000; i++) { float out[2]; (hooked ? hook_ls_single : engine_single)(at_now[d], sas[d], 2, out); }
    else sfx_ticks += 90;
    cc_now = 64;
    for (int cc = 60; cc >= 20; cc -= 8) knob(d, turned, cc_db(cc_now = cc));
    play(d, s, 20 * READ, READ);
    turn(d, s, 0, 5);
    play(d, s, 3 * BEAT, READ);
}
static void s_pad_after_knob(unsigned d, struct song *s) { cc_now = 64; play(d, s, P - 10 * READ, READ); turn(d, s, 30, 9); play(d, s, READ, READ); fx_pad(d, VOCAL); play(d, s, 3 * BEAT, READ); }
static void test_knobs(void) {
    static float clean[LONG];
    const uint32_t F = SC_SFX_FADE + (single ? 2 * SFX_SINGLE : 0);
    const struct { const char *name; unsigned parts; } c[] = {{"high", 1u << VOCAL}, {"mid", 1u << MELODY | 1u << BASS}, {"low", 1u << DRUMS}};
    float rest, g;
    for (unsigned i = 0; i < 3; i++) {
        turned = c[i].parts;
        for (unsigned k = 0; k < 4; k++) {
            only((int)k);
            both(s_turn);
            const uint32_t Q = pressed_at;
            CHECK(same(0, Q), "%s knob: something changed before it was down", c[i].name);
            if (!(turned >> k & 1u)) { CHECK(same(0, heard.n), "%s knob: part %u changed", c[i].name, k); continue; }
            g = match(k, Q + 1000, BEAT - 1000, AT - BEAT, &rest);
            CHECK(fabsf(g - SC_SFX_FIRST) < (single ? 0.02f : 0.002f) && rest < (single ? 0.03f : 0.002f), "%s knob, part %u: the first repeat has %.4f of the part, as a pad's has %.2f; %.4f left over", c[i].name, k, g, SC_SFX_FIRST, rest);
            CHECK(most(Q + (SC_SFX_PASSES - 1) * BEAT, Q + SC_SFX_PASSES * BEAT - 600) > 0 && same(Q + SC_SFX_PASSES * BEAT + F, heard.n), "%s knob, part %u: not over after ten beats", c[i].name, k);
        }
    }
    only(-1);
    turned = 1u << VOCAL;
    sfx_decks[1].single = 0; /* both sessions begin with a new piece: without key lock an echo starts with one, and where they lie goes on from the last session */
    both(s_turn);
    const uint32_t Q = pressed_at;
    for (uint32_t i = 0; i < heard.n; i++) clean[i] = added(i);
    sfx_decks[1].single = 0;
    both(s_tremble);
    float far = 0;
    for (uint32_t i = 0; i < heard.n; i++) far = fmaxf(far, fabsf(added(i) - clean[i]));
    CHECK(far < 1e-5f, "a knob that trembles at its end changes the echo by %.4f", far);
    both(s_up);
    CHECK(most(Q, Q + 40 * READ) > 0.05f && same(Q + 41 * READ + F, pressed_at), "the knob is up again, and the echo goes on");
    CHECK(most(pressed_at + 1000, pressed_at + BEAT - 1000) > 0.1f, "down a second time: no echo");
    both(s_little_up);
    CHECK(most(Q, Q + 40 * READ) > 0.05f && same(Q + 40 * READ + F, heard.n), "the knob is five steps up, and the echo goes on");
    both(s_knob_off);
    CHECK(same(0, heard.n), "the setting is off, and the knob does something");
    both(s_load_low);
    CHECK(most(Q, Q + 40 * READ) > 0.05f && same(Q + 40 * READ + F, heard.n), "a new track, and the knob at its end: the old echo goes on");
    for (unsigned i = 0; i < 4; i++) {
        set_after = (const uint32_t[]){0, 3, 40, 90}[i]; /* up to a second */
        both(s_load_and_down);
        CHECK(same(Q + 40 * READ + F, heard.n), "a new track whose part Engine takes out %u blocks after the load, for the knob stands at its end: an echo", set_after);
    }
    both(s_down_standing);
    CHECK(same(0, heard.n), "turned down on a deck that stands: an echo at the next Play");
    both(s_pause_low);
    CHECK(same(0, heard.n), "turned down in a pause, and to the bottom after it: an echo as loud as before the pause (%.3f)", most(0, heard.n));
    only(BASS);
    both(s_other_out);
    CHECK(same(0, heard.n), "a knob gives the part an echo that a pad took out before");
    only(-1);
    /* A quick turn leaves an echo, a slow one is a fade: nothing of the part comes back. Between them lies how loud the part was about a second before
     * it was gone, half or not, on every model, however long its output blocks are. */
    for (ticks_a_block = 1; ticks_a_block < 5; ticks_a_block++) {
        turn_blocks = 125; /* a second and a half: just above the limit */
        both(s_turn);
        g = match(VOCAL, pressed_at + 1000, BEAT - 1000, AT - BEAT, &rest) / SC_SFX_FIRST;
        CHECK(g >= SFX_QUICK && g < 0.7f, "a turn of 1.5 seconds, %u output blocks a read: the echo is %.3f of the part", ticks_a_block, g);
        for (turn_blocks = 175; turn_blocks <= 350; turn_blocks += 175) { /* two seconds: just below; and four */
            both(s_turn);
            CHECK(same(0, heard.n), "a turn of %.0f seconds, %u output blocks a read: an echo of a part that was faded out (%.3f)", turn_blocks * READ / 48000.0, ticks_a_block, most(0, heard.n));
        }
    }
    ticks_a_block = 2;
    turn_blocks = 20;
    /* The FX pad as it was: its echo is as loud as the part was at the press, wherever the knob came from. */
    both(s_pad_after_knob);
    g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest) / SC_SFX_FIRST;
    CHECK(fabsf(g - powf(10.0f, cc_db(30) / 20)) < 0.01f, "an FX pad with the knob half down: %.3f of the part, not %.3f", g, powf(10.0f, cc_db(30) / 20));
    printf("EQ knobs on the Stems%s: a quick turn down leaves the pad's echo, a slow one and a trembling end start none, up ends it\n", single ? ", without key lock" : "");
}

static void test_never(void) {
    for (the_part = 0; the_part < 4; the_part++) { both(s_plain); CHECK(same(0, heard.n), "the normal pad of part %u changed the sound", the_part); }
    the_part = VOCAL;
    both(s_late);
    CHECK(same(0, heard.n), "a normal press long after the FX pad has an echo");
    both(s_refused);
    CHECK(same(0, heard.n), "no Stems in memory: the pad is a plain mute");
    both(s_no_tempo);
    CHECK(same(0, heard.n), "no tempo: the pad is a plain mute");
    both(s_no_rate);
    CHECK(same(0, heard.n), "no sample rate: the pad is a plain mute");
    float rest;
    both(s_lost);
    for (int b = 0; b < 2; b++) {
        const float g = match(VOCAL, P + b * BEAT + 1000, BEAT - 1000, AT - (b + 1) * BEAT, &rest), want = b ? SC_SFX_FIRST * SC_SFX_FEEDBACK : SC_SFX_FIRST;
        CHECK(g < want * 1.01f && g > want * 0.95f && rest < (b ? 0.2f : 0.002f), "Stems that go away while it rings: repeat %d %.4f, %.4f left over", b + 1, g, rest);
    }
    CHECK(same(P + SC_SFX_PASSES * BEAT, heard.n), "Stems that go away while it rings: not over after ten beats");
    both(s_hole); /* two blocks that were not in memory: a gap in the echo, not a click */
    const uint32_t gap = P + BEAT - 20 * READ;
    CHECK(most(gap + 10, gap + 2 * READ - 10) == 0 && most(gap - READ, gap - 100) > 0.05f && most(gap + 2 * READ + 100, gap + 4 * READ) > 0.05f, "a hole in the Stems: something else is repeated");
    CHECK(jump_in(P - 10, heard.n) <= jump_in(gap + 4 * READ, P + BEAT) + 0.17f / SC_SFX_JOIN, "a hole in the Stems clicks");
    /* off: every press goes to Engine, also the two inputs we use */
    stem_fx_settings(0);
    both(s_press);
    CHECK(same(0, heard.n) && licensed[0] == 2 && !licensed[1], "off: something is different");
    press(1, END, 1);
    CHECK(licensed[1] == 2, "off: Engine's own input is taken");
    stem_fx_settings(1);
    engine_starts();
    press(1, ARM, 0); press(1, END, 0);
    CHECK(licensed[0] == 1 && licensed[1] == 1, "on: a plain Acapella / Instrumental does not reach Engine");
    PUT(pads[1], build->ls_can_use_stems_qobj_off, void *, NULL);
    press(1, ARM, 1);
    CHECK(licensed[0] == 3, "pads of no deck");
    puts("normal pads, late, refused, no tempo, off: the same as Engine alone");
}

/* Engine's Stems reader has what lies around the last read, and gets the rest ready behind that. Sent a beat back, it dropped what came next:
 * the real deck had a hole twice a second. So it is only ever asked for what the deck plays, every part on, a part out or an echo ringing,
 * and not at all while the setting is off. */
static void test_reader(void) {
    for (int way = 0; way < 2; way++) {
        single = way ? 48000.0 / 44100.0 : 0;
        for (int on = 1; on >= 0; on--) {
            stem_fx_settings(on);
            engine_starts();
            stems_a.refuse = stems_a.reads = stems_a.back = 0;
            stems_a.next = 0;
            sfx_ticks += 1000;
            go(1, AT);
            struct song s = song();
            for (int step = 0; step < 5; step++) {
                const int before = stems_a.reads, most = 2 * BEAT / (way ? SFX_SINGLE - 8 : READ) * 2;
                play(1, &s, 2 * BEAT, READ);
                const int reads = stems_a.reads - before;
                const int64_t behind = head[1] - stems_a.next;
                if (on) CHECK(reads >= 2 * BEAT / (int)SC_SFX_PIECE && reads <= most && behind >= -1 && behind <= 2 * SFX_SINGLE,
                              "%s key lock, step %d: %d reads, the last one %d frames behind the deck", way ? "without" : "with", step, reads, (int)behind);
                else CHECK(!stems_a.reads, "off: the Stems are read %d times", stems_a.reads);
                if (step == 0) fx_pad(1, VOCAL);
                if (step == 1) fx_pad(1, BASS);
                if (step == 2) press(1, VOCAL, 0);
                if (step == 3) press(1, DRUMS, 0);
            }
            CHECK(!stems_a.back, "%s key lock: the Stems reader was sent back %d times", way ? "without" : "with", stems_a.back);
            free(s.x); free(s.pos); free(s.at);
        }
    }
    single = 0;
    stem_fx_settings(1);
    puts("the Stems are read where the deck plays and nowhere else, and only while the setting is on");
}

/* Live Stems: the same, with the parts in shared memory. */
static struct ls_shm_region *live;
static size_t live_bytes;
static void live_make(unsigned planes) {
    enum { SLOT = 65536, SLOTS = 6 };
    size_t stride = (40 + (size_t)SLOT * 2 * planes * 2 + 7) & ~(size_t)7;
    live_bytes = 64 + stride * SLOTS;
    free(live);
    assert(!posix_memalign((void **)&live, 64, live_bytes));
    memset(live, 0, live_bytes);
    live->header = (struct ls_shm_header){.magic = LS_MAGIC, .version = 1, .num_slots = SLOTS, .max_slot_frames = SLOT, .sample_rate = 48000, .channels = 2, .packed_stems = (uint16_t)planes, .generation = 9, .active = 1, .total_frames = 48000 * 600};
    for (unsigned s = 0; s < SLOTS; s++) {
        struct ls_shm_slot *t = (struct ls_shm_slot *)(live->slots + s * stride);
        *t = (struct ls_shm_slot){.seq = 2, .generation = 9, .start_frame = (int64_t)s * SLOT, .frame_count = SLOT, .packed_stems = planes, .sample_rate = 48000, .channels = 2, .flags = 1};
        int16_t *pcm = (int16_t *)t->pcm;
        for (unsigned k = 0; k < planes; k++) for (unsigned i = 0; i < SLOT; i++) for (unsigned c = 0; c < 2; c++)
            pcm[(k * SLOT + i) * 2 + c] = (int16_t)lrintf(32768.0f * part(k, c, (int64_t)s * SLOT + i));
    }
}
static void live_deck(unsigned d) {
    PUT(sas[d], build->ls_sas_active_src_off + 12, void *, NULL);
    ls_hook_decks[d].slots[0] = (struct ls_map_slot){.shm = live, .bytes = live_bytes};
    assert(ls_deck_memory(&ls_hook_decks[d])); /* ls_poll_once takes the scratch before it publishes a region */
    ls_hook_decks[d].live_active = ls_hook_decks[d].published_slot = 1;
}
static void s_live(unsigned d, struct song *s) { live_deck(d); play(d, s, P, READ); if (hooked) fx_pad(d, VOCAL); else press(d, VOCAL, 0); play(d, s, 5 * BEAT, READ); press(d, VOCAL, 0); play(d, s, BEAT, READ); }
static void s_live_melody(unsigned d, struct song *s) { live_deck(d); play(d, s, P, READ); if (hooked) fx_pad(d, MELODY); else press(d, MELODY, 0); play(d, s, BEAT, READ); }
static void s_live_and_file(unsigned d, struct song *s) { live_deck(d); PUT(sas[d], build->ls_sas_active_src_off + 12, void *, &stems_a); s_press(d, s); }
static int with_echo;
static void s_live_single(unsigned d, struct song *s) {
    const uint32_t beat = (uint32_t)(BEAT / single);
    live_deck(d);
    play(d, s, P, READ);
    if (with_echo) { fx_pad(d, VOCAL); play(d, s, 4 * beat, READ); return; }
    press(d, VOCAL, 0); play(d, s, beat, READ);
    press(d, VOCAL, 0); play(d, s, beat, READ);
}
/* how loud part k is in what is heard, `beats` beats of the track late */
static float level(unsigned k, int beats, uint32_t from, uint32_t n) {
    double a = 0, b = 0, c = 0, x = 0, y = 0;
    for (uint32_t i = from; i < from + n; i++) { /* a sine: fitted with its own quarter turn, so that a wrong moment does not hide a level */
        const double w = 2 * M_PI * part_hz[k] / 48000 * (heard.at[i] - (double)beats * BEAT), s = sin(w), q = cos(w);
        a += s * s; b += s * q; c += q * q; x += s * heard.x[2 * i]; y += q * heard.x[2 * i];
    }
    const double det = a * c - b * b;
    return (float)(hypot((x * c - y * b) / det, (y * a - x * b) / det) / 0.17);
}
static void test_live(void) {
    float rest;
    live_make(4);
    both(s_live);
    CHECK(same(0, P), "Live Stems: something changed before the pad");
    float g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.005f, "Live Stems: first repeat %.4f, %.4f left over", g, rest);
    CHECK(most(P + 4 * BEAT, P + 5 * BEAT) > 0.005f && same(P + 5 * BEAT + SC_SFX_FADE, heard.n), "Live Stems: the part back, and the echo goes on");
    both(s_live_and_file); /* Engine got the track's Stems meanwhile: they are the ones, and there is one echo */
    g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(same(0, P) && fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "Live Stems beside Engine's: first repeat %.4f, %.4f left over", g, rest);
    live_make(3); /* melody is what the other three leave of the mix: there is nothing to read back */
    both(s_live_melody);
    CHECK(same(0, heard.n), "Live Stems of three parts: the melody pad is a plain mute");
    both(s_live); /* the other three are there */
    g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.005f, "Live Stems of three parts: first repeat of the vocal %.4f, %.4f left over", g, rest);
    /* a deck without key lock: the pad takes the part out of what is heard, its echo follows, and it comes back; the others stay */
    const double speeds[] = {1.0, 48000.0 / 44100.0, 0.92, 1.5};
    for (unsigned planes = 4; planes >= 3; planes--) {
        live_make(planes);
        for (unsigned i = 0; i < sizeof speeds / sizeof *speeds; i++) {
            single = speeds[i];
            const uint32_t beat = (uint32_t)(BEAT / single);
            with_echo = 0;
            both(s_live_single);
            CHECK(same(0, P), "%u Live Stems without key lock, speed %.3f: something changed before the pad", planes, single);
            for (unsigned k = 0; k < 4; k++) { /* 0.04: this stand-in draws a straight line between two frames, Engine and the hook a curve */
                const float before = level(k, 0, 0, P), with = level(k, 0, P + 1000, beat - 2000), after = level(k, 0, P + beat + 1000, beat - 1000);
                CHECK(fabsf(before - 1) < 0.04f && (k == VOCAL ? with < 0.01f : fabsf(with - 1) < 0.04f) && fabsf(after - before) < 0.005f,
                      "%u Live Stems without key lock, speed %.3f: part %u is at %.3f, %.3f while the vocal is out, %.3f after", planes, single, k, before, with, after);
            }
            CHECK(same(P + beat + 300, heard.n), "%u Live Stems without key lock, speed %.3f: not Engine's own sound again after the part is back", planes, single);
            with_echo = 1;
            both(s_live_single);
            float last = SC_SFX_FIRST;
            for (int b = 1; b <= 3; b++, last *= SC_SFX_FEEDBACK) {
                const float g = level(VOCAL, b, P + (uint32_t)(b - 1) * beat + 1500, beat - 3000);
                CHECK(g > 0.93f * last && g < 1.02f * last, "%u Live Stems without key lock, speed %.3f: repeat %d is at %.3f, not %.3f", planes, single, b, g, last);
            }
        }
        single = 0;
    }
    puts("Live Stems: the same echo, from shared memory, with key lock and without");
}

/* ---- Shift + an arrow (#582) ---- */
static unsigned the_arrow = ARM; /* its slot without the effect: Acapella, or END: Instrumental */
static int shifted = 1;
static void arrow(unsigned d) { if (shifted) press(d, ARM, 1); press(d, the_arrow, 0); }
static void s_arrow(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 14 * BEAT, READ); }
static void s_three_pads(unsigned d, struct song *s) { play(d, s, P, READ); for (unsigned k = BASS; k <= MELODY; k++) fx_pad(d, k); play(d, s, 14 * BEAT, READ); }
static int second_shift;
static void s_arrow_twice(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 40 * READ, READ); if (second_shift) press(d, ARM, 1); press(d, the_arrow, 0); play(d, s, 2 * BEAT, READ); }
static void s_arrow_and_pad(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 40 * READ, READ); press(d, DRUMS, 0); play(d, s, 14 * BEAT, READ); }
static void s_arrow_other_arrow(unsigned d, struct song *s) { play(d, s, P, READ); the_arrow = ARM; arrow(d); play(d, s, 40 * READ, READ); the_arrow = END; arrow(d); play(d, s, 14 * BEAT, READ); the_arrow = ARM; }
static void s_pad_then_arrow(unsigned d, struct song *s) { play(d, s, P - 20 * READ, READ); press(d, DRUMS, 0); play(d, s, 20 * READ, READ); arrow(d); play(d, s, 2 * BEAT, READ); }
static void s_arrow_stop(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 40 * READ, READ); sfx_ticks += 90; play(d, s, 2 * BEAT, READ); }
static void s_arrow_mode(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 40 * READ, READ); press(d, END, 1); play(d, s, BEAT, READ); }
static void s_arrow_load(unsigned d, struct song *s) { play(d, s, P, READ); arrow(d); play(d, s, 40 * READ, READ); load(d, 1); play(d, s, 2 * BEAT, READ); }
static void s_arrow_live(unsigned d, struct song *s) { live_deck(d); play(d, s, P, READ); arrow(d); play(d, s, 3 * BEAT, READ); }
/* Drums and melody are silent by the rule for a knob past 12 o'clock (#541), and Engine has their switches on. */
static void s_arrow_solo(unsigned d, struct song *s) { play(d, s, P - 20 * READ, READ); PUT(sas[d], build->ls_sas_gain_off[DRUMS], float, 0.0f); PUT(sas[d], build->ls_sas_gain_off[MELODY], float, 0.0f); play(d, s, 20 * READ, READ); arrow(d); play(d, s, 2 * BEAT, READ); }
static void test_arrow(void) {
    static float three[2 * LONG];
    const uint32_t Q = P + 40 * READ, F = SC_SFX_FADE + (single ? 2 * SFX_SINGLE : 0);
    const char *how = single ? " without key lock" : "";
    float rest, g;
    the_arrow = ARM; shifted = 1;
    /* one press is three pads, and one echo rings instead of three */
    sfx_decks[1].single = 0; /* both sessions begin with a new piece, as in test_knobs */
    both(s_three_pads);
    const uint32_t n = heard.n;
    memcpy(three, heard.x, 2 * n * sizeof(float));
    sfx_decks[1].single = 0;
    both(s_arrow);
    float far = 0;
    for (uint32_t i = 0; i < 2 * n; i++) far = fmaxf(far, fabsf(heard.x[i] - three[i]));
    CHECK(heard.n == n && far < 3e-6f, "Shift + left%s is not the three FX pads: %.6f beside them", how, far);
    CHECK(same(0, P) && most(P + 1000, P + BEAT) > 0.1f && same(P + (uint32_t)(SC_SFX_PASSES * BEAT / (single ? single : 1)) + 200, heard.n), "Shift + left%s: before the press, or after ten beats", how);
    for (unsigned k = 0; k < 4 && !single; k++) { /* what is repeated: each of the three, and never the vocal */
        only((int)k);
        both(s_arrow);
        if (k == VOCAL) { CHECK(same(0, heard.n), "Shift + left: the vocal has an echo"); continue; }
        g = match(k, P + 1000, BEAT - 1000, AT - BEAT, &rest);
        CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "Shift + left, part %u: %.4f, %.4f left over", k, g, rest);
    }
    only(-1);
    /* it really is one: all three are in the sum, and none of them has an echo of its own */
    engine_starts();
    sfx_ticks += 1000;
    go(1, AT);
    struct song s = song();
    play(1, &s, P, READ);
    arrow(1);
    play(1, &s, 3 * READ, READ);
    const struct sfx_deck *d = &sfx_decks[1];
    CHECK(d->sum.beat == BEAT && d->part[BASS].joined && d->part[DRUMS].joined && d->part[MELODY].joined && !d->part[VOCAL].beat && !d->want, "Shift + left%s: not one echo (want %x)", how, d->want);
    free(s.x); free(s.pos); free(s.at);
    /* right: the vocal */
    the_arrow = END;
    only(VOCAL);
    both(s_arrow);
    if (!single) {
        g = match(VOCAL, P + 1000, BEAT - 1000, AT - BEAT, &rest);
        CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "Shift + right: %.4f, %.4f left over", g, rest);
    }
    CHECK(most(P + 1000, P + BEAT) > 0.05f, "Shift + right%s: no echo", how);
    only(-1); loud[VOCAL] = 0;
    both(s_arrow);
    CHECK(same(0, heard.n), "Shift + right%s: the other three changed", how);
    only(-1);
    /* pressed once more, with Shift or without: all is back, and nothing rings */
    for (the_arrow = ARM; the_arrow <= END; the_arrow++) for (second_shift = 0; second_shift < 2; second_shift++) {
        both(s_arrow_twice);
        CHECK(most(P, Q) > 0.05f && same(Q + F, heard.n), "arrow %u pressed again%s%s: something rings on", the_arrow, second_shift ? " with Shift" : "", how);
    }
    the_arrow = ARM;
    /* a pad brings one of them back: its echo is over, the others' is not */
    only(DRUMS);
    both(s_arrow_and_pad);
    CHECK(most(P, Q) > 0.05f && same(Q + F, heard.n), "the drums play again%s, and their echo goes on", how);
    only(MELODY);
    both(s_arrow_and_pad);
    CHECK(most(Q + BEAT, Q + 2 * BEAT) > 0.005f, "the drums play again%s, and the melody's echo is over", how);
    /* the other arrow: the three are back, and the vocal rings */
    both(s_arrow_other_arrow);
    CHECK(most(P, Q) > 0.05f && same(Q + F, heard.n), "left, then right%s: the melody plays again, and its echo goes on", how);
    only(VOCAL);
    both(s_arrow_other_arrow);
    CHECK(same(0, Q) && most(Q + 1000, Q + BEAT) > 0.05f, "left, then right%s: no echo of the vocal", how);
    /* what was out before the press has no echo */
    only(DRUMS);
    both(s_pad_then_arrow);
    CHECK(same(0, heard.n), "the drums were out already%s, and echo at the arrow", how);
    both(s_arrow_solo);
    CHECK(same(0, heard.n), "the drums were silent by a knob past 12%s, and echo at the arrow", how);
    only(BASS);
    both(s_arrow_solo);
    CHECK(most(P, P + BEAT) > 0.05f, "a knob past 12%s: no echo of what was heard", how);
    only(-1);
    /* what ends an echo ends this one */
    both(s_arrow_mode);
    CHECK(most(Q - READ, Q) > 0.05f && same(Q + F, heard.n), "leaving the pad mode%s does not end it", how);
    both(s_arrow_load);
    CHECK(most(P, Q) > 0.05f && same(Q + (single ? 2 * SFX_SINGLE : 0), heard.n), "a new track%s starts with the old one's", how);
    if (!single) {
        both(s_arrow_stop);
        CHECK(most(P, Q) > 0.05f && same(Q, heard.n), "a stopped deck starts again with it");
        live_make(4);
        both(s_arrow_live);
        CHECK(same(0, P) && most(P + 1000, P + BEAT) > 0.1f, "Live Stems: no echo");
    }
    /* without Shift, and with the setting off, the arrows are Engine's */
    shifted = 0;
    for (the_arrow = ARM; the_arrow <= END; the_arrow++) { both(s_arrow); CHECK(same(0, heard.n), "a plain arrow%s changed the sound", how); }
    shifted = 1;
    the_arrow = ARM;
    stem_fx_settings(0);
    both(s_arrow);
    CHECK(same(0, heard.n), "off%s: an arrow has an echo", how);
    stem_fx_settings(1);
    /* the Stems are there in time on slow storage, as for a pad (#513): asked for once a part is out, and not when all are back. With Shift, without,
     * and while Stems FX Pads are off */
    for (int way = 0; way < 3; way++) {
        if (way == 2) stem_fx_settings(0);
        engine_starts();
        stems_wanted = 0;
        if (!way) press(1, ARM, 1);
        press(1, ARM, 0);
        CHECK(stems_wanted == 2, "an arrow (%d) does not ask for the Stems", way);
        stems_wanted = 0;
        press(1, ARM, 0);
        CHECK(!stems_wanted && parts_on[1] == 0x01010101u, "all parts are back (%d), and the Stems are asked for", way);
    }
    stem_fx_settings(1);
    printf("Shift + an arrow%s: one echo of all that goes out, the same as three FX pads\n", how);
}

static void test_four_decks_and_blocks(void) {
    /* four decks at once, each its own part; and the echo does not depend on how the frames are cut */
    engine_starts();
    sfx_ticks += 1000;
    struct song one[4], sizes[2];
    for (unsigned d = 0; d < 4; d++) { one[d] = song(); go(d, AT); }
    only(-1);
    for (unsigned b = 0; b < 60; b++) {
        sfx_ticks++;
        for (unsigned d = 0; d < 4; d++) { if (b == 20) fx_pad(d, d); play(d, &one[d], READ, READ); }
    }
    for (unsigned d = 0; d < 4; d++) {
        double e = 0;
        for (uint32_t i = 40 * READ; i < 60 * READ; i++) e += one[d].x[2 * i] * one[d].x[2 * i];
        CHECK(e > 0 && sfx_decks[d].part[d].beat == BEAT, "deck %u has no echo of its own", d + 1);
        for (unsigned k = 0; k < 4; k++) CHECK(k == d || !sfx_decks[d].part[k].beat, "deck %u rings part %u", d + 1, k);
        free(one[d].x); free(one[d].pos); free(one[d].at);
    }
    for (int i = 0; i < 2; i++) {
        sizes[i] = song();
        engine_starts();
        sfx_ticks += 1000;
        go(0, AT);
        play(0, &sizes[i], P, READ);
        fx_pad(0, 0);
        play(0, &sizes[i], 13 * BEAT, i ? 2047 : READ); /* more than the mixer takes at once: two pieces of one read */
    }
    float worst = 0;
    for (uint32_t i = 0; i < 2 * sizes[0].n; i++) worst = fmaxf(worst, fabsf(sizes[0].x[i] - sizes[1].x[i]));
    CHECK(sizes[0].n == sizes[1].n && worst == 0, "blocks of 2047 frames sound different (%.6f)", worst);
    /* two pads at once: neither waits for the other */
    engine_starts();
    sfx_ticks += 1000;
    go(0, AT);
    struct song two = song();
    play(0, &two, P, READ);
    fx_pad(0, VOCAL);
    fx_pad(0, MELODY);
    play(0, &two, 3 * READ, READ);
    CHECK(sfx_decks[0].part[VOCAL].there && sfx_decks[0].part[MELODY].there, "of two pads at once only one rings");
    free(two.x); free(two.pos); free(two.at);
    for (int i = 0; i < 2; i++) { free(sizes[i].x); free(sizes[i].pos); free(sizes[i].at); }
    puts("four decks, any block size");
}

/* A part goes out while the whole track plays: Engine is told where the deck will be in a second, so that the Stems are there when it comes (#513). */
static void update(void) { if (stems_wanted) stems_ahead(); } /* QQuickItem::update */
static void main_thread(void) { update(); sfx_ticks++; stems_test_ms += 5; update(); } /* two pictures, and an output block between them */
static void *other_thread(void *nothing) { stems_ahead(); return nothing; }
static void test_ahead(void) {
    for (int fx = 1; fx >= 0; fx--) for (int lock = 1; lock >= 0; lock--) {
        const char *how = fx ? lock ? "" : ", no key lock" : lock ? ", Stems FX off" : ", Stems FX off, no key lock";
        stem_fx_settings(fx);
        struct song s = song();
        engine_starts();
        single = lock ? 0 : 1.0;
        go(1, track_at + 3 * BEAT);
        memset(&kept, 0, sizeof kept);
        stems_wanted = 0;
        play(1, &s, P, READ);
        CHECK(!kept.n, "something is kept without a pad%s", how);
        const int64_t at = lock ? line[1] - READ : head[1]; // the last place the deck was read at
        press(1, VOCAL, 0);
        CHECK(!kept.n, "the pad's own thread writes Engine's table%s", how);
        pthread_t other;
        assert(!pthread_create(&other, NULL, other_thread, NULL) && !pthread_join(other, NULL));
        CHECK(!kept.n && stems_wanted == 2, "a thread that is not the main one writes Engine's table%s", how);
        main_thread();
        CHECK(!stems_wanted, "the pad is not done with%s", how);
        CHECK(kept.n == 1 && kept.sas == sas[1] && kept.place == at + 48000 && kept.entry == 1, "a part goes out at %lld: %d times, place %d, entry %d%s", (long long)at, kept.n, kept.place, kept.entry, how);
        PUT(sas[1], build->ls_sas_active_src_off, uint32_t, 0); /* the Stems are not there yet, and the DJ presses again */
        press(1, BASS, 0); main_thread();
        CHECK(kept.n == 2, "a second pad while the whole track still plays: %d times%s", kept.n, how);
        play(1, &s, 4 * READ, READ);
        press(1, DRUMS, 0); main_thread();
        press(1, DRUMS, 0); main_thread();
        CHECK(kept.n == 2, "the parts are what plays: %d times%s", kept.n, how);
        press(1, VOCAL, 0); main_thread();
        press(1, BASS, 0); main_thread();
        play(1, &s, 40 * READ, READ); /* every part is in again */
        reverse_pivot = (double)(lock ? line[1] : head[1]) - 7000;
        PUT(playback[1], SPOT_FN, uintptr_t, (uintptr_t)reverse_track_place);
        PUT(playback[1], build->ls_sas_direction_off, uint32_t, 1);
        play(1, &s, READ, READ); // raw deck positions rise while the track position moves back
        const int32_t raw_back = ls_hook_decks[1].place;
        double turned_back = 0;
        CHECK(ls_turned(sas[1], raw_back, &turned_back) && turned_back != raw_back, "reverse fixture does not turn the deck position%s", how);
        press(1, MELODY, 0); main_thread();
        const int32_t want_back = (int32_t)turned_back - 48000;
        CHECK(kept.n == 3 && kept.place == want_back, "backwards prefetch: raw %d, got %d, want %d%s", raw_back, kept.place, want_back, how);
        stems_next[1].asked = 0;
        stems_ask(1, sas[1], 48000, 4096);
        CHECK(kept.n == 4 && kept.place == want_back, "backwards pending prefetch: got %d, want %d%s", kept.place, want_back, how);
        stems_ask(1, sas[1], 48000, 4096);
        CHECK(kept.n == 4, "still approaching the backwards prefetch%s", how);
        PUT(playback[1], SPOT_FN, uintptr_t, 0);
        PUT(playback[1], build->ls_sas_direction_off, uint32_t, 0);
        press(1, MELODY, 0); main_thread();
        play(1, &s, 40 * READ, READ);
        const int n = kept.n;
        press(1, VOCAL, 0);
        play(1, &s, READ, READ); /* the parts are there before the main thread is */
        main_thread();
        CHECK(kept.n == n, "fast storage: %d times%s", kept.n - n, how);
        press(1, VOCAL, 0);
        play(1, &s, 40 * READ, READ);
        readers[1][0].rate = 0.0; /* nothing is known about the track */
        press(1, VOCAL, 0); main_thread();
        CHECK(kept.n == n + 1 && kept.place == (lock ? line[1] - READ : head[1]) + 44100, "no rate: %d times, place %d%s", kept.n - n, kept.place, how);
        press(1, VOCAL, 0); main_thread();
        const int m = kept.n;
        if (single) for (int i = 0; i < 100; i++) { float out[2]; sfx_ticks++; hook_ls_single(at_now[1] - single, sas[1], 2, out); }
        else sfx_ticks += 90;
        PUT(sas[1], build->ls_sas_active_src_off, uint32_t, 0);
        press(1, VOCAL, 0); main_thread();
        CHECK(kept.n == m, "the deck stands: the place it jumped to is the one to keep%s", how);
        stems_keep = NULL;
        play(1, &s, READ, READ);
        press(1, VOCAL, 0); main_thread(); /* another Engine */
        free(s.x); free(s.pos); free(s.at);
    }
    single = 0;
    stem_fx_settings(1);
    puts("Stems ahead of the deck");
}

/* The same for an EQ knob that takes a part out while the whole track plays: once, when it is down. */
static void test_knob_ahead(void) {
    for (int lock = 1; lock >= 0; lock--) {
        const char *how = lock ? "" : ", no key lock";
        struct song s = song();
        engine_starts();
        single = lock ? 0 : 1.0;
        go(1, track_at + 3 * BEAT);
        memset(&kept, 0, sizeof kept);
        stems_wanted = 0;
        play(1, &s, P, READ);
        const int64_t at = lock ? line[1] - READ : head[1];
        knob(1, 1u << VOCAL, -9.0f);
        CHECK(!stems_wanted, "asked before the knob is down%s", how);
        knob(1, 1u << VOCAL, -40.0f);
        CHECK(!kept.n && stems_wanted == 2, "the knob's own thread writes Engine's table, or nothing is asked (%u)%s", stems_wanted, how);
        main_thread();
        CHECK(kept.n == 1 && kept.sas == sas[1] && kept.place == at + 48000 && kept.entry == 1, "a knob takes a part out: %d times, place %d%s", kept.n, kept.place, how);
        for (int i = 0; i < 6; i++) { knob(1, 1u << VOCAL, i & 1 ? -40.0f : cc_db(1)); main_thread(); }
        CHECK(kept.n == 1, "it trembles at its end: %d times%s", kept.n, how); /* each time would put the place off */
        play(1, &s, 4 * READ, READ);
        knob(1, 1u << DRUMS, -9.0f); knob(1, 1u << DRUMS, -40.0f); main_thread();
        CHECK(kept.n == 1 && !stems_wanted, "the parts are what plays: %d times%s", kept.n, how);
        stem_fx_settings(0);
        knob(1, 1u << BASS, -9.0f); knob(1, 1u << BASS, -40.0f);
        CHECK(!stems_wanted, "the setting is off%s", how);
        stem_fx_settings(1);
        stems_keep = NULL; /* another Engine */
        knob(1, 1u << MELODY, -9.0f); knob(1, 1u << MELODY, -40.0f);
        CHECK(!stems_wanted, "without that function%s", how);
        free(s.x); free(s.pos); free(s.at);
    }
    single = 0;
    puts("Stems ahead of the deck for an EQ knob: once, when it is down");
}

/* Engine quits: the last output block is over, and the decks go. Nothing of theirs may be used then, however recently one played. */
static void test_quitting(void) {
    for (int looked = 2; looked >= 0; looked--) { /* 0: the main thread looks for the first time after that; 1: it had looked; 2: it looks all the time */
        struct song s = song();
        engine_starts();
        go(1, track_at + 3 * BEAT);
        memset(&kept, 0, sizeof kept);
        play(1, &s, P, READ);
        stems_wanted = 0;
        stems_test_ms += 120;
        if (looked) { press(1, VOCAL, 0); main_thread(); CHECK(kept.n == 1, "a playing deck: %d times", kept.n); stems_test_ms += looked == 1 ? 120 : 0; }
        else sfx_ticks++; /* some block since then */
        PUT(sas[1], build->ls_sas_active_src_off, uint32_t, 0);
        if (looked == 2) for (int i = 0; i < 20; i++) { stems_ahead(); stems_test_ms += 5; } /* looked at all along, with nothing to do */
        press(1, BASS, 0);
        for (int i = 0; i < 5; i++) { update(); stems_test_ms += 3; }
        CHECK(kept.n == !!looked, "after the last output block Engine is still told about a deck (%d)", looked);
        main_thread(); /* it was only a pause of the sound card: what was asked for is done now */
        CHECK(kept.n == !!looked + 1 && !stems_wanted, "the output runs again: %d times, %u left", kept.n - !!looked, stems_wanted);
        free(s.x); free(s.pos); free(s.at);
    }
    puts("while Engine quits no deck is used");
}

/* The DSP guards are off: hook_master_output is not there, and no output block is ever counted. A pad and a knob are served all the same, at once. */
static void test_without_the_count(void) {
    dsp_originals[DSP_MASTER] = NULL;
    struct song s = song();
    engine_starts();
    go(1, track_at + 3 * BEAT);
    ticks_a_block = 0;
    memset(&kept, 0, sizeof kept);
    stems_wanted = 0;
    play(1, &s, P, READ);
    stems_test_ms += 120;
    press(1, VOCAL, 0);
    update();
    CHECK(kept.n == 1 && kept.place == line[1] - READ + 48000 && !stems_wanted, "no DSP guards, a pad: %d times, place %d, %u left", kept.n, kept.place, stems_wanted);
    PUT(sas[1], build->ls_sas_active_src_off, uint32_t, 0);
    knob(1, 1u << DRUMS, -9.0f); knob(1, 1u << DRUMS, -40.0f);
    update();
    CHECK(kept.n == 2 && !stems_wanted, "no DSP guards, a knob: %d times, %u left", kept.n - 1, stems_wanted);
    free(s.x); free(s.pos); free(s.at);
    ticks_a_block = 2;
    dsp_originals[DSP_MASTER] = (void *)keep;
    puts("without the DSP guards: the Stems ahead of the deck as before");
}

/* The line in the deck's log, when that did not help. */
static void test_watch(void) {
    FILE *f = tmpfile();
    int err = dup(2);
    assert(f && err >= 0 && !fflush(stderr) && dup2(fileno(f), 2) == 2);
    engine_starts();
    memset(stems_late, 0, sizeof stems_late);
    for (int i = 0; i < 80; i++) { /* a look every tenth of a second */
        const int waits = (i >= 5 && i < 14) || i >= 20; /* nine looks: soon enough */
        if (i != 40) ls_hook_decks[1].place += 4410;
        PUT(sas[1], build->ls_sas_pending_src_off, uint32_t, waits || i >= 14);
        PUT(sas[1], build->ls_sas_active_src_off, uint32_t, (i >= 14 && i < 20) || i >= 55);
        PUT(sas[2], build->ls_sas_pending_src_off, uint32_t, 1); /* this deck stands */
        stems_watch();
    }
    fflush(stderr);
    assert(dup2(err, 2) == 2 && !close(err));
    char text[1024] = "";
    rewind(f);
    size_t n = fread(text, 1, sizeof text - 1, f);
    fclose(f);
    text[n] = 0;
    CHECK(!strcmp(text, "engine-ui-hook: deck 2: a Stems part is off, but the whole track still plays: its Stems are not loaded in time\n"
                        "engine-ui-hook: deck 2: the part went out after 3.4 s\n"), "the log says \"%s\"", text);
    engine_starts();
    puts("the log line");
}

/* The source is the synthetic four-part signal above. Publish the same
 * commands as the control reader, without touching the device's /run file. */
static void roll_cmd(unsigned d, unsigned k, uint32_t serial, uint32_t div, uint32_t first) {
    if (hooked)
        sc_roll_publish(2 * d + k / 2, sc_roll_control.generation, (struct sc_roll_command){serial, div, first});
}

enum { ROLL_V = 1, ROLL_D = 2, ROLL_HOLD = 6 * BEAT };
static uint32_t roll_serial, roll_anchor, roll_divisor[2];
static unsigned roll_mask;
static int roll_shift, roll_live;
static float roll_gain;

static void s_roll(unsigned d, struct song *s) {
    if (roll_live) live_deck(d);
    if (roll_gain != 1.0f) {
        PUT(sas[d], build->ls_sas_gain_off[VOCAL], float, roll_gain);
        gain[d][VOCAL] = roll_gain;
    }
    play(d, s, P, READ);
    if (hooked && roll_live)
        CHECK(sfx_decks[d].id == live && sfx_decks[d].track, "no Live Stems at the Roll input, speed %.3f", single);
    roll_anchor = (uint32_t)((int64_t)at_now[d] - track_at + roll_shift);
    const uint32_t first = roll_shift ? roll_anchor : UINT32_MAX;
    const uint32_t serial = ++roll_serial;
    for (unsigned i = 0; i < 2; i++)
        if (roll_mask & (1u << i)) roll_cmd(d, 2 * i, serial, roll_divisor[i], first);
    play(d, s, ROLL_HOLD, READ);
    CHECK(parts_on[d] == 0x01010101 && target(d, VOCAL) == roll_gain && target(d, DRUMS) == 1.0f,
          "Roll rewrote the part switches or levels");
    for (unsigned i = 0; i < 2; i++) roll_cmd(d, 2 * i, serial, 0, 0);
    play(d, s, BEAT, READ);
}

/* Compare the entire stereo mix to the sum of independently looped stems,
 * excluding only the deliberately crossfaded edges. This catches a whole-
 * deck loop, a double mix, an incorrect phase, decay, or a leaked mute. */
static void check_roll(unsigned mask, int shift, int shared, float gain_v) {
    const uint32_t stop = P + ROLL_HOLD;
    roll_mask = mask;
    roll_shift = shift;
    roll_live = shared;
    roll_gain = gain_v;
    sfx_decks[1].single = 0;
    both(s_roll);
    if (!shared) CHECK(!stems_a.back, "Roll sent the Stems reader back %d times", stems_a.back);
    const uint32_t release = stop + (ahead ? 8000 : 512);
    CHECK(same(release, heard.n), "Roll left something behind when released");
    CHECK(same(0, P), "Roll changed the mix before the press");
    CHECK(most(P, stop) > 0.05f, "no Roll on parts %u, shift %d, speed %.3f", mask, shift, single);
    float error = 0.0f;
    unsigned compared = 0;
    for (uint32_t i = P + (ahead ? 8000 : 256); i < stop; i++) {
        const int64_t at = heard.pos[i] - track_at;
        const float t = single ? (float)(heard.at[i] - floor(heard.at[i])) : 0.0f;
        float want[2] = {0};
        int edge = 0;
        for (unsigned v = 0; v < 2; v++) {
            if (!(mask & (1u << v))) continue;
            const unsigned k = 2 * v;
            const int64_t period = BEAT / roll_divisor[v], age = at - roll_anchor;
            if (age < period - 1) continue; /* the first pass must be dry */
            const int64_t j = age % period;
            if (age < period + SC_ROLL_FADE + 2 || period - j <= SC_ROLL_FADE + 2) { edge = 1; break; }
            for (unsigned c = 0; c < 2; c++) {
                const float a = part(k, c, roll_anchor + j) - part(k, c, at);
                const float b = part(k, c, roll_anchor + j + 1) - part(k, c, at + 1);
                want[c] += (k == VOCAL ? gain_v : 1.0f) * (a + (b - a) * t);
            }
        }
        if (edge) continue;
        for (unsigned c = 0; c < 2; c++) {
            const float e = heard.x[2 * i + c] - stock.x[2 * i + c] - want[c];
            error = !isfinite(e) ? 1000.0f : fmaxf(error, fabsf(e));
        }
        compared++;
    }
    CHECK(compared > ROLL_HOLD / 2 && error < (shared ? 0.00012f : 0.000003f),
          "parts %u, shift %d, speed %.3f, live %d: %u frames, error %.7f", mask, shift, single, shared, compared, error);
}

static uint32_t unavailable_frame(double at, void *self, uint32_t channels, float *out) {
    (void)at; (void)self; (void)channels; (void)out;
    return 0;
}

enum roll_loss { R_TIMEOUT, R_SEEK, R_TRACK, R_RATE, R_BPM, R_NO_STEMS, R_HOLE, R_REVERSE, R_MUTE, R_PAUSE, R_MISSED, R_EXPIRY };
static enum roll_loss roll_loss;
static int roll_slow;
static void s_roll_loss(unsigned d, struct song *s) {
    play(d, s, P, READ);
    const uint32_t serial = ++roll_serial;
    roll_cmd(d, DRUMS, serial, 16, UINT32_MAX);
    play(d, s, BEAT, READ);
    switch (roll_loss) {
    case R_TIMEOUT: roll_cmd(d, DRUMS, 0, 0, 0); break;
    case R_SEEK: go(d, head[d] + BEAT); break;
    case R_TRACK: load(d, 0); break; /* even a new track at the same addresses */
    case R_RATE: track_a.rate = 0; break;
    case R_BPM: tempos[d].own = 0; break;
    case R_NO_STEMS: give(&stems_a, NULL); break;
    case R_HOLE: stems_a.refuse = 1; break;
    case R_REVERSE: PUT(playback[d], build->ls_sas_direction_off, uint32_t, 1); break;
    case R_MUTE: press(d, DRUMS, 0); break;
    case R_PAUSE: sfx_ticks += SFX_STOOD_STILL + 1; break;
    case R_MISSED:
        if (hooked) {
            float out[2] = {0.125f, -0.25f};
            ls_single_original = unavailable_frame;
            CHECK(!hook_ls_single(at_now[d], sas[d], 2, out) && out[0] == 0.125f && out[1] == -0.25f,
                  "Roll changed a failed read");
            ls_single_original = engine_single;
        }
        break;
    case R_EXPIRY: stem_roll_settings(0); break;
    }
    if (roll_slow) single = 0.0005; /* less than one frame of the cached 64 */
    play(d, s, 3 * READ, READ);
    if (roll_slow) single = 1.0;
    track_a.rate = song_rate;
    tempos[d].own = 120.0;
    stems_a.refuse = 0;
    PUT(playback[d], build->ls_sas_direction_off, uint32_t, 0);
    if (roll_loss == R_NO_STEMS) give(&stems_a, &sources[0][1]);
    if (roll_loss == R_MUTE) press(d, DRUMS, 0);
    if (roll_loss == R_EXPIRY) stem_roll_settings(1);
    roll_cmd(d, DRUMS, serial, 16, UINT32_MAX); /* stale keep must not revive */
    play(d, s, BEAT, READ);
    roll_cmd(d, DRUMS, ++roll_serial, 16, UINT32_MAX); /* a new press must work */
    play(d, s, BEAT, READ);
    roll_cmd(d, DRUMS, roll_serial, 0, 0);
    play(d, s, READ, READ);
}

static void s_roll_cancel(unsigned d, struct song *s) {
    play(d, s, P, READ);
    const uint32_t serial = ++roll_serial;
    roll_cmd(d, VOCAL, serial, 4, AT + P + 4 * BEAT);
    play(d, s, 2 * BEAT, READ);
    if (hooked) CHECK(sfx_decks[d].roll->voice[0].period == BEAT / 4, "a four-beat wait was rejected");
    roll_cmd(d, VOCAL, serial, 0, 0);
    play(d, s, 4 * BEAT, READ);
}

static void s_roll_echo(unsigned d, struct song *s) {
    play(d, s, P, READ);
    fx_pad(d, BASS);
    roll_cmd(d, DRUMS, ++roll_serial, 16, UINT32_MAX);
    play(d, s, 3 * BEAT, READ);
    roll_cmd(d, DRUMS, roll_serial, 0, 0);
    play(d, s, BEAT, READ);
}

static void test_roll(void) {
    static const struct sc_roll_slot empty[SC_ROLL_SLOTS];
    sc_roll_control.feed = empty;
    CHECK(!sfx_roll_banks && !sc_roll_ready(), "Roll allocated before any custom pad was assigned");
    dsp_originals[DSP_MASTER] = NULL;
    stem_fx_settings(SFX_ROLL_ONLY);
    stem_roll_settings(SC_ROLL_FIXED);
    CHECK(!sfx_enabled && !sc_roll_ready() && !sfx_roll_banks, "Roll has no release watchdog without DSP master");
    dsp_originals[DSP_MASTER] = (void *)keep;
    stem_fx_settings(SFX_ECHO);
    stem_roll_settings(SC_ROLL_FIXED);
    assert(sc_roll_ready() && sfx_roll_banks);
    CHECK(sc_roll_period(120.0, 44100.0, 8) == 2756 && sc_roll_period(50.0, 48000.0, 1) == 57600 &&
          sc_roll_period(60.0, 96000.0, 1) == 96000 && !sc_roll_period(50.0, 96000.0, 1) &&
          !sc_roll_period(120.0, 48000.0, 3), "Roll folded the beat or chose an invalid duration");
    only(-1);
    roll_divisor[0] = 1;
    roll_divisor[1] = 32;
    check_roll(ROLL_V, 0, 0, 1.0f);
    check_roll(ROLL_D, 0, 0, 1.0f);
    roll_divisor[0] = 4;
    roll_divisor[1] = 16;
    track_at = 5000;
    check_roll(ROLL_V | ROLL_D, 777, 0, 0.625f);
    track_at = 0;
    check_roll(ROLL_V | ROLL_D, -11021, 0, 1.0f);
    stem_fx_settings(SFX_ROLL_ONLY);
    check_roll(ROLL_V | ROLL_D, 777, 0, 1.0f);
    both(s_press);
    CHECK(same(0, heard.n) && licensed[0] == 2, "Shift + ROLL intercepted an Echo pad");
    both(s_turn);
    CHECK(same(0, heard.n), "Shift + ROLL gave an EQ knob an echo");
    stem_fx_settings(SFX_ECHO);
    ahead = 1;
    check_roll(ROLL_V | ROLL_D, -1371, 0, 1.0f);
    ahead = 0;
    both(s_roll_cancel);
    CHECK(same(0, heard.n), "a pad released before its grid point still rolled");
    live_make(4);
    check_roll(ROLL_V | ROLL_D, 1700, 1, 1.0f);
    single = 48000.0 / 44100.0;
    check_roll(ROLL_V | ROLL_D, 1193, 0, 1.0f);
    check_roll(ROLL_V | ROLL_D, -3871, 1, 1.0f);
    single = 0;
    for (int way = 0; way < 2; way++) {
        single = way ? 1.0 : 0;
        for (roll_loss = R_TIMEOUT; roll_loss <= R_EXPIRY; roll_loss++) {
            sfx_decks[1].single = 0;
            if (roll_loss == R_MISSED && !way) continue;
            if (roll_loss == R_MUTE) only(DRUMS);
            both(s_roll_loss);
            const uint32_t lost = P + BEAT, next = lost + 3 * READ + BEAT;
            if (roll_loss == R_MUTE && !way) {
                const float edge = fabsf(heard.x[2 * lost] - heard.x[2 * lost - 2]);
                CHECK(edge < 0.122f, "Roll mute edge %.6f, the source moves at most 0.11 per frame", edge);
            }
            only(-1);
            CHECK(most(P + BEAT / 2, lost) > 0.04f && same(lost + 3 * READ + 512, next) &&
                  most(next + BEAT / 2, next + BEAT) > 0.04f && same(heard.n - 128, heard.n),
                  "Roll invalidation %d, single %d: stale audio or fresh press ignored", roll_loss, way);
        }
    }
    roll_slow = 1;
    for (roll_loss = R_TIMEOUT; roll_loss <= R_EXPIRY; roll_loss++) {
        if (roll_loss != R_TIMEOUT && roll_loss != R_MUTE && roll_loss != R_MISSED && roll_loss != R_EXPIRY) continue;
        sfx_decks[1].single = 0;
        both(s_roll_loss);
        const uint32_t lost = P + BEAT;
        CHECK(most(P + BEAT / 2, lost) > 0.04f && same(lost + 128, lost + 3 * READ),
              "Roll invalidation %d waited for a new source block while scratching", roll_loss);
    }
    roll_slow = 0;
    single = 0;
    only(BASS); /* a simultaneous Drum Roll must not touch the bass echo */
    both(s_roll_echo);
    float rest;
    const float g = match(BASS, P + 1000, BEAT - 1000, AT - BEAT, &rest);
    CHECK(fabsf(g - SC_SFX_FIRST) < 0.002f && rest < 0.002f, "Roll changed another part's Echo");
    only(-1);
    stem_roll_settings(0);
    puts("Roll: Vocal, Drums, both, release, grid, latency, Live Stems, pitch, lost context and Echo");
}

#include "test_roll_single_handoff.h"

/* Synthetic Engine eight-channel file reader, never a Live Stems sidecar. */
static unsigned cold_case;
static void s_roll_cold(unsigned d, struct song *s) {
    play(d, s, P, READ);
    if (hooked) {
        memset(&kept, 0, sizeof kept);
        stems_wanted = 0;
    }
    const uint32_t serial = ++roll_serial;
    const unsigned grid = cold_case == 1 ? AT + P : UINT32_MAX;
    roll_cmd(d, DRUMS, serial, 8, grid);
    stems_a.refuse = 1;
    play(d, s, READ, READ);
    if (hooked) {
        CHECK(!kept.n && stems_wanted == (0x100u << d), "file reader did not defer one cache hint: %x", stems_wanted);
        main_thread();
        CHECK(kept.n == 1 && kept.sas == sas[d] && !stems_wanted, "cold cache did not warm on the UI thread");
    }
    if (cold_case == 2) roll_cmd(d, DRUMS, serial, 0, 0);
    play(d, s, (cold_case == 3 ? 10 : 1) * READ, READ);
    if (hooked) CHECK(!stems_wanted && kept.n == 1, "repeated the prefetch in the same second");
    stems_a.refuse = 0;
    play(d, s, BEAT, READ);
    if (hooked && cold_case == 1)
        CHECK(sfx_decks[d].roll->voice[1].first == AT + P + BEAT / 8, "late native cache lost the quantized phase");
    roll_cmd(d, DRUMS, serial, 0, 0);
    play(d, s, READ, READ);
}

static void s_native_level(unsigned d, struct song *s) {
    if (cold_case) live_deck(d);
    play(d, s, P, READ);
    if (!hooked) return;
    struct sc_nv_message level = {0};
    const int active = sc_nv_snapshot(&sc_nv_latest[d], 0, &level) && level.epoch == sc_nv_epoch;
    if (!cold_case) {
        CHECK(active && level.loads == sfx_decks[d].loads_seen && level.level > 0 && level.level <= 100,
              "no valid meter from the original file reader: level=%u epoch=%u", level.level, level.epoch);
        sfx_stopped(&sfx_decks[d]);
        CHECK(!sc_nv_latest[d].epoch, "meter survived stop");
    } else CHECK(!active, "Live Stems incorrectly advertised as Engine file meter");
}

static void test_native_reader(void) {
    single = 0;
    stem_fx_settings(SFX_ROLL_ONLY);
    stem_roll_settings(SC_ROLL_FIXED | SC_ROLL_BUILD);
    for (cold_case = 0; cold_case < 4; ++cold_case) {
        sfx_decks[1].single = 0;
        both(s_roll_cold);
        CHECK(!stems_a.back && same(0, P + 2 * READ) && same(heard.n - 128, heard.n),
              "cold case %u sought back or leaked on release", cold_case);
        if (cold_case < 2)
            CHECK(most(P + BEAT / 2, P + BEAT) > 0.04f, "one cold read permanently lost press %u", cold_case);
        else CHECK(same(0, heard.n), "released or expired cold press %u revived", cold_case);
    }
    stem_roll_settings(0);
    stem_fx_settings(SFX_METER_ONLY);
    sc_nv_enable(1);
    live_make(4);
    for (cold_case = 0; cold_case < 2; ++cold_case) {
        both(s_native_level);
        CHECK(same(0, heard.n), "read-only meter changed audio (live=%u)", cold_case);
    }
    sc_nv_enable(0);
    stem_fx_settings(SFX_ECHO);
    puts("Original Stems: cold cache, bounded prefetch, press lifetime and read-only native meter");
}

/* New stem pads use the existing feed and the same two render paths. Compare
 * the COMPLETE stereo difference on a four-part synthetic signal. A whole-
 * track key change or a mute of an unrelated part fails the comparison. */
static uint32_t pad_action;
static int pad_shared;
enum { PAD_GRID = P + 777, PAD_END = P + 5 * BEAT };
static void s_stem_action(unsigned d, struct song *s) {
    if (pad_shared) live_deck(d);
    const unsigned part_no = pad_action >> 12 == 1 ? DRUMS : VOCAL;
    play(d, s, P, READ);
    const uint32_t serial = ++roll_serial;
    roll_cmd(d, part_no, serial, pad_action, AT + PAD_GRID);
    play(d, s, PAD_END - P, READ);
    roll_cmd(d, part_no, serial, 0, 0);
    play(d, s, READ, READ);
    CHECK(parts_on[d] == 0x01010101, "stem action %x changed a part switch", pad_action);
}

static void check_stem_action(uint32_t action, int shared) {
    pad_action = action;
    pad_shared = shared;
    sfx_decks[1].single = 0;
    both(s_stem_action);
    const unsigned k = action >> 12 == 1 ? DRUMS : VOCAL;
    CHECK(shared || !stems_a.back, "action %x read the track backwards", action);
    CHECK(same(0, PAD_GRID) && same(PAD_END + 256, heard.n), "action %x leaked outside its hold", action);
    if (action == 0x300c) {
        CHECK(same(0, heard.n), "zero semitones must be dry");
        return;
    }
    float error = 0.0f;
    unsigned count = 0;
    for (uint32_t i = PAD_GRID + SC_ROLL_FADE; i < PAD_END; ++i) {
        const uint32_t age = i - PAD_GRID;
        int64_t from;
        if (k == DRUMS) {
            if (age < BEAT / 2 + SC_ROLL_FADE) continue;
            const uint32_t stage = age / BEAT, period = BEAT >> (1 + stage);
            if (period - age % period <= SC_ROLL_FADE) continue;
            from = AT + PAD_GRID + age % period;
        } else if (action == 0x2002) {
            const uint32_t period = BEAT / 2;
            if (period - age % period <= SC_ROLL_FADE) continue;
            from = AT + PAD_GRID - period + age % period;
        } else {
            /* 750 Hz, period 64. Both delayed heads are integer cycles
             * apart, so +12 produces exactly 1500 Hz after the fade. */
            from = AT + PAD_GRID + 2 * age;
        }
        for (unsigned c = 0; c < 2; ++c) {
            const float want = part(k, c, from) - part(k, c, AT + i);
            const float e = heard.x[2 * i + c] - stock.x[2 * i + c] - want;
            error = !isfinite(e) ? 1000.0f : fmaxf(error, fabsf(e));
        }
        ++count;
    }
    CHECK(count > 3 * BEAT && error < (shared ? 0.00012f : 0.000003f) && most(PAD_GRID, PAD_END) > 0.05f,
          "stem action %x shared %d direct %.1f: %u source frames, error %.7f", action, shared, single, count, error);
}

/* At this boundary the next direct read consumes a new serial before
 * checking its cached correction. A zero note must still fade in output
 * time: the next two output blocks cover less than one source piece. */
static void s_key_zero_slow(unsigned d, struct song *s) {
    play(d, s, 64 * SFX_SINGLE, READ);
    roll_cmd(d, VOCAL, ++roll_serial, 0x3018, UINT32_MAX);
    play(d, s, 32 * SFX_SINGLE, READ);
    const uint32_t zero = s->n;
    roll_cmd(d, VOCAL, ++roll_serial, pad_action, UINT32_MAX);
    single = 1.0 / 64.0;
    play(d, s, 2 * READ, READ);
    single = 1.0;
    if (hooked) {
        CHECK(sfx_decks[d].roll->voice[0].serial == roll_serial && most(zero - READ, zero) > 0.05f,
              "zero note %x did not replace a wet key at the piece boundary", pad_action);
        CHECK(same(zero + SC_ROLL_FADE, s->n), "zero note %x waited for source frames to fade", pad_action);
    }
    roll_cmd(d, VOCAL, roll_serial, 0, 0);
}

/* A settings change on another pad must not cancel an existing vocal lease.
 * Exercise both sizes of history and both directions of the switch. */
static void s_word_assignment(unsigned d, struct song *s) {
    const unsigned base = SC_ROLL_FIXED | SC_ROLL_KEY;
    for (unsigned i = 0; i < 2; i++) {
        const unsigned before = base | (i ? SC_ROLL_WORD : 0);
        stem_roll_settings(before);
        play(d, s, 4 * READ, READ);
        const uint32_t serial = ++roll_serial;
        roll_cmd(d, VOCAL, serial, i ? 0x3018 : 32, UINT32_MAX);
        play(d, s, 4 * READ, READ);
        const uint32_t change = s->n;
        stem_roll_settings(before ^ SC_ROLL_WORD);
        play(d, s, 4 * READ, READ);
        if (hooked) {
            const struct sfx_roll *r = sfx_decks[d].roll;
            CHECK(r->voice[0].serial == serial && r->voice[0].wet == SC_ROLL_FADE &&
                  most(change + READ, s->n) > 0.05f, "Last Word assignment cut the held vocal %u", i);
        }
        roll_cmd(d, VOCAL, serial, 0, 0);
        play(d, s, 3 * READ, READ);
        if (hooked) {
            const struct sfx_roll *r = sfx_decks[d].roll;
            CHECK((r->store[0].word != NULL) == !i && !r->voice[0].period && same(s->n - READ, s->n),
                  "history did not switch cleanly after vocal %u was released", i);
        }
    }
}

/* Vary the piece size independently of the beat. No forward source here:
 * the only past samples available to the effect are its own two rings. */
static void pad_feed(struct sc_roll_voice *v, struct sc_roll_storage *m, struct sc_roll_command cmd,
                     uint32_t frames, double bpm, float *left) {
    float right[509];
    while (frames) {
        const uint32_t n = frames < 509 ? frames : 509;
        const uint32_t at = (uint32_t)v->next;
        assert(at + n <= TRACK);
        memset(left, 0, n * sizeof(float));
        memset(right, 0, n * sizeof(float));
        sc_roll_render(v, m, cmd, at, n, bpm, 48000.0, 1.0f, wave[VOCAL] + at, wave[BASS] + at, left, right);
        frames -= n;
        left += n;
    }
}

/* Drive the production DSP with irregular block boundaries. The correction
 * must remain on the first attack up to and after a quantised change. */
static void test_roll_timing(struct sc_roll_storage *m, float *y) {
    struct sc_roll_voice v = {0};
    const struct sc_roll_command off = {0}, half = {1, 2, UINT32_MAX};
    const uint32_t first = 12000, wait = 1301;
    pad_feed(&v, m, off, first, 120.0, y);
    pad_feed(&v, m, half, 33000, 120.0, y);
    const uint32_t at = (uint32_t)v.next;
    const struct sc_roll_command eighth = {2, 8, at + wait};
    pad_feed(&v, m, eighth, wait + 7000, 120.0, y);
    float err = 0.0f;
    for (unsigned i = 0; i < wait + 7000; i++) {
        const uint32_t phase = i < wait ? (at + i - first) % 12000u : (i - wait) % 3000u;
        if (i >= wait && (i - wait < SC_ROLL_FADE || phase >= 3000u - SC_ROLL_FADE)) continue;
        const float diff = y[i] - (wave[VOCAL][first + phase] - wave[VOCAL][at + i]);
        err = isfinite(diff) ? fmaxf(err, fabsf(diff)) : 1.0f;
    }
    CHECK(v.wet && v.serial == 2 && v.period == 3000 && v.phase == 1000 && err < 0.000003f,
          "gap or lost attack across quantized handoff, phase=%u err=%.6f", v.phase, err);

    /* Longer than the whole original capture. Only the recent ring can
     * provide the preceding beat; don't silence this beat to fill it. */
    const uint32_t step = (uint32_t)v.next;
    const struct sc_roll_command longer = {3, 1, step};
    pad_feed(&v, m, longer, 17003, 120.0, y);
    err = 0.0f;
    for (unsigned i = SC_ROLL_FADE; i < 17003; ++i) {
        const float diff = y[i] - (wave[VOCAL][step - BEAT + i] - wave[VOCAL][step + i]);
        err = isfinite(diff) ? fmaxf(err, fabsf(diff)) : 1.0f;
    }
    CHECK(v.wet && v.serial == 3 && v.period == BEAT && err < 0.000003f,
          "longer handoff lost in history wrap: %.6f", err);

    const struct sc_roll_command pending = {4, 4, (uint32_t)v.next + 2200};
    pad_feed(&v, m, pending, 1100, 120.0, y);
    CHECK(v.serial == 3 && v.scheduled == 4 && v.wet == SC_ROLL_FADE, "first Roll did not hold to the grid");
    pad_feed(&v, m, off, 2000, 120.0, y);
    pad_feed(&v, m, pending, 9000, 120.0, y);
    CHECK(v.serial == 4 && !v.div && !v.wet && !v.scheduled && !v.period, "release before grid revived a pad");

    /* Hundreds of non-integral cycles in noisy audio, both signs of the
     * rounding error. A beat-by-beat rounded loop drifts by many samples. */
    const double tempi[] = {123.456, 127.25, 134.8, 140.625};
    const uint32_t elapsed = 700001;
    for (unsigned j = 0; j < sizeof tempi / sizeof *tempi; ++j) {
        const double bpm = tempi[j], exact = 48000.0 * 60.0 / (bpm * 32.0);
        struct sc_roll_voice a = {0};
        pad_feed(&a, m, (struct sc_roll_command){42, 32, 0}, elapsed, bpm, y);
        const int reference = (int)elapsed - (int)floor(floor((elapsed + 0.4999999) / exact) * exact + 0.5);
        const int delta = abs((int)a.phase - reference);
        CHECK(a.wet == SC_ROLL_FADE && a.phase < a.cycle && (delta <= 1 || fabs(delta - exact) <= 1.0),
              "1/32 drift at %.3f BPM: phase %u expected %d", bpm, a.phase, reference);
    }
    puts("Roll: non-integral grid, queued legato handoff, history wrap and release before grid");
}

static void test_stem_actions(void) {
    CHECK(!sfx_word_banks, "Last Word storage allocated by fixed Roll");
    stem_roll_settings(SC_ROLL_BUILD | SC_ROLL_KEY);
    CHECK(!sfx_word_banks, "Last Word storage allocated by a different action");
    stem_roll_settings(SC_ROLL_BUILD | SC_ROLL_WORD | SC_ROLL_KEY);
    assert(sfx_word_banks);
    make_noise(); /* arbitrary, non-periodic and therefore phase-sensitive */
    struct sc_roll_storage *m = calloc(1, sizeof *m);
    float *y = calloc(TRACK, sizeof *y);
    assert(m && y);
    test_roll_timing(m, y);
    const struct sc_roll_command off = {0};
    const uint32_t quarter[] = {1, 2, 4, 8, 12, 16};
    m->word = &sfx_word_banks[0];
    for (unsigned j = 0; j < sizeof quarter / sizeof *quarter; j++) {
        struct sc_roll_voice v = {0};
        const uint32_t size = 12000 * quarter[j]; /* 60 BPM, up to 192000 frames */
        const uint32_t begin = size + 2001, late = 1001;
        const struct sc_roll_command word = {1, 0x2000 | quarter[j], begin};
        pad_feed(&v, m, off, begin + late, 60.0, y);
        pad_feed(&v, m, word, 3 * size, 60.0, y);
        float err = 0.0f;
        for (unsigned i = SC_ROLL_FADE; i < 3 * size; ++i) {
            const uint32_t index = (late + i) % size;
            if (size - index <= SC_ROLL_FADE) continue;
            const float diff = y[i] - (wave[VOCAL][begin - size + index] - wave[VOCAL][begin + late + i]);
            err = isfinite(diff) ? fmaxf(err, fabsf(diff)) : 1.0f;
        }
        CHECK(v.copied == size && err < 0.000003f, "Last Word %u/4 after ring wrap: %.6f", quarter[j], err);
    }
    struct sc_roll_voice v = {0};
    pad_feed(&v, m, off, 2000, 120.0, y);
    pad_feed(&v, m, (struct sc_roll_command){1, 0x2010, UINT32_MAX}, 100000, 120.0, y);
    CHECK(!v.period && !v.wet && v.serial == 1 && v.next == 102000,
          "a short history started later on the same press or discarded valid input");
    pad_feed(&v, m, (struct sc_roll_command){2, 0x2010, UINT32_MAX}, 509, 40.0, y);
    CHECK(!v.period && !v.wet, "Last Word shortened an oversized capture");
    v = (struct sc_roll_voice){0};
    pad_feed(&v, m, off, BEAT, 120.0, y);
    pad_feed(&v, m, (struct sc_roll_command){3, 0x2801, UINT32_MAX}, 7 * BEAT / 4, 120.0, y);
    for (unsigned loop = 0; loop <= 6; loop++) {
        const unsigned i = loop * BEAT / 4 + 300;
        const float want = loop == 6 ? 0.0f : (wave[VOCAL][BEAT * 3 / 4 + 300] - wave[VOCAL][BEAT + i]) / (float)(1u << loop);
        CHECK(fabsf(y[i] - want) < 0.000003f, "Last Word decay at repeat %u", loop);
    }
    CHECK(!v.period && !v.wet, "Last Word decay failed to return to the running track");
    for (unsigned pitch = 1; pitch <= 4; ++pitch) {
        v = (struct sc_roll_voice){0};
        pad_feed(&v, m, off, BEAT, 120.0, y);
        pad_feed(&v, m, (struct sc_roll_command){1, 0x2002u | (pitch << 8), UINT32_MAX}, BEAT, 120.0, y);
        float error = 0.0f, changed = 0.0f;
        for (uint32_t j = SC_ROLL_FADE; j < BEAT / 2; ++j) {
            const float first = y[j] + wave[VOCAL][BEAT + j];
            const float second = y[j + BEAT / 2] + wave[VOCAL][BEAT + BEAT / 2 + j];
            const float original = wave[VOCAL][BEAT / 2 + j];
            error = isfinite(first) && isfinite(second) ? fmaxf(error, fabsf(first - second)) : 1.0f;
            changed = fmaxf(changed, fabsf(first - original));
        }
        CHECK(error < 0.000003f && changed > 0.03f, "pitched Last Word %u: repeat error %.7f, changed %.5f", pitch, error, changed);
    }
    m->word = NULL;
    const uint32_t cuts[][4] = {{2, 4, 6, 8}, {4, 6, 7, 8}, {1, 2, 4, 8}};
    for (unsigned curve = 0; curve < 3; curve++) for (unsigned beats = 4; beats <= 32; beats *= 2) {
        v = (struct sc_roll_voice){0};
        const struct sc_roll_command build_up = {1, 0x1000u | (curve << 8) | beats, 0};
        for (unsigned stage = 0; stage < 4; ++stage) {
            const uint32_t change = 12000 * beats * cuts[curve][stage] / 8; /* 240 BPM */
            pad_feed(&v, m, build_up, change - (uint32_t)v.next, 240.0, y);
            CHECK(v.stage == stage && v.period == (6000u >> stage), "curve %u changed early at %u", curve, stage);
            pad_feed(&v, m, build_up, 1, 240.0, y);
            CHECK(v.stage == stage + 1 && v.period == (3000u >> stage), "curve %u missed change %u", curve, stage);
        }
        pad_feed(&v, m, build_up, 12000, 240.0, y);
        CHECK(v.period == 375 && v.wet == SC_ROLL_FADE, "Build failed to hold 1/32");
        pad_feed(&v, m, off, 128, 240.0, y);
        CHECK(!v.period && !v.wet && y[127] == 0.0f, "Build did not return to dry");
    }
    /* Poison the room first: a trigger must not read an old tail. There
     * must be early stereo reflections, without extra peak gain. */
    struct sc_roll_space room;
    for (unsigned c = 0; c < 2; ++c)
        for (unsigned i = 0; i < SC_ROLL_ROOM; ++i) m->room[c][i] = 40.0f;
    sc_roll_room_start(&room, 48000.0, 48000);
    const struct sc_roll_pair one = {1.0f, 1.0f}, zero = {0};
    struct sc_roll_pair sample = sc_roll_room(&room, m, 0, one);
    CHECK(fabsf(sample.l - 0.8f) < 0.00001f && sample.l == sample.r, "Build Space did not start at -1.94 dB");
    float stereo = 0.0f, peak = 0.0f;
    for (unsigned i = 1; i <= 48000; ++i) {
        const struct sc_roll_pair input = i < 24000 || i > 26000 ? one : zero;
        sample = sc_roll_room(&room, m, i, input);
        peak = fmaxf(peak, fmaxf(fabsf(sample.l), fabsf(sample.r)));
        if (i > 24000 && i < 26000) stereo = fmaxf(stereo, fabsf(sample.l - sample.r));
    }
    CHECK(peak <= 1.000001f && stereo > 0.01f && sample.l == 1.0f && sample.r == 1.0f,
          "Build Space peak %.5f, stereo %.5f, final gain %.5f", peak, stereo, sample.l);
    v = (struct sc_roll_voice){0};
    const struct sc_roll_command space = {1, 0x1a04, 0};
    pad_feed(&v, m, space, 8000, 240.0, y);
    CHECK(v.stage == 1 && v.space.written == 2000, "Build Space overrode the early curve or missed its entrance");
    pad_feed(&v, m, space, 41000, 240.0, y);
    CHECK(v.stage == 4 && !v.space.inv && v.period == 375, "Build Space did not return to the plain final roll");
    v = (struct sc_roll_voice){0};
    pad_feed(&v, m, off, 2048, 120.0, y);
    pad_feed(&v, m, (struct sc_roll_command){1, 0x3118, UINT32_MAX}, 960, 120.0, y);
    CHECK(v.pitch.glide == 960 && fabsf(v.pitch.speed - 0.5f) < 0.0001f, "short key glide");
    pad_feed(&v, m, (struct sc_roll_command){2, 0x3200, UINT32_MAX}, 6720, 120.0, y);
    CHECK(!v.pitch.glide && v.pitch.speed == -0.5f && v.wet == SC_ROLL_FADE, "long key glide");
    free(m);
    free(y);
    for (unsigned direct = 0; direct <= 1; ++direct) {
        single = direct ? 1.0 : 0.0;
        sfx_decks[1].single = 0;
        both(s_word_assignment);
    }
    single = 1.0;
    for (unsigned glide = 0; glide < 3; ++glide) {
        pad_action = 0x300cu | (glide << 8);
        sfx_decks[1].single = 0;
        both(s_key_zero_slow);
    }
    stem_roll_settings(SC_ROLL_BUILD | SC_ROLL_WORD | SC_ROLL_KEY);
    for (unsigned i = 0; i < TRACK; ++i) wave[VOCAL][i] = (float)sin(2 * M_PI * (i & 63u) / 64.0);
    live_make(4);
    for (unsigned direct = 0; direct <= 1; ++direct) {
        single = direct ? 1.0 : 0.0;
        for (int shared = 0; shared <= 1; ++shared) {
            check_stem_action(0x1004, shared);
            check_stem_action(0x2002, shared);
            check_stem_action(0x3018, shared);
            check_stem_action(0x300c, shared);
        }
    }
    /* Shift + 5 works without enabling Echo or mapping a custom pad. */
    stem_fx_settings(SFX_ROLL_ONLY);
    stem_roll_settings(SC_ROLL_FIXED | SC_ROLL_BUILD);
    for (unsigned direct = 0; direct <= 1; ++direct) {
        single = direct ? 1.0 : 0.0;
        check_stem_action(0x1004, 0);
        check_stem_action(0x1004, 1);
    }
    single = 0;
    make_track();
    stem_roll_settings(0);
    stem_fx_settings(SFX_ECHO);
    puts("Stem pads: Auto Build Up timing, Last Word history and decay, Vocal Key Play without changing the mix");
}

static void read_fx_settings(const char *path, const char *text) {
    static time_t stamp = 1700000000;
    FILE *f = fopen(path, "w");
    assert(f && fputs(text, f) >= 0 && !fclose(f));
    stamp += 5;
    struct timespec t[2] = {{stamp, 0}, {stamp, 0}};
    assert(!utimensat(AT_FDCWD, path, t, 0));
    four_deck_settings = path;
    lim_poll_once();
}

static void test_settings(void) {
    static char path[] = "/tmp/enginex-test-stemfx-conf", code[] = "/tmp/enginex-test-stemfx-board";
    FILE *b = fopen(code, "w");
    assert(b && fputs("JC11\n", b) >= 0 && !fclose(b));
    product_code_path = code;
    const struct { const char *text; int on; unsigned modes; } want[] = {
        {"stems_fx=0\n", 0, 0}, {"stems_eq_mode=1\n", 0, 0}, {"stems_fx=1\n", 1, 0}, {"master_limiter=1\n", 0, 0},
        {"custom_pads=VOCAL_ROLL_4\nstems_fx=0\n", 0, 0}, {"custom_pads=VOCAL_ROLL_8\nstems_fx=1\n", 1, SC_ROLL_FIXED},
        {"stems_fx=1\ncustom_pads=DRUM_ROLL_32\n", 1, SC_ROLL_FIXED},
        {"stems_fx=1\ncustom_pads=LAST_WORD_1/2,AUTO_BUILD_UP_16\n", 1, SC_ROLL_WORD | SC_ROLL_BUILD},
        {"stems_fx=1\nkey_play_vocal=true\n", 1, SC_ROLL_KEY},
        {"stems_fx=1\nkey_play_vocal=1\nkey_shift_pads=0\n", 1, 0},
        {"stems_fx=0\nkey_play_vocal=1\n", 0, 0},
        {"stems_fx=1\nkey_play_vocal=1\ncustom_pads=DRUM_ROLL_4,LAST_WORD_3\n", 1, SC_ROLL_FIXED | SC_ROLL_WORD | SC_ROLL_KEY},
        {"roll_shift_layer=1\n", 0, 0}, /* PRIME 4 is not PRIME 4+ */
        {"stems_fx=1\nauto_gain=1\n", 1, 0}
    };
    for (unsigned i = 0; i < sizeof want / sizeof *want; i++) {
        read_fx_settings(path, want[i].text);
        CHECK(sc_roll_ready() == !!want[i].modes && sfx_roll_modes == want[i].modes, "wrong Roll gate for %s", want[i].text);
        CHECK(sfx_enabled == want[i].on, "\"%s\" gives %d", want[i].text, sfx_enabled);
    }
    b = fopen(code, "w");
    assert(b && fputs("JC11S\n", b) >= 0 && !fclose(b));
    const uint64_t saved = hf_disabled();
    const struct { const char *text; int on; unsigned modes; uint64_t disabled; } layer[] = {
        {"roll_shift_layer=1\n", SFX_ROLL_ONLY, SC_ROLL_FIXED | SC_ROLL_BUILD, 0},
        {"roll_shift_layer=1\ncustom_pads=LAST_WORD_1/2,AUTO_BUILD_UP_16\nkey_play_vocal=1\nstems_fx=0\n", SFX_ROLL_ONLY, SC_ROLL_FIXED | SC_ROLL_BUILD, 0},
        {"stems_fx=0\ncustom_pads=NONE\nroll_shift_layer=1\n", SFX_ROLL_ONLY, SC_ROLL_FIXED | SC_ROLL_BUILD, 0},
        {"roll_shift_layer=0\n", 0, 0, 0},
        {"roll_shift_layer=1x\n", 0, 0, 0},
        {"roll_shift_layer=1\n", 0, 0, UINT64_C(1) << HF_STEMS},
        {"roll_shift_layer=1\n", 0, 0, UINT64_C(1) << HF_DSP_GUARDS},
        {"roll_shift_layer=1\nstems_fx=1\ncustom_pads=LAST_WORD_1/2\n", SFX_ECHO, SC_ROLL_FIXED | SC_ROLL_BUILD | SC_ROLL_WORD, 0},
        {"roll_shift_layer=0\nstems_fx=1\ncustom_pads=LAST_WORD_1/2\n", SFX_ECHO, SC_ROLL_WORD, 0},
        {"roll_shift_layer=1\n", SFX_ROLL_ONLY, SC_ROLL_FIXED | SC_ROLL_BUILD, 0},
        {"vocal_radar=1\n", SFX_METER_ONLY, 0, 0},
        {"vocal_radar=1\nstems_fx=1\n", SFX_ECHO, 0, 0},
        {"vocal_radar=1\nroll_shift_layer=1\n", SFX_ROLL_ONLY, SC_ROLL_FIXED | SC_ROLL_BUILD, 0},
        {"vocal_radar=0\n", 0, 0, 0},
        {"vocal_radar=1\n", 0, 0, UINT64_C(1) << HF_STEMS},
        {"vocal_radar=1\n", 0, 0, UINT64_C(1) << HF_DSP_GUARDS},
        {"", 0, 0, 0}
    };
    struct sfx_deck *d = &sfx_decks[1];
    d->want = d->stood = 1;
    d->armed_ms = mono_ms_now();
    const unsigned cuts = d->cuts;
    for (unsigned i = 0; i < sizeof layer / sizeof *layer; i++) {
        __atomic_store_n(&hf_mask, saved | layer[i].disabled, __ATOMIC_RELEASE);
        read_fx_settings(path, layer[i].text);
        CHECK(sfx_enabled == layer[i].on && sc_roll_ready() == !!layer[i].modes && sfx_roll_modes == layer[i].modes,
              "wrong Shift + ROLL gate for case %u: %s", i, layer[i].text);
        CHECK((sc_nv_epoch & 1u) == (layer[i].on && strstr(layer[i].text, "vocal_radar=1\n")),
              "wrong native meter gate for case %u", i);
        if (!i) CHECK(!d->want && !d->stood && !d->armed_ms && d->cuts != cuts, "Echo left armed when only ROLL remains");
    }
    __atomic_store_n(&hf_mask, saved, __ATOMIC_RELEASE);
    unlink(path); unlink(code);
    puts("stems_fx= and roll_shift_layer= in settings.conf");
}

/* The real Engine's code and tables: mapped, relocated, installed on. */
#include <elf.h>
static char *map_engine(const char *file) {
    FILE *f = fopen(file, "rb");
    assert(f);
    Elf32_Ehdr h;
    assert(fread(&h, sizeof h, 1, f) == 1 && h.e_machine == EM_ARM);
    Elf32_Phdr ph[16];
    assert(h.e_phnum <= 16 && !fseek(f, (long)h.e_phoff, SEEK_SET) && fread(ph, sizeof *ph, h.e_phnum, f) == h.e_phnum);
    size_t room = 0;
    for (int i = 0; i < h.e_phnum; i++) if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > room) room = ph[i].p_vaddr + ph[i].p_memsz;
    char *m = mmap(NULL, room, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    Elf32_Dyn *dyn = NULL;
    for (int i = 0; i < h.e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD) assert(!fseek(f, (long)ph[i].p_offset, SEEK_SET) && fread(m + ph[i].p_vaddr, 1, ph[i].p_filesz, f) == ph[i].p_filesz);
        if (ph[i].p_type == PT_DYNAMIC) dyn = (Elf32_Dyn *)(m + ph[i].p_vaddr);
    }
    fclose(f);
    uint32_t rel = 0, size = 0;
    for (; dyn && dyn->d_tag; dyn++) { if (dyn->d_tag == DT_REL) rel = dyn->d_un.d_ptr; if (dyn->d_tag == DT_RELSZ) size = dyn->d_un.d_val; }
    assert(rel && size);
    for (Elf32_Rel *r = (Elf32_Rel *)(m + rel); (char *)r < m + rel + size; r++) if (ELF32_R_TYPE(r->r_info) == R_ARM_RELATIVE) *(uint32_t *)(m + r->r_offset) += (uint32_t)(uintptr_t)m;
    return m;
}
static void test_site(const char *file) {
    char *m = map_engine(file);
    int found = 0;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) {
        const struct engine_build *b = &engine_builds[i];
        uintptr_t *slots = (uintptr_t *)(m + b->ls_stem_read_slot) - 2;
        if (!b->ls_single_fn || !b->sfx_pad_vtable || slots[2] != (uintptr_t)m + b->ls_stem_read_fn) continue;
        found++;
        build = b;
        /* The one-frame read asks its source for a frame through slot 4 too, and applies the four gains, as the block read does. */
        const char *of = *(const char **)((uintptr_t *)slots[-1] + 1);
        CHECK(strstr(of, "StemAccessSource"), "%s: that vtable belongs to %s", b->name, of);
        CHECK(slots[4] == (uintptr_t)m + b->ls_single_fn, "%s: slot 4 is another function", b->name);
        uintptr_t *pad_slots = (uintptr_t *)(m + b->sfx_pad_vtable) + 12, before[7];
        memcpy(before, pad_slots, sizeof before);
        uintptr_t *reader = (uintptr_t *)(m + b->sfx_reader_vtable);
        CHECK(!strcmp(*(const char **)((uintptr_t *)reader[-1] + 1), "18DirectAccessSource"), "%s: that reader is %s", b->name, *(const char **)((uintptr_t *)reader[-1] + 1));
        const char *tempo = *(const char **)((uintptr_t *)((uintptr_t *)(m + b->sfx_tempo_vtable))[-1] + 1);
        CHECK(!strcmp(tempo, "21PositionModifierStack"), "%s: the tempo is read in %s", b->name, tempo);
        const char *name = *(const char **)((uintptr_t *)pad_slots[-13] + 1);
        CHECK(strstr(name, "StemsPadController"), "%s: that vtable belongs to %s", b->name, name);
        ls_stem_read_original = engine_read;
        slots[2] = (uintptr_t)hook_ls_stem_read; /* Live Stems are installed first */
        uint32_t words[6][2];
        for (int k = 0; k < 6; k++) memcpy(words[k], (void *)before[k], sizeof words[k]);
        for (int bad = 0; bad < 7; bad++) { /* another Engine: hands off */
            uintptr_t *w = bad == 0 ? &pad_slots[3] : bad == 1 ? &slots[4] : bad < 4 ? (uintptr_t *)before[5] + (bad - 2) : bad == 4 ? &pad_slots[2] : &reader[bad == 5 ? 2 : 11];
            const uintptr_t change = bad == 4 ? before[2] ^ before[1] : 0x100000; /* 4: a pad function, but not this pad's */
            sfx_sas_slots = ls_single_slot = NULL;
            *w ^= change;
            find_ls_single((uintptr_t)m);
            install_stem_fx((uintptr_t)m, (size_t)sysconf(_SC_PAGESIZE));
            CHECK(!sfx_sas_slots && !memcmp(words[0], (void *)before[0], sizeof words[0]), "%s: installed on code that is not the known one (%d)", b->name, bad);
            *w ^= change;
        }
        /* Slot 21 keeps a place in memory in both readers, by the function their loads use for the start of a track; another one there is left alone. */
        CHECK(slots[21] == (uintptr_t)m + b->ls_keep_fn && *(uint32_t *)(slots[21] + 24) == 0xe590306cu && *(uint32_t *)(slots[21] + 92) == 0xe5943070u, "%s: slot 21 is another function", b->name);
        /* Slot 15 sets the four levels, compares them with those in the object, and has -40 dB for its bottom. The knobs come in through the second base:
         * its functions for one part's level each go on through slot 15 if that is another function. */
        const uint32_t *lv = (const uint32_t *)slots[15];
        const uintptr_t *second = (const uintptr_t *)((char *)slots + 0xa4);
        CHECK(slots[15] == (uintptr_t)m + b->sfx_levels_fn && lv[8] == 0xedd07a06u && *(const float *)((const char *)&lv[16] + 8 + (lv[16] & 0xffu) * 4) == SFX_KNOB_OUT, "%s: slot 15 is another function", b->name);
        CHECK((intptr_t)second[-2] == -16 && second[-1] == slots[-1], "%s: that is not the second base of StemAccessSource", b->name);
        for (int k = 8; k < 12; k++) {
            const uint32_t *f = (const uint32_t *)second[k];
            int reads = 0, calls = 0;
            for (int i = 0; i < 0xd0; i++) { reads += f[i] == 0xe591103cu; calls += f[i] == 0xe12fff11u; } /* ldr r1, [r1, #60]; bx r1 */
            CHECK(reads == 1 && calls == 1, "%s: the level function %d does not go through slot 15", b->name, k - 8);
        }
        ls_single_original = NULL;
        find_ls_single((uintptr_t)m);
        stems_keep = NULL;
        sfx_levels_original = NULL;
        install_stem_fx((uintptr_t)m, (size_t)sysconf(_SC_PAGESIZE));
        CHECK(sfx_sas_slots == slots && ls_single_slot == &slots[4] && ls_single_original == (ls_single_fn)slots[4], "%s: not found", b->name);
        CHECK(slots[2] == (uintptr_t)hook_ls_stem_read && slots[4] == (uintptr_t)m + b->ls_single_fn && reader[11] == (uintptr_t)m + b->sfx_attach_fn && slots[15] == (uintptr_t)m + b->sfx_levels_fn, "%s: Engine's reads are changed before the setting is on", b->name);
        CHECK(sfx_levels_original == (sfx_levels_fn)slots[15], "%s: the levels are not found", b->name);
        CHECK(stems_keep == (void (*)(void *, int32_t, int32_t))slots[21], "%s: a place cannot be kept", b->name);
        for (int k = 0; k < 6; k++) { /* each function goes to its hook, and the hook on to the same function, with the two values it would have loaded */
            const uint32_t *now = (const uint32_t *)before[k], *stub = (const uint32_t *)(uintptr_t)sfx_pad_original[k];
            CHECK(now[0] == 0xe51ff004u && now[1] == (uint32_t)(uintptr_t)slots_of_pads[k], "%s: pad function %d does not go to its hook", b->name, k);
            CHECK(stub[3] == (uint32_t)before[k] + 8 && stub[4] == *(uint32_t *)(before[k] + 8 + (words[k][0] & 0xfff)) && stub[5] == *(uint32_t *)(before[k] + 12 + (words[k][1] & 0xfff)), "%s: pad function %d is not itself any more", b->name, k);
        }
        sfx_ready = 0;
        stem_fx_settings(1);
        CHECK(slots[2] == (uintptr_t)hook_sfx_read && slots[4] == (uintptr_t)hook_ls_single && reader[11] == (uintptr_t)hook_sfx_attach && sfx_attach_original == (void *)(m + b->sfx_attach_fn) && slots[15] == (uintptr_t)hook_sfx_levels, "%s: not switched on", b->name);
        printf("site of %s: PASS\n", b->name);
    }
    CHECK(found == 1, "%s: %d builds match", file, found);
}

int main(int argc, char **argv) {
    hook_test_engine = 1;
    make_track();
    static _Alignas(4096) uintptr_t table[4096 / sizeof(uintptr_t)]; /* where StemAccessSource's vtable would be */
    build = NULL;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) if (!strcmp(engine_builds[i].name, "5.4.0")) build = &engine_builds[i];
    assert(build && offsetof(struct stems, stream) == 0x10 && offsetof(struct stems, rate) == 0x18 && (char *)&tempos[0].own - (char *)&tempos[0] == 0xe0); /* as DirectAccessSource and PositionModifierStack */
    sfx_tempo_vtable = (uintptr_t)tempo_vtable;
    sfx_reader_vtable = (uintptr_t)stems_vtable;
    stems_vtable[11] = (void *)attach;
    sfx_attach_original = attach;
    dsp_originals[DSP_MASTER] = (void *)keep; /* the DSP guards are on: hook_master_output counts the output blocks */
    engine_starts();
    /* never switched on: not one byte of memory, and nothing runs */
    go(1, AT);
    heard = song(); stock = song();
    fx_pad(1, 0);
    play(1, &heard, 4 * READ, READ);
    CHECK(!sfx_ready && !sfx_decks[1].tape.total && licensed[0] == 2, "off from the start: the hook did something");
    stem_fx_settings(1);
    CHECK(!sfx_ready && !sfx_enabled, "an Engine that was not recognized is touched");
    sfx_sas_slots = table;
    ls_single_slot = table + 4;
    sfx_page = 4096;
    stem_fx_settings(0);
    CHECK(!sfx_ready && !table[2] && !table[4] && !table[15], "off: Engine's reads or levels are touched");
    stem_fx_settings(1);
    assert(sfx_ready && sfx_enabled);
    CHECK(stems_vtable[11] == (void *)hook_sfx_attach, "the loads are not counted");
    CHECK(table[2] == (uintptr_t)hook_sfx_read && table[4] == (uintptr_t)hook_ls_single && !table[3] && !table[5], "not both ways of reading are taken");
    CHECK(table[15] == (uintptr_t)hook_sfx_levels, "the EQ knobs are not seen");
    for (by_knob = 0; by_knob < 2; by_knob++) { /* everything the echo has to do, by the pad and by the knob */
        if (by_knob) puts("---- the same with an EQ knob");
        test_press();
        test_rate();
        test_ends();
        test_place();
        test_without_key_lock();
    }
    by_knob = 0;
    test_knobs();
    single = 1.0;
    test_knobs();
    single = 0;
    test_never();
    test_reader();
    test_live();
    test_arrow();
    single = 1.0;
    test_arrow();
    single = 0;
    test_four_decks_and_blocks();
    test_ahead();
    test_knob_ahead();
    test_quitting();
    test_without_the_count();
    test_watch();
    test_roll();
    test_roll_single_handoff();
    test_stem_actions();
    test_stem_native_meter();
    test_native_reader();
    test_settings();
    for (int i = 1; i < argc; i++) test_site(argv[i]);
    if (argc < 2) puts("no Engine given: site test skipped");
    if (failed) printf("%d check(s) FAILED\n", failed);
    else puts("PASS");
    return failed != 0;
}
#endif
