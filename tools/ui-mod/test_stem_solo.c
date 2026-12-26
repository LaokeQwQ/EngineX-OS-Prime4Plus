/* Stems on the EQ knobs, "only this part" past 12 o'clock (#541): the rule by its numbers, and the hook around it on a stand-in for Engine's
 * StemAccessSource and StemsPadController that works as the real ones do: levels in dB and switches in the object, listeners told under its mutex, the
 * gains sent to the render thread as an event, and a pad that puts its part to 0 or -40 dB without knowing the knob.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_stem_solo.c -ldl -lpthread -lm -o t && ./t [5.4.0 Engine ...]
 * On both architectures. With Engine files of the same width it also checks every place the hook uses in them. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>
#include <elf.h>
#include <math.h>

#define CHECK(c, ...) do { if (!(c)) { printf("FAIL line %d: ", __LINE__); printf(__VA_ARGS__); puts(""); failed++; } } while (0)
static int failed;
enum { VOCAL, BASS, DRUMS, MELODY, W = sizeof(void *) };
static const float TOP = SC_SOLO_TOP;

/* ---- the rule ---- */
static float in_db(float x) { return 20.0f * log10f(x); }
static void test_rule(void) {
    float left[4];
    for (int i = 0; i <= 16; i++) { /* the table is the curve a knob has below 12, mirrored */
        const double want = i == 16 ? 0.0 : 0.01 + 0.99 * pow(1.0 - i / 16.0, 1.163);
        CHECK(fabs(sc_solo_rest(TOP * (float)i / 16.0f) - want) < 1e-6, "step %d: %f instead of %f", i, (double)sc_solo_rest(TOP * (float)i / 16.0f), want);
    }
    float before = 1.0f;
    for (int cc = 65; cc <= 127; cc++) { /* every step of a knob: always quieter, and no step is a jump */
        const float rest = sc_solo_rest(TOP * (float)(cc - 64) / 63.0f);
        CHECK(rest < before && before - rest < 0.02f, "step %d: %f after %f", cc, (double)rest, (double)before);
        before = rest;
    }
    CHECK(before == 0.0f, "the far right leaves %f", (double)before);
    const float half = in_db(sc_solo_rest(TOP / 2));
    CHECK(half < -6.0f && half > -8.0f, "halfway the others are at %.1f dB", (double)half);
    CHECK(sc_solo_rest(0.0f) == 1.0f && sc_solo_rest(-40.0f) == 1.0f && sc_solo_rest(TOP * 3) == 0.0f && sc_solo_rest(NAN) == 1.0f, "outside its range");
    /* nothing past 12: nothing changes, whatever is below */
    CHECK(!sc_solo_rule((const float[4]){0, -40, -12, 0}, 0, left) && left[0] == 1 && left[1] == 1 && left[2] == 1 && left[3] == 1, "changed below 12");
    CHECK(sc_solo_rule((const float[4]){TOP, 0, -12, 0}, 0, left) == 1 && left[0] == 1 && !left[1] && !left[2] && !left[3], "the far right alone");
    /* two past 12: the rest goes by the one that is turned further, its part is whole, and the second one's comes back by how far its knob is behind (#551) */
    CHECK(sc_solo_rule((const float[4]){TOP / 4, 0, TOP / 2, 0}, 0, left) == 5 && left[2] == 1 && left[0] == sc_solo_rest(TOP / 4) && left[1] == sc_solo_rest(TOP / 2) && left[3] == left[1], "two past 12");
    before = 0.0f;
    for (int cc = 64; cc <= 127; cc++) { /* one at the far right, the second from 12 to there: from silence to whole, always louder, and no step is a jump */
        const float db = TOP * (float)(cc - 64) / 63.0f;
        const unsigned past = sc_solo_rule((const float[4]){TOP, 0, 0, db}, 0, left);
        CHECK(past == (cc > 64 ? 9u : 1u) && left[0] == 1 && !left[1] && !left[2] && left[3] >= before && left[3] - before < 0.02f, "the second knob at step %d: %f after %f", cc, (double)left[3], (double)before);
        if (cc == 96) CHECK(in_db(left[3]) < -6.0f && in_db(left[3]) > -8.0f, "the second knob halfway: its part at %.1f dB", (double)in_db(left[3]));
        before = left[3];
    }
    CHECK(before == 1.0f, "both at the far right: the second part at %f", (double)before);
    CHECK(sc_solo_rule((const float[4]){1, 1, 1, 1}, 0, left) == 15 && left[0] == 1 && left[1] == 1 && left[2] == 1 && left[3] == 1, "all past 12");
    CHECK(sc_solo_rule((const float[4]){TOP, 0, 0, 0}, 1u << BASS, left) == 1 && left[1] == 1 && !left[2] && !left[3], "a part a pad brought back");
}

/* ---- Engine ---- */
extern char __executable_start[];
#define AT(p) ((uint32_t)((uintptr_t)(p) - (uintptr_t)__executable_start))
#define PUT(p, off, type, v) (*(type *)((char *)(p) + (off)) = (v))
#define GET(p, off, type) (*(type *)((char *)(p) + (off)))
static _Alignas(16) char sas[LS_INDEX_DECKS][0x340], pads[LS_INDEX_DECKS][0x80], handler[LS_INDEX_DECKS][0x40];
static void *listeners[LS_INDEX_DECKS][3];
static float played[LS_INDEX_DECKS][4];
static unsigned lights[LS_INDEX_DECKS];
static int events, shows, told, others, toggles;
enum { SHOW_BASE = W == 8 ? 24 : 12, PADS_BASE = W == 8 ? 16 : 8, MARK = W == 8 ? 20 : 16 };
static unsigned deck_of(const void *p, const void *of, size_t size) { return (unsigned)(((const char *)p - (const char *)of) / size); }

/* Which of its two readers a deck plays: the whole track until the parts are chosen and the piece of them under the needle is in memory. Engine asks for
 * that one piece, once; it has another one kept where slot 21 says. With piece_ms the storage takes that long, and the piece is a third of a second. */
#define PLAYS(d) GET(sas[d], build->ls_sas_active_src_off, void *)
#define CHOSEN(d) GET(sas[d], build->ls_sas_pending_src_off, void *)
static char parts_are[1];
static float gains[LS_INDEX_DECKS][4];
static unsigned piece_ms, kept_pieces;
static int runs[LS_INDEX_DECKS];
static struct { int32_t at; uint64_t there; } piece[LS_INDEX_DECKS];
static void heard(unsigned d) { for (unsigned k = 0; k < 4; k++) played[d][k] = PLAYS(d) ? gains[d][k] : 1.0f; }
static void arrive(unsigned d) { PLAYS(d) = parts_are; CHOSEN(d) = NULL; heard(d); }
static void own_keep(void *s, int32_t place, int32_t entry) {
    const unsigned d = deck_of(s, sas, sizeof sas[0]);
    assert(entry == STEMS_COMING);
    kept_pieces++;
    piece[d].at = place;
    piece[d].there = stems_test_ms + piece_ms;
}

static void own_update(void *h, void *event) { /* StemAccessSource on the render thread: a part that is switched off has no gain */
    const unsigned d = deck_of(GET(h, SOLO_OWNER, char *), sas, sizeof sas[0]);
    const unsigned char *on = (unsigned char *)event + MARK + 1;
    for (unsigned k = 0; k < 4; k++) gains[d][k] = on[k] ? GET(event, SOLO_AMOUNTS + 4 * k, float) : 0.0f;
    events++;
    if (GET(sas[d], SOLO_STEMS, uint32_t) == 1) { /* it chooses here, and only once the track's Stems are in place */
        if (on[-1]) CHOSEN(d) = PLAYS(d) = NULL; /* marked plain: the track itself */
        else if (!PLAYS(d)) {
            CHOSEN(d) = parts_are;
            if (!piece_ms) arrive(d);
        }
    }
    heard(d);
}
static void own_deferred(void *h, void *event) { own_update(h, event); }
static _Alignas(4096) void *update_vtable[4096 / W] = {[2] = (void *)own_update}, *deferred_vtable[4096 / W] = {[2] = (void *)own_deferred};
static void send_with(void *s, void **vtable) {
    _Alignas(8) char event[80] = {0};
    int plain = 1;
    for (unsigned k = 0; k < 4; k++) {
        const float db = GET(s, SFX_LEVELS + 4 * k, float);
        event[MARK + 1 + k] = GET(s, SOLO_SWITCHES + k, char);
        plain &= event[MARK + 1 + k] && db == 0.0f;
        PUT(event, SOLO_AMOUNTS + 4 * k, float, powf(10.0f, db / 20.0f));
    }
    event[MARK] = (char)plain;
    ((solo_event_fn)vtable[2])(handler[deck_of(s, sas, sizeof sas[0])], event);
}
static void own_send(void *s) { send_with(s, update_vtable); }
static char qobj[LS_INDEX_DECKS], cb[1];
static int own_can_use(void *p) { (void)p; return 1; }
static void shown(unsigned d, uint32_t switches) { /* asks first whether the deck can use Stems */
    assert(hook_ls_can_use_stems(pads[d]));
    lights[d] = 0;
    for (unsigned k = 0; k < 4; k++) lights[d] |= (switches >> (8 * k) & 1u) << k;
    shows++;
}
static void own_show(void *p, uint32_t switches) {
    const unsigned d = deck_of((char *)p - SHOW_BASE, pads, sizeof pads[0]);
    assert(pthread_mutex_trylock((pthread_mutex_t *)(sas[d] + SOLO_MUTEX)));
    shown(d, switches);
}
static void other_show(void *p, uint32_t switches) { (void)p; (void)switches; others++; }
static _Alignas(4096) void *show_vtable[4096 / W] = {[2] = (void *)own_show};
static void *other_vtable[4] = {[2] = (void *)other_show};
static int echoes_back; /* a listener writes the new levels into the knobs' properties, and they set the same levels once more */
static void own_levels(void *s, float vocal, float bass, float drums, float melody);
static _Alignas(4096) void *sas_vtable[4096 / W] = {[15] = (void *)own_levels};
static void tell_levels(void *s) {
    pthread_mutex_t *m = (pthread_mutex_t *)((char *)s + SOLO_MUTEX);
    pthread_mutex_lock(m);
    const float *v = (const float *)((char *)s + SFX_LEVELS);
    if (echoes_back) ((sfx_levels_fn)sas_vtable[15])(s, v[0], v[1], v[2], v[3]);
    pthread_mutex_unlock(m);
}
static void tell(void *s) { /* Engine tells everybody, under its mutex */
    pthread_mutex_t *m = (pthread_mutex_t *)((char *)s + SOLO_MUTEX);
    pthread_mutex_lock(m);
    told++;
    for (void **o = GET(s, SOLO_LISTENERS, void **); o != GET(s, SOLO_LISTENERS + W, void **); o++)
        if (*o) (*(solo_show_fn **)*o)[2](*o, GET(s, SOLO_SWITCHES, uint32_t));
    pthread_mutex_unlock(m);
}
static void own_levels(void *s, float vocal, float bass, float drums, float melody) { /* its slot 15 */
    const float to[4] = {vocal, bass, drums, melody};
    int moved = 0, switched = 0;
    for (unsigned k = 0; k < 4; k++) {
        if (GET(s, SFX_LEVELS + 4 * k, float) == to[k]) continue;
        moved = 1;
        PUT(s, SFX_LEVELS + 4 * k, float, to[k]);
        const char on = to[k] > -40.0f;
        switched |= GET(s, SOLO_SWITCHES + k, char) != on;
        PUT(s, SOLO_SWITCHES + k, char, on);
    }
    if (!moved) return; /* and no lock: whoever calls may have it */
    tell_levels(s);
    if (switched) tell(s);
    own_send(s);
}
static void switches(unsigned d, unsigned on) { /* its slot 10: a part whose switch changes is at 0 or -40 dB */
    int changed = 0;
    for (unsigned k = 0; k < 4; k++)
        if (GET(sas[d], SOLO_SWITCHES + k, char) != (char)(on >> k & 1)) {
            PUT(sas[d], SOLO_SWITCHES + k, char, (char)(on >> k & 1));
            PUT(sas[d], SFX_LEVELS + 4 * k, float, on >> k & 1 ? 0.0f : -40.0f);
            changed = 1;
        }
    if (!changed) return;
    tell(sas[d]);
    own_send(sas[d]);
}
static unsigned switched(unsigned d) { unsigned on = 0; for (unsigned k = 0; k < 4; k++) on |= (unsigned)GET(sas[d], SOLO_SWITCHES + k, char) << k; return on; }
static void own_pad(unsigned k, void *p) { const unsigned d = deck_of((char *)p - PADS_BASE, pads, sizeof pads[0]); toggles++; switches(d, switched(d) ^ 1u << k); shown(d, GET(sas[d], SOLO_SWITCHES, uint32_t)); } /* and shows the new switches itself */
static void own_vocal(void *p, int fx) { (void)fx; own_pad(0, p); }
static void own_bass(void *p, int fx) { (void)fx; own_pad(1, p); }
static void own_drums(void *p, int fx) { (void)fx; own_pad(2, p); }
static void own_melody(void *p, int fx) { (void)fx; own_pad(3, p); }
static _Alignas(4096) void *pads_vtable[4096 / W] = {[2] = (void *)own_vocal, (void *)own_bass, (void *)own_drums, (void *)own_melody};
static void press(unsigned d, unsigned k) { ((solo_pad_fn)pads_vtable[2 + k])(pads[d] + PADS_BASE, 0); }
static void knob(unsigned d, unsigned part, float db) { /* one part's level: Engine takes the other three from the object */
    float v[4];
    for (unsigned k = 0; k < 4; k++) v[k] = k == part ? db : GET(sas[d], SFX_LEVELS + 4 * k, float);
    ((sfx_levels_fn)sas_vtable[15])(sas[d], v[0], v[1], v[2], v[3]);
}
static char reader[LS_INDEX_DECKS][2][64]; /* a deck's readers, for the track and for its Stems: Engine keeps them, a load gives them a source */
static int attached;
static void *own_attach(void *r, void *source) { (void)source; attached++; return r; }
static _Alignas(4096) void *reader_vtable[4096 / W] = {[11] = (void *)own_attach};
static void give(unsigned d, int which) { assert(((void *(*)(void *, void *))reader_vtable[11])(reader[d][which], reader) == reader[d][which]); }
static void main_thread(void);
static int waits; /* its Stems are not in place when the load is over: whoever set this puts them there */
static int in_time; /* the last event of a load comes when the Stems are in place already */
static void load_only(unsigned d) {
    PUT(sas[d], SOLO_STEMS, uint32_t, 0);
    PLAYS(d) = CHOSEN(d) = NULL;
    give(d, 0);
    switches(d, 15);
    if (!in_time) own_send(sas[d]);
    give(d, 1);
    PUT(sas[d], SOLO_STEMS, uint32_t, !waits);
    if (in_time) own_send(sas[d]);
    heard(d);
    shown(d, GET(sas[d], SOLO_SWITCHES, uint32_t)); /* and shows the switches when it is done */
}
static void load(unsigned d) { load_only(d); main_thread(); }
static struct engine_build here;
static void engine_starts(void) {
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) if (engine_builds[i].solo_update) here = engine_builds[i];
    here.ls_stem_read_slot = AT(&sas_vtable[2]); here.sfx_levels_fn = AT(own_levels);
    here.solo_update = AT(&update_vtable[2]); here.solo_update_fn = AT(own_update);
    here.solo_deferred = AT(&deferred_vtable[2]); here.solo_deferred_fn = AT(own_deferred);
    here.solo_send_fn = AT(own_send);
    here.sfx_reader_vtable = AT(reader_vtable); here.sfx_attach_fn = AT(own_attach);
    here.solo_pads = AT(&pads_vtable[2]);
    const solo_pad_fn own[4] = {own_vocal, own_bass, own_drums, own_melody};
    for (unsigned k = 0; k < 4; k++) here.solo_pad_fn[k] = AT(own[k]);
    here.solo_show = AT(&show_vtable[2]); here.solo_show_fn = AT(own_show);
    build = &here;
    ls_can_use_stems_original = own_can_use;
    for (unsigned d = 0; d < LS_INDEX_DECKS; d++) {
        PUT(sas[d], 0, void *, sas_vtable);
        PUT(sas[d], SOLO_STEMS, uint32_t, 1);
        for (unsigned k = 0; k < 4; k++) { PUT(sas[d], SOLO_SWITCHES + k, char, 1); PUT(sas[d], SFX_LEVELS + 4 * k, float, 0.0f); played[d][k] = 1; }
        assert(!pthread_mutex_init((pthread_mutex_t *)(sas[d] + SOLO_MUTEX), NULL));
        PUT(pads[d], PADS_BASE, void *, pads_vtable);
        PUT(pads[d], SHOW_BASE, void *, show_vtable);
        PUT(pads[d], PADS_BASE + SOLO_PADS_MIXER, void *, sas[d] + SOLO_MIXER); /* one field, seen from both bases */
        assert(PADS_BASE + SOLO_PADS_MIXER == SHOW_BASE + SOLO_SHOW_MIXER);
        static void *other[2] = {other_vtable};
        listeners[d][0] = other;
        listeners[d][1] = NULL;
        listeners[d][2] = pads[d] + SHOW_BASE;
        PUT(sas[d], SOLO_LISTENERS, void *, &listeners[d][0]);
        PUT(sas[d], SOLO_LISTENERS + W, void *, &listeners[d][3]);
        PUT(handler[d], SOLO_OWNER, void *, sas[d]);
        ls_hook_decks[d].sas = sas[d];
        ls_hook_decks[d].stemmed_qobj = &qobj[d];
        PUT(pads[d], build->ls_can_use_stems_qobj_off, void *, &qobj[d]);
        PUT(pads[d], build->ls_can_use_stems_cb_off, void *, cb);
        PUT(sas[d], build->ls_sas_active_src_off + 2 * W, void *, reader[d][0]);
        PUT(sas[d], build->ls_sas_active_src_off + 3 * W, void *, reader[d][1]);
        lights[d] = 15;
    }
}
static void main_thread(void) { /* QQuickItem::update, and output blocks between */
    for (int i = 0; i < 14; i++) {
        _ZN10QQuickItem6updateEv(NULL);
        sfx_ticks++;
        stems_test_ms += 5;
        for (unsigned d = 0; d < LS_INDEX_DECKS; d++) {
            if (!runs[d]) continue;
            ls_here(&ls_hook_decks[d], ls_hook_decks[d].place + 220);
            const int32_t into = ls_hook_decks[d].place - piece[d].at;
            if (CHOSEN(d) && piece[d].there && stems_test_ms >= piece[d].there && into >= 0 && into < 14700) arrive(d);
        }
    }
}
static int plays(unsigned d, float vocal, float bass, float drums, float melody) {
    const float want[4] = {vocal, bass, drums, melody};
    for (unsigned k = 0; k < 4; k++) if (fabsf(played[d][k] - want[k]) > 1e-5f) { printf("deck %u part %u: %f instead of %f\n", d, k, (double)played[d][k], (double)want[k]); return 0; }
    return 1;
}
#define LIT(...) lit((const int[]){__VA_ARGS__}, sizeof((int[]){__VA_ARGS__}) / sizeof(int))
static unsigned lit(const int *k, size_t n) { unsigned v = 0; for (size_t i = 0; i < n; i++) v |= 1u << k[i]; return v; }
/* what a pad shows is what is heard: always */
static void honest(unsigned d, int line) {
    unsigned heard = 0;
    for (unsigned k = 0; k < 4; k++) heard |= (unsigned)(played[d][k] > 0.0f) << k;
    if (heard != lights[d]) { printf("FAIL line %d: the pads show %x, heard is %x\n", line, lights[d], heard); failed++; }
}
#define HONEST(d) honest(d, __LINE__)

static float amp(float db) { return powf(10.0f, db / 20.0f); }

static void test_off(void) {
    stem_solo_settings(1);
    CHECK(!solo_patched && !solo_on, "an Engine that was not recognized is touched");
    /* one place that is not the known one: hands off */
    install_stem_solo((uintptr_t)__executable_start, 4096);
    CHECK(!solo_known, "installed without the hook on the decks");
    void **places[] = {&sas_vtable[15], &update_vtable[2], &deferred_vtable[2], &show_vtable[2], &pads_vtable[2], &pads_vtable[5], &reader_vtable[11]};
    ls_stem_read_original = (ls_stem_read_fn)test_off;
    for (unsigned i = 0; i < sizeof places / sizeof *places; i++) {
        void *was = *places[i];
        *places[i] = (void *)test_off;
        install_stem_solo((uintptr_t)__executable_start, 4096);
        CHECK(!solo_known, "installed on another Engine (%u)", i);
        *places[i] = was;
    }
    install_stem_solo((uintptr_t)__executable_start, 4096);
    CHECK(solo_known, "not found");
    stem_solo_settings(0);
    CHECK(sas_vtable[15] == (void *)own_levels && update_vtable[2] == (void *)own_update && deferred_vtable[2] == (void *)own_deferred && show_vtable[2] == (void *)own_show &&
          pads_vtable[2] == (void *)own_vocal && reader_vtable[11] == (void *)own_attach && !solo_changed, "off: Engine is touched");
    knob(0, VOCAL, 6.0f); /* Engine's own way: louder */
    CHECK(plays(0, amp(6), 1, 1, 1), "off");
    knob(0, VOCAL, 0.0f);
}

static void test_knobs(void) {
    knob(1, VOCAL, TOP / 2); /* it stands there when the setting is switched on */
    CHECK(plays(1, amp(TOP / 2), 1, 1, 1), "off");
    stem_solo_settings(1);
    CHECK(solo_changed && pads_vtable[2] != (void *)own_vocal, "not switched on");
    main_thread();
    const float half = sc_solo_rest(TOP / 2);
    CHECK(!solo_changed && plays(1, 1, half, half, half), "a knob that already stood past 12");
    HONEST(1);
    stem_solo_settings(0);
    main_thread();
    CHECK(plays(1, amp(TOP / 2), 1, 1, 1), "off again: louder at once");
    stem_solo_settings(1);
    main_thread();
    knob(1, VOCAL, TOP);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "far right: only the vocal, lights %x", lights[1]);
    CHECK(switched(1) == 15 && GET(sas[1], SFX_LEVELS + 4 * DRUMS, float) == 0.0f && GET(sas[1], SFX_LEVELS, float) == TOP, "Engine's own levels are not the knobs' any more");
    knob(1, DRUMS, TOP / 4); /* the second one: a little (#551), the rest stays out by the further one */
    CHECK(plays(1, 1, 0, sc_solo_rest(TOP - TOP / 4), 0) && lights[1] == LIT(VOCAL, DRUMS), "two past 12, lights %x", lights[1]);
    knob(1, DRUMS, TOP);
    CHECK(plays(1, 1, 0, 1, 0) && lights[1] == LIT(VOCAL, DRUMS), "two at the far right, lights %x", lights[1]);
    knob(1, DRUMS, TOP / 4);
    knob(1, VOCAL, 0.0f);
    const float quarter = sc_solo_rest(TOP / 4);
    CHECK(plays(1, quarter, quarter, 1, quarter), "the first one back at 12");
    HONEST(1);
    knob(1, BASS, -12.0f); /* one left, one right */
    CHECK(plays(1, quarter, quarter * amp(-12), 1, quarter), "one left, one right");
    knob(1, DRUMS, 0.0f);
    CHECK(plays(1, 1, amp(-12), 1, 1), "back at 12: only the one that is left of it");
    knob(1, BASS, -40.0f);
    CHECK(plays(1, 1, 0, 1, 1) && lights[1] == LIT(VOCAL, DRUMS, MELODY), "a knob at its bottom");
    knob(1, MELODY, TOP);
    CHECK(plays(1, 0, 0, 0, 1) && lights[1] == LIT(MELODY), "right, with one at its bottom");
    knob(1, BASS, 0.0f); /* mid moves both; here one after the other, as Engine does it */
    CHECK(plays(1, 0, 0, 0, 1) && lights[1] == LIT(MELODY), "turned back under it");
    knob(1, MELODY, 0.0f);
    CHECK(plays(1, 1, 1, 1, 1) && lights[1] == 15 && !memcmp(played[1], (const float[4]){1, 1, 1, 1}, 16), "everything is there again");
    const int before = shows;
    for (int i = 1; i < 16; i++) knob(1, VOCAL, TOP * (float)i / 16.0f);
    CHECK(shows == before, "the lights are set again for every step of a knob");
    knob(1, VOCAL, 0.0f);
    CHECK(plays(2, 1, 1, 1, 1) && plays(3, 1, 1, 1, 1) && others == told, "another deck, or another listener, was touched");
}

static void test_pads(void) {
    const int began = toggles;
    /* a part that is silent because another knob is right: its light is out, and its pad brings it back */
    knob(1, VOCAL, TOP);
    press(1, DRUMS);
    CHECK(plays(1, 1, 0, 1, 0) && lights[1] == LIT(VOCAL, DRUMS) && toggles == began, "a pad of a silent part, lights %x", lights[1]);
    press(1, DRUMS);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL) && toggles == began + 1, "and out again");
    press(1, DRUMS);
    CHECK(plays(1, 1, 0, 1, 0) && lights[1] == LIT(VOCAL, DRUMS), "and in");
    knob(1, VOCAL, TOP * 0.9f);
    CHECK(played[1][DRUMS] == 1.0f && played[1][BASS] < 0.1f, "it does not stay when the knob moves");
    HONEST(1);
    knob(1, VOCAL, 0.0f);
    knob(1, VOCAL, TOP);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "the next time round it is out again");
    /* the part that is left, by its own pad: silence, not the rest of the track */
    press(1, VOCAL);
    CHECK(plays(1, 0, 0, 0, 0) && !lights[1], "the pad of the part that is left, lights %x", lights[1]);
    press(1, VOCAL);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "and back");
    press(1, VOCAL);
    knob(1, VOCAL, TOP * 0.95f);
    CHECK(played[1][VOCAL] == 1.0f && played[1][DRUMS] > 0 && played[1][DRUMS] < 0.1f, "its knob brings it back, as it always does");
    HONEST(1);
    knob(1, VOCAL, 0.0f);
    CHECK(plays(1, 1, 1, 1, 1) && lights[1] == 15 && !solo_decks[1].stay && !solo_decks[1].kept[0], "all is as before");
    /* Engine's other pads, Acapella and Instrumental of the 64-bit models, show the switches themselves too: the main thread sets the lights right */
    knob(1, VOCAL, TOP);
    main_thread();
    switches(1, LIT(VOCAL, MELODY));
    shown(1, GET(sas[1], SOLO_SWITCHES, uint32_t));
    main_thread();
    HONEST(1);
    switches(1, 15);
    shown(1, GET(sas[1], SOLO_SWITCHES, uint32_t));
    main_thread();
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "after another pad of Engine's: lights %x", lights[1]);
    CHECK(!solo_changed, "the main thread never comes to an end");
    knob(1, VOCAL, 0.0f);
    /* a part a pad took out before: it stays out, its light too, and its pad takes it back as ever */
    press(1, BASS);
    knob(1, VOCAL, TOP / 2);
    CHECK(played[1][BASS] == 0.0f, "a pad's part came back");
    HONEST(1);
    knob(1, VOCAL, TOP);
    HONEST(1);
    knob(1, VOCAL, 0.0f);
    CHECK(plays(1, 1, 0, 1, 1) && lights[1] == LIT(VOCAL, DRUMS, MELODY), "and after it");
    press(1, BASS);
    CHECK(plays(1, 1, 1, 1, 1) && lights[1] == 15, "back");
    /* halfway the parts are heard, so their pads take them out */
    knob(1, VOCAL, TOP / 2);
    press(1, MELODY);
    CHECK(played[1][MELODY] == 0.0f && lights[1] == LIT(VOCAL, BASS, DRUMS), "halfway");
    press(1, MELODY);
    CHECK(played[1][MELODY] == sc_solo_rest(TOP / 2), "back to where the knob has it");
    knob(1, VOCAL, 0.0f);
}

static void test_loads(void) { /* a load switches every part on, and the knobs stay where they are */
    knob(1, VOCAL, TOP);
    load(1);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "a song loaded with a knob at the far right");
    press(1, VOCAL);
    load(1);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "the same with the part out by its pad");
    press(1, DRUMS); /* what a pad brought back is over with the next song, on this deck alone */
    knob(2, VOCAL, TOP);
    press(2, DRUMS);
    CHECK(plays(1, 1, 0, 1, 0) && plays(2, 1, 0, 1, 0), "brought back on two decks");
    main_thread();
    give(1, 1);
    CHECK(solo_decks[1].stay && !solo_changed, "the Stems of the track that plays are no new track");
    load(1);
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "the next song has only the knob's part, lights %x", lights[1]);
    CHECK(plays(2, 1, 0, 1, 0) && lights[2] == LIT(VOCAL, DRUMS), "a load on one deck changed another");
    knob(2, VOCAL, 0.0f);
    knob(1, VOCAL, TOP * 0.6f); /* on the way back */
    knob(1, VOCAL, 0.0f);
    CHECK(plays(1, 1, 1, 1, 1) && lights[1] == 15, "back at 12");
    knob(1, VOCAL, TOP);
    send_with(sas[1], deferred_vtable);
    CHECK(plays(1, 1, 0, 0, 0), "gains for a place further on");
    stem_solo_settings(0);
    main_thread();
    CHECK(plays(1, amp(TOP), 1, 1, 1) && lights[1] == 15, "off with a knob at the far right: Engine's own way at once, lights %x", lights[1]);
    send_with(sas[1], deferred_vtable);
    CHECK(plays(1, amp(TOP), 1, 1, 1), "off: gains for a place further on");
    press(1, DRUMS);
    CHECK(plays(1, amp(TOP), 1, 0, 1) && lights[1] == LIT(VOCAL, BASS, MELODY), "off: a pad");
    press(1, DRUMS);
    knob(1, VOCAL, 0.0f);
}

/* A song loaded with a knob past 12. Its gains come before its Stems are in place, so Engine goes on with the whole track; and the storage is slow, so
 * the piece under the needle is over when it arrives. Both are seen to until the parts play, and only then and only with the choice on. */
static void test_late_stems(void) {
    static struct ls_hook_deck was;
    was = ls_hook_decks[1];
    stem_solo_settings(1);
    main_thread();
    for (in_time = 0; in_time < 2; in_time++) {
        knob(1, VOCAL, TOP);
        main_thread();
        load(1);
        CHECK(PLAYS(1) && plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "the event came %s: the parts do not play", in_time ? "in time" : "too early");
        const int whole = events;
        for (int i = 0; i < 20; i++) main_thread();
        CHECK(events == whole && !solo_late(), "%d more events while all is well", events - whole);
    }
    in_time = 0;
    waits = 1;
    load(1);
    int sent = events;
    for (int i = 0; i < 20; i++) main_thread();
    CHECK(events == sent && !PLAYS(1), "%d events for a deck whose Stems are not in place", events - sent);
    PUT(sas[1], SOLO_STEMS, uint32_t, 1); /* now they are, and nothing else happens */
    main_thread(), main_thread();
    CHECK(PLAYS(1) && plays(1, 1, 0, 0, 0) && events == sent + 1, "Stems that came after the load: the parts do not play, %d events", events - sent);
    waits = 0;
    stems_keep = own_keep;
    piece_ms = 400;
    for (int n = 0; n < 4; n++) {
        in_time = n & 1;
        piece[1].there = 0;
        load(1); /* it stands: nothing to ask for yet */
        sent = events;
        for (int i = 0; i < 20; i++) main_thread();
        CHECK(events <= sent + 1 && CHOSEN(1) && !PLAYS(1), "a deck that stands got %d events", events - sent);
        runs[1] = 1;
        if (n > 1) { /* it goes somewhere else before its piece comes */
            for (int i = 0; i < 3; i++) main_thread();
            ls_hook_decks[1].place += 500000;
        }
        const unsigned kept = kept_pieces;
        for (int i = 0; i < 30; i++) main_thread(); /* two seconds */
        CHECK(PLAYS(1) && plays(1, 1, 0, 0, 0), "slow storage, load %d: the whole track plays on", n + 1);
        const unsigned once = kept_pieces;
        CHECK(once - kept <= 3, "asked %u times", once - kept);
        for (int i = 0; i < 30; i++) main_thread();
        CHECK(kept_pieces == once, "and still asks while the parts play");
        runs[1] = 0;
        main_thread(), main_thread(), main_thread(), main_thread(); /* it stands again */
    }
    knob(1, VOCAL, 0.0f); /* at 12: the track itself, and nothing is late */
    load(1);
    CHECK(!solo_late() && !PLAYS(1) && plays(1, 1, 1, 1, 1), "every knob at 12");
    knob(1, VOCAL, TOP);
    main_thread();
    stem_solo_settings(0); /* off: Engine's own way, whatever comes too early */
    main_thread();
    in_time = 0;
    runs[1] = 1;
    load_only(1);
    sent = events;
    const unsigned kept = kept_pieces;
    for (int i = 0; i < 30; i++) main_thread();
    CHECK(events == sent && kept_pieces == kept && !PLAYS(1), "off: %d events, %u pieces asked for", events - sent, kept_pieces - kept);
    runs[1] = 0;
    piece_ms = 0;
    stems_keep = NULL;
    knob(1, VOCAL, 0.0f);
    load(1);
    ls_hook_decks[1] = was;
}

/* Every knob, pad, load and switch of the setting in any order: what is lit is what is heard, nothing is louder than its own level, and with every
 * knob at 12 and every part on the whole track is there. */
/* A listener that sets the same levels again while Engine holds the mixer's mutex: nobody may wait for that mutex there. */
static void test_inside_the_lock(void) {
    alarm(20);
    echoes_back = 1;
    knob(1, VOCAL, TOP);
    main_thread();
    CHECK(plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL), "the lights after a level set inside the lock: %x", lights[1]);
    knob(1, DRUMS, TOP);
    main_thread();
    CHECK(plays(1, 1, 0, 1, 0) && lights[1] == LIT(VOCAL, DRUMS), "and with two: %x", lights[1]);
    knob(1, DRUMS, 0.0f);
    knob(1, VOCAL, 0.0f);
    main_thread();
    CHECK(lights[1] == 15 && !solo_changed, "and back: %x", lights[1]);
    echoes_back = 0;
}
/* The setting switched again and again with knobs on both sides of 12: the last state counts, and no gain is ever outside the two ways. */
static void test_switching(void) {
    knob(1, VOCAL, TOP);
    knob(1, BASS, -12.0f);
    for (int i = 0; i < 21; i++) {
        stem_solo_settings(!solo_on);
        if (i % 3) main_thread(); /* sometimes twice before the main thread sees it */
        if (i % 3) CHECK(solo_on ? plays(1, 1, 0, 0, 0) && lights[1] == LIT(VOCAL) : plays(1, amp(TOP), amp(-12), 1, 1) && lights[1] == 15, "switched %d times, on %d", i + 1, solo_on);
    }
    main_thread();
    if (!solo_on) { stem_solo_settings(1); main_thread(); }
    CHECK(plays(1, 1, 0, 0, 0) && plays(0, 1, 1, 1, 1) && plays(2, 1, 1, 1, 1), "the last state");
    knob(2, VOCAL, TOP / 2); /* the same knob on two decks */
    knob(1, VOCAL, 0.0f);
    CHECK(plays(1, 1, amp(-12), 1, 1) && played[2][DRUMS] == sc_solo_rest(TOP / 2), "one deck's rule landed on another");
    knob(1, BASS, 0.0f);
    knob(2, VOCAL, 0.0f);
}

static void test_any_order(void) {
    uint32_t r = 541;
    echoes_back = 1;
    stem_solo_settings(1);
    main_thread();
    for (int n = 0; n < 200000 && failed < 10; n++) {
        r = r * 1664525u + 1013904223u;
        const unsigned d = r >> 30, k = r >> 28 & 3, what = r >> 20 & 15, cc = r >> 8 & 127;
        if (what < 9) knob(d, k, cc < 64 ? cc < 8 ? -40.0f : -0.625f * (float)(64 - cc) : cc > 120 ? TOP : TOP * (float)(cc - 64) / 63.0f);
        else if (what < 14) press(d, k);
        else if (what == 14) { load(d); CHECK(!solo_decks[d].stay, "a pad's part stays over a load"); }
        else { stem_solo_settings(!solo_on); main_thread(); if (!solo_on) { stem_solo_settings(1); main_thread(); } }
        main_thread();
        HONEST(d);
        for (unsigned i = 0; i < 4; i++) CHECK(played[d][i] <= 1.0f, "louder than its own level");
    }
    for (unsigned d = 0; d < LS_INDEX_DECKS; d++) {
        for (unsigned k = 0; k < 4; k++) { knob(d, k, -20.0f); knob(d, k, 0.0f); }
        CHECK(plays(d, 1, 1, 1, 1) && lights[d] == 15 && !solo_decks[d].stay, "deck %u is not whole again", d);
    }
}

static void test_setting(void) { /* the line in settings.conf */
    static char path[] = "/tmp/enginex-test-stem-solo-conf";
    const struct { const char *text; int on; } want[] = {{"stems_eq_past=louder\n", 0}, {"stems_eq_past=only\n", 1}, {"stems_eq_mode=1\n", 0}, {"stems_eq_mode=1\nstems_eq_past=only\nauto_gain=1\n", 1}, {"master_limiter=1\n", 0}};
    for (unsigned i = 0; i < sizeof want / sizeof *want; i++) {
        FILE *f = fopen(path, "w");
        assert(f && fputs(want[i].text, f) >= 0 && !fclose(f));
        struct timespec t[2] = {{1700000000 + 5 * i, 0}, {1700000000 + 5 * i, 0}};
        assert(!utimensat(AT_FDCWD, path, t, 0));
        four_deck_settings = path;
        lim_poll_once();
        CHECK(solo_on == want[i].on, "%s: %d", want[i].text, solo_on);
    }
    unlink(path);
}

/* ---- the real Engine files: every place is the one the hook takes it for ---- */
#if defined(__aarch64__)
typedef Elf64_Ehdr Ehdr; typedef Elf64_Phdr Phdr; typedef Elf64_Dyn Dyn;
enum { MACHINE = EM_AARCH64 };
#else
typedef Elf32_Ehdr Ehdr; typedef Elf32_Phdr Phdr; typedef Elf32_Dyn Dyn;
enum { MACHINE = EM_ARM };
#endif
static char *map_engine(const char *file) {
    FILE *f = fopen(file, "rb");
    assert(f);
    Ehdr h;
    Phdr ph[16];
    assert(fread(&h, sizeof h, 1, f) == 1 && h.e_machine == MACHINE && h.e_phnum <= 16 && !fseek(f, (long)h.e_phoff, SEEK_SET) && fread(ph, sizeof *ph, h.e_phnum, f) == h.e_phnum);
    size_t room = 0;
    for (int i = 0; i < h.e_phnum; i++) if (ph[i].p_type == PT_LOAD && ph[i].p_vaddr + ph[i].p_memsz > room) room = ph[i].p_vaddr + ph[i].p_memsz;
    char *m = mmap(NULL, room, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(m != MAP_FAILED);
    Dyn *dyn = NULL;
    for (int i = 0; i < h.e_phnum; i++) {
        if (ph[i].p_type == PT_LOAD) assert(!fseek(f, (long)ph[i].p_offset, SEEK_SET) && fread(m + ph[i].p_vaddr, 1, ph[i].p_filesz, f) == ph[i].p_filesz);
        if (ph[i].p_type == PT_DYNAMIC) dyn = (Dyn *)(m + ph[i].p_vaddr);
    }
    fclose(f);
#if defined(__aarch64__)
    uint64_t rel = 0, size = 0;
    for (; dyn && dyn->d_tag; dyn++) { if (dyn->d_tag == DT_RELA) rel = dyn->d_un.d_ptr; if (dyn->d_tag == DT_RELASZ) size = dyn->d_un.d_val; }
    assert(rel && size);
    for (Elf64_Rela *r = (Elf64_Rela *)(m + rel); (char *)r < m + rel + size; r++) if (ELF64_R_TYPE(r->r_info) == R_AARCH64_RELATIVE) *(uint64_t *)(m + r->r_offset) = (uint64_t)(uintptr_t)m + (uint64_t)r->r_addend;
#else
    uint32_t rel = 0, size = 0;
    for (; dyn && dyn->d_tag; dyn++) { if (dyn->d_tag == DT_REL) rel = dyn->d_un.d_ptr; if (dyn->d_tag == DT_RELSZ) size = dyn->d_un.d_val; }
    assert(rel && size);
    for (Elf32_Rel *r = (Elf32_Rel *)(m + rel); (char *)r < m + rel + size; r++) if (ELF32_R_TYPE(r->r_info) == R_ARM_RELATIVE) *(uint32_t *)(m + r->r_offset) += (uint32_t)(uintptr_t)m;
#endif
    return m;
}
static const char *class_of(const uintptr_t *vtable) { return *(const char **)((const uintptr_t *)vtable[-1] + 1); }
static void test_site(const char *file) {
    char *m = map_engine(file);
    int found = 0;
    for (unsigned i = 0; i < sizeof engine_builds / sizeof *engine_builds; i++) {
        const struct engine_build *b = &engine_builds[i];
        if (!b->solo_update || *(uintptr_t *)(m + b->ls_stem_read_slot) != (uintptr_t)m + b->ls_stem_read_fn) continue;
        found++;
        build = b;
        const uintptr_t *update = (uintptr_t *)(m + b->solo_update) - 2, *deferred = (uintptr_t *)(m + b->solo_deferred) - 2, *pad = (uintptr_t *)(m + b->solo_pads) - 2,
                        *show = (uintptr_t *)(m + b->solo_show) - 2, *of = (uintptr_t *)(m + b->sfx_reader_vtable), *own = (uintptr_t *)(m + b->ls_stem_read_slot) - 2;
        CHECK(strstr(class_of(update), "MemberFunctionHandlerI16StemAccessSourceN10StemEvents17UpdateStemAmountsE"), "%s: %s", b->name, class_of(update));
        CHECK(strstr(class_of(deferred), "MemberFunctionHandlerI16StemAccessSourceN10StemEvents25DeferredUpdateStemAmountsE"), "%s: %s", b->name, class_of(deferred));
        CHECK(!strcmp(class_of(pad), "18StemsPadController") && (intptr_t)pad[-2] == -PADS_BASE, "%s: %s at %d", b->name, class_of(pad), (int)pad[-2]);
        CHECK(!strcmp(class_of(show), "18StemsPadController") && (intptr_t)show[-2] == -SHOW_BASE, "%s: %s at %d", b->name, class_of(show), (int)show[-2]);
        CHECK(strstr(class_of(own), "StemAccessSource") && own[15] == (uintptr_t)m + b->sfx_levels_fn, "%s: slot 15", b->name);
        CHECK(!strcmp(class_of(of), "18DirectAccessSource") && of[11] == (uintptr_t)m + b->sfx_attach_fn, "%s: %s", b->name, class_of(of));
        /* the function that sends the gains is the one slot 15 ends in */
        int ends = 0;
        const uint32_t *w = (const uint32_t *)own[15];
        for (int k = 0; k < 0xc0; k++) {
#if defined(__aarch64__)
            const int64_t to = (int64_t)((int32_t)(w[k] << 6) >> 6) * 4;
            ends += (w[k] & 0xfc000000u) == 0x14000000u && (uintptr_t)&w[k] + (uintptr_t)to == (uintptr_t)m + b->solo_send_fn;
#else
            const int32_t to = ((int32_t)(w[k] << 8) >> 8) * 4 + 8;
            ends += w[k] >> 24 == 0xeau && (uintptr_t)&w[k] + (uintptr_t)to == (uintptr_t)m + b->solo_send_fn;
#endif
        }
        CHECK(ends == 1, "%s: slot 15 ends in the sending function %d times", b->name, ends);
        solo_known = 0;
        install_stem_solo((uintptr_t)m, (size_t)sysconf(_SC_PAGESIZE));
        CHECK(solo_known, "%s: not found", b->name);
        solo_known = 0;
        printf("site of %s: PASS\n", b->name);
    }
    CHECK(found == 1, "%s: %d builds match", file, found);
}

int main(int argc, char **argv) {
    hook_test_engine = 1;
    dsp_originals[DSP_MASTER] = (void *)test_rule; /* the DSP guards are on: hook_master_output counts the output blocks */
    test_rule();
    engine_starts();
    test_off();
    test_knobs();
    test_pads();
    test_loads();
    test_late_stems();
    stem_solo_settings(1);
    main_thread();
    test_inside_the_lock();
    test_switching();
    test_any_order();
    test_setting();
    for (int i = 1; i < argc; i++) test_site(argv[i]);
    printf(failed ? "FAIL: %d\n" : "stem solo: PASS\n", failed);
    return failed != 0;
}
