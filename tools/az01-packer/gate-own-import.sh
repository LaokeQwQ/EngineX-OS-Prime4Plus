# Sourced by both release gates (after deck-root.sh), which define check and wait_for. Never ships.
#
# #451: the Stems of a streamed track start with Engine importing the downloaded file (under /data) into the deck's own library. Engine
# drops a file it finds no library for without a word, so the row is looked for, not a log line.
IMPORT_FILE='enginex/Stream/Stems/gate-451/Gate Artist - Gate Import.wav'  # below /data; gate-ui-probe.qml asks Engine for this one
own_import_file() { # <host directory of /data>: two seconds of a tone
    mkdir -p "$1/${IMPORT_FILE%/*}" && python3 -I - "$1/$IMPORT_FILE" <<'PY'
import math, struct, sys, wave
with wave.open(sys.argv[1], 'wb') as w:
    w.setnchannels(2); w.setsampwidth(2); w.setframerate(44100)
    w.writeframes(b''.join(struct.pack('<hh', *(2 * [int(8000 * math.sin(i / 20))])) for i in range(88200)))
PY
}
own_import_row() { # <host directory of /data>: the file has its row in the deck's own library
    python3 -I - "$1/AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/m.db" "$IMPORT_FILE" <<'PY'
import sqlite3, sys, urllib.parse
db = sqlite3.connect('file:%s?mode=ro' % urllib.parse.quote(sys.argv[1]), uri=True, timeout=5)
sys.exit(0 if any(path.endswith('/' + sys.argv[2]) for path, in db.execute('select path from Track where path is not null')) else 1)
PY
}
own_library_import() { # <engine log> <host directory of /data>
    check "new: the root file system was still read-only while Engine ran" deck_root_is_readonly "$R"
    check "new: the probe asked Engine to import a streamed track's file" wait_for 60 grep -aqF 'SCPROBE ownimport|1|' "$1"
    check "new: Engine gave the streamed track's file its row in the deck's own library (#451)" wait_for 60 own_import_row "$2"
}
