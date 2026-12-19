// Build natively and for armhf with -Itools/ui-mod -ldl -lpthread -lm.
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#ifndef ENGINE_UI_HOOK_SOURCE
#define ENGINE_UI_HOOK_SOURCE "engine_ui_hook.c"
#endif
#include ENGINE_UI_HOOK_SOURCE
#include <assert.h>

static int stock_fallback;
static int kb_layouts_ok;
static int cache_access(const char *path, int mode) {
    assert(mode == F_OK);
    if (!strcmp(path, UI_ROOT "/safe-mode"))
        return stock_fallback ? 0 : -1;
    if (!strcmp(path, UI_ROOT "/mods-keyboard-overlay/manifest"))
        return kb_layouts_ok ? 0 : -1;
    assert(0 && "unexpected access path");
    return -1;
}

int main(void) {
    const char *key = "QML_DISK_CACHE_PATH";
    const char *stock = "/data/AppDataUser/AIR Music Technology/Engine/.cache/qml";
    void *saved_access = access_cache;
    access_cache = (void *)cache_access;
    hook_test_engine = 0;
    assert(!setenv(key, stock, 1) && !strcmp(getenv(key), stock));
    errno = 0;
    assert(setenv(NULL, stock, 1) == -1 && errno == EINVAL);
    errno = 0;
    assert(setenv("invalid=name", stock, 1) == -1 && errno == EINVAL);
    hook_test_engine = 1;
    assert(!setenv(key, stock, 1) && !strcmp(getenv(key), UI_ROOT "/qml-cache"));
    assert(!setenv(key, "another path", 0) && !strcmp(getenv(key), UI_ROOT "/qml-cache"));
    assert(!setenv("QML_FORCE_DISK_CACHE", "1", 1) && !strcmp(getenv("QML_FORCE_DISK_CACHE"), "1"));
    stock_fallback = 1;
    assert(!setenv(key, stock, 1) && !strcmp(getenv(key), stock));
    stock_fallback = 0;
    hook_test_engine = 0;
    assert(!setenv(key, stock, 1) && !strcmp(getenv(key), stock));
    /* Verify MESA_SHADER_CACHE_DIR redirection honors XDG_CACHE_HOME and safe-mode isolation. */
    {
        const char *mkey = "MESA_SHADER_CACHE_DIR";
        const char *mstock = "/data/AppDataUser/AIR Music Technology/Engine/.cache/mesa";
        char xdg_tmp[] = "/tmp/enginex-xdg-test-XXXXXX";
        assert(mkdtemp(xdg_tmp) != NULL);
        char want_mesa[256];
        snprintf(want_mesa, sizeof want_mesa, "%s/mesa", xdg_tmp);
        char xdg_slash[256];
        snprintf(xdg_slash, sizeof xdg_slash, "%s///", xdg_tmp);

        unsetenv(mkey);
        hook_test_engine = 0;
        assert(!setenv("XDG_CACHE_HOME", xdg_tmp, 1));
        assert(!setenv(mkey, mstock, 1) && !strcmp(getenv(mkey), mstock));

        hook_test_engine = 1;
        assert(!setenv(mkey, mstock, 1) && !strcmp(getenv(mkey), want_mesa));
        struct stat mst;
        assert(stat(want_mesa, &mst) == 0 && S_ISDIR(mst.st_mode));
        assert(!setenv(mkey, "other-mesa", 0) && !strcmp(getenv(mkey), want_mesa));

        /* Trailing slashes in XDG_CACHE_HOME normalize cleanly. */
        assert(!setenv("XDG_CACHE_HOME", xdg_slash, 1));
        assert(!setenv(mkey, mstock, 1) && !strcmp(getenv(mkey), want_mesa));

        /* Unset XDG_CACHE_HOME falls back to /data/enginex/cache/engine/mesa. */
        unsetenv("XDG_CACHE_HOME");
        assert(!setenv(mkey, mstock, 1) && !strcmp(getenv(mkey), "/data/enginex/cache/engine/mesa"));

        /* Safe-mode restores stock MESA_SHADER_CACHE_DIR. */
        assert(!setenv("XDG_CACHE_HOME", xdg_tmp, 1));
        stock_fallback = 1;
        assert(!setenv(mkey, mstock, 1) && !strcmp(getenv(mkey), mstock));
        stock_fallback = 0;
        hook_test_engine = 0;
        unsetenv("XDG_CACHE_HOME");
        unsetenv(mkey);
        assert(rmdir(want_mesa) == 0 && rmdir(xdg_tmp) == 0);
    }
    /* Verify QT_VIRTUALKEYBOARD_LAYOUT_PATH redirects only when a keyboard Mod
     * marker exists and not in safe-mode. */
    {
        const char *kkey = "QT_VIRTUALKEYBOARD_LAYOUT_PATH";
        const char *kstock = "qrc:/QtQuick/VirtualKeyboard/content/layouts/EngineOS/";
        unsetenv(kkey);
        hook_test_engine = 0;
    kb_layouts_ok = 1;
        assert(!setenv(kkey, kstock, 1) && !strcmp(getenv(kkey), kstock));
        hook_test_engine = 1;
        kb_layouts_ok = 0;
        assert(!setenv(kkey, kstock, 1) && !strcmp(getenv(kkey), kstock));
        kb_layouts_ok = 1;
        assert(!setenv(kkey, kstock, 1) && !strcmp(getenv(kkey), UI_ROOT "/keyboard_layouts"));
        assert(!setenv(kkey, "other-layouts", 0) && !strcmp(getenv(kkey), UI_ROOT "/keyboard_layouts"));
        stock_fallback = 1;
        assert(!setenv(kkey, kstock, 1) && !strcmp(getenv(kkey), kstock));
        stock_fallback = 0;
        kb_layouts_ok = 0;
        hook_test_engine = 0;
        unsetenv(kkey);
    }
    access_cache = saved_access;
    puts("QML+Mesa+KeyboardLayout cache: EngineX isolated; stock fallback, other processes and overwrite contract preserved: PASS");

    /* Verify single-read .pack.bin mmap loader: valid load + O(1) dir/file hit,
     * corrupt data-prefix rejection, and stale pack_id rejection (fallback to loose files). */
    {
        char tmpdir[] = "/tmp/enginex-packbin-test-XXXXXX";
        assert(mkdtemp(tmpdir) != NULL);
        char bin_path[256];
        snprintf(bin_path, sizeof bin_path, "%s/.pack.bin", tmpdir);

        const char *p1 = "/Skins/Embedded/main.qml";
        const char *d1 = "Item { id: ok }\n";
        uint32_t p1_len = (uint32_t)strlen(p1);
        uint32_t d1_len = (uint32_t)strlen(d1);
        struct pack_bin_hdr hdr;
        memset(&hdr, 0, sizeof hdr);
        hdr.magic = PACK_BIN_MAGIC;
        hdr.count = 1;
        hdr.strings_off = (uint32_t)(sizeof(struct pack_bin_hdr) + sizeof(struct pack_bin_entry));
        hdr.strings_len = p1_len + 1u;
        hdr.data_off = (uint32_t)((hdr.strings_off + hdr.strings_len + 3u) & ~3u);
        read_pack_id(hdr.pack_id, sizeof hdr.pack_id);

        struct pack_bin_entry ent;
        memset(&ent, 0, sizeof ent);
        ent.path_off = 0;
        ent.path_len = p1_len;
        ent.data_off = hdr.data_off;
        ent.data_len = d1_len;
        ent.stamp = content_stamp((const uchar *)d1, d1_len);

        uchar be_len[4];
        put32(be_len, d1_len);
        uchar zeros[4] = {0, 0, 0, 0};
        size_t pad = hdr.data_off - (hdr.strings_off + hdr.strings_len);

        int fd = open(bin_path, O_WRONLY | O_CREAT | O_TRUNC, 0644);
        assert(fd >= 0);
        assert(write(fd, &hdr, sizeof hdr) == (ssize_t)sizeof hdr);
        assert(write(fd, &ent, sizeof ent) == (ssize_t)sizeof ent);
        assert(write(fd, p1, p1_len + 1u) == (ssize_t)(p1_len + 1u));
        if (pad) assert(write(fd, zeros, pad) == (ssize_t)pad);
        assert(write(fd, be_len, 4) == 4);
        assert(write(fd, d1, d1_len) == (ssize_t)d1_len);
        close(fd);

        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(tmpdir) == 1);
        assert(pack_bin_dir_has(&g_pack_bin, "/Skins") == 1);
        assert(pack_bin_dir_has(&g_pack_bin, "/Skins/Embedded") == 1);
        assert(pack_bin_dir_has(&g_pack_bin, "/Other") == 0);
        const struct pack_bin_entry *found = pack_bin_find(&g_pack_bin, p1);
        assert(found != NULL && found->data_len == d1_len && pack_bin_read_stamp(found) == ent.stamp);
        assert(memcmp(g_pack_bin.map + found->data_off + 4, d1, d1_len) == 0);
        assert(pack_bin_find(&g_pack_bin, "/Skins/Embedded/missing.qml") == NULL);

        /* Corrupt be32 payload length prefix -> must fail closed and fall back to loose files. */
        put32(be_len, d1_len + 77u);
        fd = open(bin_path, O_WRONLY);
        assert(fd >= 0);
        assert(lseek(fd, (off_t)hdr.data_off, SEEK_SET) == (off_t)hdr.data_off);
        assert(write(fd, be_len, 4) == 4);
        close(fd);
        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(tmpdir) == 0);

        /* Restore valid prefix but mismatch pack_id -> must reject stale index. */
        put32(be_len, d1_len);
        snprintf(hdr.pack_id, sizeof hdr.pack_id, "stale-pack-id-mismatch");
        fd = open(bin_path, O_WRONLY);
        assert(fd >= 0);
        assert(write(fd, &hdr, sizeof hdr) == (ssize_t)sizeof hdr);
        assert(lseek(fd, (off_t)hdr.data_off, SEEK_SET) == (off_t)hdr.data_off);
        assert(write(fd, be_len, 4) == 4);
        close(fd);
        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(tmpdir) == 0);

        /* Bad magic -> must reject cleanly. */
        hdr.magic = 0xDEADBEEFu;
        fd = open(bin_path, O_WRONLY);
        assert(fd >= 0);
        assert(write(fd, &hdr, sizeof hdr) == (ssize_t)sizeof hdr);
        close(fd);
        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(tmpdir) == 0);

        /* F4: 32-bit armhf integer wrap when data_len == 0xFFFFFFFCu -> must reject cleanly. */
        hdr.magic = PACK_BIN_MAGIC;
        read_pack_id(hdr.pack_id, sizeof hdr.pack_id);
        ent.data_len = 0xFFFFFFFCu;
        put32(be_len, 0xFFFFFFFCu);
        fd = open(bin_path, O_WRONLY | O_TRUNC);
        assert(fd >= 0);
        assert(write(fd, &hdr, sizeof hdr) == (ssize_t)sizeof hdr);
        assert(write(fd, &ent, sizeof ent) == (ssize_t)sizeof ent);
        assert(write(fd, p1, p1_len + 1u) == (ssize_t)(p1_len + 1u));
        if (pad) assert(write(fd, zeros, pad) == (ssize_t)pad);
        assert(write(fd, be_len, 4) == 4);
        assert(write(fd, d1, d1_len) == (ssize_t)d1_len);
        close(fd);
        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(tmpdir) == 0);

        unlink(bin_path);
        rmdir(tmpdir);
        puts("pack.bin mmap loader: valid load, O(1) lookup, corrupt/stale/wrap fallback: PASS");
    }

    /* F5: Saturated dir hash table insert returns 0 and lookup terminates in bounded probes. */
    {
        uint64_t full_ht[4] = {11u, 22u, 33u, 44u};
        assert(pack_bin_dir_insert(full_ht, 4u, "/a/b/c", 6u) == 0);
        struct pack_bin_view sat_v;
        memset(&sat_v, 0, sizeof sat_v);
        sat_v.dir_ht = full_ht;
        sat_v.dir_cap = 4u;
        assert(pack_bin_dir_has(&sat_v, "/never/present") == 0);
        puts("pack.bin dir hash table: saturation error & bounded probe loop: PASS");
    }

    /* F1/F2/F3/F5/F7: Direct pack-directory walker builder (deep dirs > 256 prefixes,
     * stale .pack.bin.tmp.* reaping, byte-exact match with load_blob/content_stamp,
     * and fail-closed abort on symlink/0-byte entries so partial indexes are never published). */
    {
        char pdir[] = "/tmp/enginex-packbuild-XXXXXX";
        assert(mkdtemp(pdir) != NULL);

        /* Drop stale temp orphan to confirm builder reaps it. */
        char stale_tmp[256];
        snprintf(stale_tmp, sizeof stale_tmp, "%s/.pack.bin.tmp.99999", pdir);
        int sfd = open(stale_tmp, O_WRONLY | O_CREAT | O_TRUNC, 0644);
        assert(sfd >= 0 && write(sfd, "stale", 5) == 5 && close(sfd) == 0);

        /* Create 20 files each nested 16 unique dirs deep => 320 distinct directory prefixes (> 256). */
        char paths[20][320];
        char payloads[20][64];
        for (int f = 0; f < 20; f++) {
            char cur[384], rel[256];
            snprintf(cur, sizeof cur, "%s", pdir);
            rel[0] = 0;
            for (int d = 0; d < 16; d++) {
                char seg[32];
                snprintf(seg, sizeof seg, "/g%02d_d%02d", f, d);
                strncat(cur, seg, sizeof cur - strlen(cur) - 1);
                strncat(rel, seg, sizeof rel - strlen(rel) - 1);
                assert(mkdir(cur, 0755) == 0);
            }
            assert(snprintf(paths[f], sizeof paths[f], "%s/view_%02d.qml", rel, f) < (int)sizeof paths[f]);
            snprintf(payloads[f], sizeof payloads[f], "Item { id: v%02d; property int n: %d }\n", f, f * 17);
            char full[640];
            assert(snprintf(full, sizeof full, "%s%s", pdir, paths[f]) < (int)sizeof full);
            int fd = open(full, O_WRONLY | O_CREAT | O_TRUNC, 0644);
            assert(fd >= 0);
            size_t plen = strlen(payloads[f]);
            assert(write(fd, payloads[f], plen) == (ssize_t)plen);
            assert(close(fd) == 0);
        }

        assert(pack_bin_build_dir(pdir) == 1);
        assert(access(stale_tmp, F_OK) != 0);

        pack_bin_unload(&g_pack_bin);
        assert(pack_bin_try_load(pdir) == 1);
        assert(g_pack_bin.count == 20u);
        assert(g_pack_bin.dir_cap >= 1024u);
        for (int f = 0; f < 20; f++) {
            char dir_chk[256];
            dir_chk[0] = 0;
            for (int d = 0; d < 16; d++) {
                char seg[32];
                snprintf(seg, sizeof seg, "/g%02d_d%02d", f, d);
                strncat(dir_chk, seg, sizeof dir_chk - strlen(dir_chk) - 1);
                assert(pack_bin_dir_has(&g_pack_bin, dir_chk) == 1);
            }
            const struct pack_bin_entry *be = pack_bin_find(&g_pack_bin, paths[f]);
            assert(be != NULL);
            size_t plen = strlen(payloads[f]);
            assert(be->data_len == plen);
            assert(be32(g_pack_bin.map + be->data_off) == plen);
            assert(memcmp(g_pack_bin.map + be->data_off + 4, payloads[f], plen) == 0);
            assert(pack_bin_read_stamp(be) == content_stamp((const uchar *)payloads[f], plen));
        }
        assert(pack_bin_dir_has(&g_pack_bin, "/g99_d00") == 0);
        pack_bin_unload(&g_pack_bin);

        /* Clean up deep tree */
        char bin_rm[256];
        snprintf(bin_rm, sizeof bin_rm, "%s/.pack.bin", pdir);
        assert(unlink(bin_rm) == 0);
        for (int f = 0; f < 20; f++) {
            char full[640];
            assert(snprintf(full, sizeof full, "%s%s", pdir, paths[f]) < (int)sizeof full);
            assert(unlink(full) == 0);
            for (int d = 15; d >= 0; d--) {
                char cur[384];
                snprintf(cur, sizeof cur, "%s", pdir);
                for (int k = 0; k <= d; k++) {
                    char seg[32];
                    snprintf(seg, sizeof seg, "/g%02d_d%02d", f, k);
                    strncat(cur, seg, sizeof cur - strlen(cur) - 1);
                }
                assert(rmdir(cur) == 0);
            }
        }
        assert(rmdir(pdir) == 0);

        /* Incomplete/unindexable pack (symlink or 0-byte file) must abort without publishing .pack.bin. */
        char bad_dir[] = "/tmp/enginex-packbad-XXXXXX";
        assert(mkdtemp(bad_dir) != NULL);
        char good_f[256], zero_f[256], sym_f[256], bad_bin[256];
        snprintf(good_f, sizeof good_f, "%s/ok.qml", bad_dir);
        snprintf(zero_f, sizeof zero_f, "%s/empty.qml", bad_dir);
        snprintf(sym_f, sizeof sym_f, "%s/link.qml", bad_dir);
        snprintf(bad_bin, sizeof bad_bin, "%s/.pack.bin", bad_dir);
        int gfd = open(good_f, O_WRONLY | O_CREAT | O_TRUNC, 0644);
        assert(gfd >= 0 && write(gfd, "Item{}\n", 7) == 7 && close(gfd) == 0);
        int zfd = open(zero_f, O_WRONLY | O_CREAT | O_TRUNC, 0644);
        assert(zfd >= 0 && close(zfd) == 0);
        assert(pack_bin_build_dir(bad_dir) == 0);
        assert(access(bad_bin, F_OK) != 0);
        assert(unlink(zero_f) == 0);
        assert(symlink(good_f, sym_f) == 0);
        assert(pack_bin_build_dir(bad_dir) == 0);
        assert(access(bad_bin, F_OK) != 0);
        assert(unlink(sym_f) == 0 && unlink(good_f) == 0 && rmdir(bad_dir) == 0);

        puts("pack.bin direct builder: deep dirs (>256), stale tmp reap, fail-closed abort: PASS");
    }

    /* Verify packs/shared fallback: serves shared assets across languages (both loose and .pack.bin
     * modes), while language-specific pack entries take precedence over packs/shared. */
    {
        char lang_dir[] = "/tmp/enginex-lang-XXXXXX";
        char shared_dir[] = "/tmp/enginex-shared-XXXXXX";
        assert(mkdtemp(lang_dir) != NULL && mkdtemp(shared_dir) != NULL);
        char lp[256], sp[256], sp2[256];
        snprintf(lp, sizeof lp, "%s/a.qml", lang_dir);
        snprintf(sp, sizeof sp, "%s/a.qml", shared_dir);
        snprintf(sp2, sizeof sp2, "%s/b.png", shared_dir);
        FILE *f1 = fopen(lp, "wb"); assert(f1 && fwrite("LANG_QML", 1, 8, f1) == 8 && !fclose(f1));
        FILE *f2 = fopen(sp, "wb"); assert(f2 && fwrite("SHRD_QML", 1, 8, f2) == 8 && !fclose(f2));
        FILE *f3 = fopen(sp2, "wb"); assert(f3 && fwrite("PNG_BODY!", 1, 9, f3) == 9 && !fclose(f3));

        /* QRC v2 tree: root(0) -> children a.qml(1), b.png(2). */
        static const uchar names[] = {
            0, 5, 0, 0, 0, 0, 0, 'a', 0, '.', 0, 'q', 0, 'm', 0, 'l',
            0, 5, 0, 0, 0, 0, 0, 'b', 0, '.', 0, 'p', 0, 'n', 0, 'g',
        };
        static const uchar data[] = {0, 0, 0, 4, 's', 't', 'o', 'k'};
        for (int use_bin = 0; use_bin <= 1; use_bin++) {
            if (use_bin) {
                assert(pack_bin_build_dir(lang_dir) == 1);
                pack_bin_unload(&g_pack_bin);
                assert(pack_bin_try_load(lang_dir) == 1);
            }
            uchar tree[66] = {0};
            tree[5] = FLAG_DIRECTORY; tree[9] = 2; tree[13] = 1;
            tree[22 + 5] = FLAG_COMPRESSED; tree[22 + 21] = 1;
            tree[44 + 3] = 16; /* name offset for b.png */
            tree[44 + 5] = FLAG_COMPRESSED; tree[44 + 21] = 1;
            struct walk w = {.tree = tree, .names = names, .data = data, .node_size = 22};
            snprintf(w.pack, sizeof w.pack, "%s", lang_dir);
            snprintf(w.shared, sizeof w.shared, "%s", shared_dir);
            apply_pruned(&w, 0, "", 0, 1, 1, 0, use_bin);
            assert(w.replaced == 2);
#if defined(__aarch64__)
            assert(!w.failed);
            const uchar *b1 = (const uchar *)((intptr_t)data + (int32_t)be32(tree + 22 + 10));
            const uchar *b2 = (const uchar *)((intptr_t)data + (int32_t)be32(tree + 44 + 10));
#else
            const uchar *b1 = (const uchar *)((uintptr_t)data + (uintptr_t)be32(tree + 22 + 10));
            const uchar *b2 = (const uchar *)((uintptr_t)data + (uintptr_t)be32(tree + 44 + 10));
#endif
            assert(be32(b1) == 8 && memcmp(b1 + 4, "LANG_QML", 8) == 0);
            assert(be32(b2) == 9 && memcmp(b2 + 4, "PNG_BODY!", 9) == 0);
        }
        pack_bin_unload(&g_pack_bin);
        char lbin[256];
        snprintf(lbin, sizeof lbin, "%s/.pack.bin", lang_dir);
        assert(unlink(lbin) == 0 && unlink(lp) == 0 && unlink(sp) == 0 && unlink(sp2) == 0);
        assert(rmdir(lang_dir) == 0 && rmdir(shared_dir) == 0);
        puts("packs/shared fallback (loose + .pack.bin) and lang precedence: PASS");
    }
    return 0;
}
