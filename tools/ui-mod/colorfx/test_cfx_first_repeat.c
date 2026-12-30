/* An effect that repeats what it hears begins without a click. The DJ switches it on in the middle of a song, so its recording begins in the middle of a
 * wave. At full level from the first sample on, that edge was a step in what comes back: on a pure tone of 420 Hz the first repeat of Dub Echo began with a
 * click 7.7 dB under the song's peak, and every further repeat had it again. Every style that repeats, both sides of the knob, the rates of all models. */
#include "cfx_test.h"

#define SECONDS 1.6

/* The bend of a wave at one sample: what a click has and a tone of 420 Hz has not. */
static double bend(const float *x, unsigned from, unsigned to, unsigned *at) {
    double most = 0;
    for (unsigned i = from < 2 ? 2 : from; i < to; ++i) {
        const double b = fabs((double)x[i] - 2.0 * x[i - 1] + x[i - 2]);
        if (b > most) { most = b; *at = i; }
    }
    return most;
}

int main(void) {
    static const struct { int effect; const char *name; } styles[] = {
        {CFX_ECHO, "echo"}, {CFX_DUB_ECHO, "dub_echo"}, {CFX_LOW_CUT_ECHO, "low_cut_echo"}, {CFX_REVERB, "reverb"}, {CFX_SPACE, "space"}};
    static const unsigned rates[] = {44100, 48000, 96000};
    for (unsigned r = 0; r < 3; ++r) {
        const unsigned rate = rates[r], n = (unsigned)(SECONDS * rate);
        const double w = 6.283185307179586 * 420.0 / rate, amp = 0.35;
        for (unsigned i = 0; i < n; ++i) /* the first sample is the top of the wave */
            cfx_t_in[0][i] = cfx_t_in[1][i] = (float)(amp * cos(w * i));
        const double tone = amp * w * w; /* the bend of the tone itself */
        for (unsigned s = 0; s < sizeof styles / sizeof *styles; ++s)
            for (int side = 0; side < 2; ++side) {
                struct cfx_processor *p = cfx_t_make(styles[s].effect, 0, rate, 2);
                cfx_set_parameter(p, CFX_P_COLOR, (float)side);
                const float *in[] = {cfx_t_in[0], cfx_t_in[1]};
                float *out[] = {cfx_t_out[0][0], cfx_t_out[0][1]};
                cfx_t_render(p, in, out, n, 225, NULL, 0, 0, 0);
                unsigned at = 0;
                const double worst = bend(out[0], rate / 200, n, &at); /* from 5 ms on: the hook fades the effect itself in */
                CFX_T_CHECK(worst < 8.0 * tone + 0.004, "%s, %s side, %u Hz: a click of %.4f at %.3f s (the tone's own bend: %.4f)", styles[s].name,
                            side ? "right" : "left", rate, worst, (double)at / rate, tone);
                double back = 0; /* and it does come back: the effect is there */
                for (unsigned i = rate / 2; i < n; ++i) back += fabs((double)out[0][i] - in[0][i]);
                back /= n - rate / 2;
                /* Low Cut Echo's right side takes away what lies under 2.4 kHz, and with it nearly all of this tone. */
                const double least = styles[s].effect == CFX_LOW_CUT_ECHO && side ? 0.001 : 0.004;
                CFX_T_CHECK(back > least, "%s, %s side, %u Hz: nothing is heard of it (%.4f)", styles[s].name, side ? "right" : "left", rate, back);
                printf("%-13s %-5s %6u Hz: bend %.4f at %.3f s, the tone's own %.4f, the effect %.4f\n", styles[s].name, side ? "right" : "left", rate, worst,
                       (double)at / rate, tone, back);
            }
    }
    return cfx_t_done("test_cfx_first_repeat");
}
