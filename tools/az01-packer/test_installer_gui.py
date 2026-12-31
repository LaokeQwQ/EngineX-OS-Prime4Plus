#!/usr/bin/env python3
import http.cookiejar
import json
import os
import shutil
import subprocess
import tempfile
import time
import unittest
import urllib.request
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
CHROMIUM=next((shutil.which(x) for x in ('chromium','chromium-headless-shell','google-chrome','chromium-browser') if shutil.which(x)),None)
@unittest.skipUnless(CHROMIUM,'chromium is not installed')
class InstallerGUI(unittest.TestCase):
 def test_desktop_gui_loads_and_has_the_main_sections(self):
  with tempfile.TemporaryDirectory() as td:
   binary=os.environ.get('ENGINEX_INSTALLER_BIN') or str(Path(td)/'enginex-installer')
   if not os.environ.get('ENGINEX_INSTALLER_BIN'): subprocess.run(['go','build','-o',binary,'./cmd/enginex-installer'],cwd=ROOT,check=True)
   p=subprocess.Popen([binary,'--gui','--no-open','--gui-addr','127.0.0.1:0'],cwd=ROOT,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
   try:
    url=None; deadline=time.time()+10
    while time.time()<deadline:
     line=p.stdout.readline()
     if 'EngineX Installer GUI:' in line: url=line.split('EngineX Installer GUI:',1)[1].strip(); break
    self.assertIsNotNone(url)
    dom=subprocess.check_output([CHROMIUM,'--headless=new','--no-sandbox','--disable-gpu','--dump-dom',url],text=True,timeout=20)
    for text in ('quitBtn','steps','Install / Update','Restore official','Uninstall','Streaming backend','Diagnostics'): self.assertIn(text,dom)
    jar=http.cookiejar.CookieJar(); opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar)); opener.open(url,timeout=10).read(); bootstrap=json.loads(opener.open(url.split('/?token=')[0]+'/api/bootstrap',timeout=10).read())
    self.assertEqual(len(bootstrap['models']),16)
    self.assertIn('Denon DJ PRIME 4+',json.dumps(bootstrap,ensure_ascii=False)); self.assertIn('Denon DJ SC5000',json.dumps(bootstrap,ensure_ascii=False))
    if os.environ.get('INSTALLER_GUI_SHOTS'):
     out=Path(os.environ['INSTALLER_GUI_SHOTS']);out.mkdir(parents=True,exist_ok=True)
     for name,size in (('installer-en-desktop.png','1280,860'),('installer-en-compact.png','860,740')): subprocess.run([CHROMIUM,'--headless=new','--no-sandbox','--disable-gpu',f'--window-size={size}','--screenshot='+str(out/name),url],check=True,timeout=20)
   finally:
    p.terminate()
    try:p.wait(timeout=5)
    except subprocess.TimeoutExpired:p.kill()
    if p.stdout:p.stdout.close()
    if p.stderr:p.stderr.close()
if __name__=='__main__': unittest.main()
