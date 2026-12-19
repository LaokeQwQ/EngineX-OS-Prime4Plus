package offsetengine

import (
	"math"
	"sort"
)

// Observation is one track of a library: its header facts and the alignment of the source program's stored waveform
// with a raw decode (every frame decoded, nothing trimmed: go-mp3, or a lossless decoder).
type Observation struct {
	Key   string
	Facts Facts
	Match WaveformMatch
}

// Behaviour is one element of the MP3 atom lattice: the source drops a·F + b·D + c·P.
type Behaviour Atom

func (b Behaviour) String() string {
	s := ""
	for _, a := range []struct {
		atom Atom
		name string
	}{{AtomF, "F"}, {AtomD, "D"}, {AtomP, "P"}} {
		if Atom(b)&a.atom != 0 {
			if s != "" {
				s += "+"
			}
			s += a.name
		}
	}
	if s == "" {
		return "0"
	}
	return s
}

// ClassPosterior is the library's posterior over the source behaviour of one header class.
type ClassPosterior struct {
	Class       string
	Files       int
	Informative int
	Best        Behaviour
	PBest       float64
	Second      Behaviour
	PSecond     float64
	Deviating   []string // informative files whose evidence sits on another candidate (per-file inconsistency)
}

// SolveLibrary infers, per MP3 header class, which atoms the source program trims, from waveform evidence pooled over
// the library. phase is the source waveform's constant lag against its own decode (measured on lossless tracks of the
// same library, where nothing is trimmed). No training, no prior: every lattice element starts equal.
func SolveLibrary(obs []Observation, phase float64) []ClassPosterior {
	by := map[string][]Observation{}
	for _, o := range obs {
		if o.Facts.Format == "mp3" {
			by[o.Facts.Class()] = append(by[o.Facts.Class()], o)
		}
	}
	var out []ClassPosterior
	for class, os := range by {
		cp := ClassPosterior{Class: class, Files: len(os)}
		logp := map[Behaviour]float64{}
		for b := Behaviour(0); b < 8; b++ {
			for _, o := range os {
				if !o.Match.Informative() {
					continue
				}
				// measured: source timeline minus raw decode = -trim(source) (+ phase)
				r := (o.Match.Shift - phase) + float64(trim(Atom(b), o.Facts))
				logp[b] += studentLog(r, o.Match.Sigma())
			}
		}
		for _, o := range os {
			if o.Match.Informative() {
				cp.Informative++
			}
		}
		type kv struct {
			b Behaviour
			v float64
		}
		var all []kv
		mx := math.Inf(-1)
		for b, v := range logp {
			all = append(all, kv{b, v})
			mx = math.Max(mx, v)
		}
		z := 0.0
		for _, e := range all {
			z += math.Exp(e.v - mx)
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].v != all[j].v {
				return all[i].v > all[j].v
			}
			return all[i].b < all[j].b // equal evidence: the simplest behaviour first
		})
		cp.Best, cp.PBest = all[0].b, math.Exp(all[0].v-mx)/z
		if len(all) > 1 {
			cp.Second, cp.PSecond = all[1].b, math.Exp(all[1].v-mx)/z
		}
		for _, o := range os {
			if !o.Match.Informative() {
				continue
			}
			m := o.Match.Shift - phase
			pred := -float64(trim(Atom(cp.Best), o.Facts))
			if math.Abs(m-pred) <= 6*o.Match.Sigma()+0.5 {
				continue
			}
			for b := Behaviour(0); b < 8; b++ {
				if b != cp.Best && math.Abs(m+float64(trim(Atom(b), o.Facts))) <= 2*o.Match.Sigma()+0.5 {
					cp.Deviating = append(cp.Deviating, o.Key)
					break
				}
			}
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Class < out[j].Class })
	return out
}

// studentLog is a Student-t (3 degrees of freedom) log density with a small uniform outlier floor over ±200 ms.
func studentLog(r, sigma float64) float64 {
	const nu = 3.0
	z := r / sigma
	t := lgamma((nu+1)/2) - lgamma(nu/2) - 0.5*math.Log(nu*math.Pi) - math.Log(sigma) - (nu+1)/2*math.Log1p(z*z/nu)
	return math.Log(0.98*math.Exp(t) + 0.02/17640)
}

func lgamma(x float64) float64 { v, _ := math.Lgamma(x); return v }
