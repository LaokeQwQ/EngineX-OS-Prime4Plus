/* #454: verify the signal, independently of effect registration and settings. */
#include "cfx_test.h"

static double echo_return(unsigned rate, double hz) {
    struct cfx_processor *p = cfx_t_make(CFX_LOW_CUT_ECHO, 0, rate, 2);
    cfx_set_parameter(p, CFX_P_PARAM, 0);
    cfx_set_parameter(p, CFX_P_COLOR, 1);
    unsigned n = rate / 5;
    for (unsigned i = 0; i < n; ++i) {
        cfx_t_in[0][i] = i < rate / 20 ? (float)(0.25 * sin(6.283185307179586 * hz * i / rate)) : 0;
        cfx_t_in[1][i] = 0;
    }
    const float *in[] = {cfx_t_in[0], cfx_t_in[1]};
    float *out[] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    cfx_t_render(p, in, out, n, 225, NULL, 0, 0, 0);
    CFX_T_CHECK(cfx_t_maxabs(out[1], n) == 0, "echo crossed channels at %u Hz", rate);
    CFX_T_CHECK(!memcmp(in[0], out[0], (rate * 74 / 1000) * sizeof(float)), "early repeat at %u Hz", rate);
    double energy = 0;
    for (unsigned i = rate * 85 / 1000; i < rate * 120 / 1000; ++i)
        energy += out[0][i] * out[0][i];
    return energy;
}

static void saw_sweep(unsigned rate) {
    float *out[] = {cfx_t_out[0][0], cfx_t_out[0][1]};
    const float *in[] = {cfx_t_in[0], cfx_t_in[1]};
    const unsigned n = rate / 2;
    memset(cfx_t_in[0], 0, n * sizeof(float));
    memset(cfx_t_in[1], 0, n * sizeof(float));
    for (int side = 0; side < 2; ++side) {
        struct cfx_processor *p = cfx_t_make(CFX_MOBIUS_SAW, 0, rate, 2);
        cfx_set_parameter(p, CFX_P_COLOR, (float)side);
        cfx_t_render(p, in, out, n, 64, NULL, 0, 0, 0);
        CFX_T_CHECK(cfx_t_maxabs(out[0], n) > 0.05f, "missing synth at %u Hz", rate);
        /* The central voice starts at 220 Hz. Check its movement via the
         * fundamental at 250 ms, before rising and falling octave bands overlap. */
        double power[2] = {0};
        for (int k = 0; k < 2; ++k) {
            double re = 0, im = 0;
            for (unsigned i = rate * 20 / 100; i < rate * 30 / 100; ++i) {
                double a = 6.283185307179586 * (k ? 276 : 176) * i / rate;
                re += out[0][i] * cos(a);
                im += out[0][i] * sin(a);
            }
            power[k] = re * re + im * im;
        }
        CFX_T_CHECK(power[side] > 4 * power[1-side], "wrong sweep direction, side %d at %u Hz", side, rate);
        cfx_set_parameter(p, CFX_P_COLOR, 0.5f);
        cfx_t_render(p, in, out, n, 225, NULL, 0, 0, 0);
        CFX_T_CHECK(cfx_t_maxabs(out[0] + n - 512, 512) == 0, "saw not silent at centre, %u Hz", rate);
    }
}

int main(void) {
    struct cfx_t_opts o = cfx_t_opts_default();
    o.neutral_centre = 1;
    o.mono_matches_left = 1;
    o.latency_max = 0;
    cfx_t_conformance(CFX_LOW_CUT_ECHO, &o);
    o.generates = 1;
    cfx_t_conformance(CFX_MOBIUS_SAW, &o);
    const unsigned rates[] = {22050, 44100, 48000, 88200, 96000};
    for (unsigned i = 0; i < 5; ++i) {
        double bass = echo_return(rates[i], 80), treble = echo_return(rates[i], 4000);
        CFX_T_CHECK(treble > 0.01 && treble > bass * 100, "missing low cut at %u Hz", rates[i]);
        saw_sweep(rates[i]);
    }
    return cfx_t_done("test_cfx_454");
}
