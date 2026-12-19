/* Browser worker: resample a local stereo excerpt, then process it in output
 * time. The entire future is resident here; no latency is added to a deck. */
#include "../src-lab/src_lab.h"
#include "../pre-echo-lab/pre_echo.h"
#include "../pre-echo-lab/px_track.h"
#include <stdlib.h>
#include <math.h>

static struct px fx;
static struct srcl src;
static struct px_track track;
static float input[2048], scratch[6144];
static float *left, *right;
static unsigned count, capacity, cursor, output_rate;

float *buffer(void) { return input; }

int begin(unsigned from, unsigned to, unsigned n, int method, unsigned taps, double cutoff, double gain)
{
    if (!px_rate_supported(to) || n == 0 || n > 60 * 96000 || gain > 0 || gain < -24) return -1;
    struct srcl_config cfg = {from, to, method, taps, cutoff, 9, gain, 1};
    if (srcl_init(&src, &cfg)) return -1;
    output_rate = to;
    capacity = (unsigned)(((uint64_t)n * to + from - 1) / from) + to * 2 + 4096;
    left = calloc(capacity, sizeof(float));
    right = calloc(capacity, sizeof(float));
    if (!left || !right) return -1;
    return 0;
}

int feed(unsigned n)
{
    if (n > 1024) return -1;
    size_t used = 0;
    size_t got = srcl_process(&src, input, n, scratch, 3072, &used);
    if (used != n || got > capacity-count) return -1;
    for (size_t i=0; i<got; ++i) {
        left[count] = scratch[i*2];
        right[count++] = scratch[i*2+1];
    }
    return 0;
}

int prepare(int mode, float depth, float bpm, float beats)
{
    unsigned tail = srcl_flush_frames(&src);
    memset(input, 0, sizeof input);
    if (tail && feed(tail)) return -1;
    srcl_free(&src);
    track = (struct px_track){.l=left,.r=right,.len=count,.horizon=capacity};
    struct px_provider provider = px_track_provider(&track);
    if (px_init(&fx, output_rate, &provider)) return -1;
    struct px_params params = {
        .control=mode==0 ? 0 : mode<=2 ? -depth : depth, .bpm=bpm, .beats=beats, .feedback=0.4f,
        .left=mode==1 ? PX_LEFT_PRE_ECHO : mode==2 ? PX_LEFT_REVERSE_REVERB : PX_LEFT_OFF,
        .right=mode==3 ? PX_RIGHT_ECHO : mode==4 ? PX_RIGHT_REVERSE_DELAY : PX_RIGHT_OFF
    };
    px_set_params(&fx,&params);
    return count + (mode>=3 ? 2 * output_rate : 0);
}

int render(unsigned n)
{
    if (n > 1024 || n > capacity-cursor) return -1;
    track.now = cursor;
    px_process(&fx, cursor, left+cursor, right+cursor, scratch, scratch+1024, n);
    for (unsigned i=0;i<n;++i) {
        input[i*2] = scratch[i];
        input[i*2+1] = scratch[i+1024];
    }
    cursor += n;
    return 0;
}
