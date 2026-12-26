/* #576: packets of a Stems file that a computer made for a drive, through the hook's av_aes_crypt; FFmpeg's own is a stand-in that notes its calls.
 *   gcc -std=gnu11 -O2 -Wall -Wextra tools/ui-mod/test_stems_plain.c -ldl -lpthread -lm -o /tmp/t && /tmp/t */
#define ENGINE_UI_HOOK_TEST
int hook_test_engine;
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <dlfcn.h>
#include <stdint.h>
#include <string.h>
static struct { int calls, blocks, decrypt; void *aes; uint8_t *dst, *iv; const uint8_t *src; } ffmpeg;
static void ffmpegs_crypt(void *aes, uint8_t *dst, const uint8_t *src, int blocks, uint8_t *iv, int decrypt) {
    ffmpeg.calls++; ffmpeg.aes = aes; ffmpeg.dst = dst; ffmpeg.src = src; ffmpeg.blocks = blocks; ffmpeg.iv = iv; ffmpeg.decrypt = decrypt;
}
static void *test_dlsym(void *lib, const char *name) { return strcmp(name, "av_aes_crypt") ? dlsym(lib, name) : (void *)ffmpegs_crypt; }
#define dlsym test_dlsym
#include "engine_ui_hook.c"
#undef dlsym

static int failed;
#define CHECK(ok, what) do { int good_ = (ok); printf("%s: %s\n", good_ ? "ok" : "FAIL", what); failed += !good_; } while (0)

/* a packet of n bytes as drive_stems.py writes it; its size in blocks */
static int packed(uint8_t *out, const uint8_t *aac, int n) {
    const int all = (16 + n + 15) / 16 * 16;
    memset(out, 0, (size_t)all);
    memcpy(out, "EngineX plain 1", 16);
    memcpy(out + 16, aac, (size_t)n);
    return all / 16;
}

int main(void) {
    static uint8_t aac[4096], file[4200], was[4200], iv[16];
    for (int i = 0; i < 4096; i++) aac[i] = (uint8_t)(1 + (i * 7 + i / 255) % 255);
    hook_test_engine = 1;
    int whole = 1, padded = 1;
    for (int n = 1; n <= 700; n++) { // every length, in the packet's own memory as Engine does it
        const int blocks = packed(file, aac, n);
        file[blocks * 16] = 0xa5; // the byte behind it is not ours
        av_aes_crypt(&ffmpeg, file, file, blocks, NULL, 1);
        const int pad = file[blocks * 16 - 1], left = blocks * 16 - pad; // what Engine takes off, PKCS#7
        for (int i = 1; i <= pad; i++) padded = padded && file[blocks * 16 - i] == pad;
        padded = padded && pad == 16 && left >= n && left < n + 16 && file[blocks * 16] == 0xa5;
        whole = whole && !memcmp(file, aac, (size_t)n);
        for (int i = n; i < left; i++) whole = whole && !file[i]; // an AAC decoder skips zeros
    }
    CHECK(whole, "a packet of ours arrives as it was made, nothing but zeros behind it");
    CHECK(padded, "Engine takes the padding off as it does with its own, and nothing behind the packet is touched");
    CHECK(!ffmpeg.calls, "the cipher is not called for it");

    const int blocks = packed(file, aac, 500);
    static uint8_t other[4200];
    memcpy(was, file, sizeof was);
    av_aes_crypt(&ffmpeg, other, file, blocks, NULL, 1);
    CHECK(!memcmp(other, aac, 500) && !memcmp(file, was, sizeof was), "into another place: the source stays as it is");

    // everything else is FFmpeg's, with what it was called with, and not a byte is changed
    struct { const char *what; int blocks, decrypt, engine; uint8_t *iv; int change; } theirs[] = {
        {"a packet of Engine's own", 32, 1, 1, NULL, 0},
        {"one byte of the mark is another", 32, 1, 1, NULL, 14},
        {"Engine encrypts what it makes itself", 32, 0, 1, NULL, -1},
        {"another cipher mode (with an IV): a stream, not a Stems file", 32, 1, 1, iv, -1},
        {"a mark alone, without a packet", 1, 1, 1, NULL, -1},
        {"nothing at all", 0, 1, 1, NULL, -1},
        {"another program than Engine", 32, 1, 0, NULL, -1},
    };
    for (size_t i = 0; i < sizeof theirs / sizeof *theirs; i++) {
        packed(file, aac, 500);
        if (theirs[i].change >= 0) file[theirs[i].change] ^= 0x20;
        memcpy(was, file, sizeof was);
        memset(&ffmpeg, 0, sizeof ffmpeg);
        hook_test_engine = theirs[i].engine;
        av_aes_crypt(aac, file, file, theirs[i].blocks, theirs[i].iv, theirs[i].decrypt);
        hook_test_engine = 1;
        CHECK(ffmpeg.calls == 1 && ffmpeg.aes == aac && ffmpeg.dst == file && ffmpeg.src == file && ffmpeg.blocks == theirs[i].blocks && ffmpeg.iv == theirs[i].iv &&
              ffmpeg.decrypt == theirs[i].decrypt && !memcmp(file, was, sizeof was), theirs[i].what);
    }

    CHECK(!stems_name("._7 2710bc48-1761-4edf-b72a-fb0d1b14c835.stems") && stems_name("7 2710bc48-1761-4edf-b72a-fb0d1b14c835.stems"),
          "macOS' second file beside a Stems file is not shown to Engine");
    printf("%s\n", failed ? "FAILED" : "all ok");
    return failed != 0;
}
