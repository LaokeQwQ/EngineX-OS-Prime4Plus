/* Color FX routing: which style a channel's filter knob plays for the Sweep FX button that channel has active.
 *
 * Header-only C11, no allocation, no lock, no I/O: cfx_type_style() runs once per block in
 * hook_cfx_process (Engine's audio thread, #237); the parsers run on the settings worker only.
 *
 * Settings (/data/enginex/ui/settings.conf), all optional:
 *   color_fx_slot=<slot>          Color FX Button: all (default), per_sweep, filter, noise, echo, wash, reverb
 *   pioneer_fx=<style>            Global Color FX Style (off, spiral, pitch_echo, slip_roll, dub_echo, space, filter,
 *                                 jet, crush, echo, noise, pitch, reverb, sweep, gate_comp, auto_tune, low_cut_echo, mobius_saw)
 *   pioneer_fx_<type>=<style>     per Sweep FX button, <type> = filter, noise, echo, wash, reverb; <style> = off or one
 *                                 of the styles above. Absent, unknown text, or the old "global" value: off.
 *
 * Two modes, chosen by color_fx_slot= alone:
 *   per_sweep  each channel plays the pioneer_fx_<type>= style of the Sweep FX button it has active (off: stock);
 *              pioneer_fx= is ignored (kept in the file, it is the style again when another button is chosen).
 *   otherwise  the routing before per_sweep existed, unchanged: pioneer_fx= on the button(s) color_fx_slot= names;
 *              every pioneer_fx_<type>= line is ignored.
 * None (Sweep FX bypassed) is always stock.
 *
 * The per-button styles travel to the audio thread as one 32-bit word, one nibble per CFX_TYPE_* (shift 4 * type),
 * plus one extension bit at position type (2..6, below the first nibble at bit 8). Old styles occupy exactly
 * the same bits. Zero is every button off. */
#ifndef SC_COLOR_FX_ROUTE_H
#define SC_COLOR_FX_ROUTE_H

#include <stddef.h>
#include <string.h>
#include "pioneer_fx.h"

enum {
    CFX_TYPE_UNKNOWN = 0, /* synthetic unit-test control with NULL/empty std::string */
    CFX_TYPE_NONE    = 1, /* "None" (Sweep FX bypassed) */
    CFX_TYPE_FILTER  = 2, /* "Filter" / "Filter Roll" */
    CFX_TYPE_WASH    = 3, /* "Wash" */
    CFX_TYPE_ECHO    = 4, /* "Dub Echo" */
    CFX_TYPE_NOISE   = 5, /* "Noise" */
    CFX_TYPE_REVERB  = 6, /* "Reverb" (PRIME 4 G2 physical Reverb button) */
};
enum {
    CFX_SLOT_ALL       = 0, /* default: any active Sweep FX button (except None/Bypass) plays Color FX Style */
    CFX_SLOT_ECHO      = 1,
    CFX_SLOT_WASH      = 2,
    CFX_SLOT_NOISE     = 3,
    CFX_SLOT_FILTER    = 4,
    CFX_SLOT_REVERB    = 5,
    CFX_SLOT_PER_SWEEP = 6, /* each Sweep FX button plays its own pioneer_fx_<type>= style */
};

static inline int cfx_word_is(const char *s, size_t n, const char *w) {
    size_t k = strlen(w);
    return n == k && !memcmp(s, w, k);
}

static inline int cfx_parse_slot(const char *s) {
    if (!s) return CFX_SLOT_ALL;
    while (*s == ' ' || *s == '\t') ++s;
    size_t n = strcspn(s, " \t\r\n");
    if (cfx_word_is(s, n, "echo")) return CFX_SLOT_ECHO;
    if (cfx_word_is(s, n, "wash")) return CFX_SLOT_WASH;
    if (cfx_word_is(s, n, "noise")) return CFX_SLOT_NOISE;
    if (cfx_word_is(s, n, "filter")) return CFX_SLOT_FILTER;
    if (cfx_word_is(s, n, "reverb")) return CFX_SLOT_REVERB;
    if (cfx_word_is(s, n, "per_sweep")) return CFX_SLOT_PER_SWEEP;
    return CFX_SLOT_ALL;
}

/* SweepFxControl's effect name (Engine's own spelling) -> CFX_TYPE_*. */
static inline int cfx_type_from_name(const char *p, size_t n) {
    if (!p || n == 0 || n > 32) return CFX_TYPE_UNKNOWN;
    if (cfx_word_is(p, n, "None")) return CFX_TYPE_NONE;
    if (cfx_word_is(p, n, "Dub Echo")) return CFX_TYPE_ECHO;
    if (cfx_word_is(p, n, "Filter") || cfx_word_is(p, n, "Filter Roll")) return CFX_TYPE_FILTER;
    if (cfx_word_is(p, n, "Wash")) return CFX_TYPE_WASH;
    if (cfx_word_is(p, n, "Reverb")) return CFX_TYPE_REVERB;
    if (cfx_word_is(p, n, "Noise")) return CFX_TYPE_NOISE;
    return CFX_TYPE_NONE;
}

/* The routing of the global style when color_fx_slot= is not per_sweep: unchanged from before per_sweep. */
static inline int cfx_slot_matches(int slot, int type) {
    if (type == CFX_TYPE_NONE) return 0;
    if (type == CFX_TYPE_UNKNOWN) return 1;
    switch (slot) {
        case CFX_SLOT_ECHO:   return type == CFX_TYPE_ECHO;
        case CFX_SLOT_WASH:   return type == CFX_TYPE_WASH;
        case CFX_SLOT_NOISE:  return type == CFX_TYPE_NOISE;
        case CFX_SLOT_FILTER: return type == CFX_TYPE_FILTER;
        case CFX_SLOT_REVERB: return type == CFX_TYPE_REVERB;
        case CFX_SLOT_ALL:
        default:              return 1;
    }
}

static inline int cfx_type_overridable(int type) { return type >= CFX_TYPE_FILTER && type <= CFX_TYPE_REVERB; }

/* "<type>=<value>" after "pioneer_fx_": the CFX_TYPE_* it names, or CFX_TYPE_UNKNOWN; *value points past '='. */
static inline int cfx_override_key(const char *s, const char **value) {
    if (!s) return CFX_TYPE_UNKNOWN;
    size_t n = strcspn(s, "= \t\r\n");
    if (s[n] != '=') return CFX_TYPE_UNKNOWN;
    if (value) *value = s + n + 1;
    if (cfx_word_is(s, n, "filter")) return CFX_TYPE_FILTER;
    if (cfx_word_is(s, n, "echo")) return CFX_TYPE_ECHO;
    if (cfx_word_is(s, n, "wash")) return CFX_TYPE_WASH;
    if (cfx_word_is(s, n, "noise")) return CFX_TYPE_NOISE;
    if (cfx_word_is(s, n, "reverb")) return CFX_TYPE_REVERB;
    return CFX_TYPE_UNKNOWN;
}

/* Value of pioneer_fx_<type>= -> style (= SC_PFX_* style). Anything but one of the pioneer_fx= styles is off:
 * "off", empty, a typo, and "global" (the value earlier test builds wrote). Jet Flanger is selector-only. */
static inline unsigned cfx_parse_override(const char *s) {
    int style = sc_cfx_style_parse(s);
    return style > SC_PFX_OFF && style <= SC_PFX_MOBIUS_SAW ? (unsigned)style : 0u;
}

static inline unsigned cfx_override_get(unsigned word, int type) {
    if (!cfx_type_overridable(type)) return 0u;
    unsigned lo = (word >> (4u * (unsigned)type)) & 15u;
    unsigned style = lo | (((word >> type) & 1u) << 4);
    return style <= SC_PFX_MOBIUS_SAW ? style : 0u;
}

static inline unsigned cfx_override_set(unsigned word, int type, unsigned style) {
    if (!cfx_type_overridable(type) || style > SC_PFX_MOBIUS_SAW) return word;
    unsigned shift = 4u * (unsigned)type;
    unsigned mask = (15u << shift) | (1u << type);
    return (word & ~mask) | ((style & 15u) << shift) | ((style >> 4) << type);
}

/* One settings line; returns the word with that button's style applied (any other line leaves it unchanged). */
static inline unsigned cfx_override_line(unsigned word, const char *line) {
    if (!line || strncmp(line, "pioneer_fx_", 11)) return word;
    const char *value = NULL;
    int type = cfx_override_key(line + 11, &value);
    return type == CFX_TYPE_UNKNOWN ? word : cfx_override_set(word, type, cfx_parse_override(value));
}

/* Some Sweep FX button has a style of its own (only played with color_fx_slot=per_sweep). */
static inline int cfx_overrides_play(unsigned word) {
    for (int t = CFX_TYPE_FILTER; t <= CFX_TYPE_REVERB; ++t)
        if (cfx_override_get(word, t) != SC_PFX_OFF) return 1;
    return 0;
}

/* Some channel knob can play a style with these settings: the worker prepares the banks before publishing them,
 * and polls faster while it is true. per_sweep: a button with a style; otherwise: the global style. */
static inline int cfx_route_plays(int style, int slot, unsigned overrides) {
    return slot == CFX_SLOT_PER_SWEEP ? cfx_overrides_play(overrides) : style != SC_PFX_OFF;
}

/* Audio thread, once per block: the style a channel plays for its active Sweep FX type (SC_PFX_OFF = stock). */
static inline int cfx_type_style(int style, int slot, unsigned overrides, int type) {
    if (slot == CFX_SLOT_PER_SWEEP) return (int)cfx_override_get(overrides, type); /* None, unknown: 0 = stock */
    return style && cfx_slot_matches(slot, type) ? style : SC_PFX_OFF;
}

/* With no mixer engine, only the shared fallback processors are available. */
static inline int cfx_engine_style(int engine_new, int style) {
    if (style < SC_PFX_OFF || style > SC_PFX_MOBIUS_SAW) return SC_PFX_OFF;
    return engine_new || sc_cfx_style_is_classic(style) ? style : SC_PFX_OFF;
}

/* cfx_route_plays() for an engine: a stored new-only style does not make the classic engine prepare banks or poll fast. */
static inline int cfx_route_plays_engine(int engine_new, int style, int slot, unsigned overrides) {
    if (slot == CFX_SLOT_PER_SWEEP) {
        for (int t = CFX_TYPE_FILTER; t <= CFX_TYPE_REVERB; ++t)
            if (cfx_engine_style(engine_new, (int)cfx_override_get(overrides, t)) != SC_PFX_OFF) return 1;
        return 0;
    }
    return cfx_engine_style(engine_new, style) != SC_PFX_OFF;
}

/* The new engine plays Filter, Dub Echo and Space itself; Spiral, Pitch Echo and Slip Roll stay on the classic banks, which
 * are also the fallback of the three when a new bank cannot be made. */
static inline int cfx_style_classic_only(int style) {
    return style == SC_PFX_SPIRAL || style == SC_PFX_PITCH_ECHO || style == SC_PFX_SLIP_ROLL;
}
static inline int cfx_style_classic_twin(int style) {
    return style == SC_PFX_FILTER || style == SC_PFX_DUB_ECHO || style == SC_PFX_SPACE;
}

/* Some style of these settings is played by the classic banks (so the worker prepares them). new_failed: a new bank could
 * not be made, so the classic twin of Filter, Dub Echo and Space is needed too. */
static inline int cfx_route_needs_classic(int engine_new, int new_failed, int style, int slot, unsigned overrides) {
    if (!engine_new) return cfx_route_plays_engine(0, style, slot, overrides);
    if (slot == CFX_SLOT_PER_SWEEP) {
        for (int t = CFX_TYPE_FILTER; t <= CFX_TYPE_REVERB; ++t) {
            int st = (int)cfx_override_get(overrides, t);
            if (cfx_style_classic_only(st) || (new_failed && cfx_style_classic_twin(st))) return 1;
        }
        return 0;
    }
    return cfx_style_classic_only(style) || (new_failed && cfx_style_classic_twin(style));
}

#endif
