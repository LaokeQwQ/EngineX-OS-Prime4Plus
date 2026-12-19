import json, os, subprocess, sys, numpy as np
W = '/root/build/offset-engine-h2'
RUN = [W + '/runtime/ld-linux-armhf.so.3', '--library-path', W + '/runtime']
SECS = ['3.000', '7.4', '11.111', '15.5']
for p in [l.strip() for l in open(sys.argv[1]) if l.strip()]:
    lin = '/root/build/oe-lead-cmp/lin.f32'
    r = subprocess.run(RUN + [W + '/bin/engine-decode', p, lin], capture_output=True, text=True)
    meta = json.loads(r.stdout.strip().splitlines()[-1]); ch = meta['channels']
    L = np.fromfile(lin, '<f4'); L = L[:len(L) // ch * ch].reshape(-1, ch).mean(1).astype(np.float64)
    s = subprocess.run(RUN + ['/root/build/oe-lead-bin/engine-seek', p, '/root/build/oe-lead-cmp/sk'] + SECS, capture_output=True, text=True)
    for line in s.stdout.strip().splitlines():
        j = json.loads(line)
        x = np.fromfile('/root/build/oe-lead-cmp/sk-%d.f32' % j['k'], '<f4').astype(np.float64)
        skip = 4608  # past the decoder's warm-up after a flush
        q = x[skip:skip + 2048]
        rep = j['reported_first_sample']
        lo = max(0, rep + skip - 88200); hi = min(len(L) - len(q), rep + skip + 88200)
        # exact search: smallest max-abs difference (normalised xcorr only to shortlist)
        seg = L[lo:hi + len(q)]
        c = np.correlate(seg, q, 'valid') / (np.sqrt(np.convolve(seg * seg, np.ones(len(q)), 'valid')) * np.linalg.norm(q) + 1e-12)
        cand = np.argsort(c)[-20:]
        best = min(cand, key=lambda i: np.abs(seg[i:i + len(q)] - q).max())
        actual = lo + int(best) - skip
        md = float(np.abs(seg[best:best + len(q)] - q).max())
        print(json.dumps({'file': os.path.basename(p), 'req': j['request_samples'], 'reported': rep, 'actual': actual,
                          'err': actual - rep, 'req_err': actual - j['request_samples'], 'maxdiff': round(md, 6)}), flush=True)
