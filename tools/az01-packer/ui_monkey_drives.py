"""Sandbox only (ui-monkey.sh): the USB drives of the usb arms, as folders Engine takes with -extraDriveDir.

USB-A and USB-B are Engine drives (copies of the image's Demo library with an id of their own) with playlists three levels deep;
USB-B is large, so its list is still filling when a finger goes on. RB-C and RB-D are rekordbox sticks, made by rb_stick.py where
the tree has it; the caller converts them with rb-bridge before Engine starts, as the mount hook does.
  python3 ui_monkey_drives.py <demo m.db> <music folder> <new folder>
"""
import importlib.util
import shutil
import sqlite3
import sys
import uuid
from pathlib import Path

LIST = "INSERT INTO Playlist(title, parentListId, isPersisted, nextListId, lastEditTime, isExplicitlyExported) VALUES(?,?,1,0,1700000000,1)"


def engine_drive(demo: Path, music: Path, drive: Path, lists: int, tracks: int) -> None:
    target = drive / "Engine Library/Database2/m.db"
    target.parent.mkdir(parents=True)
    shutil.copyfile(demo, target)
    (drive / "Music").mkdir()
    for folder in ("UIMK Folder/Inner/Innermost", "UIMK Folder/Second", "Other"):   # for the Folder view
        (drive / folder).mkdir(parents=True)
        shutil.copyfile(music / "uimk-1.wav", drive / folder / "in a folder.wav")
    for n in (1, 2, 3, 4):
        shutil.copyfile(music / f"uimk-{n}.wav", drive / f"Music/uimk-{n}.wav")
    db = sqlite3.connect(target)
    old, = db.execute("SELECT uuid FROM Information").fetchone()
    mine = str(uuid.uuid5(uuid.NAMESPACE_URL, drive.name))
    db.execute("UPDATE Information SET uuid=?", (mine,))
    db.execute("UPDATE PlaylistEntity SET databaseUuid=? WHERE databaseUuid=?", (mine, old))
    db.execute("UPDATE Track SET originDatabaseUuid=? WHERE originDatabaseUuid=?", (mine, old))
    folder = db.execute(LIST, ("UIMK Set", 0)).lastrowid
    sub = db.execute(LIST, ("UIMK Sub", folder)).lastrowid
    deep = [db.execute(LIST, (t, sub)).lastrowid for t in ("UIMK One", "UIMK Two", "UIMK Three")]
    for n in range(lists):
        db.execute(LIST, (f"{drive.name} list {n:03d}", folder if n % 3 == 0 else 0))
    first, = db.execute("SELECT max(id) + 1 FROM (SELECT id FROM Track UNION SELECT trackId FROM PlaylistEntity)").fetchone()
    for n in range(4 + tracks):
        wav = f"uimk-{n % 4 + 1}.wav"
        db.execute("INSERT INTO Track(id,length,bpm,bpmAnalyzed,path,filename,title,artist,genre,fileType,isAnalyzed,isAvailable) "
                   "VALUES(?,45,120,120.0,?,?,?,?,?,'wav',0,1)",
                   (first + n, f"../Music/{wav}" + (f"#{n}" if n >= 4 else ""), wav, f"{drive.name} {n:04d}", f"Artist {n % 40}", f"Genre {n % 12}"))
    entity, = db.execute("SELECT ifnull(max(id), 0) + 1 FROM PlaylistEntity").fetchone()
    for n in range(4 + tracks):
        db.execute("INSERT INTO PlaylistEntity(id,listId,trackId,databaseUuid,nextEntityId,membershipReference) VALUES(?,?,?,?,?,0)",
                   (entity + n, deep[0], first + n, mine, entity + n + 1 if n < 3 + tracks else 0))
    db.commit()
    db.execute("VACUUM")
    db.close()
    history = demo.with_name("demo-hm.db")
    if history.is_file():   # three evenings, for the History view
        shutil.copyfile(history, target.with_name("hm.db"))
        db = sqlite3.connect(target.with_name("hm.db"))
        db.execute("UPDATE Information SET uuid=?", (mine,))
        for n in range(3):
            db.execute("INSERT INTO Historylist(sessionId,title,startTime,timezone,originDriveName,originDatabaseUuid,originListId,isDeleted,editTime) VALUES(?,?,?,'UTC',?,?,?,0,?)",
                       (f"uimk-{n}", f"UIMK evening {n + 1}", 1766000000 + 86400 * n, drive.name, mine, n + 1, 1766000000 + 86400 * n))
        db.commit()
        db.close()


def main(demo: str, music: str, out: str) -> None:
    root = Path(out)
    engine_drive(Path(demo), Path(music), root / "USB-A", 6, 0)
    engine_drive(Path(demo), Path(music), root / "USB-B", 400, 3000)
    maker = Path(__file__).resolve().parents[1] / "shadow-twin/rb_stick.py"
    if maker.is_file():
        spec = importlib.util.spec_from_file_location("rb_stick", maker)
        rb = importlib.util.module_from_spec(spec)
        sys.modules["rb_stick"] = rb
        spec.loader.exec_module(rb)
        for stick in ("RB-C", "RB-D"):
            rb.write_stick(root / stick, [rb.Spec(f"{stick.lower()}-{n}", "wav", bpm=120 + 2 * n, seconds=20) for n in range(3)])


if __name__ == "__main__":
    main(*sys.argv[1:])
