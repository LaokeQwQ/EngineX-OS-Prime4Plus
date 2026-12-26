"""A unit that wants the Stems of one song (#548), for a helper on a real computer (.github/workflows/stems-helper.yml) or by hand. Standard library only.

  real_song.py HOST:PORT SONG OUT.stems [--wait SECONDS] [--high]

Waits until the helper says in /healthz that it makes whole songs, sends the file as a unit does (internal/stems/songs_client.go), takes the answer apart
as a unit does (its length, whose song it is, our mark in every packet) and writes the finished file. Ends with 1 and the reason when anything is wrong."""
import argparse
import hashlib
import http.client
import json
import os
import socket
import struct
import sys
import time

MARK = b'EngineX plain 1\0'
HEAD = b'\0\0\0\x1cftypisom\0\0\2\0isomiso2mp41\0\0\0\x08free'
MOST = 256 << 20
SILENCE = 105  # a computer at work says something every 5 s


class Wrong(Exception):
    pass


def ability(host, port):
    """What the helper says of whole songs, or why nothing."""
    c = http.client.HTTPConnection(host, port, timeout=5)
    try:
        c.request('GET', '/healthz')
        r = c.getresponse()
        v = json.loads(r.read(65536))
        songs = v.get('songs') or {}
        if r.status == 200 and v.get('ok') and songs.get('protocol') == 1:
            return songs, v
        return None, 'it answers, but makes no whole songs: %s' % json.dumps(v)[:300]
    except (OSError, ValueError, http.client.HTTPException) as e:
        return None, 'no answer (%s)' % e
    finally:
        c.close()


def exactly(f, n):
    b = f.read(n)
    if len(b) != n:
        raise Wrong('the answer ends in the middle')
    return b


def ask(host, port, song, kind, high):
    """The finished file and the last word about it; None: no place now."""
    with socket.create_connection((host, port), 10) as s:
        s.settimeout(SILENCE)
        s.sendall(('POST /v1/stems/song HTTP/1.1\r\nHost: %s:%d\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\nExpect: 100-continue\r\n'
                   'Connection: close\r\nX-Stems-Song: 1\r\nX-Stems-Song-Kind: %s\r\n%s\r\n' % (host, port, len(song), kind, 'X-Stems-Quality: high\r\n' if high else '')).encode())
        first = b''
        while not first.endswith(b'\r\n\r\n'):  # a helper that has no place says so before the song is sent
            b = s.recv(1)
            if not b or len(first) > 16384:
                raise Wrong('no sensible answer: %r' % first[:200])
            first += b
        status = first.split(b'\r\n')[0].decode('ascii', 'replace')
        if ' 503 ' in status:
            return None
        if ' 100 ' not in status:
            raise Wrong('refused: %s %s' % (status, s.recv(300).decode('ascii', 'replace').strip()))
        s.sendall(song)
        r = http.client.HTTPResponse(s, method='POST')
        r.begin()
        if r.status != 200 or r.getheader('X-Stems-Song') != '1':
            raise Wrong('%d %s: %s' % (r.status, r.reason, r.read(300).decode('ascii', 'replace').strip()))
        file, said = bytearray(), None
        while True:
            kind, n = struct.unpack('>cI', exactly(r, 5))
            if n > 1 << 20:
                raise Wrong('a piece of %d bytes' % n)
            b = exactly(r, n)
            if kind == b'D':
                file += b
                if len(file) > MOST:
                    raise Wrong('more than %d MB' % (MOST >> 20))
            elif kind == b'P':
                at = json.loads(b)['at']
                if said is None or at >= said + 30:
                    said = at
                    print('   %.0f s of the song are separated' % at, flush=True)
            elif kind == b'E':
                v = json.loads(b)
                if v.get('no') == 'no_room':
                    return None
                if v.get('no'):
                    raise Wrong('no Stems (%s): %s' % (v['no'], v.get('why')))
                return bytes(file), v
            elif kind != b'W':
                raise Wrong('an unknown word: %r' % kind)


def boxes(b):
    out, i = {}, 0
    while i < len(b):
        n = struct.unpack_from('>I', b, i)[0] if i + 8 <= len(b) else 0
        if n < 8 or i + n > len(b):
            raise Wrong('its index is damaged')
        out[b[i + 4:i + 8]] = b[i + 8:i + n]
        i += n
    return out


def look(file, v, song):
    """As a unit looks at it before it gives the file its name."""
    if len(file) != v['size']:
        raise Wrong('%d bytes, and %d were announced' % (len(file), v['size']))
    if v.get('sha256') != hashlib.sha256(song).hexdigest():
        raise Wrong('these are the Stems of another song')
    at = len(HEAD) + 8
    if not file.startswith(HEAD) or file[at - 4:at] != b'mdat':
        raise Wrong('not a Stems file')
    end = len(HEAD) + struct.unpack_from('>I', file, len(HEAD))[0]
    track = boxes(boxes(file[end:])[b'moov'])[b'trak']
    media = boxes(boxes(track)[b'mdia'])
    sizes = boxes(boxes(media[b'minf'])[b'stbl'])[b'stsz']
    n = struct.unpack_from('>I', sizes, 8)[0]
    for size in struct.unpack_from('>%dI' % n, sizes, 12):
        if file[at:at + 16] != MARK:
            raise Wrong('a packet without our mark')
        at += size
    if at != end:
        raise Wrong('its packets do not fill it')
    rate = struct.unpack_from('>I', media[b'mdhd'], 12)[0]
    seconds = struct.unpack_from('>I', boxes(boxes(track)[b'edts'])[b'elst'], 8)[0] / 1000
    if rate != v['rate'] or abs(seconds - v['frames'] / rate) > 0.0015:
        raise Wrong('%.3f s at %d Hz, and %.3f s at %d Hz were announced' % (seconds, rate, v['frames'] / v['rate'], v['rate']))
    return seconds, rate, n


def main():
    for f in (sys.stdout, sys.stderr):
        f.reconfigure(errors='replace')
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument('helper', metavar='HOST:PORT')
    p.add_argument('song', metavar='SONG')
    p.add_argument('out', metavar='OUT.stems')
    p.add_argument('--wait', type=float, default=60, metavar='SECONDS', help='so long for the helper to start, and for a place (60)')
    p.add_argument('--high', action='store_true', help='High quality')
    a = p.parse_args()
    host, _, port = a.helper.rpartition(':')
    began = time.monotonic()
    try:
        while True:
            songs, more = ability(host, int(port))
            if songs:
                break
            if time.monotonic() - began > a.wait:
                raise Wrong(more)
            time.sleep(1)
        print('%s, %s: %d at once and %d ahead, %s' % (more.get('device'), more.get('backend'), songs['at_once'], songs['ahead'], ' and '.join(songs['quality'])), flush=True)
        with open(a.song, 'rb') as f:
            song = f.read()
        start = time.monotonic()
        while True:
            got = ask(host, int(port), song, os.path.splitext(a.song)[1][1:].lower(), a.high)
            if got:
                break
            if time.monotonic() - start > a.wait:
                raise Wrong('it has no place')
            print('   no place now', flush=True)
            time.sleep(2)
        took = time.monotonic() - start
        seconds, rate, packets = look(*got, song)
        with open(a.out + '.part', 'wb') as f:
            f.write(got[0])
        os.replace(a.out + '.part', a.out)
        print('%s: %.1f s of music at %d Hz, %d packets, %.1f MB, %s, made in %.1f s' % (os.path.basename(a.song), seconds, rate, packets, len(got[0]) / 1e6, got[1].get('model'), took))
    except (Wrong, OSError, ValueError, KeyError, struct.error, http.client.HTTPException) as e:
        print('NO STEMS for %s: %s' % (os.path.basename(a.song), e if isinstance(e, Wrong) else '%s: %s' % (type(e).__name__, e)), flush=True)
        return 1


if __name__ == '__main__':
    sys.exit(main())
