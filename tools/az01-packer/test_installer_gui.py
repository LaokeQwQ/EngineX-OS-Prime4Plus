#!/usr/bin/env python3
import os, re, shutil, subprocess, tempfile, time, unittest, urllib.request
from pathlib import Path

ROOT=Path(__file__).resolve().parents[2]
CHROMIUM=next((shutil.which(x) for x in ('chromium','chromium-headless-shell','google-chrome','chromium-browser') if shutil.which(x)),None)

@unittest.skipUnless(CHROMIUM, 'chromium is not installed')
class InstallerGUI(unittest.TestCase):
    def test_desktop_gui_loads_and_has_the_main_sections(self):
        with tempfile.TemporaryDirectory() as td:
            binary=os.environ.get('ENGINEX_INSTALLER_BIN')
            if not binary:
                binary=str(Path(td)/'enginex-installer')
                subprocess.run(['go','build','-o',binary,'./cmd/enginex-installer'],cwd=ROOT,check=True)
            p=subprocess.Popen([binary,'--gui','--no-open','--gui-addr','127.0.0.1:0'],cwd=ROOT,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
            try:
                url=None
                deadline=time.time()+10
                while time.time()<deadline:
                    line=p.stdout.readline()
                    if line and 'EngineX Installer GUI:' in line:
                        url=line.split('EngineX Installer GUI:',1)[1].strip();break
                self.assertIsNotNone(url)
                dom=subprocess.check_output([CHROMIUM,'--headless=new','--no-sandbox','--disable-gpu','--dump-dom',url],text=True,timeout=20)
                self.assertIn('Install EngineX without the command line',dom)
                self.assertIn('Restore official firmware',dom)
                self.assertIn('Streaming backend',dom)
                self.assertIn('Diagnostics',dom)
                if os.environ.get('INSTALLER_GUI_SHOTS'):
                    out=Path(os.environ['INSTALLER_GUI_SHOTS']);out.mkdir(parents=True,exist_ok=True)
                    subprocess.run([CHROMIUM,'--headless=new','--no-sandbox','--disable-gpu','--window-size=1280,860','--screenshot='+str(out/'installer-en.png'),url],check=True,timeout=20)
            finally:
                p.terminate();p.wait(timeout=5)

if __name__=='__main__': unittest.main()
