/* Unit tests for tools/enginex-rmxd/enginex_rmxd_core.h.
 * Compile: gcc -std=c11 -O2 -Wall -Wextra -Werror -fsanitize=address,undefined tools/enginex-rmxd/test_enginex_rmxd.c -lm -o /tmp/test_enginex_rmxd
 */
#define _POSIX_C_SOURCE 200809L
#include <assert.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#include "enginex_rmxd_core.h"
#include "mixxx_ui.h"

static struct sc_rmx_shm shm;
static struct rmx_ctrl ctx;

static void write_le16(uint8_t *p, uint16_t v) {
    p[0] = (uint8_t)(v & 0xffu);
    p[1] = (uint8_t)((v >> 8) & 0xffu);
}

static void write_le32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v & 0xffu);
    p[1] = (uint8_t)((v >> 8) & 0xffu);
    p[2] = (uint8_t)((v >> 16) & 0xffu);
    p[3] = (uint8_t)((v >> 24) & 0xffu);
}

static void make_test_wav16(const char *path, uint32_t rate, uint32_t frames) {
    FILE *f = fopen(path, "wb");
    assert(f != NULL);
    uint8_t hdr[44];
    memset(hdr, 0, sizeof hdr);
    memcpy(hdr + 0, "RIFF", 4);
    write_le32(hdr + 4, 36u + frames * 4u);
    memcpy(hdr + 8, "WAVEfmt ", 8);
    write_le32(hdr + 16, 16u);
    write_le16(hdr + 20, 1u);
    write_le16(hdr + 22, 2u);
    write_le32(hdr + 24, rate);
    write_le32(hdr + 28, rate * 4u);
    write_le16(hdr + 32, 4u);
    write_le16(hdr + 34, 16u);
    memcpy(hdr + 36, "data", 4);
    write_le32(hdr + 40, frames * 4u);
    assert(fwrite(hdr, 1, 44, f) == 44);
    for (uint32_t i = 0; i < frames; i++) {
        int16_t s = (int16_t)(16384.0f * sinf((float)i * 0.1f));
        uint8_t fr[4];
        write_le16(fr, (uint16_t)s);
        write_le16(fr + 2, (uint16_t)(-s));
        assert(fwrite(fr, 1, 4, f) == 4);
    }
    fclose(f);
}

static void test_knobs_mk1_and_mk2(void) {
    rmx_ctrl_init(&ctx, &shm, "/tmp/test_rmx_conf.json", "/tmp/nonexistent_rmx_banks");
    assert(shm.scene_type == SC_RMX_SCENE_FILTER);
    assert(shm.enabled == 0u); /* safe subset is opt-in and has no Engine DSP consumer */

    /* Mixxx Auto preset (0): P1 Ch1 uses CC 0..7, P2-4 Ch2-4 use CC 1..8, MK2 uses CC 70..77 */
    rmx_process_midi_msg_ch(&ctx, 0, 2, 0, 100, 100);
    assert(fabsf(shm.scene_knob - (100.0f / 127.0f)) < 1e-3f);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 1, 64, 102);
    assert(fabsf(shm.subparam_time - (64.0f / 127.0f)) < 1e-3f);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 3, 127, 104); /* K4 -> Jet Flanger (6) */
    assert(shm.scene_type == SC_RMX_SCENE_FLANGER);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 4, 65, 106); /* Isolate Low deadband +-2 */
    assert(fabsf(shm.band_knob[0] - 0.5f) < 1e-4f);
    rmx_process_midi_msg_ch(&ctx, 1, 2, 1, 0, 108);   /* Ch2 P2 CC 1 = K1 */
    assert(fabsf(shm.scene_knob - 0.0f) < 1e-4f);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 77, 127, 110); /* MK2 CC 77 = K8 (X-Pad Vol) */
    assert(fabsf(shm.sampler_level - 1.0f) < 1e-4f);

    /* Preset 2 (7 Knobs K2..K8 = CC 1..7) */
    ctx.knob_preset = 2u;
    rmx_process_midi_msg_ch(&ctx, 0, 2, 1, 90, 112); /* CC 1 -> Scene Dial */
    assert(fabsf(shm.scene_knob - (90.0f / 127.0f)) < 1e-3f);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 4, 0, 114);  /* CC 4 -> Isolate Low kill */
    assert(fabsf(shm.band_knob[0] - 0.0f) < 1e-4f);
    rmx_process_midi_msg_ch(&ctx, 0, 2, 7, 100, 116); /* CC 7 -> X-Pad Vol */
    assert(fabsf(shm.sampler_level - (100.0f / 127.0f)) < 1e-3f);
}

static void test_pads_and_selector_cc(void) {
    rmx_ctrl_init(&ctx, &shm, "/tmp/test_rmx_conf.json", "/tmp/nonexistent_rmx_banks");

    /* Top Pads 5..8 (Notes 40..43) select sample + hit, without overriding bottom roll */
    uint32_t before = shm.trig_seq[1];
    rmx_process_midi_msg_ch(&ctx, 0, 0, 41, 127, 200); /* Note 41 = Snare */
    assert(shm.xpad_instrument == 1u);
    assert(shm.trig_seq[1] == before + 1u);
    assert(fabsf(shm.trig_vel[1] - 1.0f) < 1e-4f);
    assert(shm.xpad_roll_div == 0u);
    rmx_process_midi_msg_ch(&ctx, 0, 1, 41, 0, 220);

    /* Bottom Pads 1..4 (Notes 36..39): press toggles ON/OFF, NoteOff ignored, switching pad changes speed */
    rmx_process_midi_msg_ch(&ctx, 0, 0, 38, 127, 600); /* Pad 3 -> 1/8 (div=4) ON */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_8);
    rmx_process_midi_msg_ch(&ctx, 0, 1, 38, 0, 620);   /* release stays latched ON */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_8);
    rmx_process_midi_msg_ch(&ctx, 0, 0, 38, 127, 610); /* <25ms bounce ignored */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_8);
    rmx_process_midi_msg_ch(&ctx, 0, 0, 39, 127, 660); /* Next pad -> 1/16 switches speed */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_16);
    rmx_process_midi_msg_ch(&ctx, 0, 0, 36, 127, 700); /* Prev pad -> 1/2 switches speed */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_2);
    /* Pressing Top Pad mid-roll switches instrument while keeping roll speed active */
    rmx_process_midi_msg_ch(&ctx, 0, 0, 43, 127, 730); /* Note 43 = Hi-Hat */
    assert(shm.xpad_instrument == 3u);
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_2);
    /* Pressing active bottom pad again turns roll OFF */
    rmx_process_midi_msg_ch(&ctx, 0, 0, 36, 127, 760);
    assert(shm.xpad_roll_div == SC_RMX_ROLL_OFF);

    /* Program 2 (Ch2) lpd8Notes: Note 38 = Snare (pad 5) */
    rmx_process_midi_msg_ch(&ctx, 1, 0, 38, 64, 780);
    assert(shm.xpad_instrument == 1u);
    rmx_process_midi_msg_ch(&ctx, 1, 1, 38, 0, 790);

    /* PROG CHANGE mode (0xC0): Bottom pads also toggle latch */
    rmx_process_midi_msg_ch(&ctx, 0, 3, 3, 127, 810); /* PROG 4 -> 1/16 latch */
    assert(shm.xpad_roll_div == SC_RMX_ROLL_1_16);
    rmx_on_usb_disconnect(&ctx);
    assert(shm.xpad_roll_div == SC_RMX_ROLL_OFF);
    assert(shm.connected == 0u);

    /* CC selector pad 7 cycles Scene FX forward (0 -> 1 Dub Echo) */
    uint32_t st0 = shm.scene_type;
    rmx_process_midi_msg(&ctx, 2, 18, 127, 900);
    rmx_process_midi_msg(&ctx, 2, 18, 0, 920);
    assert(shm.scene_type == (st0 + 1u) % SC_RMX_SCENE_COUNT);

    /* CC selector pad 5 cycles bank */
    rmx_process_midi_msg(&ctx, 2, 16, 127, 1000);
    rmx_process_midi_msg(&ctx, 2, 16, 0, 1020);
    assert(ctx.active_bank == 1);
}

static void test_learn_config_wav_and_clock(void) {
    const char *conf = "/tmp/test_rmx_learn.json";
    unlink(conf);
    rmx_ctrl_init(&ctx, &shm, conf, "/tmp/nonexistent_rmx_banks");

    /* MIDI Learn K4 <- CC 99 */
    ctx.learn_kind = RMX_LEARN_KNOB;
    ctx.learn_idx = 3;
    ctx.learn_expires_ms = 5000;
    rmx_process_midi_msg(&ctx, 2, 99, 100, 1000);
    assert(ctx.learn_kind == RMX_LEARN_NONE);
    assert(ctx.knob_cc[3] == 99);
    rmx_process_midi_msg(&ctx, 2, 99, 127, 1100);
    assert(shm.scene_type == SC_RMX_SCENE_FLANGER);

    shm.source_xpad = 1u;
    assert(rmx_config_save(&ctx) == 0);

    struct sc_rmx_shm shm2;
    struct rmx_ctrl ctx2;
    rmx_ctrl_init(&ctx2, &shm2, conf, "/tmp/nonexistent_rmx_banks");
    assert(rmx_config_load(&ctx2) == 0);
    assert(ctx2.knob_cc[3] == 99);
    assert(shm2.scene_type == SC_RMX_SCENE_FLANGER);
    assert(shm2.source_xpad == 1u);
    unlink(conf);

    const char *wav = "/tmp/test_rmx_kick.wav";
    make_test_wav16(wav, 44100u, 512u);
    float out_l[1024], out_r[1024];
    uint32_t out_n = 0, out_r_rate = 0;
    assert(rmx_load_wav_file(wav, out_l, out_r, 1024u, &out_n, &out_r_rate) == 0);
    assert(out_n == 512u && out_r_rate == 44100u);
    assert(fabsf(out_l[10] + out_r[10]) < 1e-4f);
    unlink(wav);

    const char *cj = "{\"clockApi\":true,\"decks\":["
                     "{\"deck\":1,\"source\":\"local\",\"playing\":false,\"master\":true,\"currentBpm\":130.0,\"beat\":0.0},"
                     "{\"deck\":2,\"source\":\"local\",\"playing\":true,\"master\":false,\"currentBpm\":124.5,\"beat\":7.625}]}";
    float bpm = 0.0f, ph = 0.0f;
    int playing = 0;
    char src[32] = "";
    assert(rmx_parse_clock_json_ex(cj, &bpm, &ph, &playing, src, sizeof src) == 1);
    assert(playing == 1);
    assert(fabsf(bpm - 124.5f) < 1e-4f);
    assert(fabsf(ph - 0.625f) < 1e-4f);
    assert(strcmp(src, "local") == 0);
}

static void test_safe_sample_publication(void) {
    rmx_ctrl_init(&ctx, &shm, "/tmp/test_rmx_safe.json", "/tmp/nonexistent_rmx_banks");
    for (unsigned i = 0; i < SC_RMX_SAMPLE_SLOTS; i++) {
        assert(shm.slots[i].ready == 0u);
        assert(shm.slots[i].frames == 0u);
        assert(strstr(ctx.sample_names[i], "DSP disabled") != NULL);
    }
    unlink("/tmp/test_rmx_safe.json");
}

static void test_json_escaping_and_wav_guards(void) {
    rmx_ctrl_init(&ctx, &shm, "/tmp/test_rmx_esc.json", "/tmp/nonexistent_rmx_banks");
    snprintf(ctx.device_name, sizeof(ctx.device_name), "Akai \"LPD8\"\\MK2");
    snprintf(ctx.last_event, sizeof(ctx.last_event), "Bad\nQuote\"");
    char jbuf[4096];
    size_t jlen = rmx_format_state_json(&ctx, jbuf, sizeof(jbuf));
    assert(jlen > 20u && jlen < sizeof(jbuf));
    assert(strstr(jbuf, "\"deviceName\":\"Akai \\\"LPD8\\\"\\\\MK2\"") != NULL);
    assert(strstr(jbuf, "\"lastEvent\":\"BadQuote\\\"\"") != NULL);

    /* Corrupt RIFF chunk claiming 0xFFFFFFFF bytes must be rejected immediately */
    const char *bad_wav = "/tmp/test_rmx_corrupt.wav";
    FILE *bf = fopen(bad_wav, "wb");
    assert(bf != NULL);
    uint8_t bad_hdr[20] = {
        'R','I','F','F', 44,0,0,0, 'W','A','V','E',
        'J','U','N','K', 0xff,0xff,0xff,0xff
    };
    assert(fwrite(bad_hdr, 1, sizeof(bad_hdr), bf) == sizeof(bad_hdr));
    fclose(bf);
    float out_l[16], out_r[16];
    uint32_t out_n = 0, out_r_rate = 0;
    assert(rmx_load_wav_file(bad_wav, out_l, out_r, 16u, &out_n, &out_r_rate) == -1);
    unlink(bad_wav);
}

int main(void) {
    assert(strstr(MIXXX_UI_HTML, "<dialog id='settingsDlg' closedby='any'") != NULL);
    assert(strstr(MIXXX_UI_HTML, "ENGINEX PIONEER FX") != NULL);
    test_knobs_mk1_and_mk2();
    test_pads_and_selector_cc();
    test_learn_config_wav_and_clock();
    test_safe_sample_publication();
    test_json_escaping_and_wav_guards();
    printf("test_enginex_rmxd: ALL TESTS PASSED\n");
    return 0;
}
