/* A single PRIME 4+ recovery screen, only between a confirmed fallback and
 * the stock Engine's first draw. Never run the film, attach a UI hook, start
 * a timer loop, request DRM ownership, or change the panel's mode here.
 *
 * The data file stores twelve stills using the decoder already shipped.
 * Frames 0 and 1 are the only non-blank backgrounds we may draw over (OEM
 * start picture and the built-in 2.20s still); they are never displayed.
 * The three cards per language start with a keyframe. See render_boot_error.py.
 */
#ifndef ENGINEX_BOOT_ERROR_H
#define ENGINEX_BOOT_ERROR_H

static int error_panel_rotation(struct start_fb *f, struct decoder_ctx *dec) {
    int blank = 1;
    for (unsigned y = 0; blank && y < f->h; ++y) {
        const uint8_t *p = f->was + (size_t)y * f->stride;
        for (unsigned x = 0; x < f->w; ++x, p += 4) {
            if (p[0] | p[1] | p[2]) { blank = 0; break; }
        }
    }
    if (blank) {
        const int rot = start_panel_turn();
        return rot >= 0 && (rot % 180 == 0) == (f->w > f->h) ? rot : -1;
    }
    int flushing = 0;
    for (unsigned i = 0; i < 2; ++i) {
        uint32_t t;
        if (!start_decode(dec, &flushing, i, &t) || t != 1000 * i) return -1;
        const struct start_pic ref = start_frame_pic(dec->frame);
        for (int rot = f->w > f->h ? 0 : 90; rot < 360; rot += 180) {
            unsigned lit;
            if (start_turn(f, rot, &ref, NULL, 0) < 0) return -1;
            if (start_differs(f, &lit) <= 4 && lit >= 500) {
                av_frame_unref(dec->frame);
                return rot;
            }
        }
        av_frame_unref(dec->frame);
    }
    return -1;
}

/* Do not paint if another writer has taken over while the slide decoded. */
static int error_panel_unchanged(const struct start_fb *f) {
    uint8_t buf[16384];
    for (size_t off = 0; off < f->size;) {
        size_t n = f->size - off;
        if (n > sizeof buf) n = sizeof buf;
        const ssize_t got = pread(f->fd, buf, n, f->at + (off_t)off);
        if (got <= 0 || memcmp(buf, f->was + off, (size_t)got)) return 0;
        off += (size_t)got;
    }
    return 1;
}

static int run_boot_error(int argc, char **argv) {
    if (argc != 5 && argc != 8) return 2;
    const char *fb = "/dev/fb0";
    const int lang = !strcmp(argv[3], "en") ? 0 : !strcmp(argv[3], "zh-Hans") ? 1 :
                     !strcmp(argv[3], "zh-Hant") ? 2 : !strcmp(argv[3], "es") ? 3 : -1;
    const int reason = !strcmp(argv[4], "E01") ? 0 : !strcmp(argv[4], "E02") ? 1 : !strcmp(argv[4], "E03") ? 2 : -1;
    if (lang < 0 || reason < 0) return 2;
    struct stat st;
    uint32_t w = 0, h = 0;
    if (argc == 8) {
        /* CI uses an existing regular file, never a device with forced geometry. */
        if (strcmp(argv[5], "--raw-file")) return 2;
        fb = argv[6];
        if (!strcmp(argv[7], "1280x800")) { w = START_W; h = START_H; }
        else if (!strcmp(argv[7], "800x1280")) { w = START_H; h = START_W; }
        else return 2;
        if (lstat(fb, &st) || !S_ISREG(st.st_mode) || st.st_size != (off_t)w * h * 4) return 2;
    } else {
        /* Only this short-lived child has a deadline. There is no wait in
         * engine-ui-guard and no dependency from Engine on the renderer. */
        alarm(2);
        if (stat(fb, &st) || !S_ISCHR(st.st_mode)) return 3;
        (void)setpriority(PRIO_PROCESS, 0, 10);
        tune_cpus();
    }
    g_start_t0 = now_ns();
    struct start_fb f;
    if (start_fb_open(&f, fb, w, h, -1, 0) < 0 || (f.stride & 3u)) return 3;
    if (fstat(f.fd, &st) || (w ? !S_ISREG(st.st_mode) : !S_ISCHR(st.st_mode))) return 3;
    if (lstat(argv[2], &st) || !S_ISREG(st.st_mode) || st.st_size <= 0 || st.st_size > (2 << 20)) return 1;
    struct decoder_ctx dec;
    if (decoder_open(&dec, argv[2], 1) < 0 || dec.fmt->nb_streams != 1 ||
        dec.duration_ms != 14000 || dec.fps_num != dec.fps_den) return 1;
    const int rotation = error_panel_rotation(&f, &dec);
    if (rotation < 0 || g_stop) return 3;
    const int first = 2 + lang * 3;
    const int64_t ts = av_rescale_q(first, (AVRational){1, 1}, dec.tb);
    if (av_seek_frame(dec.fmt, dec.vidx, ts, AVSEEK_FLAG_BACKWARD) < 0) return 1;
    avcodec_flush_buffers(dec.dec);
    int flushing = 0;
    for (int frame = first; frame <= first + reason; ++frame) {
        uint32_t t;
        if (!start_decode(&dec, &flushing, frame, &t) || t != (uint32_t)frame * 1000u) return 1;
        if (frame < first + reason) av_frame_unref(dec.frame);
    }
    const struct start_pic page = start_frame_pic(dec.frame);
    if (start_turn(&f, rotation, &page, NULL, 0) < 0) return 1;
    decoder_close(&dec);
    if (g_stop || !error_panel_unchanged(&f) || g_stop) return 3;
    return start_fb_put(&f, f.px, 0, f.size) < 0 ? 1 : 0;
}
#endif
