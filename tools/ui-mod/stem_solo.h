/* Stems on the EQ knobs, "only this part" past 12 o'clock (#541, stems_eq_past=only in settings.conf): the rule on a deck's four levels.
 *
 * Engine plays a part louder when its knob is turned past 12. Here the part stays at its own level, and the parts whose knob is not past 12 fade
 * out the further that knob is turned: the way a knob takes its own part out below 12 (scTransformStemKnob), mirrored. Halfway they are 7 dB down,
 * at the end they are silent. With two knobs past 12 the rest goes by the one that is turned further. Its part plays whole, the second one's by how far its
 * knob is behind (#551): a little past 12 it is a little louder than the rest, halfway 7 dB down, beside the first it is whole. Below 12 nothing changes.
 *
 * No libm, no memory, no state: the hook runs it on a deck's render thread (stem_solo_amounts in engine_ui_hook.c). */
#ifndef ENGINEX_STEM_SOLO_H
#define ENGINEX_STEM_SOLO_H

enum { SC_SOLO_PARTS = 4, SC_SOLO_STEPS = 16 };
#define SC_SOLO_TOP 10.0f // dB: a part's level with its knob at the far right, Engine's own

/* What is left of the other parts, by how far past 12 the knob is: 0.01 + 0.99 * (1 - x)^1.163, and nothing at the end. */
static float sc_solo_rest(float db) {
    static const float rest[SC_SOLO_STEPS + 1] = {1.0f, 0.928413f, 0.857599f, 0.787606f, 0.718486f, 0.650300f, 0.583117f, 0.517023f, 0.452117f,
                                                  0.388523f, 0.326398f, 0.265944f, 0.207442f, 0.151298f, 0.098174f, 0.049377f, 0.0f};
    if (!(db > 0.0f)) return 1.0f;
    const float at = db * ((float)SC_SOLO_STEPS / SC_SOLO_TOP);
    if (at >= (float)SC_SOLO_STEPS) return 0.0f;
    const int i = (int)at;
    return rest[i] + (rest[i + 1] - rest[i]) * (at - (float)i);
}

/* db: the four levels as their knobs have them. stay: the parts (bits) a pad brought back while they were silent. left: what to play each part's
 * own level with; the part whose knob is furthest past 12 plays at 0 dB. Returns the parts whose knob is past 12; 0 leaves every part as it is. */
static unsigned sc_solo_rule(const float db[SC_SOLO_PARTS], unsigned stay, float left[SC_SOLO_PARTS]) {
    unsigned past = 0;
    float most = 0.0f;
    for (unsigned k = 0; k < SC_SOLO_PARTS; k++)
        if (db[k] > 0.0f) {
            past |= 1u << k;
            if (db[k] > most) most = db[k];
        }
    for (unsigned k = 0; k < SC_SOLO_PARTS; k++) left[k] = stay >> k & 1u ? 1.0f : sc_solo_rest(past >> k & 1u ? most - db[k] : most);
    return past;
}
#endif
