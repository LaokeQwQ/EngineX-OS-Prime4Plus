/* Included by test_stem_fx_hook.c. A pad can be pressed while Engine is
 * still playing the interpolated correction from the last source read. */
static enum { HANDOFF_PLAY, HANDOFF_UP, HANDOFF_TIMEOUT, HANDOFF_MUTE } handoff_case;

static void s_roll_single_handoff(unsigned d, struct song *s)
{
    play(d, s, 64 * SFX_SINGLE, READ);
    const uint32_t old = ++roll_serial;
    roll_cmd(d, DRUMS, old, 8, UINT32_MAX);
    play(d, s, 128 * SFX_SINGLE + 4, READ);
    const uint32_t hit = s->n, next = ++roll_serial;
    const uint32_t grid = (uint32_t)((int64_t)at_now[d] - track_at + 311);
    roll_cmd(d, DRUMS, next, 16, grid);
    single = 0.5;
    /* More than a release fade, but only 52 source frames. No render yet. */
    play(d, s, 104, 13);
    if (hooked) {
        const struct sfx_roll *bank = sfx_decks[d].roll;
        const struct sc_roll_voice *v = &bank->voice[1];
        CHECK(v->serial == old && v->scheduled == next && v->wet == SC_ROLL_FADE &&
              (bank->ready & 2u) && !bank->output[1].fade, "cached Roll faded before its grid");
        /* Two complete 1/8 repeats have passed. This region is far from
         * the seam. Compare every cached stereo sample, not only state. */
        float error = 0.0f;
        for (uint32_t i = hit; i < s->n; ++i) {
            const int64_t at = s->pos[i] - track_at, first = at - 2 * (BEAT / 8);
            const float t = (float)(s->at[i] - (double)s->pos[i]);
            for (unsigned c = 0; c < 2; ++c) {
                const float a = part(DRUMS, c, first) - part(DRUMS, c, at);
                const float b = part(DRUMS, c, first + 1) - part(DRUMS, c, at + 1);
                const float diff = s->x[2 * i + c] - stock.x[2 * i + c] - (a + (b - a) * t);
                error = isfinite(diff) ? fmaxf(error, fabsf(diff)) : 1.0f;
            }
        }
        CHECK(error < 0.000003f, "cached Roll dip before grid, stereo error %.7f", error);
    }

    const uint32_t release = s->n;
    if (handoff_case != HANDOFF_PLAY) {
        if (handoff_case == HANDOFF_MUTE) PUT(sas[d], build->ls_sas_gain_off[DRUMS], float, 0.0f);
        else roll_cmd(d, DRUMS, handoff_case == HANDOFF_UP ? next : 0, 0, 0);
        single = 1.0 / 64.0;
        play(d, s, 192, 24); /* the same source piece must expire even now */
        if (handoff_case == HANDOFF_MUTE) PUT(sas[d], build->ls_sas_gain_off[DRUMS], float, 1.0f);
        roll_cmd(d, DRUMS, next, 16, grid); /* a stale keep must not revive it */
    }
    single = 1.0;
    play(d, s, BEAT / 8, READ);
    if (hooked) {
        const struct sc_roll_voice *v = &sfx_decks[d].roll->voice[1];
        if (handoff_case == HANDOFF_PLAY) {
            CHECK(v->serial == next && !v->scheduled && v->repeat == grid && v->div == 16 &&
                  v->wet == SC_ROLL_FADE, "cached Roll missed the scheduled change");
        } else CHECK(same(release + SC_ROLL_FADE, s->n), "cached handoff survived cancellation %d", handoff_case);
    }
    roll_cmd(d, DRUMS, next, 0, 0);
    play(d, s, READ, READ);
}

static void test_roll_single_handoff(void)
{
    stem_roll_settings(SC_ROLL_FIXED);
    single = 1.0;
    for (handoff_case = HANDOFF_PLAY; handoff_case <= HANDOFF_MUTE; ++handoff_case) {
        sfx_decks[1].single = 0;
        both(s_roll_single_handoff);
        CHECK(same(heard.n - 128, heard.n), "cached Roll did not release after handoff");
    }
    single = 0;
    stem_roll_settings(0);
}
