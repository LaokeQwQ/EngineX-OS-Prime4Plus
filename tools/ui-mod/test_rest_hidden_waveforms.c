/* Perf wave 2: the hook rests hidden deck waveforms (engine_ui_hook.c, rest_hidden_drop and its QQuickItem::update()).
 * Native on an ARM build host, no Engine or Qt needed (fake items, vtables and meta-objects):
 *   armhf:   arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_rest_hidden_waveforms.c -ldl -lpthread -lm \
 *              -o /tmp/test_rest_hidden32 && /tmp/test_rest_hidden32
 *   aarch64: gcc -O2 -Wall -Wextra -Werror tools/ui-mod/test_rest_hidden_waveforms.c -ldl -lpthread -lm \
 *              -o /tmp/test_rest_hidden64 && /tmp/test_rest_hidden64
 * The real-Engine proof (frames behind the browser, the first frame after it closes) is the perf-wave2 sandbox probe. */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine = 1;
static char stems_bundle_file[4096], stems_bin_file[4096];
#define STEMS_BUNDLE_PROCESSOR stems_bundle_file
#define STEMS_BUNDLE_BIN_PROCESSOR stems_bin_file
static char stems_no_enginex[1];
#define STEMS_ENGINEX_PROCESSOR stems_no_enginex
#define STEMS_ENGINEX_BIN_PROCESSOR stems_no_enginex
#include "engine_ui_hook.c"
#include <assert.h>

#define DIR "/tmp/enginex-test-rest-hidden"
#define CONF DIR "/settings.conf"

/* A QMetaObject starts with its superclass pointer; the fake one adds a class name and at most one declared property. */
struct fake_mo { const struct fake_mo *super; const char *name; const char *prop; };
/* A QObject starts with its vtable pointer; slot 0 is metaObject(). */
/* still: the value of the item's scRestWhileHidden (the pack sets it once the deck has not moved for a second). */
struct fake_item { const void *const *vtbl; const struct fake_mo *mo; int visible; int updates; int still; };

static int class_name_calls, index_calls, metacalls;
static const void *fake_meta_object(const void *self) { return ((const struct fake_item *)self)->mo; }
static const char *fake_class_name(const void *mo) { class_name_calls++; return ((const struct fake_mo *)mo)->name; }
static int fake_index_of_property(const void *mo, const char *name) {
    index_calls++;
    int i = 0;
    for (const struct fake_mo *m = mo; m; m = m->super, ++i)
        if (m->prop && !strcmp(m->prop, name)) return i;
    return -1;
}
static int fake_is_visible(const void *self) { return ((const struct fake_item *)self)->visible; }
static void fake_update(void *self) { ((struct fake_item *)self)->updates++; }
/* QMetaObject::metacall(object, ReadProperty = 1, absolute index, argv): the bool goes to argv[0]. */
static int fake_metacall(void *self, int call, int index, void **argv) {
    metacalls++;
    assert(call == 1 && index >= 0 && argv && argv[0] && argv[2]);
    *(_Bool *)argv[0] = ((struct fake_item *)self)->still != 0;
    *(int *)argv[2] = 0;
    return -1;
}

/* One vtable per C++ class, as in Engine: WaveFormItem (QQmlElement<WaveFormItem>) and a plain item class. */
static const void *const waveform_vtbl[] = {(const void *)fake_meta_object};
static const void *const plain_vtbl[] = {(const void *)fake_meta_object};

static const struct fake_mo mo_quick = {NULL, "QQuickItem", NULL};
static const struct fake_mo mo_wave = {&mo_quick, "WaveFormItem", NULL};
static const struct fake_mo mo_wave_qml = {&mo_wave, "Waveform_QMLTYPE_7", NULL};             /* stock Waveform.qml */
static const struct fake_mo mo_deck = {&mo_wave_qml, "Waveform_QML_12", "scRestWhileHidden"}; /* SlipWaveform's two */
static const struct fake_mo mo_marked_rect = {&mo_quick, "Rectangle_QML_3", "scRestWhileHidden"};

static void update(struct fake_item *it) { _ZN10QQuickItem6updateEv(it); }

static void write_conf(const char *text) {
    FILE *f = fopen(CONF, "w");
    assert(f);
    fputs(text, f);
    fclose(f);
    rest_hidden_checked_ms = 0; /* the next hidden update re-reads at once (otherwise at most once a second) */
}

static void test_setting_line(void) {
    assert(rest_hidden_setting_line("pause_hidden_waveforms=0\n") == 0);
    assert(rest_hidden_setting_line("pause_hidden_waveforms=false\n") == 0);
    assert(rest_hidden_setting_line("pause_hidden_waveforms=FALSE\n") == 0);
    assert(rest_hidden_setting_line("pause_hidden_waveforms=1\n") == 1);
    assert(rest_hidden_setting_line("pause_hidden_waveforms=true\n") == 1);
    assert(rest_hidden_setting_line("drive_protect=0\n") == -1);
    assert(rest_hidden_setting_line("xpause_hidden_waveforms=0\n") == -1);
}

int main(void) {
    qqi_update_cache = (void *)fake_update;
    qqi_visible_cache = (void *)fake_is_visible;
    qmo_classname_cache = (void *)fake_class_name;
    qmo_indexofprop_cache = (void *)fake_index_of_property;
    qmo_metacall_cache = (void *)fake_metacall;
    mkdir(DIR, 0700);
    unlink(CONF);
    four_deck_settings = CONF;
    test_setting_line();

    /* The default is on, and is the one Go and build_packs.py use (test_ui_mod.py compares the three). */
    assert(SC_REST_HIDDEN_DEFAULT == 1);

    struct fake_item deck = {waveform_vtbl, &mo_deck, 0, 0, 1};       /* a hidden, still deck waveform the pack marked */
    struct fake_item stock_wave = {waveform_vtbl, &mo_wave_qml, 0, 0, 1}; /* another hidden Waveform: never rested */
    struct fake_item rect = {plain_vtbl, &mo_marked_rect, 0, 0, 1};    /* marked, but not a waveform: never rested */
    struct fake_item plain = {plain_vtbl, &mo_quick, 0, 0, 1};

    /* No settings.conf: default on. Hidden marked deck waveform: every update dropped. */
    for (int i = 0; i < 5; ++i) update(&deck);
    assert(deck.updates == 0 && rest_hidden_dropped == 5);
    /* Shown again: updates go through at once (the pack's onVisibleChanged update() is one of them). Only a waveform that is seen counts as asking for a picture (#506). */
    assert(!screen_gap.last && !screen_threads[0]);
    deck.visible = 1;
    update(&deck);
    assert(screen_gap.last && screen_gap.first && screen_threads[0] == (int)syscall(SYS_gettid));
    assert(deck.updates == 1 && rest_hidden_dropped == 5);
    deck.visible = 0;
    update(&deck);
    assert(deck.updates == 1 && rest_hidden_dropped == 6);

    /* A deck that plays, jumps or loads while covered (scRestWhileHidden false): its waveform keeps following, as stock, so
     * it is never shown with an older position; once still again it rests. */
    deck.still = 0;
    update(&deck);
    update(&deck);
    assert(deck.updates == 3 && rest_hidden_dropped == 6);
    deck.still = 1;
    update(&deck);
    assert(deck.updates == 3 && rest_hidden_dropped == 7);
    deck.updates = 1;
    rest_hidden_dropped = 6;

    /* Anything else is untouched, hidden or not. */
    update(&stock_wave);
    update(&rect);
    update(&plain);
    plain.visible = 1;
    update(&plain);
    assert(stock_wave.updates == 1 && rect.updates == 1 && plain.updates == 2 && rest_hidden_dropped == 6);

    /* The C++ class is learned once per vtable; the mark and its value are read only for a hidden waveform. */
    int cn = class_name_calls, ic = index_calls, mc = metacalls;
    for (int i = 0; i < 100; ++i) { update(&deck); update(&stock_wave); update(&rect); update(&plain); }
    assert(class_name_calls == cn && index_calls - ic == 200); /* deck and stock_wave: hidden waveforms */
    assert(metacalls - mc == 100); /* deck only: stock_wave has no mark, rect and plain are no waveforms */
    assert(rest_nkinds == 2);
    deck.updates = stock_wave.updates = rect.updates = plain.updates = 0;
    rest_hidden_dropped = 0;

    /* Switch off in the Web Console (settings.conf pause_hidden_waveforms=0): stock, every update goes through. */
    write_conf("drive_protect=1\npause_hidden_waveforms=0\nled_brightness=80\n");
    update(&deck);
    update(&deck);
    assert(deck.updates == 2 && rest_hidden_dropped == 0);
    /* Hand-edited values. */
    write_conf("pause_hidden_waveforms=false\n");
    update(&deck);
    assert(deck.updates == 3 && rest_hidden_dropped == 0);
    write_conf("pause_hidden_waveforms=1\n");
    update(&deck);
    assert(deck.updates == 3 && rest_hidden_dropped == 1);
    write_conf("pause_hidden_waveforms=0\n");
    update(&deck);
    assert(deck.updates == 4 && rest_hidden_dropped == 1);
    /* Key absent (the Web Console writes it only when it differs from the default): back to the default, on. */
    write_conf("drive_protect=1\n");
    update(&deck);
    assert(deck.updates == 4 && rest_hidden_dropped == 2);
    write_conf("pause_hidden_waveforms=0\n");
    update(&deck);
    assert(deck.updates == 5);
    unlink(CONF);
    rest_hidden_checked_ms = 0;
    update(&deck);
    assert(deck.updates == 5 && rest_hidden_dropped == 3);

    /* Re-read at most once a second: a change inside the second waits for the next poll. */
    write_conf("pause_hidden_waveforms=1\n");
    update(&deck);
    assert(rest_hidden_dropped == 4);
    FILE *f = fopen(CONF, "w");
    assert(f);
    fputs("pause_hidden_waveforms=0\n", f);
    fclose(f);
    update(&deck);
    assert(rest_hidden_dropped == 5 && deck.updates == 5);
    rest_hidden_checked_ms -= 1001;
    update(&deck);
    assert(rest_hidden_dropped == 5 && deck.updates == 6);

    /* Any other process than Engine: stock. */
    write_conf("pause_hidden_waveforms=1\n");
    hook_test_engine = 0;
    update(&deck);
    assert(deck.updates == 7 && rest_hidden_dropped == 5);
    hook_test_engine = 1;
    update(&deck);
    assert(deck.updates == 7 && rest_hidden_dropped == 6);

    /* A Qt symbol that does not resolve (none in this test process): the item cannot be classified, stock. */
    void *saved = qmo_indexofprop_cache;
    struct fake_item deck2 = {waveform_vtbl, &mo_deck, 0, 0, 1};
    qmo_indexofprop_cache = NULL;
    update(&deck2);
    assert(qmo_indexofprop_cache == NULL && deck2.updates == 1);
    qmo_indexofprop_cache = saved;
    update(&deck2);
    assert(deck2.updates == 1 && rest_hidden_dropped == 7);
    saved = qmo_metacall_cache;
    qmo_metacall_cache = NULL;
    update(&deck2);
    assert(qmo_metacall_cache == NULL && deck2.updates == 2 && rest_hidden_dropped == 7);
    qmo_metacall_cache = saved;
    update(&deck2);
    assert(deck2.updates == 2 && rest_hidden_dropped == 8);

    unlink(CONF);
    rmdir(DIR);
    printf("test_rest_hidden_waveforms: OK (%s)\n", sizeof(void *) == 4 ? "armhf" : "aarch64");
    return 0;
}
