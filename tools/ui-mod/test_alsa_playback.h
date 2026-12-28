/* The tests include engine_ui_hook.c without its Engine constructor. Model
 * the non-RT playback setup too: only the ALSA backend is fake. In particular
 * snd_pcm_hw_params, not the test or the audio callback, arms the write path. */
#ifndef SC_TEST_ALSA_PLAYBACK_H
#define SC_TEST_ALSA_PLAYBACK_H

struct test_playback_params { unsigned rate, channels; };

static int test_hw_apply(void *pcm, void *params) { return pcm && params ? 0 : -EINVAL; }
static int test_hw_stream(void *pcm) { (void)pcm; return 0; } /* playback */
static const char *test_hw_name(void *pcm) { (void)pcm; return "hw:0"; }
static int test_hw_rate(const void *params, unsigned *rate, int *dir) {
    *rate = ((const struct test_playback_params *)params)->rate;
    *dir = 0;
    return 0;
}
static int test_hw_channels(const void *params, unsigned *channels) {
    *channels = ((const struct test_playback_params *)params)->channels;
    return 0;
}
static int test_hw_format(const void *params, int *format) { (void)params; *format = DVS_ALSA_FMT_S32_LE; return 0; }
static int test_hw_width(int format) { return format == DVS_ALSA_FMT_S32_LE ? 32 : 0; }
static int test_hw_access(const void *params, int *access) { (void)params; *access = 3; return 0; } /* RW interleaved */

static int test_playback_setup(void *pcm, unsigned rate, unsigned channels) {
    struct test_playback_params params = {rate, channels};
    alsa_hw_cache = (void *)test_hw_apply;
    alsa_stream_cache = (void *)test_hw_stream;
    alsa_name_cache = (void *)test_hw_name;
    alsa_hw_rate_cache = (void *)test_hw_rate;
    alsa_hw_ch_cache = (void *)test_hw_channels;
    alsa_hw_fmt_cache = (void *)test_hw_format;
    alsa_fmt_width_cache = (void *)test_hw_width;
    alsa_hw_access_cache = (void *)test_hw_access;
    return snd_pcm_hw_params(pcm, &params);
}
#endif
