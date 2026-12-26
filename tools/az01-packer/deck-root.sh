# Sourced by both release gates and by new sandboxes that run the deck's Engine (bash, root, a private mount namespace). Never ships.
#
# A deck mounts "/" read-only on both generations (stock fstab: "/dev/root / auto ro"). A sandbox with a writable root runs an Engine no
# DJ has: from v5.4.0.3-r5 to v5.4.0.4-r3 an EngineX guard took the read-only "/" for a read-only stick, no deck could import a file into
# its own library, so no streamed track ever got its Stems, and every sandbox was green (#451).
#
#   . "$REPO/tools/az01-packer/deck-root.sh"
#   ... mount the rootfs at "$R", /dev, /proc, /data and the rest, put the fixtures in place ...
#   deck_root_readonly "$R"            the last step before the deck's programs start; afterwards only DECK_WRITABLE can be written
#
# test_deck_root.py fails on a script that starts Engine on a writable root and is not on its list of older, unconverted ones.

# What a deck can write: its partitions (/data, and /var/lib which is kept on it), the kernel's file systems, the tmpfs mounts of the
# stock mount units (/media, /run, /secure-media, /tmp, /var/volatile) and the stock var-volatile-*.service copies (/srv, /var/cache,
# /var/spool). Everything else of "/" is read-only.
DECK_WRITABLE='/data /dev /media /proc /run /secure-media /srv /sys /tmp /var/cache /var/lib /var/spool /var/volatile'

# The mount a path is on: the last line, since mounts can lie on top of each other.
deck_mount_of() { findmnt -n -o TARGET -T "$1" | tail -n 1; }

deck_root_is_readonly() { # <root>: 0 when "/" of the sandbox cannot be written
    ! { : > "$1/.deck-root-write-test"; } 2>/dev/null || { rm -f "$1/.deck-root-write-test"; return 1; }
}

deck_root_readonly() { # <root>
    local r p tmp
    r=$(realpath "$1") || return 1
    [ "$(deck_mount_of "$r")" = "$r" ] || mount --rbind "$r" "$r" || return 1
    for p in $DECK_WRITABLE; do
        { [ -d "$r$p" ] && [ ! -L "$r$p" ]; } || continue
        [ "$(deck_mount_of "$r$p")" = "$r" ] || continue # the sandbox has a mount of its own there
        if ! deck_root_is_readonly "$r"; then
            mount --bind "$r$p" "$r$p" || return 1
        elif [ "$p" = /data ]; then
            echo "deck-root: mount /data before deck_root_readonly" >&2
            return 1
        else # an image mounted read-only cannot lend a writable directory: a tmpfs with the same content, as the deck's own copies are
            tmp=$(mktemp -d) && mount -t tmpfs tmpfs "$tmp" && cp -a "$r$p/." "$tmp/" && mount --bind "$tmp" "$r$p" && umount "$tmp" && rmdir "$tmp" || return 1
        fi
    done
    mount -o remount,bind,ro "$r" || return 1
    deck_root_is_readonly "$r" || { echo "deck-root: $r is still writable" >&2; return 1; }
}
