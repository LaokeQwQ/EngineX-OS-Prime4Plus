/* #545: Stems made on the unit, out of reach of the computer.
 *
 * Engine keeps the Stems of a song as "<library>/Stems/<number> <uuid>.stems". When Engine DJ on the computer syncs a drive with "Export Stems" on,
 * it deletes every file in that folder that it has not made itself, so everything made on the unit is gone.
 * With stems_home=enginex the unit puts what it makes for a drive's song into "<library>/.enginex/stems/" (beside our loudness readings), which the
 * computer leaves alone. And whatever the setting says: a file that the library does not have is looked for there.
 *
 * Engine never learns of it. It asks libc for the one name as always, and the functions that answer (open, stat, access, rename, unlink) look in the
 * second folder; when it reads the Stems folder, the names of the second one follow. The library's own file always comes first, so a file the computer
 * has made is never hidden by one of ours.
 *
 * Only libraries on drives: the unit's own library is never synced.
 *
 * #549: Stems that are made again. Engine deletes the old file first and only then puts the song into its queue, so the new one comes minutes or hours
 * later, or never: the unit goes off, the computer that makes them is away, the drive is full. So the service names the file in SC_STEMS_AGAIN before the
 * deck asks Engine to delete it, and it is not deleted then but moved to "<library>/.enginex/stems-old/<name>" ("<name>.enginex" when it lay in our
 * folder). It goes when the new one is finished. One that waits there when Engine reads the library's Stems folder the next time goes back to its
 * place; while the unit runs the service does that (pkg/webui/stems_old.go). */
#ifndef ENGINEX_STEMS_HOME_H
#define ENGINEX_STEMS_HOME_H

#include <stdio.h>
#include <string.h>

#ifndef SC_STEMS_DRIVES
#define SC_STEMS_DRIVES "/media/"
#endif
#ifndef SC_STEMS_AGAIN
#define SC_STEMS_AGAIN "/run/enginex/stems-again"
#endif

/* "/media/<drive>/Engine Library/Stems/<name>.stems" -> "/media/<drive>/Engine Library/.enginex/stems/<name>.stems". 0: any other path. */
static int sc_stems_ours(const char *path, char *out, size_t room) {
    static const char library[] = "/Engine Library/Stems/";
    const size_t n = path ? strlen(path) : 0, drives = sizeof SC_STEMS_DRIVES - 1;
    if (n < drives + sizeof library + 6 || strcmp(path + n - 6, ".stems") || strncmp(path, SC_STEMS_DRIVES, drives)) return 0;
    const char *at = strchr(path + drives, '/');
    if (!at || at == path + drives || strncmp(at, library, sizeof library - 1)) return 0;
    const char *name = at + sizeof library - 1;
    if (name[0] < '1' || name[0] > '9' || strchr(name, '/')) return 0;
    const int len = snprintf(out, room, "%.*s/Engine Library/.enginex/stems/%s", (int)(at - path), path, name);
    return len > 0 && (size_t)len < room;
}

/* The folder itself: "/media/<drive>/Engine Library/Stems" -> "/media/<drive>/Engine Library/.enginex/stems". Engine lists it when a drive comes in, and
 * makes the drive's Stems list of what it reads. */
static int sc_stems_ours_dir(const char *path, char *out, size_t room) {
    static const char library[] = "/Engine Library/Stems";
    size_t n = path ? strlen(path) : 0;
    const size_t drives = sizeof SC_STEMS_DRIVES - 1;
    while (n > 1 && path[n - 1] == '/') n--;
    if (n < drives + sizeof library || strncmp(path, SC_STEMS_DRIVES, drives)) return 0;
    const char *at = strchr(path + drives, '/');
    if (!at || at == path + drives || (size_t)(path + n - at) != sizeof library - 1 || strncmp(at, library, sizeof library - 1)) return 0;
    const int len = snprintf(out, room, "%.*s/Engine Library/.enginex/stems", (int)(at - path), path);
    return len > 0 && (size_t)len < room;
}

/* "<any library>/Stems/<name>.stems" -> "<that library>/.enginex/stems-old/<name>.stems", ours: with ".enginex" behind it. Every library, the unit's own too.
 * 0: any other path. */
static int sc_stems_old(const char *path, int ours, char *out, size_t room) {
    static const char library[] = "/Engine Library/Stems/";
    const size_t n = path ? strlen(path) : 0;
    if (n < sizeof library + 6 || path[0] != '/' || strcmp(path + n - 6, ".stems")) return 0;
    const char *name = strrchr(path, '/') + 1;
    if ((size_t)(name - path) < sizeof library - 1 || strncmp(name - (sizeof library - 1), library, sizeof library - 1) || name[0] < '1' || name[0] > '9') return 0;
    const int len = snprintf(out, room, "%.*s.enginex/stems-old/%s%s", (int)(name - path - 6), path, name, ours ? ".enginex" : "");
    return len > 0 && (size_t)len < room;
}

/* Is this the file of the song that is made again? The service lists it under every name the library has. */
static int sc_stems_again(const char *path) {
    char line[4096];
    int named = 0;
    FILE *f = fopen(SC_STEMS_AGAIN, "re");
    while (f && !named && fgets(line, sizeof line, f)) {
        line[strcspn(line, "\n")] = 0;
        named = !strcmp(line, path);
    }
    if (f) fclose(f);
    return named;
}

#endif
