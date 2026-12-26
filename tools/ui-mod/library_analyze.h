/* "Analyze Playlist": Engine analyses the library track itself.
 *
 * Included once, by engine_ui_hook.c. stream-sync sends the id of one library track (Engine's
 * universal id: drive index << 48 | Track.id, the trackId of a row in the track list) to a root-only
 * datagram socket. The hook posts an event to Engine's own AnalysisQueue, which adds that track to its
 * queue on its own thread, exactly as Engine's "analyze unanalyzed tracks" does. Everything after that
 * is stock: OfflineAnalyzer runs with Engine's preferences (or BeatGridX answers, when it is the chosen
 * Analysis Engine, the same way it does for a deck load) and Engine stores the result in the drive's
 * library over its own connection. Nothing outside Engine writes m.db. The queue leaves a track alone
 * that is loaded on a deck.
 *
 * Unknown Engine, or one byte that is not as expected: no patch and no socket, and the button is not
 * offered. No audio-thread code, no cost while nothing is sent. */
#ifndef ENGINEX_LIBRARY_ANALYZE_H
#define ENGINEX_LIBRARY_ANALYZE_H

/* AnalysisQueue: the entry of addTracks(QList<qint64> const &, int) with its first instructions, and
 * the vtable (address point) with the class's own destructors. The slots are the same in every build:
 * 3 and 4 are the destructors, 5 is QObject::event, 10 is QObject::connectNotify. */
struct la_site {
    const char *name;
    uintptr_t add_tracks;
    uint32_t code[3];
    uintptr_t vtable, d1, d0;
};
enum { LA_D1 = 3, LA_D0 = 4, LA_EVENT = 5, LA_CONNECT = 10 };

static const struct la_site la_sites[] = {
#if defined(__aarch64__)
    {"5.4.0-az04", 0xc28d70, {0xd503233f, 0xd10303ff, 0x90011803}, 0x2eca980, 0xab0300, 0xab04e0},
#else
    {"5.4.0", 0xb568a4, {0xe16d42f4, 0xe1cd81f0, 0xe1cda1f8}, 0x2cdb3d4, 0x97cfac, 0x97d290},
    {"5.4.0-sclive4", 0xb5a534, {0xe16d42f4, 0xe1cd81f0, 0xe1cda1f8}, 0x2d5cd34, 0x975c2c, 0x975f10},
#endif
};

struct la_qlist { void *d; const int64_t *ptr; intptr_t size; }; /* QList<qint64>; qsizetype */

static pthread_mutex_t la_mu = PTHREAD_MUTEX_INITIALIZER;
static void *la_queue;       /* Engine's AnalysisQueue while it lives */
static int64_t la_id;        /* the one id on its way; 0: none */
static int la_event_type;
static int la_fd = -1;
static void (*la_add_tracks)(void *, const struct la_qlist *, int);
static void *(*la_d1_original)(void *);
static void *(*la_d0_original)(void *);
static int (*la_event_original)(void *, void *);
static void (*la_connect_original)(void *, const void *);
static void (*la_post_event)(void *, void *, int);
static void (*la_qevent_ctor)(void *, int);
static void *(*la_op_new)(size_t);

/* One id in decimal, nothing else. */
static int64_t la_parse(const char *msg, size_t len) {
    if (!len || len > 19) return 0;
    uint64_t v = 0;
    for (size_t i = 0; i < len; i++) {
        if (msg[i] < '0' || msg[i] > '9') return 0;
        v = v * 10 + (uint64_t)(msg[i] - '0');
    }
    return v > INT64_MAX || !(v & 0xffffffffffffULL) ? 0 : (int64_t)v;
}

static void la_capture(void *self) {
    if (__atomic_load_n(&la_queue, __ATOMIC_ACQUIRE)) return;
    pthread_mutex_lock(&la_mu);
    if (!la_queue) __atomic_store_n(&la_queue, self, __ATOMIC_RELEASE);
    pthread_mutex_unlock(&la_mu);
}

static void la_forget(void *self) {
    pthread_mutex_lock(&la_mu);
    if (la_queue == self) {
        __atomic_store_n(&la_queue, NULL, __ATOMIC_RELEASE);
        la_id = 0;
    }
    pthread_mutex_unlock(&la_mu);
}

static void *la_d1(void *self) { la_forget(self); return la_d1_original(self); }
static void *la_d0(void *self) { la_forget(self); return la_d0_original(self); }
static void la_connect(void *self, const void *signal) { la_capture(self); la_connect_original(self, signal); }

/* On the queue's own thread. QEvent::t follows the vtable pointer. */
static int la_event(void *self, void *ev) {
    la_capture(self);
    uint16_t type = 0;
    if (ev) memcpy(&type, (const char *)ev + sizeof(void *), sizeof type);
    if (!ev || type != la_event_type) return la_event_original(self, ev);
    pthread_mutex_lock(&la_mu);
    const int64_t id = la_id;
    la_id = 0;
    pthread_mutex_unlock(&la_mu);
    if (id) {
        const struct la_qlist one = {NULL, &id, 1};
        la_add_tracks(self, &one, 0);
    }
    return 1;
}

/* postEvent only appends to the queue's event list, so it is safe under the lock that keeps the object alive. */
static int la_send(int64_t id) {
    int sent = 0;
    pthread_mutex_lock(&la_mu);
    void *ev = la_queue && id > 0 && !la_id ? la_op_new(32) : NULL;
    if (ev) {
        memset(ev, 0, 32);
        la_qevent_ctor(ev, la_event_type);
        la_id = id;
        la_post_event(la_queue, ev, 0);
        sent = 1;
    }
    pthread_mutex_unlock(&la_mu);
    return sent;
}

static void *la_listener(void *arg) {
    (void)arg;
    prctl(PR_SET_NAME, "sc-lib-analyze", 0, 0, 0);
    char buf[64];
    for (;;) {
        ssize_t n = recv(la_fd, buf, sizeof buf, 0);
        if (n > 0) la_send(la_parse(buf, (size_t)n));
        else if (n < 0 && errno != EINTR) return NULL;
    }
}

static int la_bind(const char *path) {
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    if (strlen(path) >= sizeof addr.sun_path) return -1;
    strcpy(addr.sun_path, path);
    char dir[sizeof addr.sun_path];
    strcpy(dir, path);
    char *slash = strrchr(dir, '/');
    if (slash && slash != dir) { *slash = 0; mkdir(dir, 0755); }
    int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC, 0);
    if (fd < 0) return -1;
    unlink(path);
    if (bind(fd, (struct sockaddr *)&addr, sizeof addr) || chmod(path, 0600)) {
        close(fd);
        unlink(path);
        return -1;
    }
    return fd;
}

/* 1: installed. 0: nothing was changed. The shadow decks' regrid bridge (players) may already sit in the
 * same slots; this one is installed after it and calls it. */
static int install_library_analyze(uintptr_t base, size_t page, const char *path) {
    const struct la_site *s = NULL;
    for (size_t i = 0; i < sizeof la_sites / sizeof *la_sites; i++)
        if (!strcmp(la_sites[i].name, build->name)) s = &la_sites[i];
    if (!s || !hf_on(HF_UI_PACKS)) return 0;
    unlink(path); /* a socket left by an Engine that had the button must not offer it here */
    if (memcmp((const void *)(base + s->add_tracks), s->code, sizeof s->code)) return 0;
    uintptr_t *vt = (uintptr_t *)(base + s->vtable);
    const uintptr_t event = (uintptr_t)dlsym(RTLD_DEFAULT, "_ZN7QObject5eventEP6QEvent");
    const uintptr_t connect = (uintptr_t)dlsym(RTLD_DEFAULT, "_ZN7QObject13connectNotifyERK11QMetaMethod");
    int stock = vt[LA_D1] == base + s->d1 && vt[LA_D0] == base + s->d0 && event && vt[LA_EVENT] == event && vt[LA_CONNECT] == connect;
#if !defined(__aarch64__)
    int bridged = shadow_aq_vtable_installed && vt[LA_D1] == (uintptr_t)shadow_analysis_queue_dtor_d1 &&
                  vt[LA_D0] == (uintptr_t)shadow_analysis_queue_dtor_d0 && vt[LA_EVENT] == (uintptr_t)shadow_analysis_queue_event &&
                  vt[LA_CONNECT] == (uintptr_t)shadow_analysis_queue_connect;
    if (!bridged && !stock) return 0;
#else
    if (!stock) return 0;
#endif
    int (*reg)(int) = dlsym(RTLD_DEFAULT, "_ZN6QEvent17registerEventTypeEi");
    void (*dtor)(void *) = dlsym(RTLD_DEFAULT, "_ZN6QEventD1Ev");
    la_post_event = dlsym(RTLD_DEFAULT, "_ZN16QCoreApplication9postEventEP7QObjectP6QEventi");
    la_qevent_ctor = dlsym(RTLD_DEFAULT, "_ZN6QEventC1ENS_4TypeE");
    la_op_new = dlsym(RTLD_DEFAULT, sizeof(void *) == 8 ? "_Znwm" : "_Znwj");
    if (!reg || !dtor || !la_post_event || !la_qevent_ctor || !la_op_new) return 0;
    const int type = reg(-1);
    if (type < 1000 || type > 65535) return 0;
    /* The event's layout, checked on a real one: the type follows the vtable pointer, all in 32 bytes. */
    unsigned char probe[64] = {0};
    uint16_t t = 0;
    la_qevent_ctor(probe, type);
    memcpy(&t, probe + sizeof(void *), sizeof t);
    dtor(probe);
    for (size_t i = 32; i < sizeof probe; i++) if (probe[i]) return 0;
    if (t != type) return 0;
    if ((la_fd = la_bind(path)) < 0) return 0;
    la_event_type = type;
    la_add_tracks = (void (*)(void *, const struct la_qlist *, int))(base + s->add_tracks);
    la_d1_original = (void *(*)(void *))vt[LA_D1];
    la_d0_original = (void *(*)(void *))vt[LA_D0];
    la_event_original = (int (*)(void *, void *))vt[LA_EVENT];
    la_connect_original = (void (*)(void *, const void *))vt[LA_CONNECT];
    patch_pointer(HF_UI_PACKS, &vt[LA_D1], (uintptr_t)la_d1, page);
    patch_pointer(HF_UI_PACKS, &vt[LA_D0], (uintptr_t)la_d0, page);
    patch_pointer(HF_UI_PACKS, &vt[LA_EVENT], (uintptr_t)la_event, page);
    patch_pointer(HF_UI_PACKS, &vt[LA_CONNECT], (uintptr_t)la_connect, page);
    fprintf(stderr, "engine-ui-hook: library tracks can be analyzed by Engine (%s)\n", path);
    return 1;
}
#endif
