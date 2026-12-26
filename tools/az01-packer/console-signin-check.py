#!/usr/bin/env python3
"""console-signin-check.py <enginex-suite> <port>: a real browser (Chromium) and the unit's own program: who has typed the access code once is not asked again.

It signs in, comes back by a link of another site (for the browser the same as a QR code or another app: it keeps a SameSite=Strict cookie back for that page),
switches HTTPS on, signs in there and then at the plain address again. Both have to go on without the code (discussion 554). The address must not be a loopback
one, for a browser treats those as HTTPS; in a room of its own, as root:

    UNIT_IP=192.168.77.7 unshare -m -n sh -c "mount -t tmpfs none /data; mkdir -p /data/enginex; ip link set lo up; ip link add d0 type dummy
      ip addr add 192.168.77.7/24 dev d0; ip link set d0 up; exec python3 tools/az01-packer/console-signin-check.py <enginex-suite> 18100"

SPDX-License-Identifier: GPL-3.0-or-later"""
import asyncio
import http.server
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request

import websockets

PROG = sys.argv[1]; CODE = 'ABCD-EFGH'; ASKS = 'ASKS FOR THE CODE'; IP = os.environ.get('UNIT_IP', '127.0.0.1'); PORT, OTHER, DBG = int(sys.argv[2]), int(sys.argv[2]) + 1, int(sys.argv[2]) + 2
w = tempfile.mkdtemp(prefix='signin-')
os.makedirs(w + '/state'); os.makedirs(w + '/ui')
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.send_header('Content-Type', 'text/html'); self.end_headers(); self.wfile.write(b'<title>elsewhere</title><p>a page of somebody else')
    def log_message(self, *a): pass
srv = http.server.ThreadingHTTPServer(('127.0.0.1', OTHER), H); threading.Thread(target=srv.serve_forever, daemon=True).start()
env = dict(os.environ, HOME=w)
os.symlink(os.path.abspath(PROG), w + '/enginex-suite')
unit = subprocess.Popen([w + '/enginex-suite', 'stream-sync', '--listen', f'{IP}:{PORT}', '--https-listen', f'{IP}:{PORT + 3}', '--state-dir', w + '/state', '--access-token', CODE], env=env, stdout=open(w + '/unit.log', 'w'), stderr=subprocess.STDOUT)
br = subprocess.Popen(['chromium-headless-shell', '--no-sandbox', '--disable-gpu', '--ignore-certificate-errors', f'--remote-debugging-port={DBG}', f'--user-data-dir={w}/br', 'about:blank'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
def get(u, n=60):
    for _ in range(n):
        try: return urllib.request.urlopen(u, timeout=2).read()
        except Exception: time.sleep(0.25)
    raise SystemExit('no answer from ' + u + '\n' + open(w + '/unit.log').read()[-1500:])
async def main():
    get(f'http://{IP}:{PORT}/')
    tab = [t for t in json.loads(get(f'http://127.0.0.1:{DBG}/json')) if t['type'] == 'page'][0]
    async with websockets.connect(tab['webSocketDebuggerUrl'], max_size=None) as ws:
        n = 0
        async def call(m, **p):
            nonlocal n; n += 1; me = n
            await ws.send(json.dumps({'id': me, 'method': m, 'params': p}))
            while True:
                r = json.loads(await asyncio.wait_for(ws.recv(), 20))
                if r.get('id') == me: return r.get('result', r)
        async def js(e):
            r = await call('Runtime.evaluate', expression=e, awaitPromise=True, returnByValue=True)
            return r.get('result', {}).get('value')
        async def where():
            """Which page is there when it has come to rest: the form that asks for the code, or the console?"""
            last = ''
            for _ in range(24):
                await asyncio.sleep(0.25)
                last = await js("location.origin+' '+(document.querySelector('form#login[action=\"/login\"]')?'ASKS FOR THE CODE':document.title==='elsewhere'?'elsewhere':'console')")
                if _ > 9 and last: break
            return last
        async def link(u):  # as a tap on a link of another page: the browser knows that somebody else opened this one
            await call('Page.navigate', url=f'http://localhost:{OTHER}/'); await asyncio.sleep(0.6)
            await js(f"location.href='{u}'"); return await where()
        async def signin():
            await js(f"document.getElementById('token').value='{CODE}';document.getElementById('login').requestSubmit()"); return await where()
        unit_at, wrong = f'http://{IP}:{PORT}/', []
        def say(what, got, want):
            print(f'{what:26s}{got}' + ('' if got.endswith(want) else f'   WRONG, not {want}'))
            if not got.endswith(want): wrong.append(what)
        await call('Page.enable'); await call('Page.navigate', url=unit_at)
        say('first visit', await where(), ASKS); say('after typing the code', await signin(), 'console')
        await call('Page.navigate', url=unit_at); say('typed into the browser', await where(), 'console')
        for i in range(3): say(f'opened by another page {i + 1}', await link(unit_at), 'console')
        await js('location.reload()'); say('and reloaded', await where(), 'console')
        port = await js("fetch('/api/ui?consoleHttps=1',{method:'POST'}).then(r=>r.json()).then(v=>v.httpsPort||0)")
        await call('Network.clearBrowserCookies'); tls = f'https://{IP}:{port}/'
        await call('Page.navigate', url=tls); say('HTTPS, first visit', await where(), ASKS); say('HTTPS, code typed', await signin(), 'console')
        await call('Page.navigate', url=unit_at); say('then plain HTTP', await where(), ASKS); say('HTTP, code typed', await signin(), 'console')
        await call('Page.navigate', url=f'http://localhost:{OTHER}/'); await asyncio.sleep(0.5)
        await call('Page.navigate', url=unit_at); say('HTTP, the next visit', await where(), 'console')
        await call('Page.navigate', url=tls); say('HTTPS, the next visit', await where(), 'console')
    print('\n'.join(l for l in open(w + '/unit.log').read().splitlines() if 'console:' in l))
    print(f'FAIL: {", ".join(wrong)}' if wrong else 'PASS: console-signin-check')
    return bool(wrong)
try: code = asyncio.run(main())
finally:
    br.kill(); unit.terminate(); srv.shutdown(); time.sleep(0.5); shutil.rmtree(w, ignore_errors=True)
sys.exit(code)
