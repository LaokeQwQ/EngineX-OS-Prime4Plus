# Auto Tune parameters

Controls are quantised to the reference 8-bit range.

| ID | Meaning | Range | Centre code | Default | Smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | Correction amount | 0 to 100 percent of the detected note correction | 127 and 128 are neutral and dry | 0 percent | 20 ms |
| `CFX_P_PARAM` | Retune speed | 400 ms to 3 ms, exponential | n/a | 34.6 ms | Per detected note |
| `CFX_P_X0` | Scale | major, natural minor, chromatic, major pentatonic, minor pentatonic | n/a | chromatic | Discrete |
| `CFX_P_X1` | Key | F# through F, with C at the centre of the control | n/a | C | Discrete |
| `CFX_P_X2` | Reference tuning | -50 to +50 cents | n/a | 0 cents | Applied to pitch analysis |

Pitch analysis uses a decimated YIN tracker with a 0.004 RMS gate, an 8 ms analysis hop, a two-lag-range integration window, and a 120 ms correction hold through short unvoiced gaps. Low-confidence edge minima and unstable voiced frames do not sustain the hold. The correction then follows the shared Pitch resampler.
