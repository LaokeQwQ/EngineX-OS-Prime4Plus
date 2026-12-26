package bgxsolver

// Marker represents a BeatGridX anchor marker for constant-tempo beatgrids.
type Marker struct {
	T    float64 `json:"t"`
	Beat int     `json:"beat"`
}

// BarPhaseSegment describes a contiguous beat-index range sharing a bar-phase state (v1.3).
type BarPhaseSegment struct {
	StartBeat int     `json:"start_beat"`
	EndBeat   int     `json:"end_beat"`
	Phase     int     `json:"phase"`
	StartT    float64 `json:"start_t"`
	EndT      float64 `json:"end_t"`
}

// Config holds parameters for Global Grid Solver v1.2 / v1.3 / v1.4.
// DefaultV12Config() returns the frozen commit 55fc81c parameters.
// DefaultV13Config() returns the v1.3 parameters.
// DefaultV14Config() returns the v1.4 parameters.
type Config struct {
	FPS           float64
	Meter         int
	EpsMs         float64
	KnotStep      int
	LamTV         float64
	FitThr        float64
	AssignTol     float64
	HuberDelta    float64
	PeakMode      string // "frame" (v1.2/v1.3 default) or "parabolic" (v1.1 default)
	OnsetFloor    float64
	Prior4        float64
	EpsTV         float64 // v1.3 Charbonnier smoothing (default 1e-6)
	RhoRidge      float64 // v1.3 ridge regularization (default 1e-12)
	GammaSlipBars float64 // v1.3 dynamic bar-phase Viterbi penalty in clean-bar units (default 2.5)
}

// DefaultV12Config returns the frozen BeatGridX solver v1.2 parameters (commit 55fc81c).
func DefaultV12Config() Config {
	return Config{
		FPS:        50.0,
		Meter:      4,
		EpsMs:      26.7,
		KnotStep:   16,
		LamTV:      1.0,
		FitThr:     0.4,
		AssignTol:  0.12,
		HuberDelta: 0.008,
		PeakMode:   "frame",
		OnsetFloor: 0.05,
		Prior4:     1.0,
	}
}

// DefaultV13Config returns the BeatGridX solver v1.3 parameters.
// LamTV = 0.5 matches v1.2's effective slope-change penalty after fixing the v1.1/v1.2
// factor-of-2 mismatch between J(beta) and its quadratic majorizer.
func DefaultV13Config() Config {
	return Config{
		FPS:           50.0,
		Meter:         4,
		EpsMs:         26.7,
		KnotStep:      16,
		LamTV:         0.5,
		FitThr:        0.4,
		AssignTol:     0.12,
		HuberDelta:    0.008,
		PeakMode:      "frame",
		OnsetFloor:    0.05,
		Prior4:        1.0,
		EpsTV:         1e-6,
		RhoRidge:      1e-12,
		GammaSlipBars: 2.5,
	}
}

// DefaultV14Config returns the BeatGridX solver v1.4 parameters (metrical-ratio
// candidates, 1-to-1 period-relative peak F1, midpoint contrast, downbeat bar scoring).
func DefaultV14Config() Config {
	return DefaultV13Config()
}

// DefaultV15Config returns the BeatGridX solver v1.5 parameters (octave candidates
// with 1-to-1 period-relative peak F1 and full v1.3 spline/meter pipeline).
func DefaultV15Config() Config {
	return DefaultV13Config()
}

// SolverInfo carries diagnostic metadata matching the BeatGridX Python solver dictionary.
type SolverInfo struct {
	Version                             string            `json:"version,omitempty"`
	PhaseS                              float64           `json:"phase_s,omitempty"`
	PeriodS                             float64           `json:"period_s,omitempty"`
	PeakF                               float64           `json:"peak_f,omitempty"`
	V14Score                            *float64          `json:"v14_score,omitempty"`
	T4TStat                             *float64          `json:"t4_tstat,omitempty"`
	DynamicFlag                         *bool             `json:"dynamic_flag,omitempty"`
	BarPosMeans                         []float64         `json:"bar_pos_means,omitempty"`
	BarMargin                           *float64          `json:"bar_margin,omitempty"`
	BarHalfBarRatio                     *float64          `json:"bar_halfbar_ratio,omitempty"`
	V11Fallback                         string            `json:"v11,omitempty"`
	V11D95Ms                            *float64          `json:"v11_D95_ms,omitempty"`
	V11Dynamic                          *bool             `json:"v11_dynamic,omitempty"`
	V11EpsMs                            *float64          `json:"v11_eps_ms,omitempty"`
	V11NAssigned                        *int              `json:"v11_n_assigned,omitempty"`
	V11ConstPhaseS                      *float64          `json:"v11_const_phase_s,omitempty"`
	V11ConstPeriodS                     *float64          `json:"v11_const_period_s,omitempty"`
	V11DynValid                         *bool             `json:"v11_dyn_valid,omitempty"`
	MeterScores                         map[int]float64   `json:"meter_scores,omitempty"`
	MeterHat                            *int              `json:"meter_hat,omitempty"`
	BarAbstain                          *bool             `json:"bar_abstain,omitempty"`
	BarAbstainReason                    *string           `json:"bar_abstain_reason,omitempty"`
	DownbeatsMeter                      []float64         `json:"downbeats_meter,omitempty"`
	BarPhaseSlips                       *int              `json:"bar_phase_slips,omitempty"`
	BarPhaseBoundaryUnidentifiableBeats *int              `json:"bar_phase_boundary_unidentifiable_beats,omitempty"`
	BarPhaseSegments                    []BarPhaseSegment `json:"bar_phase_segments,omitempty"`
	V13MMMaxIncrease                    *float64          `json:"v13_mm_max_increase,omitempty"`
}

// Result is the BeatGridX solver output matching the Python dict schema.
type Result struct {
	BPM       *float64   `json:"bpm"`
	Beats     []float64  `json:"beats"`
	Downbeats []float64  `json:"downbeats"`
	Markers   []Marker   `json:"markers"`
	Solver    SolverInfo `json:"solver"`
	Error     *string    `json:"error"`
}
