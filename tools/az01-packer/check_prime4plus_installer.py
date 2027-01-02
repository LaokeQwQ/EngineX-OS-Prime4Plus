#!/usr/bin/env python3
"""Release gate: check all desktop archives and the Linux GUI without device discovery."""
import http.cookiejar
import json
from pathlib import Path
import select
import subprocess
import sys
import tarfile
import tempfile
import urllib.request
import zipfile


ROOT = Path(__file__).resolve().parents[2]
UI = ROOT / "cmd/enginex-installer/gui_ui"
LAUNCHERS = {
    "linux-amd64.tar.gz": "enginex-installer-gui.sh",
    "windows-amd64.zip": "EngineX-Installer-GUI.bat",
    "macos-amd64.zip": "EngineX-Installer-GUI.command",
    "macos-arm64.zip": "EngineX-Installer-GUI.command",
}


def archived_files(path, launcher):
    if path.suffix == ".zip":
        binary = "enginex-installer.exe" if launcher.endswith(".bat") else "enginex-installer"
        with zipfile.ZipFile(path) as archive:
            if launcher.endswith(".command") and not archive.getinfo(launcher).external_attr >> 16 & 0o111:
                raise ValueError(f"{launcher} not executable")
            return archive.read(binary), archive.read(launcher)
    with tarfile.open(path) as archive:
        if not archive.getmember("./" + launcher).mode & 0o111:
            raise ValueError(f"{launcher} not executable")
        return (archive.extractfile("./enginex-installer").read(),
                archive.extractfile("./" + launcher).read())


def smoke_linux(binary, tag):
    # Only fetch local assets + bootstrap, never run the browser's scan or start a job.
    with tempfile.TemporaryDirectory() as td:
        exe = Path(td) / "enginex-installer"
        exe.write_bytes(binary)
        exe.chmod(0o700)
        with subprocess.Popen([str(exe), "--gui", "--no-open", "--gui-addr", "127.0.0.1:0"],
                              cwd=td, stdout=subprocess.PIPE, text=True) as proc:
            try:
                if not select.select([proc.stdout], [], [], 15)[0]:
                    raise TimeoutError("Desktop installer did not start")
                line = proc.stdout.readline().strip()
                if not line.startswith("EngineX Installer GUI: http://127.0.0.1:"):
                    raise ValueError("Missing local GUI endpoint")
                url = line.removeprefix("EngineX Installer GUI: ")
                base = url.split("/?token=", 1)[0]
                client = urllib.request.build_opener(
                    urllib.request.ProxyHandler({}),
                    urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

                def fetch(address):
                    with client.open(address, timeout=10) as response:
                        return response.read()

                if fetch(url) != (UI / "index.html").read_bytes():
                    raise ValueError("Stale packaged installer homepage")
                for name in ("mark.png", "app.js", "style.css"):
                    if fetch(base + "/static/" + name) != (UI / name).read_bytes():
                        raise ValueError(f"Stale or missing GUI asset: {name}")
                config = json.loads(fetch(base + "/api/bootstrap"))
                if config["version"] != tag or config["prime4plus"] is not True:
                    raise ValueError("Not the tagged PRIME 4+ edition")
                if [(m["code"], m["hint"]) for m in config["models"]] != [("jc11s", "gen2_fastboot")]:
                    raise ValueError("Wrong model or preparation guide")
            finally:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


def check(out):
    tag = (out / "RELEASE-TAG.txt").read_text().strip()
    mark = (UI / "mark.png").read_bytes()
    if not mark or mark != (ROOT / "docs/site/header-mark-96.png").read_bytes():
        raise ValueError("The original installer and website marks must match")
    for platform, launcher in LAUNCHERS.items():
        path, = out.glob("EngineX-Installer-*-" + platform)
        binary, script = archived_files(path, launcher)
        if b"--gui" not in script or tag.encode() not in binary:
            raise ValueError(f"{path.name}: missing launcher option or release revision")
        for name in ("mark.png", "index.html", "app.js", "style.css"):
            content = (UI / name).read_bytes()
            if not content or content not in binary:
                raise ValueError(f"{path.name}: missing {name}")
        if platform.startswith("linux"):
            smoke_linux(binary, tag)
        print(f"{path.name}: {tag} desktop GUI, original mark and launcher OK")


if __name__ == "__main__":
    check(Path(sys.argv[1]))
