/* EngineX features that a build or the deck can switch off.
 *
 * Build:   ENGINEX_HOOK_DISABLE="stems,zoom30" sh tools/ui-mod/build.sh
 * Deck:    names in /data/enginex/hook-disable.conf (comma, space or one per line,
 *          '#' starts a comment), read once per process: change it, then restart Engine.
 * A feature is on unless the build or the deck file names it. HF_ALWAYS (0) marks
 * what is never switchable. mount-hook is handled by the bundle (boot-activate.sh,
 * build-data-bundle.py --no-edisksd-hook); this hook only knows the name.
 *
 * Included once, by engine_ui_hook.c. Only libc and raw syscalls: the hook's own
 * open/stat wrappers call hf_on(), so reading the file must not go through them. */
#ifndef ENGINEX_HOOK_FEATURES_H
#define ENGINEX_HOOK_FEATURES_H

#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

/* X(ID, "name"): one line each, build.sh reads the names from these lines. mount-hook,
 * deemixd and internal-heal have no site in the hook: the boot script leaves
 * them out (the edisksd preload, the services) and engine-ui-guard skips the internal
 * library check. rb-bridge also gates imported-analysis replay/overview repair.
 * Naming them here keeps them known names. */
#define ENGINEX_HOOK_FEATURES(X) \
    X(GATEWAY, "gateway") \
    X(SSO, "sso") \
    X(APPLE_MUSIC, "apple-music") \
    X(STEMS, "stems") \
    X(STEMS_ENCODE, "stems-encode") \
    X(BLUETOOTH, "bluetooth") \
    X(FILESYSTEMS, "filesystems") \
    X(READONLY_STICKS, "readonly-sticks") \
    X(LIMITER_MENU, "limiter-menu") \
    X(STEMS_EQ, "stems-eq") \
    X(OUTPUT_EQ, "output-eq") \
    X(SWEEP_FX, "sweep-fx") \
    X(ZOOM30, "zoom30") \
    X(REC_STREAMING, "rec-streaming") \
    X(AUX_INPUT, "aux-input") \
    X(FOUR_DECK, "four-deck") \
    X(INSTANT_DOUBLE, "instant-double") \
    X(DSP_GUARDS, "dsp-guards") \
    X(PHONO_OUT, "phono-out") \
    X(REVERB_TAIL, "reverb-tail") \
    X(JOG_NUDGE, "jog-nudge") \
    X(SRC_MODE, "src-mode") \
    X(SONG_SOUND, "song-sound") \
    X(SQLITE_TUNING, "sqlite-tuning") \
    X(TELEMETRY_BLOCK, "telemetry-block") \
    X(VENDOR_UPDATE_BLOCK, "vendor-update-block") \
    X(THREAD_TUNING, "thread-tuning") \
    X(ALSA_TIMESTAMP, "alsa-timestamp") \
    X(STAGELINQ_WLAN, "stagelinq-wlan") \
    X(STAGELINQ_TIMEOUT, "stagelinq-timeout") \
    X(LINK_TCP, "link-tcp") \
    X(UI_PACKS, "ui-packs") \
    X(SHADOW_PAUSED_FOLLOW, "shadow-paused-follow") \
    X(MOUNT_HOOK, "mount-hook") \
    X(RB_BRIDGE, "rb-bridge") \
    X(DEEMIXD, "deemixd") \
    X(INTERNAL_HEAL, "internal-heal") \
    X(DRIVE_PROTECT, "drive-protect") \
    X(LC6000_USB_HUB, "lc6000-usb-hub") \
    X(TRACK_GAIN, "track-gain") \
    X(DVS, "dvs") \
    X(INPUT_WAIT, "input-wait") \
    X(SYNC_PHASE, "sync-phase") \
    X(MOD_SOUND, "mod-sound") \
    X(FLUSH_ZERO, "flush-zero") \
    X(ON_AIR, "on-air") \
    X(LEAN_MIX, "lean-mix") \
    X(PLAY_ALONG, "play-along") \
    X(FIELD_GUARD, "field-guard") \
    X(LINK_READY, "link-ready") \
    X(SILENT_CUE, "silent-cue") \
    X(HOLD_ECHO_OFF, "hold-echo-off") \
    X(FILTER_ENDSTOP, "filter-endstop") \
    X(UNICODE_SEARCH, "unicode-search") \
    X(PINYIN_SEARCH, "pinyin-search")

enum {
    HF_ALWAYS = 0,
#define HF_ENUM(id, name) HF_##id,
    ENGINEX_HOOK_FEATURES(HF_ENUM)
#undef HF_ENUM
    HF_COUNT
};
_Static_assert(HF_COUNT <= 64, "hook features must fit one 64-bit mask");

static const char *const hf_names[HF_COUNT] = {
    [HF_ALWAYS] = "",
#define HF_NAME(id, name) [HF_##id] = name,
    ENGINEX_HOOK_FEATURES(HF_NAME)
#undef HF_NAME
};

/* All names, one comma between them and one trailing NUL. */
#define HF_NAME_SIZE(id, name) + sizeof(name)
enum { HF_NAMES_CAP = 0 ENGINEX_HOOK_FEATURES(HF_NAME_SIZE) };
#undef HF_NAME_SIZE

// Instruction tagging is checked before compilation; disabled instructions become NOPs.
#define HF_CONFIG(feature, word) (hf_on(feature) ? (uint32_t)(word) : UINT32_C(0xe320f000))
#define HF_CONFIG_COPY(feature, dst, src, size) do { if (hf_on(feature)) memcpy(dst, src, size); } while (0)
#define HF_INTERPOSE(feature) _Static_assert((feature) >= HF_ALWAYS && (feature) < HF_COUNT, "missing hook feature");

#define AZ04_EXEMPT(reason)

#ifndef ENGINEX_HOOK_DISABLE
#define ENGINEX_HOOK_DISABLE ""
#endif
#ifndef HOOK_DISABLE_PATH
#define HOOK_DISABLE_PATH "/data/enginex/hook-disable.conf"
#endif
#ifndef HOOK_PERF_SETTINGS_PATH
#define HOOK_PERF_SETTINGS_PATH "/data/enginex/ui/settings.conf"
#endif
#ifndef HOOK_LEGACY_CLUB_PATH
#define HOOK_LEGACY_CLUB_PATH "/data/enginex/mods-state/minimal-club-mode/paused.json"
#endif

enum {
    HF_PERF_STANDARD = 0,
    HF_PERF_CLUB = 1,
    HF_PERF_MINIMAL = 2,
    HF_PERF_ULTRA = 3
};

static int hf_separator(char c) { return c == ',' || c == ' ' || c == '\t' || c == '\r' || c == '\n'; }

static int hf_lookup(const char *name, size_t size) {
    for (int f = 1; f < HF_COUNT; f++)
        if (strlen(hf_names[f]) == size && !memcmp(hf_names[f], name, size)) return f;
    return HF_ALWAYS;
}

/* The mask of the named features; *unknown counts names that are not features. */
static uint64_t hf_parse(const char *text, size_t size, unsigned *unknown) {
    uint64_t mask = 0;
    size_t i = 0;
    while (i < size && text[i]) {
        if (text[i] == '#') {
            while (i < size && text[i] && text[i] != '\n') i++;
        } else if (hf_separator(text[i])) {
            i++;
        } else {
            size_t start = i;
            while (i < size && text[i] && !hf_separator(text[i]) && text[i] != '#') i++;
            int f = hf_lookup(text + start, i - start);
            if (f) mask |= UINT64_C(1) << f;
            else if (unknown) (*unknown)++;
        }
    }
    return mask;
}

static void hf_log(const char *text);

static int hf_write_all(int fd, const char *buf, size_t len) {
    size_t off = 0;
    while (off < len) {
        long w = syscall(SYS_write, fd, buf + off, len - off);
        if (w < 0) {
            if (errno == EINTR) continue;
            return 0;
        }
        if (w == 0) return 0;
        off += (size_t)w;
    }
    return 1;
}

/* Only the first reader gets here (hf_state), so one static buffer is enough. A file
 * larger than it would lose names at its end: refuse it whole and say so. */
static char hf_text[64 * 1024];
static uint64_t hf_read(const char *path, unsigned *unknown) {
    long fd;
    do {
        fd = syscall(SYS_openat, AT_FDCWD, path, O_RDONLY | O_CLOEXEC);
    } while (fd < 0 && errno == EINTR);
    if (fd < 0) return 0;
    size_t got = 0;
    while (got < sizeof hf_text) {
        long n = syscall(SYS_read, (int)fd, hf_text + got, sizeof hf_text - got);
        if (n < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (n == 0) break;
        got += (size_t)n;
    }
    char more;
    int too_large = 0;
    if (got == sizeof hf_text) {
        long n;
        do {
            n = syscall(SYS_read, (int)fd, &more, 1);
        } while (n < 0 && errno == EINTR);
        too_large = n > 0;
    }
    syscall(SYS_close, (int)fd);
    if (too_large) {
        hf_log("engine-ui-hook: hook-disable.conf is larger than 64 KiB; ignored\n");
        return 0;
    }
    return hf_parse(hf_text, got, unknown);
}

static const char *hf_path = HOOK_DISABLE_PATH; /* tests point it elsewhere */
static const char *hf_perf_settings_path = HOOK_PERF_SETTINGS_PATH;
static const char *hf_legacy_club_path = HOOK_LEGACY_CLUB_PATH;
static uint64_t hf_mask;
static int hf_perf_mode;
static int hf_state; /* 0 not read, 1 being read, 2 read */

static size_t hf_read_small(const char *path, char *buf, size_t cap) {
    if (!path || !path[0] || cap < 2) return 0;
    long fd = syscall(SYS_openat, AT_FDCWD, path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    size_t got = 0;
    long n;
    while (got < cap - 1 && (n = syscall(SYS_read, (int)fd, buf + got, cap - 1 - got)) > 0)
        got += (size_t)n;
    syscall(SYS_close, (int)fd);
    buf[got] = 0;
    return got;
}

static int hf_parse_perf_val(const char *v, size_t len) {
    while (len && (*v == ' ' || *v == '\t' || *v == '\r')) { v++; len--; }
    while (len && (v[len - 1] == ' ' || v[len - 1] == '\t' || v[len - 1] == '\r')) len--;
    if (len == 4 && !memcmp(v, "club", 4)) return HF_PERF_CLUB;
    if (len == 7 && !memcmp(v, "minimal", 7)) return HF_PERF_MINIMAL;
    if (len == 5 && !memcmp(v, "ultra", 5)) return HF_PERF_ULTRA;
    return HF_PERF_STANDARD;
}

static int hf_read_perf_mode(void) {
    char buf[4096];
    size_t got = hf_read_small(hf_perf_settings_path, buf, sizeof buf);
    int found = 0, mode = HF_PERF_STANDARD;
    for (size_t i = 0; i < got; ) {
        size_t end = i;
        while (end < got && buf[end] != '\n') end++;
        const char *line = buf + i;
        size_t len = end - i;
        while (len && (*line == ' ' || *line == '\t')) { line++; len--; }
        if (len >= 17 && !memcmp(line, "performance_mode=", 17)) {
            found = 1;
            mode = hf_parse_perf_val(line + 17, len - 17);
        }
        i = end < got ? end + 1 : got;
    }
    if (found) return mode;
    got = hf_read_small(hf_legacy_club_path, buf, sizeof buf);
    if (got > 0 && (strstr(buf, "\"active\":true") || strstr(buf, "\"active\": true")) &&
        !strstr(buf, "restore-needed")) {
        return HF_PERF_CLUB;
    }
    return HF_PERF_STANDARD;
}

static uint64_t hf_perf_mask(int mode) {
    uint64_t club = (UINT64_C(1) << HF_GATEWAY) | (UINT64_C(1) << HF_SSO) |
                    (UINT64_C(1) << HF_APPLE_MUSIC) | (UINT64_C(1) << HF_STEMS) |
                    (UINT64_C(1) << HF_STEMS_ENCODE) | (UINT64_C(1) << HF_DEEMIXD) |
                    (UINT64_C(1) << HF_REC_STREAMING);
    uint64_t minimal = club | (UINT64_C(1) << HF_STEMS_EQ) | (UINT64_C(1) << HF_FOUR_DECK) |
                       (UINT64_C(1) << HF_TRACK_GAIN) | (UINT64_C(1) << HF_LIMITER_MENU) |
                       (UINT64_C(1) << HF_SHADOW_PAUSED_FOLLOW);
    uint64_t ultra = minimal | (UINT64_C(1) << HF_BLUETOOTH) | (UINT64_C(1) << HF_SWEEP_FX) |
                     (UINT64_C(1) << HF_ZOOM30) | (UINT64_C(1) << HF_AUX_INPUT) |
                     (UINT64_C(1) << HF_INSTANT_DOUBLE) | (UINT64_C(1) << HF_PHONO_OUT) |
                     (UINT64_C(1) << HF_REVERB_TAIL) | (UINT64_C(1) << HF_STAGELINQ_WLAN) |
                     (UINT64_C(1) << HF_STAGELINQ_TIMEOUT);
    if (mode == HF_PERF_ULTRA) return ultra;
    if (mode == HF_PERF_MINIMAL) return minimal;
    if (mode == HF_PERF_CLUB) return club;
    return 0;
}

static void hf_log(const char *text) {
    if (text[0]) (void)hf_write_all(STDERR_FILENO, text, strlen(text));
}

static uint64_t hf_with_needs(uint64_t mask) {
    if (mask & (UINT64_C(1) << HF_SSO)) mask |= UINT64_C(1) << HF_GATEWAY;
    if (mask & (UINT64_C(1) << HF_GATEWAY)) mask |= UINT64_C(1) << HF_PLAY_ALONG;
    if (mask & (UINT64_C(1) << HF_DSP_GUARDS)) mask |= UINT64_C(1) << HF_PHONO_OUT;
    return mask;
}

/* Build and deck mask, read once. A caller racing the first read gets the build mask plus any runtime-off bits. */
static uint64_t hf_disabled(void) {
    if (__atomic_load_n(&hf_state, __ATOMIC_ACQUIRE) == 2)
        return __atomic_load_n(&hf_mask, __ATOMIC_ACQUIRE);
    unsigned unknown = 0;
    uint64_t mask = hf_with_needs(hf_parse(ENGINEX_HOOK_DISABLE, sizeof ENGINEX_HOOK_DISABLE - 1, NULL));
    int expected = 0;
    if (!__atomic_compare_exchange_n(&hf_state, &expected, 1, 0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) {
        if (expected == 2) return __atomic_load_n(&hf_mask, __ATOMIC_ACQUIRE);
        return mask | __atomic_load_n(&hf_mask, __ATOMIC_ACQUIRE);
    }
    int pm = hf_read_perf_mode();
    __atomic_store_n(&hf_perf_mode, pm, __ATOMIC_RELEASE);
    mask = hf_with_needs(mask | hf_read(hf_path, &unknown) | hf_perf_mask(pm));
    /* Merge with any bits hf_runtime_off() added while hf_state == 1 so none are lost. */
    mask = __atomic_or_fetch(&hf_mask, mask, __ATOMIC_ACQ_REL);
    __atomic_store_n(&hf_state, 2, __ATOMIC_RELEASE);
    if (unknown) hf_log("engine-ui-hook: hook-disable.conf names an unknown feature; ignored\n");
    return mask;
}

__attribute__((unused)) static int hf_perf_mode_get(void) {
    hf_disabled();
    return __atomic_load_n(&hf_perf_mode, __ATOMIC_ACQUIRE);
}

/* Forget the cached mask (tests, after changing hf_path or the file). */
static uint64_t hf_unavailable, hf_unproven, hf_live_mask;
__attribute__((unused)) static void hf_reload(void) {
    __atomic_store_n(&hf_unavailable, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&hf_live_mask, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&hf_unproven, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&hf_perf_mode, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&hf_mask, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&hf_state, 0, __ATOMIC_RELEASE);
}

static int hf_on(int feature) {
    return feature <= HF_ALWAYS || feature >= HF_COUNT || !(hf_disabled() & (UINT64_C(1) << feature));
}

/* A feature this process turned out not to have (an Engine build without a verified
 * site): off from here on, and hf_publish() lists it with what the build left out, so
 * the console shows it as not available instead of asking for an Engine restart. */
__attribute__((unused)) static void hf_runtime_off(int feature) {
    if (feature <= HF_ALWAYS || feature >= HF_COUNT) return;
    hf_disabled();
    uint64_t bit = UINT64_C(1) << feature;
    __atomic_or_fetch(&hf_unavailable, bit, __ATOMIC_RELEASE);
    __atomic_or_fetch(&hf_mask, hf_with_needs(bit), __ATOMIC_RELEASE);
}

/* A feature whose sites this process patched only on demand (Track Gain on Load: not while its setting is Off when
 * Engine starts). hf_publish() lists it under live=, so the console and the deck know that turning the setting on
 * needs an Engine restart when it is not there. Call before hf_publish(). */
__attribute__((unused)) static void hf_live(int feature) {
    if (feature > HF_ALWAYS && feature < HF_COUNT) __atomic_or_fetch(&hf_live_mask, UINT64_C(1) << feature, __ATOMIC_RELEASE);
}

/* "gateway,stems" for a mask; "" when it names nothing. */
static void hf_names_of(uint64_t mask, char *out, size_t size) {
    size_t used = 0;
    if (size) out[0] = 0;
    for (int f = 1; f < HF_COUNT && size; f++) {
        if (!(mask & (UINT64_C(1) << f))) continue;
        size_t n = strlen(hf_names[f]);
        if (used + (used ? 1 : 0) + n + 1 > size) break;
        if (used) out[used++] = ',';
        memcpy(out + used, hf_names[f], n);
        used += n;
        out[used] = 0;
    }
}

/* The features this process runs without, for the start-up log. */
static void hf_describe(char *out, size_t size) { hf_names_of(hf_disabled(), out, size); }

#ifndef HOOK_FEATURES_STATE_PATH
#define HOOK_FEATURES_STATE_PATH "/run/enginex/hook-features"
#endif
static const char *hf_state_path = HOOK_FEATURES_STATE_PATH; /* tests point it elsewhere */

/* Tells stream-sync what the running Engine was started with: the web console's feature
 * menu and the QML rows of switched-off features read it. hook-disable.conf alone is not
 * enough: it may have changed since Engine started, and the build list is not in it.
 *   pid=<Engine pid>\nbuild=<names>\noff=<names>\n[on=shadow-paused-follow\n][live=track-gain\n]
 * on= names what this hook does and a hook of before it did not: not being in off= cannot
 * say that, and a UI pack that left a shadow deck paused under a hook that does not move
 * its line would show a waveform that stands still.
 * live= names the features patched on demand that this process did patch (hf_live); not there while the setting
 * of such a feature was Off at start, so the setting needs an Engine restart to take effect.
 * Written to a temporary file and renamed, so a reader never sees half of it. */
static void hf_publish(void) {
    char build_off[HF_NAMES_CAP], off[HF_NAMES_CAP], live[128], livetext[160];
    char text[2 * HF_NAMES_CAP + sizeof livetext + 80], tmp[288], dir[256];
    uint64_t unavail = __atomic_load_n(&hf_unavailable, __ATOMIC_ACQUIRE);
    hf_names_of(hf_with_needs(hf_parse(ENGINEX_HOOK_DISABLE, sizeof ENGINEX_HOOK_DISABLE - 1, NULL)) | unavail, build_off, sizeof build_off);
    hf_names_of(hf_disabled(), off, sizeof off);
    hf_names_of(__atomic_load_n(&hf_live_mask, __ATOMIC_ACQUIRE) & ~hf_disabled(), live, sizeof live);
    snprintf(livetext, sizeof livetext, "%s%s%s", live[0] ? "live=" : "", live, live[0] ? "\n" : "");
    int n = snprintf(text, sizeof text, "pid=%d\nbuild=%s\noff=%s\n%s%s", (int)getpid(), build_off, off,
                     hf_on(HF_SHADOW_PAUSED_FOLLOW) && !(__atomic_load_n(&hf_unproven, __ATOMIC_ACQUIRE) & (UINT64_C(1) << HF_SHADOW_PAUSED_FOLLOW)) ? "on=shadow-paused-follow\n" : "", livetext);
    if (n < 0 || (size_t)n >= sizeof text) return;
    if ((size_t)snprintf(dir, sizeof dir, "%s", hf_state_path) >= sizeof dir) return;
    char *slash = strrchr(dir, '/');
    if (slash && slash != dir) {
        *slash = 0;
        mkdir(dir, 0755);
    }
    long pid = (long)getpid();
    long tid = (long)syscall(SYS_gettid);
    if ((size_t)snprintf(tmp, sizeof tmp, "%s.tmp.%ld.%ld", hf_state_path, pid, tid) >= sizeof tmp) return;
    long fd;
    do {
        fd = syscall(SYS_openat, AT_FDCWD, tmp, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
    } while (fd < 0 && errno == EINTR);
    if (fd < 0) return;
    int ok = hf_write_all((int)fd, text, (size_t)n);
    if (syscall(SYS_close, (int)fd) != 0) ok = 0;
    if (!ok || rename(tmp, hf_state_path) != 0) unlink(tmp);
}

/* A feature that is installed but depends on something Engine has yet to do in this
 * process: hf_publish() does not list it under on= between hf_await() and hf_proven().
 * hf_proven() publishes once, from the thread that saw it work. */
__attribute__((unused)) static void hf_await(int feature) {
    if (feature > HF_ALWAYS && feature < HF_COUNT) __atomic_or_fetch(&hf_unproven, UINT64_C(1) << feature, __ATOMIC_RELEASE);
}
__attribute__((unused)) static void hf_proven(int feature) {
    uint64_t bit = feature > HF_ALWAYS && feature < HF_COUNT ? UINT64_C(1) << feature : 0;
    if (!(__atomic_load_n(&hf_unproven, __ATOMIC_ACQUIRE) & bit)) return;
    if (__atomic_fetch_and(&hf_unproven, ~bit, __ATOMIC_ACQ_REL) & bit) hf_publish();
}

#endif
