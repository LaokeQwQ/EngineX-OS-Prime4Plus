"""#464: compare isolated impulse trains captured digitally, without peak normalization.

Input is a stereo WAV of regularly spaced isolated impulses. Provide the expected
spacing in seconds at the recorded playback speed. Omit leading/trailing silence.
"""
import argparse
import json
from pathlib import Path

import numpy as np
from scipy.io import wavfile
from scipy.signal import find_peaks, resample_poly


def db(value):
    return round(float(20 * np.log10(max(value, 1e-12))), 3)


def measure(path, spacing):
    rate, data = wavfile.read(path)
    if data.ndim != 2 or data.shape[1] != 2 or not (0.05 <= spacing <= 5):
        raise ValueError("expected stereo and 0.05–5 seconds between impulses")
    if data.dtype.kind == "i":
        data = data.astype(float) / (2 ** (data.dtype.itemsize * 8 - 1))
    elif data.dtype.kind != "f":
        raise ValueError("use signed PCM or float")
    if not np.isfinite(data).all() or not np.any(data):
        raise ValueError("invalid or silent capture")
    result = {"rate_hz": rate, "channels": []}
    period = spacing * rate
    for samples in data.T:
        amplitude = np.abs(samples)
        peak = amplitude.max()
        indices, _ = find_peaks(amplitude, height=peak * .35, distance=int(period * .7))
        if len(indices) < 9 or np.any(np.abs(np.diff(indices) - period) > .05 * period):
            raise ValueError("need at least nine evenly spaced impulses per channel")
        # Separate the immediate filter response from distant inter-pulse ripple.
        span = int(.4 * period)
        indices = indices[(indices >= span) & (indices + span < samples.size)]
        if len(indices) < 9:
            raise ValueError("need nine complete windows")
        positions = np.arange(-span, span)
        windows = samples[indices[:, None] + positions]
        near = int(.003 * rate)
        def rms(mask):
            return [db(np.sqrt(np.mean(part ** 2))) for part in np.array_split(windows[:, mask], 3)]
        # Overlap chunks so the interpolation filter sees across all seams.
        oversampled = 0.
        for start in range(0, samples.size, rate):
            seg = samples[max(0, start - 64):start + rate + 64]
            up = resample_poly(seg, 4, 1)
            valid = up[4 * min(start, 64):4 * (min(start, 64) + rate)]
            oversampled = max(oversampled, np.abs(valid).max())
        result["channels"].append({
            "windows": len(indices), "sample_peak_dbfs": db(peak),
            "estimated_4x_peak_dbfs": db(oversampled),
            "pre_rms_dbfs": rms((positions >= -near) & (positions < 0)),
            "post_rms_dbfs": rms((positions > 0) & (positions <= near)),
            "between_rms_dbfs": rms(np.abs(positions) > near),
        })
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("spacing", type=float)
    parser.add_argument("captures", type=Path, nargs="+")
    args = parser.parse_args()
    print(json.dumps([{"file": p.name, **measure(p, args.spacing)} for p in args.captures], indent=2))
