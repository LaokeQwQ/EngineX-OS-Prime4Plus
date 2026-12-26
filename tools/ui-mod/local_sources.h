/* Sources that need no internet open without it (#570; libengine-ui-hook.so, feature gateway).
 *
 * A CDJ's stick or rekordbox over Pro DJ Link, a NAS, a WebDAV server, another player's servers and the drives in OmniSource are
 * shown in the place of Engine's TIDAL provider. Engine asks one function before it opens a streaming provider or loads one of its
 * songs: "is the network online (ConnMan's word for: the internet answers), or does this provider work without it?". Engine's own
 * Remote Library, which lives in the local network, says yes to the second; TIDAL says no. So without internet, with only a cable to a
 * CDJ or with Wi-Fi that leads nowhere, selectSourceProvider returned before it opened anything, and LOAD said "No network
 * connection", although nothing here goes to the internet.
 *
 * After a tap the browser asks once more, in a function of its own: "is the streaming source the one I am on now?". Without internet Engine says
 * yes only when the browser is there already, so the first tap since the unit was switched on ended without a word, and so did a tap after a USB
 * drive (hook_net_current).
 *
 * The same question is answered here with the same two calls into Engine. Only where the answer would be "needs the internet", and
 * only for the provider we show our sources in:
 *   - a LOAD: a song with a number of ours (from SC_LS_FIRST_ID up; TIDAL has none there) goes on, stream-sync has it or says why not. The
 *     transfer of its file, for which Engine asks again without naming the song, goes on for SC_LS_TRANSFER_SECONDS after that;
 *   - anything else: the source chosen in settings.conf (scope=) decides, and OmniSource (omni_source=1) shows local drives in it.
 * TIDAL itself and the other services keep Engine's answer.
 *
 * Nothing here runs on the audio thread. The hooked functions are listed per build (engine_build.ls_net_*) and left alone when their
 * code is not as expected. */
#ifndef ENGINEX_LOCAL_SOURCES_H
#define ENGINEX_LOCAL_SOURCES_H

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define SC_LS_FIRST_ID 1900000000LL /* idFirst in pkg/webui/gateway_ids.go */
#define SC_LS_TRANSFER_SECONDS 10

/* Does this source live in the DJ's own network or on this unit? The ids are uiScopes in pkg/webui. */
static int sc_ls_scope_local(const char *scope) {
    static const char *const names[] = {"rekordbox", "nas"}, *const kinds[] = {"nas:", "webdav:", "linknas:", "linkwebdav:"};
    for (unsigned i = 0; i < sizeof names / sizeof *names; i++)
        if (!strcmp(scope, names[i])) return 1;
    for (unsigned i = 0; i < sizeof kinds / sizeof *kinds; i++)
        if (!strncmp(scope, kinds[i], strlen(kinds[i]))) return 1;
    return 0;
}

/* The source on show, read from settings.conf when Engine asks: a tap on a source writes it there first. OmniSource lists the drives in every
 * source but two: what is open in TIDAL is answered by TIDAL itself, and Apple Music is left as it is (playlists in pkg/webui/tidal_gateway.go).
 * Without internet those two have nothing to show, so they keep Engine's "No connection". */
static int sc_ls_shown_local(const char *settings) {
    FILE *f = fopen(settings, "re");
    if (!f) return 0;
    char line[1024];
    int scope = 0, omni = 0, drives = 1;
    while (fgets(line, sizeof line, f)) {
        line[strcspn(line, "\r\n")] = 0;
        if (!strncmp(line, "scope=", 6)) {
            scope = sc_ls_scope_local(line + 6);
            drives = strcmp(line + 6, "tidal") && strcmp(line + 6, "applemusic");
        } else if (!strncmp(line, "omni_source=", 12)) omni = !strcmp(line + 12, "1") || !strcasecmp(line + 12, "true");
    }
    fclose(f);
    return scope || (omni && drives);
}

/* A track's address (streaming://TIDAL/Track/<number>) with a number that stream-sync gave out. */
static int sc_ls_own_uri(const char *uri, size_t size) {
    static const char prefix[] = "streaming://TIDAL/Track/";
    const size_t start = sizeof prefix - 1;
    if (!uri || size <= start || size > start + 10 || memcmp(uri, prefix, start)) return 0;
    long long id = 0;
    for (size_t i = start; i < size; i++) {
        if (uri[i] < '0' || uri[i] > '9') return 0;
        id = id * 10 + (uri[i] - '0');
    }
    return id >= SC_LS_FIRST_ID;
}

#endif
