// Engine's large waveform filled with rekordbox's (rekordbox_wave.h), against a stand-in for Engine's builder and job and
// for stream-sync. Included after test_rekordbox_file.h by test_stems_feature.c (armhf) and test_az04_hook.c (64-bit):
// the offsets of the builder differ between the two.
// And what the hook does for every track: the loudest hit stays in the waveform on every load.
#ifndef TEST_REKORDBOX_WAVE_H
#define TEST_REKORDBOX_WAVE_H

enum { RBW_FRAMES = 420, RBW_BLOCKS = 40000 };
static _Alignas(16) uchar rbw_builder[0x300], rbw_job[0x200];
static uint16_t rbw_blocks[RBW_BLOCKS + 1][6];
static int rbw_marked, rbw_next_mark, rbw_stock_runs, rbw_stop_at, rbw_signals, rbw_signalled;

static void rbw_put(uchar *at, unsigned off, const void *v, size_t n) { memcpy(at + off, v, n); }
static void rbw_put_i32(uchar *at, unsigned off, int v) { rbw_put(at, off, &v, 4); }

// Engine's own block function: it marks a block done and leaves silence in it.
static void rbw_mark(void *b, int block, const float *samples, int count) {
    assert(b == rbw_builder && block == rbw_next_mark && count == 2 && samples[0] == 0.f && samples[1] == 0.f);
    memset(rbw_blocks[block], 0, sizeof rbw_blocks[block]);
    rbw_next_mark++, rbw_marked++;
    if (rbw_marked == rbw_stop_at) rbw_put_i32(rbw_builder, WF_BUILDER_STATE_OFF, 1);
}
static const void *rbw_meta_of(const void *o) { assert(o == rbw_job); return &rbw_signals; }
static void rbw_wave_signal(void *o, const void *meta, int signal, void **args) {
    assert(o == rbw_job && meta == &rbw_signals && signal == WF_JOB_BLOCKS_DONE);
    assert(*(int *)args[1] == rbw_signalled); // each block is announced once, in order
    rbw_signalled += *(int *)args[2];
    rbw_signals++;
}
static void rbw_stock_run(void *job) { assert(job == rbw_job); rbw_stock_runs++; }

static void rbw_new_builder_of(int frames, int blocks, int known, const char *rel) {
    static void *vtable[8];
    static void *job_vtable[4];
    static uint16_t wide[PATH_MAX];
    static const float peaks[3] = {0.7f, 0.4f, 0.2f}, smooth[3] = {0.5f, 0.25f, 0.f};
    char path[PATH_MAX];
    vtable[4] = (void *)rbw_mark, job_vtable[0] = (void *)rbw_meta_of;
    memset(rbw_builder, 0, sizeof rbw_builder), memset(rbw_job, 0, sizeof rbw_job), memset(rbw_blocks, 0xff, sizeof rbw_blocks);
    void *vt = vtable, *jvt = job_vtable, *b = rbw_builder, *first = rbw_blocks, *end = rbw_blocks + blocks + 1;
    rbw_put(rbw_builder, 0, &vt, sizeof vt);
    rbw_put_i32(rbw_builder, WF_B_CHANNELS, 2), rbw_put_i32(rbw_builder, WF_B_FRAMES, frames), rbw_put_i32(rbw_builder, WF_B_COUNT, blocks);
    rbw_builder[WF_B_PEAKS_KNOWN] = (uchar)known;
    rbw_put(rbw_builder, WF_B_PEAKS, known ? peaks : (const float[3]){0, 0, 0}, sizeof peaks);
    rbw_put(rbw_builder, WF_B_BLOCKS, &first, sizeof first), rbw_put(rbw_builder, WF_B_BLOCKS + sizeof first, &end, sizeof end);
    for (int c = 0; c < 6; c++) rbw_put(rbw_builder, WF_B_SMOOTH + 12 * (unsigned)c, smooth, sizeof smooth);
    const int n = snprintf(path, sizeof path, "%s/media/%s", rbw_dir, rel);
    for (int i = 0; i < n; i++) wide[i] = (uchar)path[i];
    struct oa_string s = {NULL, wide, n};
    rbw_put(rbw_job, 0, &jvt, sizeof jvt), rbw_put(rbw_job, WF_JOB_BUILDER_OFF, &b, sizeof b), rbw_put(rbw_job, WF_JOB_PATH_OFF, &s, sizeof s);
    rbw_marked = rbw_next_mark = rbw_stock_runs = rbw_signals = rbw_signalled = rbw_stop_at = 0;
}

static void rbw_new_builder(int blocks, int known, const char *rel) { rbw_new_builder_of(RBW_FRAMES, blocks, known, rel); }

static void rbw_job_file(const char *path) {
    static uint16_t wide[PATH_MAX];
    const int n = (int)strlen(path);
    for (int i = 0; i < n; i++) wide[i] = (uchar)path[i];
    struct oa_string s = {NULL, wide, n};
    rbw_put(rbw_job, WF_JOB_PATH_OFF, &s, sizeof s);
}

// An answer as pkg/bridge/ondemand_wave.go encodes it: silence, but for one full low entry a second and a steady middle.
static size_t rbw_wave_reply(unsigned char *out, uint32_t count, double start) {
    const double head[6] = {150, 44100, start, 0.7, 0.3, 0.2};
    memcpy(out, "RBXW1", 5), memcpy(out + 5, &count, 4), memcpy(out + 9, head, sizeof head);
    for (uint32_t i = 0; i < count; i++) {
        out[57 + 3 * i] = i % 150 == 0 ? 255 : 0;
        out[58 + 3 * i] = 128;
        out[59 + 3 * i] = 0;
    }
    return 57 + 3 * (size_t)count;
}

static void test_rekordbox_wave_blocks(void) {
    static unsigned char reply[64 + 3 * 9000];
    struct sc_rbw_wave w;
    size_t n = rbw_wave_reply(reply, 9000, 0);
    assert(sc_rbw_parse_wave(reply, n, &w) && w.count == 9000 && w.per_second == 150);
    assert(!sc_rbw_parse_wave(reply, n - 1, &w) && !sc_rbw_parse_wave(reply, 40, &w) && !sc_rbw_parse_wave((const unsigned char *)"XXXXX", 5, &w));
    assert(sc_rbw_parse_wave(reply, n, &w));
    // 60 s of waveform is this audio's to two seconds and a hundredth.
    assert(sc_rbw_fits(&w, 60LL * 44100) && sc_rbw_fits(&w, 62LL * 44100) && !sc_rbw_fits(&w, 70LL * 44100) && !sc_rbw_fits(&w, 50LL * 44100));
    // No hit is lost, whatever the block length is, and it is in the block that holds its middle.
    static const int lengths[] = {140, 420, 1000};
    for (int k = 0; k < 3; k++) {
        const int frames = lengths[k], blocks = 60 * 44100 / frames;
        for (int second = 1; second < 59; second++) {
            const double middle = (second + 0.5 / 150) * 44100;
            float band[3], top = 0;
            int at = 0;
            for (int i = (int)(middle / frames) - 6; i < (int)(middle / frames) + 6 && i < blocks; i++) {
                sc_rbw_block(&w, (double)i * frames, frames, band);
                if (band[0] > top) top = band[0], at = i;
                assert(band[1] > 0.499f && band[1] < 0.504f && band[2] == 0.f);
            }
            assert(top > (frames < 294 ? 0.75f : 0.999f) && at - (int)(middle / frames) <= 1 && (int)(middle / frames) - at <= 1);
        }
    }
    // rekordbox's clock starts before Engine's by the encoder's delay: entry 0 lies before sample 0.
    n = rbw_wave_reply(reply, 9000, -2257);
    assert(sc_rbw_parse_wave(reply, n, &w));
    float band[3];
    sc_rbw_block(&w, 44100 - 2257 + 100, 100, band);
    assert(band[0] > 0.8f);
    // Before and after the waveform there is silence, not another track's memory.
    sc_rbw_block(&w, -90000, 420, band);
    assert(!band[0] && !band[1] && !band[2]);
    sc_rbw_block(&w, 70.0 * 44100, 420, band);
    assert(!band[0] && !band[1] && !band[2]);
    assert(sc_rbw_u16(-1) == 0 && sc_rbw_u16(0.5f) == 32768 && sc_rbw_u16(1) == 65535 && sc_rbw_u16(9) == 65535);
}

static void test_rekordbox_wave_job(void) {
    static unsigned char reply[64 + 3 * 60000];
    const int blocks = 6300; // 60 s
    size_t n = rbw_wave_reply(reply, 9000, 0);
    wf_activate = rbw_wave_signal;
    wf_run_orig = rbw_stock_run;
    // The whole waveform is there before Engine's job reads any audio: every block done, announced once, none beyond.
    for (int known = 0; known < 2; known++) {
        rbw_new_builder(blocks, known, "LIBRARY/Contents/a.mp3");
        rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
        waveform_job_run(rbw_job);
        assert(rbw_asked == 1 && rbw_marked == blocks && rbw_signalled == blocks && rbw_stock_runs == 1);
        assert(strstr(rbw_request, "POST /v1/enginex/rekordbox/track-wave ") && strstr(rbw_request, "/media/LIBRARY/Contents/a.mp3"));
        const float middle = 128 / 255.f * (known ? 1.f : 0.3f);
        for (int i = 0; i < blocks; i++) {
            assert(abs((int)rbw_blocks[i][1] - (int)(middle * 65535)) < 140 && !rbw_blocks[i][2]);
            assert(rbw_blocks[i][0] != 0xffff || rbw_blocks[i][1] != 0xffff); // no block is left "not done"
        }
        assert(rbw_blocks[blocks - 2][4] > rbw_blocks[1][4]); // the colours are smoothed as Engine's
        for (int c = 0; c < 6; c++) assert(rbw_blocks[blocks][c] == 0xffff); // Engine's spare block stays as it was
        float peaks[3];
        memcpy(peaks, rbw_builder + WF_B_PEAKS, sizeof peaks);
        assert(known ? peaks[0] == 0.7f : peaks[0] > 0.69f && peaks[1] > 0.14f); // unknown peaks are the loudest block's
    }
    // The styles with 315 blocks a second store how loud the audio is, whether the peaks are known or not. Known peaks
    // stay as they are, unknown ones are given.
    for (int known = 0; known < 3; known++) {
        rbw_new_builder_of(140, 3 * blocks, known, "LIBRARY/Contents/a.mp3");
        if (known == 2) rbw_put(rbw_builder, WF_B_PEAKS, (const float[3]){0.25f, 0.4f, 0.15f}, 12); // a quiet track is lifted
        rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
        waveform_job_run(rbw_job);
        assert(rbw_marked == 3 * blocks && rbw_signalled == 3 * blocks);
        for (int i = 3; i < 3 * blocks - 3; i++) assert(abs((int)rbw_blocks[i][1] - (int)(128 / 255.f * 0.3f * (known == 2 ? 1.25f : 1.f) * 65535)) < 140);
        float peaks[3];
        memcpy(peaks, rbw_builder + WF_B_PEAKS, sizeof peaks);
        assert(known ? peaks[1] == 0.4f : peaks[0] > 0.6f && peaks[1] > 0.14f && peaks[1] < 0.16f);
    }
    // A long track is announced in pieces, so that the part at the needle is drawn while the rest is filled.
    n = rbw_wave_reply(reply, 57143, 0);
    rbw_new_builder(RBW_BLOCKS, 1, "EXPORT/Contents/a.mp3");
    rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
    waveform_job_run(rbw_job);
    assert(rbw_marked == RBW_BLOCKS && rbw_signalled == RBW_BLOCKS && rbw_signals == 3 && rbw_stock_runs == 1);
    // The deck ejects the track meanwhile: the fill ends at once.
    rbw_new_builder(RBW_BLOCKS, 1, "EXPORT/Contents/a.mp3");
    rbw_stop_at = 500;
    rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
    waveform_job_run(rbw_job);
    assert(rbw_marked <= 1024 && rbw_stock_runs == 1);
    // Whatever does not fit leaves the builder untouched and Engine builds its own: no detail waveform, no answer,
    // another file's length, a builder that is laid out in another way, a file that is on no rekordbox drive.
    n = rbw_wave_reply(reply, 9000, 0);
    for (int k = 0; k < 7; k++) {
        rbw_new_builder(blocks, 1, k == 5 ? "PLAIN/Music/a.mp3" : "LIBRARY/Contents/a.mp3");
        struct rbw_answer a = {200, reply, n, 0};
        if (k == 0) a.status = 422;
        if (k == 1) a.status = 0;
        if (k == 2) a.sent = n / 2;
        if (k == 3) rbw_put_i32(rbw_builder, WF_B_COUNT, blocks + 1);
        if (k == 4) rbw_put_i32(rbw_builder, WF_B_CHANNELS, 40);
        if (k == 6) a.len = rbw_wave_reply(reply, 3000, 0); // 20 s of waveform for 60 s of audio
        rbw_expect(&a, 1);
        waveform_job_run(rbw_job);
        assert(rbw_asked == (k != 5) && !rbw_marked && !rbw_signals && rbw_stock_runs == 1 && rbw_blocks[0][0] == 0xffff);
    }
    // A job without a builder is Engine's business.
    memset(rbw_job + WF_JOB_BUILDER_OFF, 0, sizeof(void *));
    rbw_expect(rbw_answers, 0);
    waveform_job_run(rbw_job);
    assert(rbw_stock_runs == 2 && !rbw_asked);
}

static char rbw_copy[PATH_MAX - 32];
static unsigned char rbw_copy_reply[64 + 3 * 9000];
static size_t rbw_copy_size;
static void rbw_put_file(const char *ext, const void *b, size_t n) {
    char path[PATH_MAX];
    snprintf(path, sizeof path, "%s%s", rbw_copy, ext);
    FILE *f = fopen(path, "wb");
    assert(f && fwrite(b, 1, n, f) == n && !fclose(f));
}
static void *rbw_late_copy(void *unused) {
    char from[PATH_MAX], to[PATH_MAX];
    snprintf(from, sizeof from, "%s" SC_RBW_COPY_COMES, rbw_copy), snprintf(to, sizeof to, "%s" SC_RBW_COPY, rbw_copy);
    usleep(150000);
    rbw_put_file(SC_RBW_COPY_COMES, rbw_copy_reply, rbw_copy_size);
    assert(!rename(from, to));
    return unused;
}

// A track of another deck's drive is asked for by Engine's address of it; a shadow deck's copy has the answer beside it.
static void test_rekordbox_wave_elsewhere(void) {
    static unsigned char reply[64 + 3 * 9000];
    const int blocks = 6300;
    const size_t n = rbw_wave_reply(reply, 9000, 0);
    static const struct { const char *file; int asks; } net[] = {
        {"net://76ae0112-edaa-499d-8151-4c50f84a6f4e/STICK/Contents/A B/a.mp3", 1},
        {"net://76ae0112-edaa-499d-8151-4c50f84a6f4e/(Unknown)/Music/a.mp3", 0},
        {"net://76ae0112-edaa-499d-8151-4c50f84a6f4e/STICK", 0},
        {"net:///STICK/a.mp3", 0},
        {"streaming://TIDAL/Track/1", 0},
    };
    for (size_t k = 0; k < sizeof net / sizeof *net; k++) {
        rbw_new_builder(blocks, 1, "LIBRARY/Contents/a.mp3");
        rbw_job_file(net[k].file);
        rbw_expect(&(struct rbw_answer){200, reply, n, 0}, 1);
        waveform_job_run(rbw_job);
        assert(rbw_asked == net[k].asks && rbw_marked == (net[k].asks ? blocks : 0) && rbw_stock_runs == 1);
        assert(sc_rbw_on_stick(net[k].file) == net[k].asks);
        if (!k) assert(strstr(rbw_request, "\"net://76ae0112-edaa-499d-8151-4c50f84a6f4e/STICK/Contents/A B/a.mp3\""));
    }
    char dir[PATH_MAX - 64], cmd[PATH_MAX];
    snprintf(dir, sizeof dir, "%s/enginex/shadow-v3/peer-1f/Contents", rbw_dir);
    snprintf(cmd, sizeof cmd, "mkdir -p '%s'", dir);
    assert(!system(cmd));
    snprintf(rbw_copy, sizeof rbw_copy, "%s/a.mp3", dir);
    rbw_copy_size = rbw_wave_reply(rbw_copy_reply, 9000, 0);
    for (int k = 0; k < 4; k++) { // beside it; on its way; damaged; none
        pthread_t late;
        if (k == 0) rbw_put_file(SC_RBW_COPY, rbw_copy_reply, rbw_copy_size);
        if (k == 1) {
            rbw_put_file(SC_RBW_COPY_COMES, "", 0);
            assert(!pthread_create(&late, NULL, rbw_late_copy, NULL));
        }
        if (k == 2) rbw_put_file(SC_RBW_COPY, rbw_copy_reply, rbw_copy_size / 2);
        rbw_new_builder(blocks, 1, "LIBRARY/Contents/a.mp3");
        rbw_job_file(rbw_copy);
        rbw_expect(&(struct rbw_answer){404, (const unsigned char *)"{}", 2, 0}, 1);
        waveform_job_run(rbw_job);
        if (k == 1) assert(!pthread_join(late, NULL));
        // Turned round: a copy with no picture beside it at all asks stream-sync once, before Engine calculates one.
        assert(rbw_marked == (k < 2 ? blocks : 0) && rbw_stock_runs == 1 && rbw_asked == (k == 3));
        assert(k != 3 || (strstr(rbw_request, "POST /v1/enginex/shadow/copy-wave ") && strstr(rbw_request, "/a.mp3\"}")));
        char gone[PATH_MAX];
        snprintf(gone, sizeof gone, "%s" SC_RBW_COPY, rbw_copy);
        assert(unlink(gone) == 0 || k == 3);
    }
    snprintf(cmd, sizeof cmd, "rm -r '%s/enginex'", rbw_dir);
    assert(!system(cmd));
}

// The loudest hit of a track, block by block as Engine works it out in all three 5.4.0 builds: the first load takes the peak from it, every later
// one divides by that peak, and a block with a band above 1 is drawn as silence.
enum { RBW_HITS = 3000 };
static float rbw_hit[3]; // its sums of squares
static int rbw_missing;
// The root as Engine takes it: an estimate, two steps, and not rounded to the nearest. That is why the very hit a peak came from can end up above it.
#include <arm_neon.h>
#if !defined(__aarch64__)
__attribute__((target("fpu=neon")))
#endif
static float rbw_root(float v) {
    const float32x4_t x = vdupq_n_f32(v);
    float32x4_t r = vrsqrteq_f32(x);
    r = vmulq_f32(vrsqrtsq_f32(vmulq_f32(x, r), r), r);
    r = vmulq_f32(vrsqrtsq_f32(vmulq_f32(x, r), r), r);
    return vgetq_lane_f32(vmulq_f32(x, r), 0);
}
static void rbw_loudest_run(void *job) {
    float scale[3];
    assert(job == rbw_job);
    memcpy(scale, rbw_builder + WF_B_SCALE, sizeof scale);
    int silent = 0;
    for (int c = 0; c < 3; c++) {
        const float height = rbw_root(rbw_hit[c] * scale[c]);
        silent |= height > 1.f;
        assert(height > 0.9999f && height < 1.0001f);
    }
    rbw_missing += silent;
    rbw_stock_runs++;
}
static void test_waveform_keeps_its_loudest_hit(void) {
    wf_run_orig = rbw_loudest_run;
    int before = 0;
    unsigned seed = 1;
    for (int k = 0; k < RBW_HITS; k++) {
        const int channels = 1 + (k & 1), frames = k % 3 ? 420 : 457;
        const float n = (float)(frames * channels * channels);
        float peaks[3], scale[3];
        rbw_new_builder_of(frames, 6300, 1, "PLAIN/Music/a.mp3"); // no rekordbox drive: nobody is asked
        rbw_put_i32(rbw_builder, WF_B_CHANNELS, channels);
        int silent = 0;
        for (int c = 0; c < 3; c++) {
            rbw_hit[c] = n * (0.01f + 0.99f * (float)(rand_r(&seed) % 100000) / 100000.f);
            peaks[c] = rbw_root(rbw_hit[c] * (1.f / n));
            scale[c] = 1.f / (n * (peaks[c] * peaks[c]));
            silent |= rbw_root(rbw_hit[c] * scale[c]) > 1.f;
        }
        before += silent;
        rbw_put(rbw_builder, WF_B_PEAKS, peaks, sizeof peaks), rbw_put(rbw_builder, WF_B_SCALE, scale, sizeof scale);
        waveform_job_run(rbw_job);
        float after[3];
        memcpy(after, rbw_builder + WF_B_PEAKS, sizeof after);
        assert(!memcmp(after, peaks, sizeof peaks)); // what the drawing reads stays as it was
    }
    // The fault itself: without the hair many a loudest hit is missing. The 64-bit processor rounds once where the other does twice: seldom there.
    printf("the loudest hit was missing in %d of %d tracks\n", before, RBW_HITS);
    assert(before > (sizeof(void *) == 4 ? RBW_HITS / 10 : 0));
    assert(!rbw_missing && rbw_stock_runs == 1);
    // A silent band has no peak: Engine divides by 1 there, and the other bands are still kept.
    const float some[3] = {0.5f, 0.f, 0.25f}, by[3] = {1.f / (1680 * 0.25f), 1.f / 1680, 1.f / (1680 * 0.0625f)};
    float now[3];
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_put(rbw_builder, WF_B_PEAKS, some, 12), rbw_put(rbw_builder, WF_B_SCALE, by, 12);
    wf_keep_loudest(rbw_builder);
    memcpy(now, rbw_builder + WF_B_SCALE, 12);
    for (int c = 0; c < 3; c++) assert(now[c] < by[c] && now[c] > by[c] * 0.9999f);
    // First load, peaks not known, or numbers that are not the division by these peaks: nothing is touched.
    for (int k = 0; k < 4; k++) {
        const float odd[3] = {by[0], by[1], k == 1 ? by[2] * 2 : by[2]};
        rbw_new_builder(6300, k != 0, "PLAIN/Music/a.mp3"), rbw_put(rbw_builder, WF_B_PEAKS, some, 12), rbw_put(rbw_builder, WF_B_SCALE, odd, 12);
        if (k == 2) rbw_put_i32(rbw_builder, WF_B_CHANNELS, 0);
        if (k == 3) rbw_put_i32(rbw_builder, WF_B_FRAMES, 9000);
        wf_keep_loudest(rbw_builder);
        memcpy(now, rbw_builder + WF_B_SCALE, 12);
        assert(!memcmp(now, odd, 12));
    }
    wf_run_orig = rbw_stock_run;
}

// What the linked players get of this player's own waveforms (wave_share.h). wsh_run stands for Engine's job: it looks at what is on the disk
// while it works, fills the blocks, and is broken off where the test wants it.
static char wsh_dir[PATH_MAX];
static int wsh_leave, wsh_state = 2, wsh_saw_job, wsh_saw_wave; // wsh_leave: so many blocks at the end stay untouched
static int wsh_count(const char *end) {
    int n = 0;
    DIR *d = opendir(wsh_dir);
    if (!d) return -1;
    for (struct dirent *e; (e = readdir(d));) {
        const size_t have = strlen(e->d_name), want = strlen(end);
        n += have >= want && !strcmp(e->d_name + have - want, end);
    }
    closedir(d);
    return n;
}
static void wsh_run(void *job) {
    assert(job == rbw_job);
    wsh_saw_job = wsh_count(".job"), wsh_saw_wave = wsh_count(".wave");
    const int count = wf_i32(rbw_builder, WF_B_COUNT);
    for (int i = 0; i < count - wsh_leave; i++)
        for (int c = 0; c < 6; c++) rbw_blocks[i][c] = (uint16_t)(257 * ((i + 40 * c) % 200));
    rbw_put(rbw_builder, WF_B_PEAKS, (const float[3]){0.5f, 0.25f, 0.125f}, 12); // learnt by the first load
    rbw_put_i32(rbw_builder, WF_BUILDER_STATE_OFF, wsh_state); // Engine's own leaves 2 at its end, and 3 where somebody has broken it off
    rbw_stock_runs++;
}
static size_t wsh_read(const char *path, unsigned char *out, size_t cap) {
    char name[PATH_MAX + 64];
    snprintf(name, sizeof name, "%s/%016llx.wave", wsh_dir, (unsigned long long)sc_ws_number(path));
    FILE *f = fopen(name, "rb");
    if (!f) return 0;
    const size_t n = fread(out, 1, cap, f);
    fclose(f);
    return n;
}
static void test_wave_share(void) {
    static unsigned char b[7 * SC_WS_ENTRIES + PATH_MAX];
    char song[PATH_MAX], name[PATH_MAX + 64];
    int32_t head[6];
    int64_t file[2];
    float peaks[3];
    snprintf(wsh_dir, sizeof wsh_dir, "%s/shared", rbw_dir), sc_ws_dir = wsh_dir;
    mkdir(wsh_dir, 0755);
    snprintf(name, sizeof name, "%s/0123-4.job", wsh_dir), fclose(fopen(name, "w")); // of an Engine that crashed
    sc_ws_open();
    assert(!wsh_count(".job") && wsh_count("engine") == 1);
    snprintf(name, sizeof name, "%s/engine", wsh_dir);
    FILE *f = fopen(name, "r");
    int pid = 0;
    assert(f && fscanf(f, "%d", &pid) == 1 && pid == (int)getpid());
    fclose(f);
    snprintf(song, sizeof song, "%s/song.mp3", rbw_dir);
    f = fopen(song, "w"), fputs("twelve bytes", f), fclose(f);
    wf_run_orig = wsh_run;
    // A song nobody has analysed, its peaks not known: a marker while the job works, the finished blocks afterwards.
    rbw_new_builder(6300, 0, "PLAIN/Music/a.mp3"), rbw_job_file(song);
    waveform_job_run(rbw_job);
    assert(wsh_saw_job == 1 && !wsh_saw_wave && !wsh_count(".job") && !wsh_count(".part") && wsh_count(".wave") == 1);
    size_t n = wsh_read(song, b, sizeof b);
    assert(n == 60 + strlen(song) + 6 * 6300 && !memcmp(b, "EXWAVE1", 8));
    memcpy(head, b + 8, sizeof head), memcpy(file, b + 32, sizeof file), memcpy(peaks, b + 48, sizeof peaks);
    struct stat st;
    assert(!stat(song, &st) && file[0] == 12 && file[1] == (int64_t)st.st_mtim.tv_sec * 1000000000 + st.st_mtim.tv_nsec);
    assert(head[0] == RBW_FRAMES && head[1] == 6300 && head[2] == 1 && head[3] == 6300 && head[4] == (int)strlen(song) && !head[5]);
    assert(peaks[0] == 0.5f && peaks[1] == 0.25f && peaks[2] == 0.125f && !memcmp(b + 60, song, strlen(song)));
    const unsigned char *e = b + 60 + strlen(song);
    for (int i = 0; i < 6300; i++)
        for (int c = 0; c < 6; c++) assert(e[6 * i + c] == (i + 40 * c) % 200);
    // A job that is broken off leaves nothing half done, and the song's finished picture stays.
    wsh_leave = 3000;
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file(song);
    waveform_job_run(rbw_job);
    assert(wsh_saw_job == 1 && !wsh_count(".job") && !wsh_count(".part") && wsh_read(song, b, sizeof b) == n);
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file("/nowhere/other.mp3");
    waveform_job_run(rbw_job);
    assert(!wsh_read("/nowhere/other.mp3", b, sizeof b) && wsh_count(".wave") == 1);
    // Broken off just before its end (of an hour's mix the last fiftieth is more than a minute): no silence in the place of the music.
    wsh_leave = 60, wsh_state = 3;
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file("/nowhere/other.mp3");
    waveform_job_run(rbw_job);
    assert(!wsh_read("/nowhere/other.mp3", b, sizeof b) && !wsh_count(".job") && wsh_count(".wave") == 1);
    wsh_state = 2;
    // A song on another player: no file to look at here. A file a little shorter than its header says: silence at the end. A job that could fill nothing has no picture.
    wsh_leave = 120;
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file("/nowhere/other.mp3");
    waveform_job_run(rbw_job);
    assert(wsh_read("/nowhere/other.mp3", b, sizeof b) == 60 + 18 + 6 * 6300);
    memcpy(file, b + 32, sizeof file), memcpy(head, b + 8, sizeof head);
    assert(head[5] == 120 && !file[0] && !file[1] && b[78 + 6 * 6179 + 2] == (6179 + 80) % 200 && !b[78 + 6 * 6180] && !b[78 + 6 * 6299 + 5]);
    wsh_leave = 6300;
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file("/nowhere/empty.mp3");
    waveform_job_run(rbw_job);
    assert(!wsh_read("/nowhere/empty.mp3", b, sizeof b));
    wsh_leave = 0;
    // A shadow deck's copy is another player's song: that one shares it.
    char copy[PATH_MAX];
    snprintf(copy, sizeof copy, "%s/enginex/shadow-v3/peer-0123456789abcdef/a.mp3", rbw_dir);
    snprintf(name, sizeof name, "%s/enginex", rbw_dir), mkdir(name, 0755);
    snprintf(name, sizeof name, "%s/enginex/shadow-v3", rbw_dir), mkdir(name, 0755);
    snprintf(name, sizeof name, "%s/enginex/shadow-v3/peer-0123456789abcdef", rbw_dir), mkdir(name, 0755);
    fclose(fopen(copy, "w"));
    assert(oa_is_shadow_path(copy));
    const int before = wsh_count(".wave");
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file(copy);
    waveform_job_run(rbw_job);
    assert(!wsh_saw_job && wsh_count(".wave") == before && rbw_stock_runs == 1);
    // The source's blocks came with the copy: Engine finds every block done, in the source's own picture, announced once.
    char beside[PATH_MAX + 8];
    snprintf(beside, sizeof beside, "%s%s", copy, SC_RBW_COPY);
    wf_run_orig = rbw_stock_run, wf_activate = rbw_wave_signal;
    // Whole; the copy's row has no peaks; the file has none and the copy's row neither; none in the file, the row's are kept; two
    // blocks to an entry; taken up to here. Not taken: three blocks to an entry, the RGB style's blocks, another length, cut short, more
    // missing than there is.
    static const float theirs[3] = {0.25f, 0.5f, 0.125f};
    for (int k = 0; k < 10; k++) {
        static unsigned char mine[60 + 6 * 6300];
        const int step = k == 4 ? 2 : k == 5 ? 3 : 1, blocks = k == 7 ? 6200 : 6300, known = k != 1 && k != 2;
        const int32_t h[6] = {k == 6 ? 140 : RBW_FRAMES, blocks, step, (blocks + step - 1) / step, 0, k == 9 ? 6301 : 13};
        memset(mine, 0, 60), memcpy(mine, "EXWAVE1", 8), memcpy(mine + 8, h, sizeof h);
        if (k != 2 && k != 3) memcpy(mine + 48, theirs, sizeof theirs);
        for (int i = 0; i < h[3]; i++)
            for (int c = 0; c < 6; c++) mine[60 + 6 * i + c] = i == 77 ? 255 : (unsigned char)((i + 40 * c) % 200);
        f = fopen(beside, "wb"), fwrite(mine, 1, 60 + 6 * (size_t)h[3] - (k == 8), f), fclose(f);
        rbw_new_builder(6300, known, "PLAIN/Music/a.mp3"), rbw_job_file(copy);
        waveform_job_run(rbw_job);
        const int taken = k != 2 && k < 5;
        assert(rbw_stock_runs == 1 && rbw_marked == (taken ? 6300 : 0) && rbw_signalled == rbw_marked);
        if (!taken) {
            assert(rbw_builder[WF_B_PEAKS_KNOWN] == (uchar)known); // as it was: Engine calculates as the official one does
            continue;
        }
        // The peaks the source drew with are the copy's now, whatever its row said, and the builder knows them: at the end it
        // leaves the blocks alone.
        float peaks[3];
        memcpy(peaks, rbw_builder + WF_B_PEAKS, sizeof peaks);
        assert(rbw_builder[WF_B_PEAKS_KNOWN] == 1 && !memcmp(peaks, k == 3 ? (const float[3]){0.7f, 0.4f, 0.2f} : theirs, sizeof peaks));
        for (int i = 0; i < 6300; i++) {
            assert(sc_ws_untouched(rbw_blocks[i]) == (i >= 6300 - 13)); // all ones: a block nobody has done, as at the end of the source's
            if (i >= 6300 - 13) continue;
            const int e = i / step;
            for (int c = 0; c < 6; c++) assert(e == 77 ? rbw_blocks[i][c] >= 0xfffe : rbw_blocks[i][c] == 257 * ((e + 40 * c) % 200));
        }
        assert(rbw_blocks[6300][0] == 0xffff && rbw_blocks[6300][5] == 0xffff); // none beyond
    }
    // The source draws in another style: its blocks do not fit this builder, rekordbox's picture beside them does.
    {
        static unsigned char mine[60 + 6 * 300], theirs_rbx[64 + 3 * 9000];
        const int32_t h[6] = {140, 300, 1, 300, 0, 0};
        memcpy(mine, "EXWAVE1", 8), memcpy(mine + 8, h, sizeof h);
        f = fopen(beside, "wb"), fwrite(mine, 1, sizeof mine, f), fclose(f);
        const size_t size = rbw_wave_reply(theirs_rbx, 9000, 0);
        char more[sizeof beside];
        snprintf(more, sizeof more, "%s" SC_RBW_COPY_MORE SC_RBW_COPY, copy);
        f = fopen(more, "wb"), fwrite(theirs_rbx, 1, size, f), fclose(f);
        rbw_new_builder(6300, 0, "PLAIN/Music/a.mp3"), rbw_job_file(copy);
        waveform_job_run(rbw_job);
        assert(rbw_marked == 6300 && rbw_stock_runs == 1 && abs((int)rbw_blocks[100][1] - (int)(128 / 255.f * 0.3f * 65535)) < 140);
        unlink(more);
    }
    unlink(beside);
    wf_run_orig = wsh_run;
    // Only the last few songs stay, the newest of them.
    for (int i = 0; i < 3 * SC_WS_FILES; i++) {
        char each[64];
        snprintf(each, sizeof each, "/nowhere/%d.mp3", i);
        rbw_new_builder(100, 1, "PLAIN/Music/a.mp3"), rbw_job_file(each);
        waveform_job_run(rbw_job);
        nanosleep(&(struct timespec){0, 12000000}, NULL); // the disk's clock has steps
        assert(wsh_count(".wave") <= SC_WS_FILES && wsh_read(each, b, sizeof b));
    }
    assert(wsh_count(".wave") == SC_WS_FILES && !wsh_read(song, b, sizeof b) && !wsh_read("/nowhere/3.mp3", b, sizeof b));
    // An hour's mix is no larger than a file may be: several blocks to an entry, their mean.
    static uint16_t many[6 * 200000];
    for (int i = 0; i < 200000; i++) many[6 * i] = i % 2 ? 257 * 200 : 0, many[6 * i + 5] = 257;
    const struct sc_ws_wave mix = {many, 420, 200000, {1, 1, 1}};
    assert(sc_ws_end("/nowhere/mix.wav", "", &mix) && wsh_read("/nowhere/mix.wav", b, sizeof b) == 60 + 16 + 6 * 100000);
    memcpy(head, b + 8, sizeof head);
    assert(head[1] == 200000 && head[2] == 2 && head[3] == 100000 && b[76] == 100 && !b[77] && b[81] == 1 && b[76 + 6 * 99999] == 100);
    // Long songs take the room of several short ones: the newest stays, whatever its size.
    const struct sc_ws_wave large = {many, 420, 160000, {1, 1, 1}};
    for (int i = 0; i < 6; i++) {
        char each[64];
        snprintf(each, sizeof each, "/nowhere/long %d.wav", i);
        assert(sc_ws_end(each, "", &large) && wsh_read(each, b, sizeof b));
        nanosleep(&(struct timespec){0, 12000000}, NULL);
    }
    assert(wsh_count(".wave") == (int)(SC_WS_BYTES / (60 + 6 * 160000)));
    // No room or no directory: the song plays on, nothing else happens.
    sc_ws_dir = "/nowhere/at/all";
    rbw_new_builder(6300, 1, "PLAIN/Music/a.mp3"), rbw_job_file(song);
    waveform_job_run(rbw_job);
    assert(rbw_stock_runs == 1);
    sc_ws_dir = SC_WS_DIR;
    wf_run_orig = rbw_stock_run;
    puts("The finished large waveform is there for the linked players, whole or not at all: PASS");
}

static void test_rekordbox_wave(void) {
    test_rekordbox_wave_blocks();
    test_rekordbox_wave_job();
    test_rekordbox_wave_elsewhere();
    test_waveform_keeps_its_loudest_hit();
    test_wave_share();
    puts("Engine's large waveform is whole at once from rekordbox's, or Engine's own as before: PASS");
}

#endif
