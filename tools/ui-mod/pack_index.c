// The hook's own reading of a pack directory, without Engine (pack-tree-sandbox.sh, test_pack_delta.py):
//   pack_index <pack directory>                 make its index (.pack.bin)
//   pack_index loose|index <pack directory> -   for every path on stdin: path, size and content stamp of what the hook gives Engine
// Build: gcc -O2 -w pack_index.c -ldl -lpthread -lm
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#include "engine_ui_hook.c"
int main(int argc, char **argv) {
    if (argc == 2) return !pack_bin_build_dir(argv[1]);
    if (argc != 4) return 2;
    int index = !strcmp(argv[1], "index");
    struct pack_delta delta = {0};
    if (index ? !pack_bin_build_dir(argv[2]) || !pack_bin_try_load(argv[2]) : !pack_delta_open(&delta, argv[2])) return 1;
    char path[512];
    while (fgets(path, sizeof path, stdin)) {
        path[strcspn(path, "\n")] = 0;
        uint64_t stamp = 0;
        const uchar *blob = NULL;
        if (index) {
            const struct pack_bin_entry *e = pack_bin_find(&g_pack_bin, path);
            if (e) { blob = g_pack_bin.map + e->data_off; stamp = content_stamp(blob + 4, be32(blob)); }
        } else {
            blob = pack_load(argv[2], &delta, path, 0, &stamp);
        }
        if (!blob) printf("%s missing\n", path);
        else printf("%s %u %llu\n", path, be32(blob), (unsigned long long)stamp);
    }
    return 0;
}
