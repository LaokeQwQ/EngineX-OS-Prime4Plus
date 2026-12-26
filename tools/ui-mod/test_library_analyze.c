// "Analyze Playlist" through Engine's own queue (library_analyze.h), both ABIs:
//   arm-linux-gnueabihf-gcc -O2 -rdynamic -o test_library_analyze test_library_analyze.c -ldl -lpthread   (native gcc for AArch64)
//   ./test_library_analyze <stock 5.4.0 Engine>...   Engines of the other ABI are skipped.
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
#include <assert.h>

// Qt's entry points as the hook resolves them (dlsym), hence -rdynamic.
static int events, connects, d1s, d0s, posted;
static void *posted_to, *posted_event;
int qobject_event(void *self, void *ev) __asm__("_ZN7QObject5eventEP6QEvent");
int qobject_event(void *self, void *ev) { (void)self; (void)ev; events++; return 7; }
void qobject_connect(void *self, const void *m) __asm__("_ZN7QObject13connectNotifyERK11QMetaMethod");
void qobject_connect(void *self, const void *m) { (void)self; (void)m; connects++; }
int register_type(int hint) __asm__("_ZN6QEvent17registerEventTypeEi");
int register_type(int hint) { assert(hint == -1); return 40001; }
void qevent_ctor(void *ev, int type) __asm__("_ZN6QEventC1ENS_4TypeE");
void qevent_ctor(void *ev, int type) { uint16_t t = (uint16_t)type; memcpy((char *)ev + sizeof(void *), &t, 2); }
void qevent_dtor(void *ev) __asm__("_ZN6QEventD1Ev");
void qevent_dtor(void *ev) { (void)ev; }
void post_event(void *to, void *ev, int prio) __asm__("_ZN16QCoreApplication9postEventEP7QObjectP6QEventi");
void post_event(void *to, void *ev, int prio) { assert(!prio); posted_to = to; posted_event = ev; posted++; }
#if defined(__aarch64__)
void *op_new(size_t n) __asm__("_Znwm");
#else
void *op_new(size_t n) __asm__("_Znwj");
#endif
void *op_new(size_t n) { return malloc(n); }

static void *mock_d1(void *s) { d1s++; return s; }
static void *mock_d0(void *s) { d0s++; return s; }
static int64_t added[8];
static int adds;
static void mock_add(void *q, const struct la_qlist *l, int tag) {
    assert(q == (void *)&events && l->size == 1 && tag == 0);
    added[adds++] = *l->ptr;
}

static void test_parse(void) {
    assert(la_parse("3377699720527973", 16) == 3377699720527973LL);
    assert(la_parse("101", 3) == 101);
    static const char *bad[] = {"", "0", "-1", " 1", "1\n", "0x5", "281474976710656" /* a drive, no track */, "9223372036854775809", "99999999999999999999"};
    for (size_t i = 0; i < sizeof bad / sizeof *bad; i++) assert(!la_parse(bad[i], strlen(bad[i])));
}

static void test_behaviour(const struct engine_build *b, const struct la_site *s) {
    const size_t page = 4096, size = (s->vtable + 3 * page) & ~(page - 1);
    char *image = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    assert(image != MAP_FAILED);
    const uintptr_t base = (uintptr_t)image;
    uintptr_t *vt = (uintptr_t *)(image + s->vtable);
    char dir[] = "/tmp/laXXXXXX", run[64], sock[96];
    assert(mkdtemp(dir));
    snprintf(run, sizeof run, "%s/run", dir);
    snprintf(sock, sizeof sock, "%s/a.sock", run);
    build = b;
    // Not the expected Engine: nothing is patched, and a socket left by another Engine goes away with the offer.
    assert(!mkdir(run, 0755));
    int stale = open(sock, O_CREAT | O_WRONLY, 0600);
    assert(stale >= 0 && !close(stale));
    assert(!install_library_analyze(base, page, sock) && access(sock, F_OK));
    memcpy(image + s->add_tracks, s->code, sizeof s->code);
    vt[LA_D1] = base + s->d1;
    vt[LA_D0] = base + s->d0;
    vt[LA_EVENT] = (uintptr_t)qobject_event;
    vt[LA_CONNECT] = (uintptr_t)mock_d1;
    assert(!install_library_analyze(base, page, sock) && access(sock, F_OK) && vt[LA_EVENT] == (uintptr_t)qobject_event);
    vt[LA_CONNECT] = (uintptr_t)qobject_connect;
    assert(install_library_analyze(base, page, sock) == 1);
    struct stat st;
    assert(!stat(sock, &st) && S_ISSOCK(st.st_mode) && (st.st_mode & 0777) == 0600);
    assert(vt[LA_D1] == (uintptr_t)la_d1 && vt[LA_D0] == (uintptr_t)la_d0 && vt[LA_EVENT] == (uintptr_t)la_event && vt[LA_CONNECT] == (uintptr_t)la_connect);
    la_d1_original = mock_d1;
    la_d0_original = mock_d0;
    la_add_tracks = mock_add;
    void *q = &events; // stands for the AnalysisQueue object
    assert(!la_send(101) && !posted); // no queue yet
    la_connect(q, NULL);
    assert(connects == 1);
    assert(la_send(101) && posted == 1 && posted_to == q);
    assert(!la_send(102) && posted == 1); // one at a time
    char other[32] = {0};
    qevent_ctor(other, 40002);
    assert(la_event(q, other) == 7 && events == 1 && !adds); // Engine's own events are Engine's
    assert(la_event(q, posted_event) == 1 && events == 1 && adds == 1 && added[0] == 101);
    assert(la_event(q, posted_event) == 1 && adds == 1); // nothing twice
    // Through the socket, as stream-sync sends it.
    pthread_t t;
    assert(!pthread_create(&t, NULL, la_listener, NULL));
    int fd = socket(AF_UNIX, SOCK_DGRAM, 0);
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    strcpy(addr.sun_path, sock);
    assert(sendto(fd, "nonsense", 8, 0, (void *)&addr, sizeof addr) == 8);
    assert(sendto(fd, "3377699720527973", 16, 0, (void *)&addr, sizeof addr) == 16);
    for (int i = 0; i < 2000 && __atomic_load_n(&posted, __ATOMIC_ACQUIRE) < 2; i++) usleep(1000);
    assert(posted == 2 && la_event(q, posted_event) == 1 && adds == 2 && added[1] == 3377699720527973LL);
    // The queue goes with Engine's shutdown: a late request finds nothing.
    assert(la_send(103));
    la_d1(q);
    assert(d1s == 1 && !la_send(104));
    la_connect(q, NULL);
    la_d0(q);
    assert(d0s == 1 && !la_send(105) && posted == 3);
    close(fd);
    unlink(sock);
    rmdir(run);
    rmdir(dir);
}

#if defined(__aarch64__)
typedef Elf64_Ehdr Eh; typedef Elf64_Shdr Sh; typedef Elf64_Phdr Ph; typedef Elf64_Sym Sy; typedef Elf64_Rela Re;
#define RSYM ELF64_R_SYM
#define RTYPE ELF64_R_TYPE
#define RELATIVE R_AARCH64_RELATIVE
#define SHT_R SHT_RELA
#else
typedef Elf32_Ehdr Eh; typedef Elf32_Shdr Sh; typedef Elf32_Phdr Ph; typedef Elf32_Sym Sy; typedef Elf32_Rel Re;
#define RSYM ELF32_R_SYM
#define RTYPE ELF32_R_TYPE
#define RELATIVE R_ARM_RELATIVE
#define SHT_R SHT_REL
#endif
static const char *elf;
static const char *at(uintptr_t v) {
    const Eh *e = (const void *)elf;
    const Ph *p = (const void *)(elf + e->e_phoff);
    for (int i = 0; i < e->e_phnum; i++)
        if (p[i].p_type == PT_LOAD && v >= p[i].p_vaddr && v < p[i].p_vaddr + p[i].p_filesz) return elf + p[i].p_offset + (v - p[i].p_vaddr);
    return NULL;
}
// What the loader puts at v: an address in Engine, or the name of an imported function.
static uintptr_t slot(uintptr_t v, const char **name) {
    const Eh *e = (const void *)elf;
    const Sh *s = (const void *)(elf + e->e_shoff);
    *name = "";
    for (int i = 0; i < e->e_shnum; i++) {
        if (s[i].sh_type != SHT_R) continue;
        const Re *r = (const void *)(elf + s[i].sh_offset);
        for (size_t k = 0; k < s[i].sh_size / sizeof *r; k++) {
            if (r[k].r_offset != v) continue;
            if (RTYPE(r[k].r_info) == RELATIVE) {
#if defined(__aarch64__)
                return (uintptr_t)r[k].r_addend;
#else
                return *(const uint32_t *)at(v);
#endif
            }
            const Sh *sym = &s[s[i].sh_link];
            const Sy *y = (const Sy *)(elf + sym->sh_offset) + RSYM(r[k].r_info);
            *name = elf + s[sym->sh_link].sh_offset + y->st_name;
            return 0;
        }
    }
    return 0;
}
static int test_sites(const char *path) {
    int fd = open(path, O_RDONLY);
    struct stat st;
    assert(fd >= 0 && !fstat(fd, &st));
    elf = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    assert(elf != MAP_FAILED && !close(fd));
    if (elf[EI_CLASS] != (sizeof(void *) == 8 ? ELFCLASS64 : ELFCLASS32)) return 0;
    const struct engine_build *b = NULL;
    const Eh *e = (const void *)elf;
    const Ph *p = (const void *)(elf + e->e_phoff);
    for (int i = 0; i < e->e_phnum; i++)
        for (size_t k = 0; p[i].p_type == PT_NOTE && k < sizeof engine_builds / sizeof *engine_builds; k++)
            if (memmem(elf + p[i].p_offset, p[i].p_filesz, engine_builds[k].id, 20)) b = &engine_builds[k];
    assert(b);
    const struct la_site *s = NULL;
    for (size_t i = 0; i < sizeof la_sites / sizeof *la_sites; i++)
        if (!strcmp(la_sites[i].name, b->name)) s = &la_sites[i];
    assert(s);
    assert(!memcmp(at(s->add_tracks), s->code, sizeof s->code));
    const char *n;
    uintptr_t info = slot(s->vtable - sizeof(void *), &n); // the class's typeinfo, then its name
    assert(!strcmp(at(slot(info + sizeof(void *), &n)), "13AnalysisQueue"));
    assert(slot(s->vtable + LA_D1 * sizeof(void *), &n) == s->d1 && slot(s->vtable + LA_D0 * sizeof(void *), &n) == s->d0);
    slot(s->vtable + LA_EVENT * sizeof(void *), &n);
    assert(!strncmp(n, "_ZN7QObject5eventEP6QEvent", 26));
    slot(s->vtable + LA_CONNECT * sizeof(void *), &n);
    assert(!strncmp(n, "_ZN7QObject13connectNotifyERK11QMetaMethod", 42));
    fprintf(stderr, "sites of %s: ok\n", b->name);
    return 1;
}

int main(int argc, char **argv) {
    test_parse();
    const size_t n = sizeof la_sites / sizeof *la_sites;
    assert(n == sizeof engine_builds / sizeof *engine_builds); // every Engine the hook runs in
    for (size_t i = 0; i < n; i++) {
        pid_t pid = fork(); // the module keeps one queue per process
        if (!pid) {
            const struct engine_build *b = NULL;
            for (size_t k = 0; k < n; k++)
                if (!strcmp(engine_builds[k].name, la_sites[i].name)) b = &engine_builds[k];
            assert(b);
            test_behaviour(b, &la_sites[i]);
            _exit(0);
        }
        int rc;
        assert(waitpid(pid, &rc, 0) == pid && !rc);
    }
    int seen = 0;
    for (int i = 1; i < argc; i++) seen += test_sites(argv[i]);
    fprintf(stderr, "library analyze: PASS (%d stock Engines)\n", seen);
    return argc > 1 && !seen;
}
