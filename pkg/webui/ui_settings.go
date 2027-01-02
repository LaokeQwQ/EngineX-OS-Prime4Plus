package webui

// Deck UI settings read by the QML in the UI packs (tools/ui-mod) and by
// engine_ui_hook.c, which only understands this key=value file.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/mods"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Build metadata injected at link time via -ldflags:
//
//	-X github.com/Cd1s/EngineX-OS/pkg/webui.BuildTag=...
//	-X github.com/Cd1s/EngineX-OS/pkg/webui.BuildTrack=...
//	-X github.com/Cd1s/EngineX-OS/pkg/webui.ReleaseBuild=1
var (
	BuildTag     string
	BuildTrack   = "dev"
	ReleaseBuild string
)

func currentBuildTag() string {
	if ReleaseBuild == "1" {
		return ""
	}
	if tag := strings.TrimSpace(BuildTag); tag != "" {
		return tag
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev string
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && s.Value != "" {
			rev = s.Value
			if len(rev) > 7 {
				rev = rev[:7]
			}
			break
		}
	}
	if rev == "" {
		return ""
	}
	track := strings.TrimSpace(os.Getenv("ENGINEX_BUILD_TRACK"))
	if track == "" {
		track = strings.TrimSpace(BuildTrack)
	}
	if track == "" {
		track = "dev"
	}
	return track + " " + rev
}

// uiCapabilities describes hardware-gated EngineX features derived from the
// device-tree board prefix (never Engine's Config.device.isPlayer).
type uiCapabilities struct {
	Mixer            bool `json:"mixer"`
	FourDeck         bool `json:"fourDeck"`
	AutoLoopKnob     bool `json:"autoLoopKnob"`
	BeatJumpPads     bool `json:"beatJumpPads"`
	TrackSkipKeys    bool `json:"trackSkipKeys"`
	ParameterButtons bool `json:"parameterButtons"`
	StemsEq          bool `json:"stemsEq"`
	LineInAux        bool `json:"lineInAux"`
	// StagelinqTimeout: the StageLinQ peer expiry site the UI hook can lengthen exists only in the
	// newer 32-bit Engine (stagelinq-timeout, test_stagelinq_wlan.c). Offered on its two models that
	// have no network socket and were asked for: SC LIVE 4 and SC LIVE 2 (#577).
	StagelinqTimeout bool `json:"stagelinqTimeout"`
	Gen2             bool `json:"gen2"`
	RemoteStems      bool `json:"remoteStems"`
	JogWheel         bool `json:"jogWheel"`
	SDHighSpeed      bool `json:"sdHighSpeed"`
	// TrackGain: Track Gain on Load is enabled across all 16 EngineX models (trackGainBoardOn in track_gain.go /
	// sc_tg_board_find in trackgain.h): Gen-2 armhf mixers, Gen-1 armhf mixers, Gen-2 AZ04 64-bit mixers, and Gen-1
	// standalone players (digital per-deck smoother in hook_master_output). Unknown board codes refuse with 501.
	TrackGain  bool `json:"trackGain"`
	APFSShadow bool `json:"apfsShadow"`
	DVS        bool `json:"dvs"`
	// DVSDecks: the decks that have an input for a turntable (Deck 1 only, Deck 1 and Deck 2, or all four).
	DVSDecks int `json:"dvsDecks"`
	// DVSMics: Deck 2's turntable is on the microphone inputs, which are silent while it uses DVS (dvsMicBoards).
	DVSMics bool `json:"dvsMics"`
	// OutputEQ: EngineX's own Output EQ (#511) on a mixer's Main output. Not on the 64-bit models: their Engine shows its own
	// (Settings > Mixer), and two in a row would move every band twice. OutputEQBooth: the models
	// whose second output pair is measured to be Booth (bluetoothLayers). MicFX: EngineX's own Mic FX (#493), SC LIVE 2 / SC LIVE 4 and the
	// Mixstreams (#589).
	OutputEQ      bool `json:"outputEq"`
	OutputEQBooth bool `json:"outputEqBooth"`
	MicFX         bool `json:"micFx"`
	// MicFX2: a second microphone with a Mic FX setting of its own. SC LIVE 4 only: the SC LIVE 2 and the Mixstreams have one microphone input.
	MicFX2 bool `json:"micFx2"`
	// MicEchoBeats: the official microphone echo can follow the lead deck's beat (#547), on the models whose Engine has it open for everybody.
	MicEchoBeats bool `json:"micEchoBeats"`
	// HeadphoneGain: EngineX's own Headphone Gain (#540, headphoneGainBoards), where Engine mixes the headphones itself.
	HeadphoneGain bool `json:"headphoneGain"`
	// StemsFX: EngineX's own Stems FX pads (#511). The 64-bit models have Engine's.
	StemsFX bool `json:"stemsFx"`
	// Pads: performance pads of a deck, 4 or 8. EngineStemsFX: Engine's own Stems FX.
	Pads          int  `json:"pads"`
	EngineStemsFX bool `json:"engineStemsFx"`
	// FaderFXKeys: the unit has its own Fader FX buttons (PRIME 4 G2, SYSTEM ONE), so there is no Fader Echo switch of ours.
	FaderFXKeys bool `json:"faderFxKeys"`
	// ChannelFX: every channel has its own effect, which FX Off on Track Load switches off (#468). The other mixers share two effect units.
	ChannelFX bool `json:"channelFx"`
	// ComputerMode: Engine's own Computer Mode, which the unit can start in (#571).
	ComputerMode bool `json:"computerMode"`
}

func boardCapabilities(board string) uiCapabilities {
	if board == "" {
		return uiCapabilities{
			Mixer:            true,
			FourDeck:         true,
			AutoLoopKnob:     true,
			TrackSkipKeys:    true,
			ParameterButtons: true,
			StemsEq:          true,
			RemoteStems:      true,
			JogWheel:         true,
			SDHighSpeed:      true,
			TrackGain:        true,
			DVS:              true,
			DVSDecks:         4,
			OutputEQ:         true,
			StemsFX:          true,
			Pads:             8,
			ChannelFX:        true,
		}
	}
	isPlayer := playerBoards[board]
	isMixstream := mixstreamBoards[board]
	isAZ04 := az04Boards[board]
	return uiCapabilities{
		Mixer:            !isPlayer,
		FourDeck:         fourDeckBoards[board],
		AutoLoopKnob:     !isMixstream,
		BeatJumpPads:     isMixstream,
		TrackSkipKeys:    !noTrackSkipKeyBoards[board],
		ParameterButtons: parameterButtonBoards[board],
		StemsEq:          !isPlayer,
		LineInAux:        board == "SCLIVE4",
		StagelinqTimeout: board == "SCLIVE4" || board == "SCLIVE2",
		Gen2:             dataBundleBoards[board],
		RemoteStems:      true,
		JogWheel:         !isPlayer && !motorizedBoards[board],
		SDHighSpeed:      !isAZ04,
		TrackGain:        trackGainBoardOn(board),
		APFSShadow:       isAZ04,
		DVS:              dvsBoards[board],
		DVSDecks:         dvsDecks(board),
		DVSMics:          dvsMicBoards[board],
		OutputEQ:         !isPlayer && !isAZ04,
		OutputEQBooth:    slices.Index(bluetoothLayers(board), "Booth") == 1,
		MicFX:            board == "SCLIVE4" || board == "SCLIVE2" || isMixstream,
		MicFX2:           board == "SCLIVE4",
		MicEchoBeats:     isAZ04,
		HeadphoneGain:    headphoneGainBoards[board],
		StemsFX:          !isAZ04,
		Pads:             padsPerDeck(board),
		EngineStemsFX:    isAZ04,
		FaderFXKeys:      isAZ04,
		ChannelFX:        !isPlayer && !sharedFXBoards[board],
		ComputerMode:     computerModeBoard(board),
	}
}

// padsPerDeck: PRIME GO / GO+, SC LIVE 2 and the Mixstreams have four pads a deck, every other model eight (Engine's hardwarePadsCount).
func padsPerDeck(board string) int {
	switch board {
	case "PRIMEGO", "PRIMEGOPLUS", "SCLIVE2", "MIXSTREAMPRO", "MIXSTREAMPROPLUS", "MIXSTREAMPROGO":
		return 4
	}
	return 8
}

// deviceCapabilities derives hardware capabilities from /sys/firmware/devicetree/base/compatible.
// Off a deck (no compatible entries) it keeps boardCapabilities("") defaults; on a deck with a
// present but unrecognized board code, TrackGain is disabled so unknown models refuse with 501.
func deviceCapabilities(compat []string) uiCapabilities {
	if board := imagePrefix(compat); board != "" {
		return boardCapabilities(board)
	}
	caps := boardCapabilities("")
	if len(compat) > 0 {
		caps.TrackGain = false
	}
	return caps
}

const (
	defaultUIDir           = "/data/enginex/ui"
	maxTrackedWriteClients = 64
)

var (
	uiThemes       = []string{"stock", "gothic-void", "cyber-booth", "aurora-nebula", "sakura-night", "custom"}
	uiThemeAliases = map[string]string{
		"club-oled":     "gothic-void",
		"cyber-neon":    "cyber-booth",
		"pioneer-pro":   "aurora-nebula",
		"emerald-pulse": "aurora-nebula",
		"crimson-booth": "sakura-night",
	}
	uiBootAnims = []string{"stock", "cyber", "vinyl", "minimal", "custom"}
)

// writeSeqTracker enforces monotonic per-client write ordering under the caller's write lock,
// preventing a delayed or timed-out POST from overwriting a newer committed setting.
type writeSeqTracker struct {
	seqs  map[string]int64
	order []string
}

func parseClientWriteSeq(r *http.Request) (clientID string, seq int64, ok bool) {
	clientID = strings.TrimSpace(r.Header.Get("X-UI-Client-Id"))
	raw := strings.TrimSpace(r.Header.Get("X-UI-Write-Seq"))
	if clientID == "" || raw == "" || len(clientID) > 64 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return clientID, n, true
}

func (t *writeSeqTracker) stale(clientID string, seq int64) bool {
	if clientID == "" || seq <= 0 || t.seqs == nil {
		return false
	}
	last, ok := t.seqs[clientID]
	return ok && seq <= last
}

func (t *writeSeqTracker) record(clientID string, seq int64) {
	if clientID == "" || seq <= 0 {
		return
	}
	if t.seqs == nil {
		t.seqs = make(map[string]int64)
	}
	if last, ok := t.seqs[clientID]; ok {
		if seq > last {
			t.seqs[clientID] = seq
		}
		return
	}
	if len(t.order) >= maxTrackedWriteClients {
		evict := t.order[0]
		t.order = t.order[1:]
		delete(t.seqs, evict)
	}
	t.order = append(t.order, clientID)
	t.seqs[clientID] = seq
}

var (
	uiLanguages       = []string{"en", "zh-Hans", "zh-Hant", "es"}
	uiKeyboardLayouts = []string{"en_US"}
	uiWaveforms       = []string{"denon", "rgb", "3band", "blue"}
	// Built-in services migrate on by default; personal cloud storage requires an explicit opt-in.
	uiServices       = []string{"tidal", "netease", "spotify", "deezer", "soundcloud", "beatport", "applemusic"}
	allUIServices    = append(slices.Clone(uiServices), providers.GoogleDrive, providers.OneDrive)
	uiQualities      = []string{qualityFLAC, quality320k}
	uiSpotifySources = []string{"auto", "deezer", "netease", "beatport", "applemusic", "soundcloud"}
	uiNeteaseModes   = []string{neteaseOfficial, neteaseDeemix}
	uiStemsTargets   = []string{"official", "auto", "lan", "server", "local"}
	// #507: Stems quality for LAN/Server htdemucs renders. Standard (htdemucs) is the default and is never written.
	uiStemsQualities = []string{stemsQualityStandard, stemsQualityHigh}
	// TIDAL logs in through Engine's own flow against TIDAL's servers.
	loginServices = []string{"netease", "spotify", "deezer", "soundcloud", "beatport", "applemusic", providers.GoogleDrive, providers.OneDrive}

	uiStreamSortRoles  = []string{"default", "bpm", "key", "rating", "song", "artist", "length", "dateImported", "genre", "comment", "year"}
	uiStreamSortOrders = []string{"asc", "desc"}
	uiSyncGuardPcts    = []int{0, 10, 15, 20}
	// StageLinQ Timeout in s; 5 is Engine's own, the only ones the UI hook writes are the others.
	uiStagelinqTimeouts = []int{5, 10, 15, 20, 30}
	uiFineTempoRanges   = []int{1, 2, 4, 6, 8}
	uiGlideRates        = []float64{0.5, 1, 2, 5, 10, 15} // Glide to Original Tempo: BPM change per bar
	// UI Scale presets: the QML mod scales the loaded UI live (EmbeddedMain uiLoader).
	uiUIScales = []int{110, 105, 100, 95, 90, 85, 80, 75}
	// Keep style order stable across upgrades. Engine names are accepted only for legacy clients.
	uiPioneerFxModes     = []string{"off", "spiral", "pitch_echo", "slip_roll", "dub_echo", "space", "filter", "jet", "crush", "echo", "noise", "pitch", "reverb", "sweep", "gate_comp", "auto_tune", "low_cut_echo", "mobius_saw"}
	uiColorFxEngines     = []string{"classic", "new"}
	uiColorFxSlots       = []string{"all", "per_sweep", "filter", "noise", "echo", "wash", "reverb"}
	uiPioneerFxOverrides = uiPioneerFxModes // a Sweep FX button's own style: off or one of the global styles
	// Per-button Color FX matrix for PRIME 4+'s 4 physical Sweep FX buttons (Filter, Echo, Wash, Noise).
	uiColorFxSlotStyleDefaults = []string{"stock", "stock", "stock", "stock"}
	uiColorFxSlotStyles        = append([]string{"stock"}, uiPioneerFxModes[1:]...)
	uiGitHubMirrors            = []string{"auto", "gh-proxy", "off"}
	uiImeModes                 = []string{"native", "zh"}
	uiShadowModes              = []string{"auto", "engine", "cdj"}
	uiRbLibraryViews           = []string{"folders", "merged", "device", "onelibrary"}
	uiFxTimeModes              = []string{"beats", "ms"}
	uiFxSelectTimeouts         = []int{0, 1500, 3000, 5000, 8000}
	uiFxKnobSteps              = []int{1, 2, 3, 4, 6}
	uiFanModes                 = []string{"auto", "cool", "quiet", "max"}
	uiPerfProfiles             = []string{"balanced", "performance", "cool"}
	uiReverbOffTails           = []string{"off", "5-8s", "8-12s", "follow"}
	uiJogNudgeCurves           = []string{"stock", "cdj"}
	uiStemsEqPasts             = []string{"louder", "only"}     // #541
	uiStemsHomes               = []string{"library", "enginex"} // #545
	uiStemsComputers           = []string{stemsComputersOne, stemsComputersAll}
	uiJogNudgeMaxes            = []string{"100", "150", "200"}
	uiSrcModes                 = []string{"sinc", "cubic", "direct"}
	uiTrackSounds              = []string{"clean", "stock"} // #464
	uiPhonoModes               = []string{"line", "1.228v", "0.316v", "2mv", "5mv", "10mv", "20mv"}
	uiMixstreamFxDefaults      = []string{"Echo", "Flanger", "Delay", "Phaser"}
	// All 26 Engine Beat FX, spelled exactly as Engine's MainFxCollection names them (case-sensitive).
	uiMixstreamFxChoices = []string{
		"Echo", "Echo Out", "Swell Verb", "Delay", "Flanger", "Phaser", "Hold Echo", "Ping Pong", "Recycler",
		"Roll", "Stutter Out", "Riser", "Pitch Down", "Scale Down", "Reverb", "LFO Verb", "Reverb Drop",
		"Reverse Verb", "Reverb Rise", "Flanger (-)", "Flex Gate", "BeatBreak", "LFO Filter", "Backspin",
		"Brake", "Crush",
	}
	// deckBarAction (#381): what the deck control row's empty gap on Mixstream Pro holds. slip is the on-screen SLIP
	// button (default), beatjump the inline x1/2 and x2 buttons, off leaves the stock gap.
	uiDeckBarActions       = []string{"slip", "beatjump", "off"}
	uiDeckBarActionDefault = "slip"
	// trackGain: Track Gain on Load. The level a freshly loaded track is brought to with the channel's LEVEL trim on
	// the printed "0" mark: -9 LUFS plus 0, -3 or -6 dB of headroom. off (default) leaves every channel at gain 1.0.
	uiTrackGains       = []string{"off", "0", "-3", "-6"}
	uiTrackGainDefault = "off"
	uiDVSModes         = []string{"off", "auto", "serato", "traktor", "pioneer"}
	uiDVSDefault       = "off"
	uiDVSStartDefault  = 10
	uiDVSStartMax      = 30
	// readOnlyMedia (#466, #477): how removable USB/SD drives mount.
	// normal (default): mount every USB/SD at once, as the official software does;
	// ask: prompt on the deck on insert (10 s, then as the DJ answered for this drive before);
	// always: mount every USB/SD read-only without prompting.
	// Until 5.4.0.5 the default was ask, and the question lay outside the picture on every model but one: each drive came 10 s late.
	uiReadOnlyMediaModes   = []string{"ask", "always", "normal"}
	uiReadOnlyMediaDefault = "normal"
	// profileLoadMode controls the stock drive-profile prompt. Ask is the
	// default; the automated paths still use LoadApplicationProfile.
	uiProfileLoadModes   = []string{"ask", "always_yes", "always_no"}
	uiProfileLoadDefault = "ask"
	// padModeSlots (#381): the four Pad Mode slots, each a pad mode name or Default (the stock mode of that slot).
	uiPadModeSlotDefaults = []string{"Default", "Default", "Default", "Default"}
	uiPadModeSlotChoices  = []string{"Default", "CUES", "LOOPS", "AUTO", "ROLL", "SLICER", "FIXED", "SAMPLER", "STEMS", "BEAT_JUMP", "CUSTOM"}
	// customPads (#573): what each pad does in the pad mode "Custom": pads 1-8 of the left deck, then of the right one, which counts only
	// with customPadsSplit. Four-pad decks have 5-8 on their second page. The same list is PAD_JOBS in tools/ui-mod/build_packs.py.
	uiPadLengths        = []string{"1/32", "1/16", "1/8", "1/4", "1/2", "1", "2", "4", "8", "16", "32", "64"}
	uiPadRolls          = []string{"1/32", "1/16", "1/8", "1/4T", "1/4", "1/2T", "1/2", "1T", "1", "2", "4"}
	uiPadStemRolls      = []string{"1/32", "1/16", "1/8", "1/4", "1/2", "1"}
	uiCustomPadJobs     = customPadJobs()
	uiCustomPadDefaults = slices.Repeat([]string{"CUE1", "LOOP_4", "STEM_DRUMS", "STEM_VOCAL", "CUE2", "ROLL_1/2", "JUMP_BACK", "JUMP_FWD"}, 2)
	// Stock Search.qml menuRoles order (5.3.0 & 5.0.4). Embedded Engine resets search
	// constraints to Title + Artist on every start; settings.conf persists custom selections.
	uiSearchFields        = []string{"song", "artist", "album", "length", "key", "comment", "bpm", "genre", "label", "year", "dateImported", "filename"}
	uiDefaultSearchFields = []string{"song", "artist"}
)

func parseReadOnlyMedia(val string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "ask":
		return "ask", true
	case "always", "1", "true":
		return "always", true
	case "normal", "0", "false":
		return "normal", true
	default:
		return "", false
	}
}

// migrateReadOnlyMediaLocked rewrites legacy boolean read_only_media values
// (1/true -> always, 0/false -> the default normal, omitted) in settings.conf without
// disturbing any other line. Must be called with uiMu held.
func (s *Server) migrateReadOnlyMediaLocked() {
	confPath := filepath.Join(s.uiDir(), "settings.conf")
	b, err := os.ReadFile(confPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(b), "\n")
	changed := false
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && key == "read_only_media" {
			low := strings.ToLower(strings.TrimSpace(val))
			switch low {
			case "1", "true":
				out = append(out, "read_only_media=always")
				changed = true
				continue
			case "0", "false":
				changed = true
				continue
			}
		}
		out = append(out, line)
	}
	if !changed {
		return
	}
	text := strings.Join(out, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_ = writeSettingsWithBackstop(s.uiDir(), confPath, []byte(text), 0o644)
}

func parseSearchFields(val string) ([]string, bool) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return slices.Clone(uiDefaultSearchFields), true
	}
	seen := make(map[string]bool)
	for _, part := range strings.Split(trimmed, ",") {
		p := strings.TrimSpace(part)
		if p == "" || !slices.Contains(uiSearchFields, p) {
			return nil, false
		}
		seen[p] = true
	}
	if len(seen) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(seen))
	for _, role := range uiSearchFields {
		if seen[role] {
			out = append(out, role)
		}
	}
	return out, true
}

type searchFieldsCacheEntry struct {
	raw   string
	roles []string
}

var searchFieldsFileCache atomic.Pointer[searchFieldsCacheEntry]

// parseSearchFieldsFile parses the search_fields= value from settings.conf into
// canonical uiSearchFields order. All callers treat uiSettings.SearchFields as
// read-only (saveUI joins/compares, uiStatus marshals JSON, uiUpdate replaces the
// slice header); caching the last parsed raw string lock-free gives zero heap
// allocations on repeated unchanged custom settings loads.
func parseSearchFieldsFile(val string) []string {
	if val == "" {
		return uiDefaultSearchFields
	}
	if cached := searchFieldsFileCache.Load(); cached != nil && cached.raw == val {
		return cached.roles
	}
	var seen uint64
	count := 0
	for s := val; ; {
		part, rest, found := strings.Cut(s, ",")
		if idx := slices.Index(uiSearchFields, strings.TrimSpace(part)); idx >= 0 && idx < 64 {
			bit := uint64(1) << uint(idx)
			if seen&bit == 0 {
				seen |= bit
				count++
			}
		}
		if !found {
			break
		}
		s = rest
	}
	res := uiDefaultSearchFields
	if count > 0 {
		out := make([]string, 0, count)
		for i, role := range uiSearchFields {
			if seen&(uint64(1)<<uint(i)) != 0 {
				out = append(out, role)
			}
		}
		if !slices.Equal(out, uiDefaultSearchFields) {
			res = out[:len(out):len(out)]
		}
	}
	if len(val) <= 256 {
		searchFieldsFileCache.Store(&searchFieldsCacheEntry{
			raw:   strings.Clone(val),
			roles: res,
		})
	}
	return res
}

// parseChoiceList reads a comma-separated list of exactly count entries, each one of choices.
func parseChoiceList(val string, count int, choices []string) ([]string, bool) {
	parts := strings.Split(val, ",")
	if len(parts) != count {
		return nil, false
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if !slices.Contains(choices, p) {
			return nil, false
		}
		out[i] = p
	}
	return out, true
}

func parseMixstreamFx(val string) ([]string, bool) {
	return parseChoiceList(val, len(uiMixstreamFxDefaults), uiMixstreamFxChoices)
}

func customPadJobs() []string {
	jobs := []string{"NONE"}
	for n := 1; n <= 8; n++ {
		jobs = append(jobs, "CUE"+strconv.Itoa(n))
	}
	with := func(kind string, of []string) {
		for _, n := range of {
			jobs = append(jobs, kind+n)
		}
	}
	parts := []string{"VOCAL", "MELODY", "BASS", "DRUMS"}
	with("LOOP_", uiPadLengths)
	with("ROLL_", uiPadRolls)
	jobs = append(jobs, "JUMP_BACK", "JUMP_FWD") // by the length set on the deck
	with("JUMP_BACK_", uiPadLengths)
	with("JUMP_FWD_", uiPadLengths)
	with("STEM_", append(slices.Clone(parts), "ACAPELLA", "INSTRUMENTAL")) // only the vocal; all but the vocal
	with("STEMFX_", parts)
	// Append only: the deck sends one-based job indices over the pad bus.
	// The two stem rolls have fixed lengths, independent of the deck's Roll page.
	with("VOCAL_ROLL_", uiPadStemRolls)
	with("DRUM_ROLL_", uiPadStemRolls)
	with("AUTO_BUILD_UP_", []string{"4", "8", "16", "32"})
	with("LAST_WORD_", []string{"1/4", "1/2", "1", "2", "3", "4"})
	with("STEM_RELAY_", []string{"VOCAL", "DRUMS", "BASS", "MELODY", "MASHUP"})
	return jobs
}

func parseCustomPads(val string) ([]string, bool) {
	return parseChoiceList(val, len(uiCustomPadDefaults), uiCustomPadJobs)
}

func parsePadModeSlots(val string) ([]string, bool) {
	return parseChoiceList(val, len(uiPadModeSlotDefaults), uiPadModeSlotChoices)
}

const (
	qualityFLAC = "flac"
	quality320k = "320k"

	stemsQualityStandard = "standard"
	stemsQualityHigh     = "high"

	// NetEase tracks download from NetEase itself, which works with nothing but a
	// NetEase login. Deemix mode tries the deck's Deemix first to spare the
	// account's monthly download quota, and falls back to NetEase.
	neteaseOfficial = "official"
	neteaseDeemix   = "deemix"
)

type usbPrepareStatus struct {
	State string `json:"state,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Done  int    `json:"done,omitempty"`
	Total int    `json:"total,omitempty"`
	Error string `json:"error,omitempty"`
	// Mount: the preparing drive's mount point (rb-bridge's status), the id of its Source list row.
	// The deck blocks only that row; a status without it blocks none (#5404).
	Mount string `json:"mount,omitempty"`
}

type uiSettings struct {
	CloudAvailable         []string          `json:"cloudAvailable"`
	SpotifySource          string            `json:"spotifySource"`
	EngineLighting         bool              `json:"engineLighting"` // Stock lighting switch; opt in, saved independently of Engine shutdown.
	SoundSwitchQuickAccess bool              `json:"soundSwitchQuickAccess"`
	USBPreparing           bool              `json:"usbPreparing,omitempty"`
	USBPrepare             *usbPrepareStatus `json:"usbPrepare,omitempty"`
	Version                string            `json:"version,omitempty"`
	Quality                string            `json:"quality"`
	NeteaseMode            string            `json:"neteaseMode"`
	StemsTarget            string            `json:"stemsTarget"`
	StemsQuality           string            `json:"stemsQuality"` // #507: standard or high
	Playhead               float64           `json:"playhead"`
	// AutoAnalyze retains the user's preference (#55). The UI pack currently
	// fails closed: no automatic analysis until a bounded native adapter is verified.
	AutoAnalyze bool `json:"autoAnalyze"`
	// MasterLimiter turns on the soft clipper / peak limiter engine_ui_hook.c
	// applies to Engine's audio output (#58). Off by default.
	MasterLimiter bool `json:"masterLimiter"`
	// AutoGain raises quiet material toward 0 dBFS (at most +9 dB) ahead of the
	// limiter, which then always runs (#64). Off by default.
	AutoGain bool `json:"autoGain"`
	// Output EQ (#511): EngineX's own Low / Mid / High tone control of the Main output, in dB, and of Booth with OutputEQBooth
	// (output_eq*=, engine_ui_hook.c). Off by default.
	OutputEQ      bool `json:"outputEq"`
	OutputEQBooth bool `json:"outputEqBooth"`
	OutputEQLow   int  `json:"outputEqLow"`
	OutputEQMid   int  `json:"outputEqMid"`
	OutputEQHigh  int  `json:"outputEqHigh"`
	// HeadphoneGain (#540): EngineX's own Headphone Gain in dB, -10 to +10 (headphone_gain=, engine_ui_hook.c), on the models whose headphones Engine
	// mixes itself. The PRIME 4 and PRIME 4+ have the official setting. Not in Settings Copy: how loud a headphone socket is differs from model to model.
	HeadphoneGain int `json:"headphoneGain"`
	// Mic FX (#493): EngineX's own reverb or beat echo on the microphone, amount in percent, echo time in beats of the lead deck
	// (mic_fx*=, engine_ui_hook.c). Off by default.
	MicFX       string `json:"micFx"`
	MicFXAmount int    `json:"micFxAmount"`
	MicFXBeats  string `json:"micFxBeats"`
	// Mic 2's own Mic FX (mic_fx_2*=): "same" (the default) is Mic 1's effect and amount; off, reverb or echo with its own amount.
	// The echo's beats are one setting for both.
	MicFX2       string `json:"micFx2"`
	MicFX2Amount int    `json:"micFx2Amount"`
	// MicEchoBeats (#547): the part of a beat of the lead deck after which the official microphone echo of PRIME 4 G2 and SYSTEM ONE repeats
	// (mic_echo_beats=, engine_ui_hook.c); "off" (the default) is the speed chosen on the unit.
	MicEchoBeats string `json:"micEchoBeats"`
	// AutoMix (#578, auto_mix.go): while the official Continue is on, the next song comes in on a free deck before the last one has ended. In time with
	// it or not, over 2, 4, 8 or 16 bars, and back to its own BPM afterwards, over 2, 4, 8 or 16 bars or by how far it is (auto), or not. auto_mix=1,
	// auto_mix_sync=0, auto_mix_bars=, auto_mix_return=0, auto_mix_return_bars=, auto_mix_style=eq (mixed by shelves, not faded), auto_mix_range=.
	AutoMix           bool   `json:"autoMix"`
	AutoMixSync       bool   `json:"autoMixSync"`
	AutoMixBars       string `json:"autoMixBars"`
	AutoMixReturn     bool   `json:"autoMixReturn"`
	AutoMixReturnBars string `json:"autoMixReturnBars"`
	AutoMixRange      string `json:"autoMixRange"`
	AutoMixStyle      string `json:"autoMixStyle"`
	// AIBeatgrid analyses tracks EngineX imports (downloads, streams, Wi-Fi Drop) with BeatGridX
	// (pkg/beatgrid): O(1)-RAM NEON streaming DiagSSM + Solver v1.3 + AudioTimeline offset alignment
	// across all formats and multi-hour sets. Never hijacks direct USB/SD OfflineAnalyzer loads and
	// never touches locked grids or existing analyses. Off by default: Engine is the default analyzer.
	AIBeatgrid bool `json:"aiBeatgrid"`
	// Analyzer is the same setting as AIBeatgrid under its user-facing name: "engine" (the
	// default, also for a missing or unknown value) or "beatgridx". It is derived on every load and save, never stored on its own, so
	// the deck and the Web Console cannot disagree.
	Analyzer string `json:"analyzer"`
	// AnalyzePlaylist shows the analyze button in the player's playlist browser (analyze_playlist=1).
	// Off by default, also for a settings file from before the key.
	AnalyzePlaylist bool   `json:"analyzePlaylist"`
	PerformanceMode string `json:"performanceMode"`
	// FanMode, PerfProfile and AutoSched are PRIME 4+ runtime controls. They
	// remain persisted in settings.conf even when the host has no thermal sysfs.
	FanMode     string `json:"fanMode"`
	PerfProfile string `json:"perfProfile"`
	AutoGC      bool   `json:"autoGc"`
	AutoSched   bool   `json:"autoSched"`
	// Deck-side integrations retained by the PRIME 4+ fork.
	GitHubMirror   string `json:"githubMirror"`
	ImeMode        string `json:"imeMode"`
	ImeFuzzy       bool   `json:"imeFuzzy"`
	StageLinqRelay bool   `json:"stageLinqRelay"`
	UiTheme        string `json:"uiTheme"`
	BootAnim       string `json:"bootAnim"`
	ThemeRev       int64  `json:"themeRev"`
	BootPreviewSeq int64  `json:"bootPreviewSeq"`
	// PhonoA / PhonoB configure native Line output level / inverse-RIAA PHONO per layer on Gen-1
	// standalone players ("line", "1.228v", "0.316v", "2mv", "5mv", "10mv", "20mv"). Default "line".
	PhonoA string `json:"phonoA"`
	PhonoB string `json:"phonoB"`
	// DVSDeck1..4 configure per-deck timecode control on all-in-one units (#333).
	// Valid values: "off" (default), "auto", "serato", "traktor", "pioneer".
	DVSDeck1 string `json:"dvsDeck1"`
	DVSDeck2 string `json:"dvsDeck2"`
	DVSDeck3 string `json:"dvsDeck3"`
	DVSDeck4 string `json:"dvsDeck4"`
	// DVSStart1..4: so many seconds at the beginning of a control vinyl are the start of the track (#333, #506), whole ones, 0 to
	// uiDVSStartMax. 0: the track begins at the very first groove. A control CD has no such part.
	DVSStart1 int `json:"dvsStart1"`
	DVSStart2 int `json:"dvsStart2"`
	DVSStart3 int `json:"dvsStart3"`
	DVSStart4 int `json:"dvsStart4"`
	// OmniSource adds every mounted drive's playlists and tracks, and the other
	// services' playlists, to the streaming browser (#62). Off by default.
	OmniSource bool `json:"omniSource"`
	// RemoteLoad lets a LAN client load a track into an idle deck from an
	// external drive. Deck-only: loopback POST the legacy UI endpoint sets it, /api/ui
	// refuses it. Off by default.
	RemoteLoad bool `json:"remoteLoad"`
	// ProlinkShare enables Pro DJ Link: announces this deck, lets rb-bridge read
	// Pioneer/rekordbox libraries on the LAN, and exports this deck's drives (#59, #63).
	// Off by default.
	ProlinkShare bool `json:"prolinkShare"`
	// RekordboxShare is the folder of the computer with rekordbox that a mounted network
	// share shows (/Users/dj/Music), so its tracks are found inside the share. Empty:
	// the share shows the computer's whole disk.
	RekordboxShare     string   `json:"rekordboxShare"`
	RekordboxName      string   `json:"rekordboxName,omitempty"` // status only: the computer on the link, for the source's name
	Language           string   `json:"language"`
	KeyboardLayout     string   `json:"keyboardLayout"`
	KeyboardLayouts    []string `json:"keyboardLayouts"`
	Waveform           string   `json:"waveform"`
	Sources            []string `json:"sources"`
	Scope              string   `json:"scope"`
	GitHubRepo         string   `json:"githubRepo"`
	SafeMode           bool     `json:"safeMode"`
	SettingsUnsaved    bool     `json:"settingsUnsaved,omitempty"` // status only: /data had no room, settings are only in the guard's /run copy (#497)
	LoggedIn           []string `json:"loggedIn"`
	AmHelperConfigured bool     `json:"amHelperConfigured"`
	TidalLoggedIn      bool     `json:"tidalLoggedIn"`
	TidalSynthetic     bool     `json:"tidalSynthetic"`
	FourDeckWaveform   bool     `json:"fourDeckWaveform"`
	FourDeckRole       string   `json:"fourDeckRole"`
	ShadowMode         string   `json:"shadowMode"` // which path draws a shadow deck: auto = Engine loads every source whose file this player can have and stock components draw it (EngineX peer; CDJ playing from USB or SD), a CDJ without such a file goes to the display renderer, engine = Engine loads every source, cdj = display renderer for every source
	ProlinkWaveform    bool     `json:"prolinkWaveform"`
	BroadcastEnabled   bool     `json:"broadcastEnabled"`
	AutoTracklist      bool     `json:"autoTracklist"`
	InstantStems       bool     `json:"instantStems"` // the saved switch of real-time Stems (#197): instant-stems.json, not settings.conf
	UpfaderEcho        bool     `json:"upfaderEcho"`
	// CrossfaderReverse remembers the software mixer switch across Engine restarts.
	CrossfaderReverse bool `json:"crossfaderReverse"`
	// PairedView (#201): a standalone player in the 4-deck layout shows Engine's own
	// 2-deck view instead, this unit's active layer and the other player's active
	// deck (its layer followed). Needs FourDeckWaveform: setting it turns that on,
	// turning that off clears it.
	PairedView bool `json:"pairedView"`
	// ConsoleLineView (console linking, stage 1): on PRIME 4, PRIME 4+, SC LIVE 4 and PRIME 4 G2 a linked
	// player or CDJ is shown on a mixer channel while that channel's input is Line / AUX. Display only:
	// nothing is loaded, no deck is taken, FourDeckWaveform and the 4-deck role stay ignored on a console.
	// Off by default, honoured on those four boards only, never copied between units.
	ConsoleLineView bool `json:"consoleLineView"`
	// ConsoleDecks (console linking, stage 2, the row Show Console): on SC5000, SC5000M, SC6000 and SC6000M in
	// the 4-deck layout the decks of a linked console appear in the lanes this player has free, display only.
	// Off by default, needs FourDeckWaveform, honoured on those four boards only, never copied between units.
	ConsoleDecks bool `json:"consoleDecks"`
	// ShareDecks (the row Share Decks, #329): on SC5000, SC5000M, SC6000 and SC6000M in the Stock layout the
	// decks of this player are shown by a linked console's Line In view; the player keeps its stock screen and
	// controls (no 4-deck layout). It samples and sends only while such a console asks. Off by default, honoured
	// on those four boards only, never copied between units; without effect in the 4-deck layout, which shares anyway.
	ShareDecks bool `json:"shareDecks"`
	// DebugTelemetry logs every shadow deck update and decision (shadow_debug.go).
	// Development only: off by default, and nothing in the image turns it on.
	DebugTelemetry bool `json:"debugTelemetry"`
	VerboseLog     bool `json:"verboseLog"`

	StreamSortRole       string   `json:"streamSortRole,omitempty"`
	StreamSortOrder      string   `json:"streamSortOrder,omitempty"`
	SearchFields         []string `json:"searchFields"`
	BrowserDualColumn    bool     `json:"browserDualColumn"`
	TracklistWaveform    bool     `json:"tracklistWaveform"`
	TapWaveformToPreview bool     `json:"tapWaveformToPreview"`
	RbLibraryView        string   `json:"rbLibraryView"`
	CueCountdown         bool     `json:"cueCountdown"`
	DriveProtect         bool     `json:"driveProtect"`
	BootFilm             bool     `json:"bootFilm"`        // #475: the start-up film, on unless boot_film=0; read at every Engine start (bootvid_hook.h)
	TrackArrows          bool     `json:"trackArrows"`     // #542: the previous / next arrows beside the track name on units without such buttons, on unless track_arrows=0
	LoudnessOnDrive      bool     `json:"loudnessOnDrive"` // #504: Track Gain readings also kept on the library's drive (track_gain_drive.go); on unless loudness_on_drive=0
	// PauseHiddenWaveforms (perf wave 2, "Rest the screen while the deck view is hidden"): while the browser or the Control Center
	// hides the main deck view, the waveforms of decks that stand still stop asking for a new frame every frame (the hook drops their
	// update calls) and hidden busy indicators stop turning; they resume on the first frame they are shown again. Web Console only (no deck-screen
	// control, 11-26 rule). On by default in test builds until the maintainer has checked it on a deck; settings.conf keeps only
	// the off state (pause_hidden_waveforms=0).
	PauseHiddenWaveforms bool `json:"pauseHiddenWaveforms"`
	BpmDecimals          int  `json:"bpmDecimals"`
	SyncGuardPct         int  `json:"syncGuardPct"`
	StagelinqTimeout     int  `json:"stagelinqTimeout"` // s a StageLinQ peer may stay silent (stagelinq_timeout=, engine_ui_hook.c; 5 = stock)
	BtOut                int  `json:"btOut"`            // output pair Bluetooth audio out sends (bt_out=, engine_ui_hook.c; 0 = Master / Layer A), named per model in bluetooth.go
	SwapLoopOrder        bool `json:"swapLoopOrder"`
	LedBrightness        int  `json:"ledBrightness"`
	// TransitionHints shows Remote Load crowd announcements on the waveform;
	// HintSeconds is how long they stay while the track is audible (0: until
	// the DJ taps them away). HintSize is their text size, 0 Small to 3 Extra Large.
	TransitionHints bool `json:"transitionHints"`
	HintSeconds     int  `json:"hintSeconds"`
	HintSize        int  `json:"hintSize"`
	// UIScale enlarges or shrinks Engine's whole interface; it takes effect at the next
	// Engine start, so the Control Center row asks before applying it.
	UIScale              int      `json:"uiScale"`
	StemsEqMode          bool     `json:"stemsEqMode"`
	StemsEqPast          string   `json:"stemsEqPast"`     // #541: what a knob past 12 o'clock does in Stems EQ Mode: louder (Engine's way, the default) or only (stem_solo.h)
	StemsHome            string   `json:"stemsHome"`       // #545: where the deck puts the Stems it makes for a drive's track: library (Engine's way, the default) or enginex (stems_home.h)
	StemsComputers       string   `json:"stemsComputers"`  // #548: who makes a list of the Stems Manager: one (Engine, one song at a time, the default) or all (every computer of the network at once, stems_computers.go)
	EqModeBadges         bool     `json:"eqModeBadges"`    // #463: the status bar's 1 EQ / 1 ST channel badges (eq_mode_badges=1; off by default)
	PlaylistButtons      bool     `json:"playlistButtons"` // #601: Playlist Bank buttons A B C on the screen of the library (playlist_buttons=1; off by default)
	ShowStemsSource      bool     `json:"showStemsSource"` // #594: what made a track's Stems, beside the Stems icon in the unit's lists, on unless show_stems_source=0
	FxOffOnLoad          bool     `json:"fxOffOnLoad"`
	ReadOnlyMedia        string   `json:"readOnlyMedia"`
	ProfileLoadMode      string   `json:"profileLoadMode"`
	APFSShadow           bool     `json:"apfsShadow"` // PR #444: opt-in read-only APFS via shadow ext4 on AZ04 (off by default)
	HotCueParameterStems bool     `json:"hotCueParameterStems"`
	StemsFX              bool     `json:"stemsFx"`        // #511: Stems echo-outs and PRIME 4+ Custom stem rolls (stems_fx=1, stem_fx.h; off by default)
	KeyShiftPads         bool     `json:"keyShiftPads"`   // Shift + HOT CUE enters Pioneer Key Shift pad mode (default true; key_shift_pads=0 disables)
	KeyShiftCue          int      `json:"keyShiftCue"`    // designated Hot Cue 1..8 (or 0 = Off / key-only) triggered by Key Shift pads (default 1)
	RollShiftLayer       bool     `json:"rollShiftLayer"` // JC11S Shift + Roll; independent of Echo and custom mappings.
	KeyPlayHold          bool     `json:"keyPlayHold"`
	KeyPlayScale         string   `json:"keyPlayScale"`
	KeyPlayGlide         string   `json:"keyPlayGlide"`
	KeyPlayVocal         bool     `json:"keyPlayVocal"`
	BuildCurve           string   `json:"buildCurve"`
	BuildSpace           bool     `json:"buildSpace"`
	WordPitch            int      `json:"wordPitch"`
	WordDecay            bool     `json:"wordDecay"`
	RelayLatch           bool     `json:"relayLatch"`
	StreamStemsAuto      bool     `json:"streamStemsAuto"`
	MixMemory            bool     `json:"mixMemory"`
	GigMemory            bool     `json:"gigMemory"`
	DropGuide            bool     `json:"dropGuide"`
	VocalRadar           bool     `json:"vocalRadar"`
	GuideA               int      `json:"guideA"`
	GuideB               int      `json:"guideB"`
	GuideCueA            int      `json:"guideCueA"`
	GuideCueB            int      `json:"guideCueB"`
	RadarBars            int      `json:"radarBars"`
	BeatJumpPads         bool     `json:"beatJumpPads"`
	PitchBendBeatJump    bool     `json:"pitchBendBeatJump"`
	FineTempoMode        bool     `json:"fineTempoMode"`
	FineTempoRange       int      `json:"fineTempoRange"`
	RestoreBpmOnUnsync   bool     `json:"restoreBpmOnUnsync"` // #289: Sync off with the tempo control at 0 % returns the deck to the track's original BPM
	GlideToOriginal      bool     `json:"glideToOriginal"`    // hold the deck header's pitch value: Sync off, then glide back to the original BPM
	GlideRate            float64  `json:"glideRate"`          // the glide's tempo change in BPM per bar (uiGlideRates)
	MixstreamFx          []string `json:"mixstreamFx"`
	TrackGain            string   `json:"trackGain"`             // off | 0 | -3 | -6: Track Gain on Load level in dB (track_gain=, engine_ui_hook.c)
	DeckBarAction        string   `json:"deckBarAction"`         // #381: slip | beatjump | off (deck_bar_action=, engine_ui_hook.c)
	RollHideTriplets     bool     `json:"rollHideTriplets"`      // #381: Roll pad hides 1/4T, 1/2T and 1T (roll_hide_triplets=1, engine_ui_hook.c)
	BeatFxHidden         []string `json:"beatFxHidden"`          // #509: Beat FX hidden from the deck's effects lists (beatfx_hidden=, beatfx_hide.go)
	BeatFxNames          []string `json:"beatFxNames,omitempty"` // #509: this board's list as the deck's UI pack reported it (not saved)
	PadModeSlots         []string `json:"padModeSlots"`          // #381: the four Pad Mode slots (pad_mode_slots=, engine_ui_hook.c)
	CustomPads           []string `json:"customPads"`            // #573: the pads of the mode "Custom" (custom_pads=, uiCustomPadJobs)
	CustomPadsSplit      bool     `json:"customPadsSplit"`       // #573: the right deck has pads of its own (custom_pads_split=1)
	JogInvertLeft        bool     `json:"jogInvertLeft"`
	JogInvertRight       bool     `json:"jogInvertRight"`
	SdHighSpeed          bool     `json:"sdHighSpeed"`
	SdHighSpeedPending   bool     `json:"sdHighSpeedPending,omitempty"`
	ColorFxEngine        string   `json:"colorFxEngine"` // compatibility field for older consoles and settings copies
	PioneerFx            string   `json:"pioneerFx"`
	ColorFxSlots         []string `json:"colorFxSlots,omitempty"`
	ColorFxSlot          string   `json:"colorFxSlot"`
	PioneerFxFilter      string   `json:"pioneerFxFilter,omitempty"`
	PioneerFxEcho        string   `json:"pioneerFxEcho,omitempty"`
	PioneerFxWash        string   `json:"pioneerFxWash,omitempty"`
	PioneerFxNoise       string   `json:"pioneerFxNoise,omitempty"`
	PioneerFxReverb      string   `json:"pioneerFxReverb,omitempty"`
	FXSelectorAvailable  bool     `json:"fxSelectorAvailable"`
	ColorFXAvailable     bool     `json:"colorFxAvailable"`
	FxTimeMode           string   `json:"fxTimeMode"`
	FxTimeMs             int      `json:"fxTimeMs"`
	FxSelectTimeoutMs    int      `json:"fxSelectTimeoutMs"`
	FxKnobStep           int      `json:"fxKnobStep"`
	// ReverbOffTail (#369): Classic Beat FX Reverb tail decay after switching FX OFF
	// ("off" stock, "5-8s", "8-12s", or "follow" knob). Default "off".
	ReverbOffTail string `json:"reverbOffTail"`
	// JogNudgeCurve / JogNudgeMax (#391): outer-ring jog nudge curve ("stock", "cdj")
	// and max forward nudge bend ("100", "150", "200") on standalone players.
	JogNudgeCurve string `json:"jogNudgeCurve"`
	JogNudgeMax   string `json:"jogNudgeMax"`
	// SrcMode (#464): 48->96 kHz ALSA output resampler on standalone players
	// ("sinc" = stock 5.4.0 32-tap Kaiser sinc, "cubic" = classic 5.3.0 4-point Catmull-Rom,
	// "direct" = none, the outputs run at Engine's own 48 kHz;
	// read at Engine startup so changing requires an Engine restart).
	SrcMode string `json:"srcMode"`
	// TrackSound (#464): how a song sounds when its tempo or its sample rate is changed, on every model: "clean" (the default, by
	// tools/ui-mod/song_reader.h) or "stock", as Engine makes it. The hook reads it while Engine runs.
	TrackSound string `json:"trackSound"`

	RelayURL          string `json:"relayUrl"`
	DeemixPasswordSet bool   `json:"deemixPasswordSet"`

	// ComputerModeStart (#571): off, next, always or button; a file of its own, not settings.conf (computer_mode.go). Never copied.
	ComputerModeStart string `json:"computerModeStart"`

	// Status only: SC LIVE 4's second input is AUX, so there is no second microphone to set.
	Mic2Aux bool `json:"mic2Aux,omitempty"`

	// Status only, never saved: the export runs (ON waits for a Rekordbox USB), and
	// the board is a standalone player without channel faders (#52).
	ProlinkExportActive bool   `json:"prolinkExportActive"`
	Player              bool   `json:"player"`
	Board               string `json:"board,omitempty"`
	BuildTag            string `json:"buildTag,omitempty"`
	// "r3" of the release v5.4.0.5-r3: a re-release keeps its version number, so the version alone does not tell which one a deck has.
	Release      string         `json:"release,omitempty"`
	Capabilities uiCapabilities `json:"capabilities"`
	// The role engine-ui-guard applied at Engine's last start (auto resolved).
	FourDeckRoleActive string `json:"fourDeckRoleActive,omitempty"`
	TimeZone           string `json:"timezone,omitempty"`
	DeckClock          bool   `json:"deckClock,omitempty"`
	// MaestroMod is the enabled MaestroDMX Mod (#361), whose panel the Control Center shows as a tab.
	MaestroMod string `json:"maestroMod,omitempty"`
	// ModTiles are the Control Center tiles of the enabled Mods (#534), in their order. None outside the
	// Standard mode, which is where the interface has the Mods' files at all.
	ModTiles []mods.Tile `json:"modTiles,omitempty"`
	// Status only: the loudness backfill (Track Gain on Load) is running. The UI pack then sends the decks' play
	// state (the Track Gain tick) even with the setting Off, so the backfill can wait while a deck plays.
	TrackGainWatch bool `json:"trackGainWatch,omitempty"`
	// Status only: the running Engine's hook has Track Gain on Load patched in (or no hook state to say otherwise). False
	// means the setting was Off when Engine started: turning it on takes an Engine restart (the hook patches nothing while
	// the setting is Off).
	TrackGainLive bool `json:"trackGainLive"`
	// Status only: the community Mod Automix DJ is on, so our Auto Mix stays off (#578).
	AutoMixMod   bool `json:"autoMixMod,omitempty"`
	ConsoleHTTPS bool `json:"consoleHttps"`
	HTTPSPort    int  `json:"httpsPort,omitempty"`

	// WebDAV and NAS (status only): the servers of each kind, without passwords,
	// with their Sources IDs; WebDAVOn and NASOn are the two rows in Settings ->
	// Services.
	WebDAV        []serverView       `json:"webdav,omitempty"`
	NAS           []serverView       `json:"nas,omitempty"`
	LinkedServers []linkedServerView `json:"linkedServers,omitempty"`
	WebDAVOn      bool               `json:"webdavOn,omitempty"`
	NASOn         bool               `json:"nasOn,omitempty"`
	// WebDAVSwitch and NASSwitch are those rows once the DJ used them: "1" on, "0"
	// off. Empty: on while a server of that kind is set up (a released deck's
	// carries over; an empty source is not put on every deck).
	WebDAVSwitch string `json:"-"`
	NASSwitch    string `json:"-"`
	Rev          int64  `json:"rev,omitempty"`
	Epoch        string `json:"epoch,omitempty"`
}

// uiFourDeckRoles are the decks a player plays in the 4-deck layout (#49/#160), RCA A then B.
// auto: 13 for an odd Engine player number, 24 for an even one (engine-ui-guard), or 12 on an all-in-one console.
var uiFourDeckRoles = []string{"auto", "13", "24", "12", "34", "1", "2", "3", "4"}

// fourDeckRolePath is where engine-ui-guard leaves the role it applied.
var fourDeckRolePath = "/run/enginex-assignments/role"

// uiScaleEnvPath records ENGINEX_UI_SCALE for Engine's unit (the
// engine.service.d/70-ui-scale.conf drop-in). It is deliberately not QT_SCALE_FACTOR,
// which leaves a black band under EGLFS. A package var so tests can point it at a temp dir.
var (
	uiScaleMu      sync.Mutex
	uiScaleEnvPath = "/data/enginex/ui-scale.env"
)

// writeUIScaleEnv records the scale chosen in Settings -> Device, and drops the file again at 100% so the unit keeps Denon's stock size. It sits
// outside ui/, which an update replaces wholesale.
func writeUIScaleEnv(pct int) error {
	uiScaleMu.Lock()
	defer uiScaleMu.Unlock()

	if !slices.Contains(uiUIScales, pct) || pct == 100 {
		if err := os.Remove(uiScaleEnvPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	dir := filepath.Dir(uiScaleEnvPath)
	scale := strconv.FormatFloat(float64(pct)/100, 'f', -1, 64)
	text := "ENGINEX_UI_SCALE=" + scale + "\n"
	err := retryAfterReap(dir, func() error {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return writeAtomicTemp(dir, ".ui-scale-*", uiScaleEnvPath, []byte(text), 0o644)
	})
	if err != nil && isNoSpace(err) {
		if oerr := overwriteExistingBlock(uiScaleEnvPath, []byte(text)); oerr == nil {
			return nil
		}
	}
	return err
}

func (s *Server) uiDir() string {
	if s.cfg.UIDir != "" {
		return s.cfg.UIDir
	}
	return defaultUIDir
}

func (s *Server) availableKeyboardLayouts() []string {
	layouts := mods.NewManager(s.mediaRoot(), s.uiDir()).AvailableKeyboardLayouts()
	if len(layouts) == 0 || layouts[0] != "en_US" {
		layouts = append([]string{"en_US"}, layouts...)
	}
	return layouts
}

// uiServicesBeforeKnown are the services a settings file without "known=" (up to
// 5.3.0.1) was written against. 5.0.4.2 saved all five by default, so without this
// a service added later (Beatport) stayed hidden on every upgraded deck.
var uiServicesBeforeKnown = []string{"tidal", "netease", "spotify", "deezer", "soundcloud"}

// Only unsigned decimal integers are accepted by the UI and DSP readers.
func uiFxTimeInteger(text string) (int64, error) {
	if len(text) > 10 {
		return 0, errors.New("invalid milliseconds")
	}
	for _, c := range text {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid milliseconds")
		}
	}
	n, err := strconv.ParseUint(text, 10, 32)
	return int64(n), err
}

// loadUI must be called with uiMu held. Bad or missing values get defaults.
// uiPauseHiddenWaveformsDefault is the default of PauseHiddenWaveforms. Test builds of the perf wave carry it on; to ship it
// off (or on) by default, change this one constant: settings.conf stores a value only when it differs from the default.
const uiPauseHiddenWaveformsDefault = true

// dvsStarts are the four "Track start" settings, Deck 1 first.
func (v *uiSettings) dvsStarts() [4]*int {
	return [4]*int{&v.DVSStart1, &v.DVSStart2, &v.DVSStart3, &v.DVSStart4}
}

// dvsStart reads one of them: whole seconds, 0 to uiDVSStartMax.
func dvsStart(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	return n, err == nil && n >= 0 && n <= uiDVSStartMax
}

func (s *Server) loadUI() uiSettings {
	known, saved, shadowModeSet, perfModeSet, dvsMics := uiServicesBeforeKnown, false, false, false, ""
	v := uiSettings{
		Language: "en", KeyboardLayout: "en_US", Waveform: "denon", Sources: slices.Clone(uiServices), Scope: "deezer", Quality: qualityFLAC, NeteaseMode: neteaseOfficial, SpotifySource: "auto", StemsTarget: "official", StemsQuality: stemsQualityStandard, GitHubRepo: defaultGitHubRepo, FourDeckWaveform: false, FourDeckRole: "auto", ShadowMode: "auto", ProlinkWaveform: true, PerformanceMode: PerfModeStandard,
		AIBeatgrid: false, TracklistWaveform: true, TapWaveformToPreview: false, RbLibraryView: "folders", CueCountdown: true, DriveProtect: true, BootFilm: true, TrackArrows: true, ShowStemsSource: true, LoudnessOnDrive: true, PauseHiddenWaveforms: uiPauseHiddenWaveformsDefault, BpmDecimals: 2, TransitionHints: true, HintSeconds: 15, HintSize: 1, FineTempoRange: 4, GlideRate: 1,
		StreamSortRole: "default", StreamSortOrder: "asc", SearchFields: uiDefaultSearchFields, LedBrightness: 100, PioneerFx: "off", ColorFxEngine: "new", ColorFxSlot: "all", UIScale: 100,
		FanMode: "auto", PerfProfile: "balanced", AutoGC: true, AutoSched: true,
		KeyShiftPads: true, KeyShiftCue: 1,
		GitHubMirror: "auto", ImeMode: "native", ImeFuzzy: true, UiTheme: "stock", BootAnim: "stock",
		FxTimeMode: "beats", FxTimeMs: 500, FxSelectTimeoutMs: 3000, FxKnobStep: 3, ReverbOffTail: "off", JogNudgeCurve: "stock", JogNudgeMax: "100", SrcMode: "sinc", TrackSound: "clean", PhonoA: "line", PhonoB: "line", MixstreamFx: slices.Clone(uiMixstreamFxDefaults),
		MicFX: "off", MicFXAmount: 50, MicFXBeats: "0.5", MicFX2: "same", MicFX2Amount: 50, MicEchoBeats: "off", AutoMixSync: true, AutoMixBars: "4", AutoMixReturn: true, AutoMixReturnBars: "16", AutoMixStyle: "fade", AutoMixRange: "deck", StemsEqPast: "louder", StemsHome: "library", StemsComputers: stemsComputersOne,
		TrackGain: uiTrackGainDefault, DeckBarAction: uiDeckBarActionDefault, PadModeSlots: slices.Clone(uiPadModeSlotDefaults), CustomPads: slices.Clone(uiCustomPadDefaults), ReadOnlyMedia: uiReadOnlyMediaDefault, ProfileLoadMode: uiProfileLoadDefault,
		DVSDeck1: uiDVSDefault, DVSDeck2: uiDVSDefault, DVSDeck3: uiDVSDefault, DVSDeck4: uiDVSDefault,
		DVSStart1: uiDVSStartDefault, DVSStart2: uiDVSStartDefault, DVSStart3: uiDVSStartDefault, DVSStart4: uiDVSStartDefault,
		PioneerFxFilter: "off", PioneerFxNoise: "off", PioneerFxEcho: "off", PioneerFxWash: "off", PioneerFxReverb: "off",
		StagelinqTimeout: 5,
		// BeatJumpPads is off by default on every board, the four players' Shift + LOOP pad mode included (they have
		// physical Beat Jump buttons): only beat_jump_pads=1 turns it on.
	}
	performance := v.performanceSettings()
	for _, pref := range performance {
		pref.assign(pref.initial)
	}
	v.KeyboardLayouts = s.availableKeyboardLayouts()
	v.CloudAvailable = []string{}
	cloudCfg := s.loadCloudAppConfig()
	for _, k := range []string{providers.GoogleDrive, providers.OneDrive} {
		if providers.CloudConfiguredWith(k, cloudCfg) {
			v.CloudAvailable = append(v.CloudAvailable, k)
		}
	}
	b, fromRun, _ := readSettingsSource(s.uiDir())
	v.SettingsUnsaved = fromRun
	for _, line := range strings.Split(string(b), "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "engine_lighting":
			v.EngineLighting = val == "1" || strings.EqualFold(val, "true")
		case "sound_switch_quick_access":
			v.SoundSwitchQuickAccess = val == "1" || strings.EqualFold(val, "true")
		case "performance_mode":
			v.PerformanceMode = NormalizePerformanceMode(val)
			perfModeSet = true
		case "lang":
			if slices.Contains(uiLanguages, val) {
				v.Language = val
			}
		case "keyboard_layout":
			if slices.Contains(v.KeyboardLayouts, val) {
				v.KeyboardLayout = val
			}
		case "waveform":
			if slices.Contains(uiWaveforms, val) {
				v.Waveform = val
			}
		case "github_repo":
			if githubRepoRE.MatchString(val) {
				v.GitHubRepo = val
			}
		case "scope":
			if _, _, server := serverScopeOf(val); val == "" || server || isPeerServerScope(val) || isCloud(val) || slices.Contains(uiScopes, val) {
				v.Scope = val
			}
		case "quality":
			if slices.Contains(uiQualities, val) {
				v.Quality = val
			}
		case "spotify_source":
			if slices.Contains(uiSpotifySources, val) {
				v.SpotifySource = val
			}
		case "netease_mode":
			if slices.Contains(uiNeteaseModes, val) {
				v.NeteaseMode = val
			}
		case "stems_target":
			if slices.Contains(uiStemsTargets, val) {
				v.StemsTarget = val
			}
		case "stems_quality":
			if slices.Contains(uiStemsQualities, val) {
				v.StemsQuality = val
			}
		case "playhead":
			if f, err := strconv.ParseFloat(val, 64); err == nil && validPlayhead(f) {
				v.Playhead = f
			}
		case "sources":
			if list, err := parseUISources(val); err == nil {
				v.Sources, saved = list, true
			}
		case "auto_analyze":
			v.AutoAnalyze = val == "1"
		case "master_limiter":
			v.MasterLimiter = val == "1"
		case "analyze_playlist":
			v.AnalyzePlaylist = val == "1"
		case "auto_gain":
			v.AutoGain = val == "1"
		case "output_eq":
			v.OutputEQ = val == "1"
		case "output_eq_booth":
			v.OutputEQBooth = val == "1"
		case "output_eq_low", "output_eq_mid", "output_eq_high":
			if n, err := strconv.Atoi(val); err == nil && validOutputEQ(n) {
				*v.outputEQBand(key) = n
			}
		case "headphone_gain":
			if n, err := strconv.Atoi(val); err == nil && validHeadphoneGain(n) {
				v.HeadphoneGain = n
			}
		case "mic_fx":
			if slices.Contains(uiMicFXTypes, val) {
				v.MicFX = val
			}
		case "mic_fx_amount":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 100 {
				v.MicFXAmount = n
			}
		case "mic_fx_beats":
			if slices.Contains(uiMicFXBeats, val) {
				v.MicFXBeats = val
			}
		case "mic_fx_2":
			if slices.Contains(uiMicFX2Types, val) {
				v.MicFX2 = val
			}
		case "mic_fx_2_amount":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 100 {
				v.MicFX2Amount = n
			}
		case "mic_echo_beats":
			if slices.Contains(uiMicEchoBeats, val) {
				v.MicEchoBeats = val
			}
		case "analysis_engine":
			// The only line that selects the analyzer, as in the hook and the deck. The old ai_beatgrid switch of
			// 5.4.0.2 is ignored (#10): a file that carries only ai_beatgrid=1 means Engine everywhere, the
			// hook's first-load analysis included, and the DJ picks BeatGridX once.
			if slices.Contains(uiAnalyzers, val) {
				v.AIBeatgrid = val == analyzerBeatGridX
			}
		case "phono_a":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiPhonoModes, mode) {
				v.PhonoA = mode
			}
		case "phono_b":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiPhonoModes, mode) {
				v.PhonoB = mode
			}
		case "dvs_deck1":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiDVSModes, mode) {
				v.DVSDeck1 = mode
			}
		case "dvs_deck2":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiDVSModes, mode) {
				v.DVSDeck2 = mode
			}
		case "dvs_mics":
			dvsMics = strings.ToLower(strings.TrimSpace(val))
		case "dvs_deck3":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiDVSModes, mode) {
				v.DVSDeck3 = mode
			}
		case "dvs_deck4":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiDVSModes, mode) {
				v.DVSDeck4 = mode
			}
		case "dvs_start1", "dvs_start2", "dvs_start3", "dvs_start4":
			n, ok := dvsStart(val)
			if !ok {
				n = uiDVSStartDefault
			}
			*v.dvsStarts()[key[len(key)-1]-'1'] = n
		case "omni_source":
			v.OmniSource = val == "1"
		case "remote_load":
			v.RemoteLoad = val == "1"
		case "auto_tracklist":
			v.AutoTracklist = val == "1" || strings.EqualFold(val, "true")
		case "rekordbox_share":
			if validRekordboxShare(val) {
				v.RekordboxShare = val
			}
		case "prolink_share", "prolink_export":
			if val == "1" {
				v.ProlinkShare = true
			}
		case "known":
			known = strings.Split(val, ",")
		case "four_deck_role":
			if slices.Contains(uiFourDeckRoles, val) {
				v.FourDeckRole = val
			}
		case "paired_view":
			// Retired (#201): handled once on startup/load by migrateLinkedViewLocked.
		case "console_line_view":
			v.ConsoleLineView = val == "1"
		case "console_decks":
			v.ConsoleDecks = val == "1"
		case "share_decks":
			v.ShareDecks = val == "1"
		case "four_deck_waveform":
			if val == "1" || strings.EqualFold(val, "true") {
				v.FourDeckWaveform = true
			} else if val == "0" || strings.EqualFold(val, "false") {
				v.FourDeckWaveform = false
			}
		case "shadow_mode":
			if slices.Contains(uiShadowModes, val) {
				v.ShadowMode, shadowModeSet = val, true
			}
		case "shadow_legacy_engine": // the key before shadow_mode; read, never written
			if b, ok := parseBoolParam(val); ok && !shadowModeSet {
				v.ShadowMode = map[bool]string{false: "cdj", true: "engine"}[b]
			}
		case "prolink_waveform":
			if val == "0" || strings.EqualFold(val, "false") {
				v.ProlinkWaveform = false
			} else if val == "1" || strings.EqualFold(val, "true") {
				v.ProlinkWaveform = true
			}
		case "upfader_echo":
			if val == "1" || strings.EqualFold(val, "true") {
				v.UpfaderEcho = true
			} else if val == "0" || strings.EqualFold(val, "false") {
				v.UpfaderEcho = false
			}
		case "crossfader_reverse":
			if b, ok := parseBoolParam(val); ok {
				v.CrossfaderReverse = b
			}
		case "verbose_log":
			v.VerboseLog = val == "1" || strings.EqualFold(val, "true")
		case "debug_telemetry":
			v.DebugTelemetry = val == "1" || strings.EqualFold(val, "true")
		case "stream_sort_role":
			if role, ok := canonicalStreamSortRole(val); ok {
				v.StreamSortRole = role
			}
		case "stream_sort_order":
			// uiUpdate saves it lower case; a file edited by hand or written by an older build may not.
			if order := strings.ToLower(strings.TrimSpace(val)); slices.Contains(uiStreamSortOrders, order) {
				v.StreamSortOrder = order
			}
		case "search_fields":
			v.SearchFields = parseSearchFieldsFile(val)
		case "cue_countdown":
			v.CueCountdown = val != "0" && !strings.EqualFold(val, "false")
		case "drive_protect":
			v.DriveProtect = val != "0" && !strings.EqualFold(val, "false")
		case "boot_film":
			v.BootFilm = val != "0" && !strings.EqualFold(val, "false")
		case "track_arrows":
			v.TrackArrows = val != "0" && !strings.EqualFold(val, "false")
		case "loudness_on_drive":
			v.LoudnessOnDrive = val != "0" && !strings.EqualFold(val, "false")
		case "pause_hidden_waveforms":
			v.PauseHiddenWaveforms = val != "0" && !strings.EqualFold(val, "false")
		case "transition_hints":
			v.TransitionHints = val != "0"
		case "hint_seconds":
			if n, err := strconv.Atoi(val); err == nil && validHintSeconds(n) {
				v.HintSeconds = n
			}
		case "hint_size":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 3 {
				v.HintSize = n
			}
		case "bpm_decimals":
			if val == "1" {
				v.BpmDecimals = 1
			} else if val == "2" {
				v.BpmDecimals = 2
			}
		case "browser_dual_column":
			v.BrowserDualColumn = val == "1" || strings.EqualFold(val, "true")
		case "tracklist_waveform":
			if val == "0" || strings.EqualFold(val, "false") {
				v.TracklistWaveform = false
			} else if val == "1" || strings.EqualFold(val, "true") {
				v.TracklistWaveform = true
			}
		case "tap_waveform_preview":
			v.TapWaveformToPreview = val == "1" || strings.EqualFold(val, "true")
		case "rb_library_view":
			if slices.Contains(uiRbLibraryViews, val) {
				v.RbLibraryView = val
			}
		case "bt_out":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n < 5 {
				v.BtOut = n
			}
		case "sync_guard_pct":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiSyncGuardPcts, n) {
				v.SyncGuardPct = n
			}
		case "stagelinq_timeout":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiStagelinqTimeouts, n) {
				v.StagelinqTimeout = n
			}
		case "swap_loop_order":
			v.SwapLoopOrder = val == "1" || strings.EqualFold(val, "true")
		case "led_brightness":
			if n, err := strconv.Atoi(val); err == nil && n >= 20 && n <= 100 {
				v.LedBrightness = n
			}
		case "ui_scale":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiUIScales, n) {
				v.UIScale = n
			}
		case "stems_eq_mode":
			v.StemsEqMode = val == "1" || strings.EqualFold(val, "true")
		case "stems_eq_past":
			if slices.Contains(uiStemsEqPasts, val) {
				v.StemsEqPast = val
			}
		case "stems_computers":
			if slices.Contains(uiStemsComputers, val) {
				v.StemsComputers = val
			}
		case "stems_home":
			if slices.Contains(uiStemsHomes, val) {
				v.StemsHome = val
			}
		case "show_stems_source":
			v.ShowStemsSource = val != "0" && !strings.EqualFold(val, "false")
		case "eq_mode_badges":
			v.EqModeBadges = val == "1" || strings.EqualFold(val, "true")
		case "playlist_buttons":
			v.PlaylistButtons = val == "1" || strings.EqualFold(val, "true")
		case "fx_off_on_load":
			v.FxOffOnLoad = val == "1" || strings.EqualFold(val, "true")
		case "read_only_media":
			if mode, ok := parseReadOnlyMedia(val); ok {
				v.ReadOnlyMedia = mode
			}
		case "profile_load_mode":
			if slices.Contains(uiProfileLoadModes, val) {
				v.ProfileLoadMode = val
			}
		case "apfs_shadow":
			v.APFSShadow = val == "1" || strings.EqualFold(val, "true")
		case "hot_cue_parameter_stems":
			v.HotCueParameterStems = val == "1" || strings.EqualFold(val, "true")
		case "stems_fx":
			v.StemsFX = val == "1"
		case "auto_mix", "auto_mix_sync", "auto_mix_bars", "auto_mix_return", "auto_mix_return_bars", "auto_mix_style", "auto_mix_range":
			v.loadAutoMix(key, val)
		case "beat_jump_pads":
			v.BeatJumpPads = val == "1" || strings.EqualFold(val, "true")
		case "pitch_bend_beat_jump":
			v.PitchBendBeatJump = val == "1" || strings.EqualFold(val, "true")
		case "fine_tempo_mode":
			v.FineTempoMode = val == "1" || strings.EqualFold(val, "true")
		case "fine_tempo_range":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiFineTempoRanges, n) {
				v.FineTempoRange = n
			}
		case "restore_bpm_on_unsync":
			v.RestoreBpmOnUnsync = val == "1" || strings.EqualFold(val, "true")
		case "glide_to_original":
			v.GlideToOriginal = val == "1" || strings.EqualFold(val, "true")
		case "glide_rate":
			if f, err := strconv.ParseFloat(val, 64); err == nil && slices.Contains(uiGlideRates, f) {
				v.GlideRate = f
			}
		case "mixstream_fx":
			if fx, ok := parseMixstreamFx(val); ok {
				v.MixstreamFx = fx
			}
		case "track_gain":
			if slices.Contains(uiTrackGains, val) {
				v.TrackGain = val
			}
		case "deck_bar_action":
			if slices.Contains(uiDeckBarActions, val) {
				v.DeckBarAction = val
			}
		case "roll_hide_triplets":
			v.RollHideTriplets = val == "1" || strings.EqualFold(val, "true")
		case "beatfx_hidden":
			v.BeatFxHidden = loadBeatFxHidden(val)
		case "pad_mode_slots":
			if slots, ok := parsePadModeSlots(val); ok {
				v.PadModeSlots = slots
			}
		case "custom_pads":
			if pads, ok := parseCustomPads(val); ok {
				v.CustomPads = pads
			}
		case "custom_pads_split":
			v.CustomPadsSplit = val == "1"
		case "jog_invert_left":
			v.JogInvertLeft = val == "1" || strings.EqualFold(val, "true")
		case "jog_invert_right":
			v.JogInvertRight = val == "1" || strings.EqualFold(val, "true")
		case "sd_high_speed":
			v.SdHighSpeed = val == "1" || strings.EqualFold(val, "true")
		case "key_shift_pads":
			v.KeyShiftPads = val != "0" && !strings.EqualFold(val, "false")
		case "key_shift_cue":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 && n <= 8 {
				v.KeyShiftCue = n
			}
		case "cfx_slots":
			if slots, ok := parseColorFxSlots(val); ok {
				v.ColorFxSlots = slots
			}
		case "github_mirror":
			if slices.Contains(uiGitHubMirrors, val) {
				v.GitHubMirror = val
			}
		case "ime_mode":
			if slices.Contains(uiImeModes, val) {
				v.ImeMode = val
			}
		case "ime_fuzzy":
			v.ImeFuzzy = val != "0" && !strings.EqualFold(val, "false")
		case "ui_theme":
			if theme, ok := normalizeUiTheme(val); ok {
				v.UiTheme = theme
			}
		case "boot_anim":
			if slices.Contains(uiBootAnims, val) {
				v.BootAnim = val
			}
		case "stagelinq_relay":
			v.StageLinqRelay = val == "1" || strings.EqualFold(val, "true")
		case "pioneer_fx":
			if slices.Contains(uiPioneerFxModes, val) {
				v.PioneerFx = val
			}
		case "color_fx_slot":
			if slices.Contains(uiColorFxSlots, val) {
				v.ColorFxSlot = val
			}
		case "pioneer_fx_filter", "pioneer_fx_noise", "pioneer_fx_echo", "pioneer_fx_wash", "pioneer_fx_reverb":
			if p := v.pioneerFxOverride(strings.TrimPrefix(key, "pioneer_fx_")); p != nil && slices.Contains(uiPioneerFxOverrides, val) {
				*p = val
			}
		case "fx_time_mode":
			v.FxTimeMode = "beats"
			if val == "ms" {
				v.FxTimeMode = "ms"
			}
		case "fx_time_ms":
			v.FxTimeMs = 500
			if n, err := uiFxTimeInteger(val); err == nil {
				v.FxTimeMs = int(max(10, min(4000, n)))
			}
		case "fx_select_timeout_ms":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiFxSelectTimeouts, n) {
				v.FxSelectTimeoutMs = n
			}
		case "fx_knob_step":
			if n, err := strconv.Atoi(val); err == nil && slices.Contains(uiFxKnobSteps, n) {
				v.FxKnobStep = n
			}
		case "fan_mode":
			if slices.Contains(uiFanModes, val) {
				v.FanMode = val
			}
		case "perf_profile":
			if slices.Contains(uiPerfProfiles, val) {
				v.PerfProfile = val
			}
		case "auto_gc":
			v.AutoGC = val != "0" && !strings.EqualFold(val, "false")
		case "auto_sched":
			v.AutoSched = val != "0" && !strings.EqualFold(val, "false")
		case "reverb_off_tail":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiReverbOffTails, mode) {
				v.ReverbOffTail = mode
			}
		case "jog_nudge_curve":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiJogNudgeCurves, mode) {
				v.JogNudgeCurve = mode
			}
		case "jog_nudge_max":
			mode := strings.TrimSpace(val)
			if slices.Contains(uiJogNudgeMaxes, mode) {
				v.JogNudgeMax = mode
			}
		case "src_mode":
			mode := strings.ToLower(strings.TrimSpace(val))
			if slices.Contains(uiSrcModes, mode) {
				v.SrcMode = mode
			}
		case "track_sound":
			if slices.Contains(uiTrackSounds, val) {
				v.TrackSound = val
			}
		case "console_https":
			v.ConsoleHTTPS = val == "1" || strings.EqualFold(val, "true")
		case "webdav":
			if val == "0" || val == "1" {
				v.WebDAVSwitch = val
			}
		case "nas":
			if val == "0" || val == "1" {
				v.NASSwitch = val
			}
		default:
			for _, pref := range performance {
				if key == pref.disk {
					pref.assign(val)
					break
				}
			}
		}
	}
	if v.GuideA == v.GuideB {
		v.GuideA, v.GuideB = 1, 2
	}
	// A legacy scope-only file is an explicit selection. Never resurrect a source
	// that the owner has explicitly disabled with a sources= line.
	if !saved && isCloud(v.Scope) {
		v.Sources = append(v.Sources, v.Scope)
	}
	if saved { // services added since the file was written start enabled; ones turned off stay off
		for _, name := range uiServices {
			if !slices.Contains(known, name) && !slices.Contains(v.Sources, name) {
				v.Sources = append(v.Sources, name)
			}
		}
		v.Sources, _ = parseUISources(strings.Join(v.Sources, ",")) // fixed order
	}
	if !v.FourDeckWaveform {
		v.PairedView = false // #201: the paired view is a view of the 4-deck layout; a stray key alone is not it
	}
	if v.ConsoleLineView && !consoleLineBoards[imagePrefix(deviceCompatible())] {
		v.ConsoleLineView = false // a stored or copied value means nothing on any other board
	}
	if v.ConsoleDecks && (!v.FourDeckWaveform || !playerBoards[imagePrefix(deviceCompatible())]) {
		v.ConsoleDecks = false // the row belongs to the 4-deck layout of the standalone players; a stray key alone is nothing
	}
	if v.ShareDecks && !playerBoards[imagePrefix(deviceCompatible())] {
		v.ShareDecks = false // a stored or copied value means nothing on any other board
	}
	for i, n := range v.dvsStarts() {
		if *n == uiDVSStartDefault {
			continue // nobody chose: the model is not asked for (these settings are read all the time)
		}
		if board := imagePrefix(deviceCompatible()); board != "" && i >= dvsDecks(board) {
			*n = uiDVSStartDefault // means nothing for a deck without an input for a turntable
		}
	}
	if dvsAnyActive(v) || dvsMics != "" {
		if board := imagePrefix(deviceCompatible()); board != "" {
			// Where Deck 2's turntable silences the microphones the choice has a name of its own in the file: a dvs_deck2 is one that an
			// older version left there, and nobody's microphones go silent for it.
			if dvsMicBoards[board] {
				v.DVSDeck2 = uiDVSDefault
				if slices.Contains(uiDVSModes, dvsMics) {
					v.DVSDeck2 = dvsMics
				}
			}
			// Left from a version that offered DVS here, or on this deck (#333): off, and out of the file with the next change.
			for i, mode := range []*string{&v.DVSDeck1, &v.DVSDeck2, &v.DVSDeck3, &v.DVSDeck4} {
				if i >= dvsDecks(board) {
					*mode = uiDVSDefault
				}
			}
		}
	}
	if slices.Contains(allUIServices, v.Scope) && !slices.Contains(v.Sources, v.Scope) {
		v.Scope = ""
	}
	v.SafeMode = bootMarker(s.uiDir(), "safe-mode")
	if !perfModeSet && legacyClubModeActive(legacyClubModePausedPath) {
		v.PerformanceMode = PerfModeClub
	}
	v.PerformanceMode = NormalizePerformanceMode(v.PerformanceMode)
	s.cloudExtras.Store(cloudExtraMask(v))
	s.prolinkShareOn.Store(v.ProlinkShare)
	s.imeFuzzyDisabled.Store(!v.ImeFuzzy)
	s.stageLinqRelayOn.Store(v.StageLinqRelay)
	// Migrate the four PRIME 4+ buttons into the upstream routing table once.
	// An explicit per_sweep table always wins, regardless of file order.
	if v.ColorFxSlot != "per_sweep" && s.colorFXOnBoard() && len(v.ColorFxSlots) != 0 && !slices.Equal(v.ColorFxSlots, uiColorFxSlotStyleDefaults) {
		v.setLegacyColorFxSlots(v.ColorFxSlots)
	}
	v.ColorFxSlots = v.legacyColorFxSlots()
	v.ThemeRev = s.themeRev.Load()
	v.BootPreviewSeq = s.bootPreviewSeq.Load()
	v.Analyzer = analyzerName(v.AIBeatgrid)
	return v
}

// Analyzer choices (#290 and every EngineX import): BeatGridX grid and BPM, or Engine's own analysis.
const (
	analyzerBeatGridX = "beatgridx"
	analyzerEngine    = "engine"
)

var uiAnalyzers = []string{analyzerBeatGridX, analyzerEngine}

func analyzerName(beatGridX bool) string {
	if beatGridX {
		return analyzerBeatGridX
	}
	return analyzerEngine
}

func parseUISources(val string) ([]string, error) {
	list := []string{}
	for _, name := range allUIServices { // fixed order and no duplicates
		if slices.Contains(strings.Split(val, ","), name) {
			list = append(list, name)
		}
	}
	for _, name := range strings.Split(val, ",") {
		// rekordbox, NAS and WebDAV are in the status's list but are not switched
		// here: the deck sends that list back when the DJ flips a service.
		if _, _, server := serverScopeOf(name); server || isPeerServerScope(name) || name == rekordboxScope || name == nasScope || name == webdavScope {
			continue
		}
		if name != "" && !slices.Contains(allUIServices, name) {
			return nil, errors.New("unknown source: " + name)
		}
	}
	return list, nil
}

// publishUIChange updates the live services after a successful settings write.
// A settings-copy undo restores raw bytes, so it cannot go through saveUI.
// Call with uiMu held, before committing the UI revision.
func (s *Server) publishUIChange(prev, v uiSettings) {
	s.cloudExtras.Store(cloudExtraMask(v))
	s.prolinkShareOn.Store(v.ProlinkShare)
	s.imeFuzzyDisabled.Store(!v.ImeFuzzy)
	s.stageLinqRelayOn.Store(v.StageLinqRelay)
	s.applyShadowFlags(v)
	s.syncSpotifyMDNS(v)
	s.wakeProlinkExport()
	if prev.ProlinkShare != v.ProlinkShare {
		s.notifyProlinkChange(v.ProlinkShare)
		if !v.ProlinkShare {
			s.ClearEmbeddedProlink()
		}
	}
	for _, oldSrc := range prev.Sources {
		if !slices.Contains(v.Sources, oldSrc) {
			s.releaseBrowseCaches()
			break
		}
	}
	// A later successful /data write may persist a previously /run-only
	// boot choice even when this request changes an unrelated setting.
	if prev.BootAnim != v.BootAnim || prev.SettingsUnsaved {
		s.syncBootSplashConfigLocked(v.BootAnim)
	}
	if prev.UiTheme != v.UiTheme || prev.BootAnim != v.BootAnim {
		s.notifyThemeWatchers()
	}
	// Includes settings-copy prestart and imports, not just /api/ui.
	if prev.FanMode != v.FanMode {
		s.notifyFanMode()
	}
	if prev.PerfProfile != v.PerfProfile || prev.AutoSched != v.AutoSched {
		s.triggerPerfTuneAsync()
	}
}

func (s *Server) saveUI(v uiSettings, exportRequested ...bool) (err error) {
	prev := s.loadUI()
	endMut := s.beginUIMutation()
	defer func() {
		if err == nil {
			s.publishUIChange(prev, v)
		} else {
			s.prolinkShareOn.Store(prev.ProlinkShare)
			s.imeFuzzyDisabled.Store(!prev.ImeFuzzy)
			s.stageLinqRelayOn.Store(prev.StageLinqRelay)
		}
		endMut(err == nil)
	}()
	was := false
	if s.prolinkExport != nil && (v.ProlinkShare != prev.ProlinkShare || len(exportRequested) > 0 && exportRequested[0]) {
		wantExport := s.prolinkExportWant(v.ProlinkShare)
		was = s.prolinkExport.Status().Enabled
		s.prolinkShareOn.Store(v.ProlinkShare)
		if err = s.prolinkExport.SetEnabled(wantExport); err != nil {
			if !wantExport {
				return err
			}
			// ON stays ON without a Rekordbox USB; retryExport starts it once one is mounted.
			log.Printf("stream-sync: Pro DJ Link export waits: %v", err)
			err = nil
		}
		defer func() {
			if err != nil && was != wantExport {
				_ = s.prolinkExport.SetEnabled(was)
			}
		}()
	}
	dir := s.uiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	stemsTarget := v.StemsTarget
	if !slices.Contains(uiStemsTargets, stemsTarget) {
		stemsTarget = "official"
	}
	text := "lang=" + v.Language + "\nwaveform=" + v.Waveform + "\nsources=" + strings.Join(v.Sources, ",") + "\nknown=" + strings.Join(allUIServices, ",") + "\nscope=" + v.Scope + "\nquality=" + v.Quality + "\nspotify_source=" + v.SpotifySource + "\nnetease_mode=" + v.NeteaseMode + "\nstems_target=" + stemsTarget + "\nplayhead=" + strconv.FormatFloat(v.Playhead, 'f', -1, 64) + "\n"
	if slices.Contains(uiGitHubMirrors, v.GitHubMirror) && v.GitHubMirror != "auto" {
		text += "github_mirror=" + v.GitHubMirror + "\n"
	}
	if slices.Contains(uiImeModes, v.ImeMode) && v.ImeMode != "native" {
		text += "ime_mode=" + v.ImeMode + "\n"
	}
	if !v.ImeFuzzy {
		text += "ime_fuzzy=0\n"
	}
	if v.StageLinqRelay {
		text += "stagelinq_relay=1\n"
	}
	if theme, ok := normalizeUiTheme(v.UiTheme); ok && theme != "stock" {
		text += "ui_theme=" + theme + "\n"
	}
	if slices.Contains(uiBootAnims, v.BootAnim) && v.BootAnim != "stock" {
		text += "boot_anim=" + v.BootAnim + "\n"
	}
	if v.KeyboardLayout != "" && v.KeyboardLayout != "en_US" {
		text += "keyboard_layout=" + v.KeyboardLayout + "\n"
	}
	if v.StemsQuality == stemsQualityHigh { // absent: Standard, which older builds and the renderer assume too
		text += "stems_quality=" + stemsQualityHigh + "\n"
	}
	if v.EngineLighting {
		text += "engine_lighting=1\n"
	}
	if v.SoundSwitchQuickAccess {
		text += "sound_switch_quick_access=1\n"
	}
	if pm := NormalizePerformanceMode(v.PerformanceMode); pm != PerfModeStandard || legacyClubModeActive(legacyClubModePausedPath) {
		text += "performance_mode=" + pm + "\n"
	}
	if v.WebDAVSwitch != "" { // absent: on while a WebDAV server is set up
		text += "webdav=" + v.WebDAVSwitch + "\n"
	}
	if v.NASSwitch != "" { // absent: on while a NAS server is set up
		text += "nas=" + v.NASSwitch + "\n"
	}
	if v.FourDeckWaveform {
		text += "four_deck_waveform=1\n"
	}
	if v.ShadowMode != "auto" {
		text += "shadow_mode=" + v.ShadowMode + "\n"
	}
	if v.ConsoleLineView {
		text += "console_line_view=1\n"
	}
	if v.ConsoleDecks && v.FourDeckWaveform {
		text += "console_decks=1\n"
	}
	if v.ShareDecks {
		text += "share_decks=1\n"
	}
	if v.FourDeckRole != "auto" {
		text += "four_deck_role=" + v.FourDeckRole + "\n"
	}
	if !v.ProlinkWaveform {
		text += "prolink_waveform=0\n"
	}
	if v.UpfaderEcho {
		text += "upfader_echo=1\n"
	}
	if v.CrossfaderReverse {
		text += "crossfader_reverse=1\n"
	}
	if v.AutoAnalyze {
		text += "auto_analyze=1\n"
	}
	if v.VerboseLog {
		text += "verbose_log=1\n"
	}
	if v.DebugTelemetry {
		text += "debug_telemetry=1\n"
	}
	if v.MasterLimiter {
		text += "master_limiter=1\n"
	}
	if v.AnalyzePlaylist {
		text += "analyze_playlist=1\n"
	}
	if v.AutoGain {
		text += "auto_gain=1\n"
	}
	text += v.soundText()
	text += v.autoMixText()
	if !v.AIBeatgrid {
		// Read only by 5.4.0.2 and older, which turn AI Beatgrid on only for ai_beatgrid=1; this build ignores
		// the line. No ai_beatgrid=1 is written for BeatGridX either, so a downgrade never switches it on (#10).
		text += "ai_beatgrid=0\n"
	}
	// Always explicit: the Engine hook takes over analysis only for the exact value beatgridx.
	text += "analysis_engine=" + analyzerName(v.AIBeatgrid) + "\n"
	if v.PhonoA != "" && v.PhonoA != "line" {
		text += "phono_a=" + v.PhonoA + "\n"
	}
	if v.PhonoB != "" && v.PhonoB != "line" {
		text += "phono_b=" + v.PhonoB + "\n"
	}
	if v.DVSDeck1 != "" && v.DVSDeck1 != uiDVSDefault && slices.Contains(uiDVSModes, v.DVSDeck1) {
		text += "dvs_deck1=" + v.DVSDeck1 + "\n"
	}
	if v.DVSDeck2 != "" && v.DVSDeck2 != uiDVSDefault && slices.Contains(uiDVSModes, v.DVSDeck2) {
		key := "dvs_deck2="
		if dvsMicBoards[imagePrefix(deviceCompatible())] {
			key = "dvs_mics="
		}
		text += key + v.DVSDeck2 + "\n"
	}
	if v.DVSDeck3 != "" && v.DVSDeck3 != uiDVSDefault && slices.Contains(uiDVSModes, v.DVSDeck3) {
		text += "dvs_deck3=" + v.DVSDeck3 + "\n"
	}
	if v.DVSDeck4 != "" && v.DVSDeck4 != uiDVSDefault && slices.Contains(uiDVSModes, v.DVSDeck4) {
		text += "dvs_deck4=" + v.DVSDeck4 + "\n"
	}
	for i, n := range v.dvsStarts() {
		if *n != uiDVSStartDefault && *n >= 0 && *n <= uiDVSStartMax {
			text += fmt.Sprintf("dvs_start%d=%d\n", i+1, *n)
		}
	}
	if v.OmniSource {
		text += "omni_source=1\n"
	}
	if v.RemoteLoad {
		text += "remote_load=1\n"
	}
	if v.AutoTracklist {
		text += "auto_tracklist=1\n"
	}
	if v.ProlinkShare {
		text += "prolink_share=1\n"
	}
	if v.RekordboxShare != "" {
		text += "rekordbox_share=" + v.RekordboxShare + "\n"
	}
	if v.StreamSortRole != "" && v.StreamSortRole != "default" {
		text += "stream_sort_role=" + v.StreamSortRole + "\n"
	}
	if v.StreamSortOrder != "" && v.StreamSortOrder != "asc" {
		text += "stream_sort_order=" + v.StreamSortOrder + "\n"
	}
	if len(v.SearchFields) > 0 && !slices.Equal(v.SearchFields, uiDefaultSearchFields) {
		text += "search_fields=" + strings.Join(v.SearchFields, ",") + "\n"
	}
	if !v.CueCountdown {
		text += "cue_countdown=0\n"
	}
	if !v.DriveProtect {
		text += "drive_protect=0\n"
	}
	if !v.BootFilm {
		text += "boot_film=0\n"
	}
	if !v.TrackArrows {
		text += "track_arrows=0\n"
	}
	if !v.LoudnessOnDrive {
		text += "loudness_on_drive=0\n"
	}
	if v.PauseHiddenWaveforms != uiPauseHiddenWaveformsDefault {
		if v.PauseHiddenWaveforms {
			text += "pause_hidden_waveforms=1\n"
		} else {
			text += "pause_hidden_waveforms=0\n"
		}
	}
	if !v.TransitionHints {
		text += "transition_hints=0\n"
	}
	if v.HintSeconds != 15 {
		text += "hint_seconds=" + strconv.Itoa(v.HintSeconds) + "\n"
	}
	if v.HintSize != 1 {
		text += "hint_size=" + strconv.Itoa(v.HintSize) + "\n"
	}
	if v.BpmDecimals == 1 {
		text += "bpm_decimals=1\n"
	}
	if v.BrowserDualColumn {
		text += "browser_dual_column=1\n"
	}
	if !v.TracklistWaveform {
		text += "tracklist_waveform=0\n"
	}
	if v.TapWaveformToPreview {
		text += "tap_waveform_preview=1\n"
	}
	if slices.Contains(uiRbLibraryViews, v.RbLibraryView) && v.RbLibraryView != "folders" {
		text += "rb_library_view=" + v.RbLibraryView + "\n"
	}
	if v.BtOut > 0 && v.BtOut < 5 {
		text += "bt_out=" + strconv.Itoa(v.BtOut) + "\n"
	}
	if v.SyncGuardPct != 0 {
		text += "sync_guard_pct=" + strconv.Itoa(v.SyncGuardPct) + "\n"
	}
	if v.StagelinqTimeout != 5 && slices.Contains(uiStagelinqTimeouts, v.StagelinqTimeout) {
		text += "stagelinq_timeout=" + strconv.Itoa(v.StagelinqTimeout) + "\n"
	}
	if v.SwapLoopOrder {
		text += "swap_loop_order=1\n"
	}
	if v.LedBrightness != 100 && v.LedBrightness >= 20 && v.LedBrightness <= 100 {
		text += "led_brightness=" + strconv.Itoa(v.LedBrightness) + "\n"
	}
	if slices.Contains(uiUIScales, v.UIScale) && v.UIScale != 100 {
		text += "ui_scale=" + strconv.Itoa(v.UIScale) + "\n"
	}
	if v.StemsEqMode {
		text += "stems_eq_mode=1\n"
	}
	if v.StemsEqPast != "louder" && slices.Contains(uiStemsEqPasts, v.StemsEqPast) {
		text += "stems_eq_past=" + v.StemsEqPast + "\n"
	}
	if v.StemsComputers == stemsComputersAll {
		text += "stems_computers=" + v.StemsComputers + "\n"
	}
	if v.StemsHome != "library" && slices.Contains(uiStemsHomes, v.StemsHome) {
		text += "stems_home=" + v.StemsHome + "\n"
	}
	if v.EqModeBadges {
		text += "eq_mode_badges=1\n"
	}
	if v.PlaylistButtons {
		text += "playlist_buttons=1\n"
	}
	if !v.ShowStemsSource {
		text += "show_stems_source=0\n"
	}
	if v.FxOffOnLoad {
		text += "fx_off_on_load=1\n"
	}
	if v.ReadOnlyMedia != uiReadOnlyMediaDefault && slices.Contains(uiReadOnlyMediaModes, v.ReadOnlyMedia) {
		text += "read_only_media=" + v.ReadOnlyMedia + "\n"
	}
	if v.ProfileLoadMode != uiProfileLoadDefault && slices.Contains(uiProfileLoadModes, v.ProfileLoadMode) {
		text += "profile_load_mode=" + v.ProfileLoadMode + "\n"
	}
	if v.APFSShadow {
		text += "apfs_shadow=1\n"
	} else if _, err := os.Stat("/data/enginex/apfs-shadow.enable"); err == nil {
		// Explicit off overrides a legacy lab marker file when the DJ disables the setting.
		text += "apfs_shadow=0\n"
	}
	if v.HotCueParameterStems {
		text += "hot_cue_parameter_stems=1\n"
	}
	if v.StemsFX {
		text += "stems_fx=1\n"
	}
	if v.BeatJumpPads {
		text += "beat_jump_pads=1\n"
	}
	if v.PitchBendBeatJump {
		text += "pitch_bend_beat_jump=1\n"
	}
	if v.FineTempoMode {
		text += "fine_tempo_mode=1\n"
	}
	if slices.Contains(uiFineTempoRanges, v.FineTempoRange) && v.FineTempoRange != 4 {
		text += "fine_tempo_range=" + strconv.Itoa(v.FineTempoRange) + "\n"
	}
	if !v.KeyShiftPads {
		text += "key_shift_pads=0\n"
	}
	if v.KeyShiftCue != 1 {
		text += "key_shift_cue=" + strconv.Itoa(v.KeyShiftCue) + "\n"
	}
	text += v.performanceConfig()
	if v.RestoreBpmOnUnsync {
		text += "restore_bpm_on_unsync=1\n"
	}
	if v.GlideToOriginal {
		text += "glide_to_original=1\n"
	}
	if slices.Contains(uiGlideRates, v.GlideRate) && v.GlideRate != 1 {
		text += "glide_rate=" + strconv.FormatFloat(v.GlideRate, 'g', -1, 64) + "\n"
	}
	if len(v.MixstreamFx) == len(uiMixstreamFxDefaults) && !slices.Equal(v.MixstreamFx, uiMixstreamFxDefaults) {
		text += "mixstream_fx=" + strings.Join(v.MixstreamFx, ",") + "\n"
	}
	if v.TrackGain != uiTrackGainDefault && slices.Contains(uiTrackGains, v.TrackGain) {
		text += "track_gain=" + v.TrackGain + "\n"
	}
	if v.DeckBarAction != uiDeckBarActionDefault && slices.Contains(uiDeckBarActions, v.DeckBarAction) {
		text += "deck_bar_action=" + v.DeckBarAction + "\n"
	}
	if v.RollHideTriplets {
		text += "roll_hide_triplets=1\n"
	}
	if hidden := loadBeatFxHidden(strings.Join(v.BeatFxHidden, ",")); len(hidden) > 0 {
		text += "beatfx_hidden=" + strings.Join(hidden, ",") + "\n"
	}
	if len(v.PadModeSlots) == len(uiPadModeSlotDefaults) && !slices.Equal(v.PadModeSlots, uiPadModeSlotDefaults) {
		text += "pad_mode_slots=" + strings.Join(v.PadModeSlots, ",") + "\n"
	}
	if len(v.CustomPads) == len(uiCustomPadDefaults) && !slices.Equal(v.CustomPads, uiCustomPadDefaults) {
		text += "custom_pads=" + strings.Join(v.CustomPads, ",") + "\n"
	}
	if v.CustomPadsSplit {
		text += "custom_pads_split=1\n"
	}
	if v.JogInvertLeft {
		text += "jog_invert_left=1\n"
	}
	if v.JogInvertRight {
		text += "jog_invert_right=1\n"
	}
	if v.SdHighSpeed {
		text += "sd_high_speed=1\n"
	}
	// Older hooks still need the marker when a style is selected.
	if (!s.fxSelectorAvailable() || s.colorFXAvailable()) && (v.PioneerFx != "" && v.PioneerFx != "off" || v.ColorFxSlot == "per_sweep") {
		text += "color_fx_engine=new\n"
	}
	if (!s.fxSelectorAvailable() || s.colorFXAvailable()) && v.PioneerFx != "" && v.PioneerFx != "off" {
		text += "pioneer_fx=" + v.PioneerFx + "\n"
	}
	if v.ColorFxSlot != "" && v.ColorFxSlot != "all" && slices.Contains(uiColorFxSlots, v.ColorFxSlot) {
		text += "color_fx_slot=" + v.ColorFxSlot + "\n"
	}
	if !s.fxSelectorAvailable() || s.colorFXAvailable() {
		for _, t := range uiPioneerFxTypes {
			if val := *v.pioneerFxOverride(t); val != "off" && slices.Contains(uiPioneerFxOverrides, val) {
				text += "pioneer_fx_" + t + "=" + val + "\n"
			}
		}
	}
	if v.FxTimeMode == "ms" {
		text += "fx_time_mode=ms\n"
	}
	if v.FxTimeMs != 500 && v.FxTimeMs >= 10 && v.FxTimeMs <= 4000 {
		text += "fx_time_ms=" + strconv.Itoa(v.FxTimeMs) + "\n"
	}
	if v.FxSelectTimeoutMs != 3000 && slices.Contains(uiFxSelectTimeouts, v.FxSelectTimeoutMs) {
		text += "fx_select_timeout_ms=" + strconv.Itoa(v.FxSelectTimeoutMs) + "\n"
	}
	if v.FxKnobStep != 3 && slices.Contains(uiFxKnobSteps, v.FxKnobStep) {
		text += "fx_knob_step=" + strconv.Itoa(v.FxKnobStep) + "\n"
	}
	if slices.Contains(uiFanModes, v.FanMode) && v.FanMode != "auto" {
		text += "fan_mode=" + v.FanMode + "\n"
	}
	if slices.Contains(uiPerfProfiles, v.PerfProfile) && v.PerfProfile != "balanced" {
		text += "perf_profile=" + v.PerfProfile + "\n"
	}
	if !v.AutoGC {
		text += "auto_gc=0\n"
	}
	if !v.AutoSched {
		text += "auto_sched=0\n"
	}
	if v.ReverbOffTail != "" && v.ReverbOffTail != "off" && slices.Contains(uiReverbOffTails, v.ReverbOffTail) {
		text += "reverb_off_tail=" + v.ReverbOffTail + "\n"
	}
	if v.JogNudgeCurve != "" && v.JogNudgeCurve != "stock" && slices.Contains(uiJogNudgeCurves, v.JogNudgeCurve) {
		text += "jog_nudge_curve=" + v.JogNudgeCurve + "\n"
	}
	if v.JogNudgeMax != "" && v.JogNudgeMax != "100" && slices.Contains(uiJogNudgeMaxes, v.JogNudgeMax) {
		text += "jog_nudge_max=" + v.JogNudgeMax + "\n"
	}
	if v.SrcMode != "" && v.SrcMode != "sinc" && slices.Contains(uiSrcModes, v.SrcMode) {
		text += "src_mode=" + v.SrcMode + "\n"
	}
	if v.TrackSound != "clean" && slices.Contains(uiTrackSounds, v.TrackSound) {
		text += "track_sound=" + v.TrackSound + "\n"
	}
	if v.GitHubRepo != defaultGitHubRepo {
		text += "github_repo=" + v.GitHubRepo + "\n"
	}
	if v.ConsoleHTTPS {
		text += "console_https=1\n"
	}
	path := filepath.Join(dir, "settings.conf")
	if existing, err := os.ReadFile(path); err == nil && string(existing) == text {
		if runDir := bootRunDir(dir); runDir != "" {
			_ = os.Remove(filepath.Join(runDir, "settings.conf"))
		}
		return writeUIScaleEnv(v.UIScale)
	}
	if err = writeSettingsWithBackstop(dir, path, []byte(text), 0o644); err != nil {
		return err
	}
	s.syncDVSProcess(v)
	return writeUIScaleEnv(v.UIScale)
}

func normalizeColorFxSlotStyle(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "off" || s == "none" {
		s = "stock"
	}
	if !slices.Contains(uiColorFxSlotStyles, s) {
		return "", false
	}
	return s, true
}

func parseColorFxSlots(val string) ([]string, bool) {
	parts := strings.Split(val, ",")
	if len(parts) != len(uiColorFxSlotStyleDefaults) {
		return nil, false
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		style, ok := normalizeColorFxSlotStyle(p)
		if !ok {
			return nil, false
		}
		out[i] = style
	}
	return out, true
}

// cfx_slots used Filter/Echo/Wash/Noise order (not uiPioneerFxTypes order).
// Keep just one persisted routing table; never clear the fifth, Reverb, button.
var legacyColorFxButtons = [...]string{"filter", "echo", "wash", "noise"}

func (v *uiSettings) setLegacyColorFxSlots(slots []string) {
	v.ColorFxSlot = "per_sweep"
	for i, t := range legacyColorFxButtons {
		style := slots[i]
		if style == "stock" {
			style = "off"
		}
		*v.pioneerFxOverride(t) = style
	}
}

func (v *uiSettings) legacyColorFxSlots() []string {
	slots := slices.Clone(uiColorFxSlotStyleDefaults)
	if v.ColorFxSlot == "per_sweep" {
		for i, t := range legacyColorFxButtons {
			if style := *v.pioneerFxOverride(t); style != "" && style != "off" {
				slots[i] = style
			}
		}
	}
	return slots
}

func (s *Server) updateLegacyColorFxSlots(v *uiSettings, q url.Values) bool {
	var slots []string
	if q.Has("colorFxSlots") {
		var ok bool
		if slots, ok = parseColorFxSlots(q.Get("colorFxSlots")); !ok {
			return false
		}
	}
	for i, keys := range [4][2]string{
		{"colorFxSlotFilter", "cfxSlot1"}, {"colorFxSlotEcho", "cfxSlot2"},
		{"colorFxSlotWash", "cfxSlot3"}, {"colorFxSlotNoise", "cfxSlot4"},
	} {
		for _, k := range keys {
			if !q.Has(k) {
				continue
			}
			style, ok := normalizeColorFxSlotStyle(q.Get(k))
			if !ok {
				return false
			}
			if slots == nil {
				slots = v.legacyColorFxSlots()
			}
			slots[i] = style
		}
	}
	if slots != nil && q.Get("colorFxSlot") != "per_sweep" {
		if !s.colorFXOnBoard() {
			return false
		}
		v.setLegacyColorFxSlots(slots)
		if !q.Has("pioneerFx") {
			v.PioneerFx = "off"
		}
	}
	return true
}

// Color FX Button = Per Sweep FX (color_fx_slot=per_sweep, engine_ui_hook.c color_fx_route.h): pioneer_fx_<type>= is
// what one Sweep FX button's filter knob plays then, off (the default, never written) or a style; pioneer_fx= stays saved
// but is not played. With any other color_fx_slot= the per-button styles are kept but not played. A value that is not a
// style (the "global" of earlier test builds, a typo) reads as off, as in the hook. The JSON fields are omitempty so a
// settings copy from a deck without them names no invalid empty value.
// The buttons, in the Color FX Button order:
var uiPioneerFxTypes = []string{"filter", "noise", "echo", "wash", "reverb"}

// colorFXOnBoard: this deck has Color FX on its channel knobs, so Per Sweep FX can be chosen. Not on the players
// (no channel knob) nor on a PX board whose hook runs the FX selector without Color FX.
func (s *Server) colorFXOnBoard() bool {
	return !playerBoards[s.board] && (!s.fxSelectorAvailable() || s.colorFXAvailable())
}

// pioneerFxOverride is the field of one Sweep FX button's style, or nil for a name that is not one.
func (v *uiSettings) pioneerFxOverride(t string) *string {
	switch t {
	case "filter":
		return &v.PioneerFxFilter
	case "echo":
		return &v.PioneerFxEcho
	case "wash":
		return &v.PioneerFxWash
	case "noise":
		return &v.PioneerFxNoise
	case "reverb":
		return &v.PioneerFxReverb
	}
	return nil
}

// uiPioneerFxQueryKey is the /api/ui parameter and JSON name of a Sweep FX button's style: pioneerFxFilter, ...
func uiPioneerFxQueryKey(t string) string {
	return "pioneerFx" + strings.ToUpper(t[:1]) + t[1:]
}

// Caller holds uiMu. Preserve unrelated/unknown settings during migration.
func (s *Server) migratePioneerFX() error {
	path := filepath.Join(s.uiDir(), "settings.conf")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if !strings.HasPrefix(line, "pioneer_fx=") {
			kept = append(kept, line)
		}
	}
	if len(kept) == len(lines) {
		return nil
	}
	f, err := os.CreateTemp(s.uiDir(), ".fx-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.Join(kept, "\n"))
	if err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err == nil {
		err = ce
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Server) deckClockWanted(now time.Time) bool {
	if s.shadow != nil {
		s.shadow.mu.Lock()
		polled := s.shadow.clockPolled
		s.shadow.mu.Unlock()
		if !polled.IsZero() && now.Sub(polled) < 15*time.Second {
			return true
		}
	}
	if preparing, _ := s.usbPreparingState(now); preparing {
		return true
	}
	if s.prolinkExport != nil && s.prolinkShareOn.Load() && s.prolinkExport.HasPlayers() { // a CDJ wants to know what our decks do (link_unit.go)
		return true
	}
	if s.liveStemsReadyAndEnabled() || s.stemsMgr.computers.tells.Load() { // the drive is read with care while a deck plays (stems_disk.go)
		return true
	}
	m := s.modsManager()
	// The Maestro build runs under its own id; older installs still use the shared one.
	return m.IsModEnabled("maestro-dmx-studio") || m.IsModEnabled("dmx-studio")
}

// maestroMod is the id of the enabled MaestroDMX Mod, "" without one. Its panel must be in the applied
// overlay, so a Mod this firmware refused has no tab. Early Maestro builds ran under DMX Studio's own
// id; the official DMX Studio has no MaestroNative.qml and never gets the tab.
func (s *Server) maestroMod() string {
	overlay := filepath.Join(s.uiDir(), "mods-overlay", "EngineXMods")
	for _, mod := range [][2]string{{"maestro-dmx-studio", "Panel.qml"}, {"dmx-studio", "MaestroNative.qml"}} {
		if _, err := os.Stat(filepath.Join(overlay, mod[0], mod[1])); err == nil && s.modsManager().IsModEnabled(mod[0]) {
			return mod[0]
		}
	}
	return ""
}

// scope is the service the deck's native browser currently shows.
func (s *Server) scope() string {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().Scope
}

func (s *Server) deezerARLReady() bool {
	if strings.TrimSpace(s.savedDeezerOwner().ARL) == "" {
		return false
	}
	s.mu.Lock()
	deleted := s.ownerDeleted["deezer"]
	s.mu.Unlock()
	return !deleted
}

// scopeLoggedIn reports whether the DJ has an active login (or link source)
// for scope. Real TIDAL logs in via Engine's native OAuth flow after selecting
// TIDAL, so it is gated by the TIDAL switch in sources rather than here.
func (s *Server) scopeLoggedIn(scope string) bool {
	if scope == "" || scope == "tidal" {
		return true
	}
	if scope == rekordboxScope {
		return s.rekordboxHost() != nil || len(s.rbxPlayers()) > 0
	}
	if scope == nasScope {
		return s.nasAvailable()
	}
	if _, _, server := serverScopeOf(scope); server {
		_, ok := s.serverByScope(scope)
		return ok
	}
	if k, pk, sid, ok := parsePeerServerScope(scope); ok {
		_, _, alive := s.peerServerEndpoint(k, pk, sid)
		return alive
	}
	if scope == "deezer" && s.deezerARLReady() {
		return true
	}
	if s.tidal == nil {
		return false
	}
	for _, session := range s.tidal.sourcesFor(scope) {
		if !session.Guest && session.Provider == scope && ready(session.p) {
			return true
		}
	}
	return false
}

// One metadata lookup only: never follow symlinks or read USB contents here.
func (s *Server) usbPreparingState(now time.Time) (bool, *usbPrepareStatus) {
	path := s.cfg.USBPreparingPath
	if path == "" {
		path = "/run/enginex-usb-preparing"
	}
	readStatus := func(p string, maxAge time.Duration) (string, bool) {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() {
			return "", false
		}
		age := now.Sub(info.ModTime())
		if age > maxAge || age < -5*time.Second {
			return "", false
		}
		if info.Size() <= 0 || info.Size() > 4096 {
			return "", true
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return "", true
		}
		return strings.TrimSpace(string(data)), true
	}

	// The status of a job that was killed is no conversion: the banner goes with it.
	if text, ok := readStatus(path, 30*time.Second); ok && bridge.ConversionInProgress(path) {
		if strings.HasPrefix(text, "{") {
			var st usbPrepareStatus
			if json.Unmarshal([]byte(text), &st) == nil {
				if st.State == "error" {
					return false, &st
				}
				if st.State == "" {
					st.State = "loading"
				}
				if st.Kind == "" {
					st.Kind = "usb"
				}
				return true, &st
			}
		}
		return true, nil
	}

	if text, ok := readStatus(path+".err", 8*time.Second); ok && strings.HasPrefix(text, "{") {
		var st usbPrepareStatus
		if json.Unmarshal([]byte(text), &st) == nil && st.Error != "" {
			st.State = "error"
			return false, &st
		}
	}
	return false, nil
}

func (s *Server) isLegacy504Pack() bool {
	enDir := filepath.Join(s.uiDir(), "packs", "en")
	if _, err := os.Stat(filepath.Join(enDir, "Skins", "EmbeddedCommon", "EmbeddedMain.qml")); err == nil {
		if _, jerr := os.Stat(filepath.Join(enDir, "ControlSurfaceModules", "ControlSurfaceModules", "JogWheel.qml")); errors.Is(jerr, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (s *Server) uiStatus(w http.ResponseWriter, r *http.Request) {
	var (
		v            uiSettings
		relay        relayConfigStatus
		tunnelStatus TunnelStatus
	)
	// The screen's own poll says which deck of the Engine Link this unit is (only the unit itself is believed). Without
	// it a console with no linked view on could not answer a linked deck about its own drives.
	if r.URL.Path == "/v1/enginex/ui" && writeBackFromDeck(r) {
		s.observeLinkHeader(r)
	}
	s.readUISnapshotWithLive(func(epoch string) ([]string, []string, func(int64)) {
		s.uiMu.Lock()
		s.migrateLinkedViewLocked()
		s.migrateReadOnlyMediaLocked()
		v = s.loadUI()
		nasReady := s.nasAvailableLocked()
		nf := s.loadNASFileLocked()
		v.WebDAV, v.NAS = serverViews(kindWebDAV, nf), serverViews(kindNAS, nf)
		v.WebDAVOn, v.NASOn = serversOn(kindWebDAV, v, nf), serversOn(kindNAS, v, nf)
		// Every enabled server of a kind that is on is its own entry in Sources (the
		// slot's SMB server is "nas", added below as before).
		var serverScopes []string
		for _, k := range serverKinds {
			if !serversOn(k, v, nf) {
				continue
			}
			for _, e := range serverEntries(k, nf) {
				if e.qualified() && nasConfigReady(e.cfg) {
					serverScopes = append(serverScopes, e.Scope())
				}
			}
		}
		localTargets := s.localEnabledTargetHashesLocked(v, nf)
		s.setPeerLocalTargets(localTargets)
		v.FXSelectorAvailable = s.fxSelectorAvailable()
		v.ColorFXAvailable = s.colorFXAvailable()
		// pioneer_fx is the channel knobs' style now; only a PX board without them drops it.
		if v.FXSelectorAvailable && !v.ColorFXAvailable {
			if err := s.migratePioneerFX(); err != nil {
				log.Printf("FX selector settings migration: %v", err)
			}
			v.PioneerFx = "off"
			if v.ColorFxSlot == "per_sweep" {
				v.ColorFxSlot = "all"
			}
			v.ColorFxSlots = slices.Clone(uiColorFxSlotStyleDefaults)
			for _, t := range uiPioneerFxTypes {
				*v.pioneerFxOverride(t) = "off"
			}
		}
		v.TimeZone = s.loadSavedTimeZoneLocked()
		v.ComputerModeStart = s.computerModeStart()
		s.uiMu.Unlock()
		v.AmHelperConfigured = s.appleMusic != nil && s.appleMusic.HelperConfig().URL != ""
		v.TidalLoggedIn = s.tidal != nil && s.tidal.hasRealAuth()
		v.TidalSynthetic = s.tidal != nil && s.tidal.isSyntheticAccountOnly()
		v.BroadcastEnabled = s.BroadcastEnabled()
		v.InstantStems = s.instantStemsOn.Load()
		v.LoggedIn = []string{}
		if s.tidal != nil {
			for _, session := range s.tidal.sources() {
				if !session.Guest && ready(session.p) && !slices.Contains(v.LoggedIn, session.Provider) {
					v.LoggedIn = append(v.LoggedIn, session.Provider)
				}
			}
		}
		if !slices.Contains(v.LoggedIn, "deezer") && s.deezerARLReady() {
			v.LoggedIn = append(v.LoggedIn, "deezer")
		}
		name := ""
		if host := s.rekordboxHostIf(v.ProlinkShare); host != nil { // not saved: the source is there while the computer is
			name = host.Name
		} else if players := s.rbxPlayersIf(v.ProlinkShare); len(players) > 0 { // or a player whose media it lists
			name = players[0].Name
		}
		if name != "" {
			v.Sources = append(slices.Clone(v.Sources), rekordboxScope)
			v.LoggedIn = append(v.LoggedIn, rekordboxScope)
			v.RekordboxName = name
		}
		if nasReady {
			v.Sources = append(slices.Clone(v.Sources), nasScope)
			v.LoggedIn = append(v.LoggedIn, nasScope)
		}
		v.Sources = append(slices.Clone(v.Sources), serverScopes...)
		v.LoggedIn = append(v.LoggedIn, serverScopes...)
		if linked := s.linkedServerViews(localTargets); len(linked) > 0 {
			v.LinkedServers = linked
			for _, lv := range linked {
				v.Sources = append(slices.Clone(v.Sources), lv.Scope)
				v.LoggedIn = append(v.LoggedIn, lv.Scope)
			}
		}
		if !PerfModeBlocksOptionalServices(v.PerformanceMode) {
			relay = s.relayStatusView()
			v.RelayURL, v.DeemixPasswordSet = relay.RelayURL, relay.PasswordSet
		}
		if s.prolinkExport != nil {
			st := s.prolinkExport.Status()
			v.ProlinkExportActive = st.Enabled && st.Root != ""
		}
		if r.URL.Path == "/v1/enginex/ui" {
			tunnelStatus = s.TunnelManager().Status("")
		}
		v.Epoch = epoch
		return v.Sources, v.LoggedIn, func(rev int64) { v.Rev = rev }
	})
	if ver := s.installedVersion(); ver != "" && ver != "dev" {
		v.Version = ver
		v.Release = s.installedReRelease(ver)
	}
	compat := deviceCompatible()
	board := imagePrefix(compat)
	v.Board = board
	v.BuildTag = currentBuildTag()
	v.Player = playerBoards[board]
	v.Capabilities = deviceCapabilities(compat)
	if s.isLegacy504Pack() {
		v.Capabilities.JogWheel = false
	}
	if !v.Capabilities.JogWheel {
		v.JogInvertLeft = false
		v.JogInvertRight = false
	}
	if !v.Player {
		v.PhonoA = "line"
		v.PhonoB = "line"
		v.JogNudgeCurve = "stock"
		v.JogNudgeMax = "100"
		v.SrcMode = "sinc"
	}
	if v.PhonoA == "" {
		v.PhonoA = "line"
	}
	if v.PhonoB == "" {
		v.PhonoB = "line"
	}
	if v.JogNudgeCurve == "" {
		v.JogNudgeCurve = "stock"
	}
	if v.JogNudgeMax == "" {
		v.JogNudgeMax = "100"
	}
	if v.SrcMode == "" {
		v.SrcMode = "sinc"
	}
	if !v.Capabilities.DVS {
		v.DVSDeck1, v.DVSDeck2, v.DVSDeck3, v.DVSDeck4 = uiDVSDefault, uiDVSDefault, uiDVSDefault, uiDVSDefault
		for _, n := range v.dvsStarts() {
			*n = uiDVSStartDefault
		}
	}
	if v.DVSDeck1 == "" {
		v.DVSDeck1 = uiDVSDefault
	}
	if v.DVSDeck2 == "" {
		v.DVSDeck2 = uiDVSDefault
	}
	if v.DVSDeck3 == "" {
		v.DVSDeck3 = uiDVSDefault
	}
	if v.DVSDeck4 == "" {
		v.DVSDeck4 = uiDVSDefault
	}
	v.SdHighSpeedPending = s.sdHighSpeedPending(v.SdHighSpeed)
	v.BeatFxNames = s.beatFxNames()
	if v.BeatFxHidden == nil {
		v.BeatFxHidden = []string{}
	}
	v.FourDeckRoleActive = s.activeRole(v)
	now := time.Now()
	v.DeckClock = s.deckClockWanted(now)
	v.MaestroMod = s.maestroMod()
	v.ModTiles = nil
	if NormalizePerformanceMode(v.PerformanceMode) == PerfModeStandard {
		v.ModTiles = s.modsManager().ControlCenterTiles()
	}
	v.TrackGainWatch = s.trackGainBackfillActive()
	v.TrackGainLive = trackGainHookLive()
	v.AutoMixMod = s.modsManager().IsModEnabled("automix-go")
	v.Mic2Aux = mic2Aux(v.Capabilities)
	if !v.Capabilities.TrackGain {
		v.TrackGain, v.TrackGainWatch = uiTrackGainDefault, false // not available on this model: whatever settings.conf says
	}
	if v.DeckClock {
		s.rbPriorityQueue().RefreshDeckActivity(now)
	}
	v.USBPreparing, v.USBPrepare = s.usbPreparingState(now)
	httpsOn := s.httpsOfferedLocked(v.ConsoleHTTPS)
	if httpsOn {
		v.HTTPSPort = s.httpsPortNum()
	}
	consoleLink := "http://" + lanHost() + ":8080"
	if httpsOn {
		consoleLink = "https://" + net.JoinHostPort(lanHost(), s.httpsPortStr())
	}
	if public := s.publicConsoleURL(); public != "" {
		consoleLink = public
	}
	// The deck's own pack applies the answer to a setting it posts like a poll's: an answer
	// without what the poll has (the hook's state among it) took that away until the next
	// poll that applies, 3 to 30 s later, and a paused shadow copy played for that long.
	if r.URL.Path == "/v1/enginex/ui" {
		dbg := v.DebugTelemetry || shadowDebugFlagged()
		v.DebugTelemetry = dbg
		if s.shadow != nil {
			s.shadow.dbg.set(dbg)
		}
		featuresOff := runningFeaturesOff()
		if featuresOff == nil {
			featuresOff = []string{}
		}
		pausedFollow := runningFeatureOn("shadow-paused-follow")
		if s.shadow != nil {
			s.shadow.pausedFollow.Store(pausedFollow)
		}
		var coming *map[string]string
		if songs := s.along.troubles(); songs != nil {
			coming = &songs
		}
		body, err := json.Marshal(struct {
			uiSettings
			AccessCode string       `json:"accessCode"`
			ConsoleURL string       `json:"consoleUrl"`
			Tunnel     TunnelStatus `json:"tunnel"`
			// LANStems: the home legacy-stemsd last seen, for Settings -> About (#148).
			LANStems *stems.LANState `json:"lanStems,omitempty"`
			// FeaturesOff: hook features the running Engine has off; always sent
			// (empty [] when none or unknown) so a running UI clears stale entries.
			FeaturesOff []string `json:"featuresOff"`
			// ShadowPausedFollow: the running hook moves a paused shadow deck's line;
			// always sent (also false) so a running UI clears stale true state.
			ShadowPausedFollow bool `json:"shadowPausedFollow"`
			// ModsOff: this EngineX start runs without the DJ's Mods (see modsSwitchedOff); the deck says so once.
			ModsOff bool `json:"modsOff,omitempty"`
			// Coming: there while a deck has a song that still comes in; it names those that have not come far enough or never will
			// (alongSongs.troubles).
			Coming *map[string]string `json:"coming,omitempty"`
		}{v, s.cfg.AccessToken, consoleLink, tunnelStatus, relay.LANStems, featuresOff, pausedFollow, s.modsSwitchedOff(), coming})
		if err != nil {
			s.failUI(w, http.StatusInternalServerError, err)
			return
		}
		// The Engine UI polls this periodically; an unchanged digest spares it the
		// JSON.parse and ~40 property writes (V4 garbage on the GUI thread), and
		// If-None-Match spares transferring/buffering the body altogether (304).
		digest := strconv.FormatUint(fnvSum(string(body)), 16)
		w.Header().Set("X-UI-Digest", digest)
		w.Header().Set("ETag", `"`+digest+`"`)
		s.setUIRevHeaders(w, v.Rev, v.Epoch)
		if inm := strings.Trim(strings.TrimSpace(r.Header.Get("If-None-Match")), `"`); inm != "" && inm == digest {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(append(body, '\n'))
		return
	}
	s.setUIRevHeaders(w, v.Rev, v.Epoch)
	respond(w, v)
}

func parseBoolParam(val string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "1", "true":
		return true, true
	case "0", "false":
		return false, true
	default:
		return false, false
	}
}

// streamSortRoleAliases are the other names a sort menu gives the roles of uiStreamSortRoles (lower case).
// Engine's classic menu says song, bpm, artist, key, rating, length, dateImported and playOrder; the One
// Library menu's SortViewModel names its fields itself. A name nobody knows is still refused.
var streamSortRoleAliases = map[string]string{
	"playorder": "default", "title": "song", "name": "song", "musicalkey": "key", "camelot": "key",
	"duration": "length", "dateadded": "dateImported", "dateimported": "dateImported",
}

// canonicalStreamSortRole is the role of uiStreamSortRoles that a menu's field name stands for.
func canonicalStreamSortRole(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if slices.Contains(uiStreamSortRoles, name) {
		return name, true
	}
	if role, ok := streamSortRoleAliases[strings.ToLower(name)]; ok {
		return role, true
	}
	for _, role := range uiStreamSortRoles {
		if strings.EqualFold(role, name) {
			return role, true
		}
	}
	return "", false
}

// uiUpdate changes the settings named in the query string. restart=1 restarts
// Engine afterwards, for settings that take effect when Engine starts. A
// language switches the deck live (the pack follows lang= through its UI
// poll); only the Ultra pack bakes its language, so the console asks for a
// restart there.
func (s *Server) uiUpdate(w http.ResponseWriter, r *http.Request) {
	q, queryErr := url.ParseQuery(r.URL.RawQuery)
	if r.Body != nil && strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body map[string]any
		r.Body = http.MaxBytesReader(w, r.Body, jsonBodyLimit)
		dec := json.NewDecoder(r.Body)
		// Exactly one value: anything but white space after it is a bad request too. No body at all is fine when the query
		// names the settings: the page's selects POST ui?key=value and send nothing else (#507).
		err := dec.Decode(&body)
		if noBody := err == io.EOF && len(q) > 0; !noBody && (err != nil || dec.Decode(new(any)) != io.EOF) {
			s.failUI(w, http.StatusBadRequest, errors.New("invalid settings JSON"))
			return
		}
		for k, v := range body {
			if !q.Has(k) {
				q.Set(k, fmt.Sprint(v))
			}
		}
	}
	padEdit, padStatus := parsePerformancePadEdit(r, q, queryErr)
	if padStatus != 0 {
		s.failUI(w, padStatus, errors.New("invalid custom pad edit"))
		return
	}
	if q.Has("applyScene") && !s.guardPerformanceScene(w, r) {
		return
	}
	// A sort menu names its fields its own way (canonicalStreamSortRole), and asc/desc in either case.
	if q.Has("streamSortRole") {
		if role, ok := canonicalStreamSortRole(q.Get("streamSortRole")); ok {
			q.Set("streamSortRole", role)
		}
	}
	if q.Has("streamSortOrder") {
		q.Set("streamSortOrder", strings.ToLower(strings.TrimSpace(q.Get("streamSortOrder"))))
	}
	if q.Has("fxUnit") || q.Has("fxMode") {
		s.fxSelectorUpdate(w, r, q)
		return
	}
	if q.Has("timezone") && len(q) == 1 {
		s.timezoneUpdate(w, q.Get("timezone"))
		return
	}
	if q.Has("computerModeStart") { // #571
		if len(q) != 1 {
			s.failUI(w, 400, errors.New("computerModeStart is set alone"))
			return
		}
		s.computerModeStartUpdate(w, r, q.Get("computerModeStart"))
		return
	}
	// #509: the deck's UI pack reports the board's Beat FX list; never from the LAN console API.
	if q.Has("beatFxNames") {
		if strings.HasPrefix(r.URL.Path, "/api/") || len(q) != 1 {
			s.failUI(w, 400, errors.New("beatFxNames is reported by the deck alone"))
			return
		}
		s.beatFxNamesUpdate(w, q.Get("beatFxNames"))
		return
	}
	// The switch belongs to the deck: not from the LAN console API. Tunnels
	// never reach /v1 (the gateway refuses relayed requests, ForwardHandler).
	if (q.Has("remoteLoad") || q.Has("remote_load")) && strings.HasPrefix(r.URL.Path, "/api/") {
		s.failUI(w, 403, errors.New("remoteLoad can only be changed on the deck"))
		return
	}
	if q.Has("relayUrl") && !validRelayURL(q.Get("relayUrl")) {
		s.failUI(w, 400, errInvalidRelayURL)
		return
	}
	// Validate the scope once, before login lookup and before taking uiMu.
	if q.Has("scope") {
		want := q.Get("scope")
		if _, _, server := serverScopeOf(want); !server && !isPeerServerScope(want) && !isCloud(want) && !slices.Contains(uiScopes, want) {
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		if !s.scopeLoggedIn(want) {
			s.failUI(w, http.StatusConflict, errors.New("source is not logged in"))
			return
		}
	}
	clientID, writeSeq, hasWriteSeq := parseClientWriteSeq(r)
	s.uiMu.Lock()
	if r.Context().Err() != nil {
		s.uiMu.Unlock()
		return
	}
	if hasWriteSeq && s.uiWriteSeq.stale(clientID, writeSeq) {
		s.uiMu.Unlock()
		s.failUI(w, http.StatusConflict, errors.New("stale write sequence"))
		return
	}
	s.migrateLinkedViewLocked()
	s.migrateReadOnlyMediaLocked()
	v := s.loadUI()
	keyboardLayouts := v.KeyboardLayouts
	if len(keyboardLayouts) == 0 {
		keyboardLayouts = s.availableKeyboardLayouts()
	}
	pairedParamSet, pairedParamVal := false, false
	prevShadowMode := v.ShadowMode
	prevConsoleHTTPS := v.ConsoleHTTPS
	prevSdHighSpeed := v.SdHighSpeed
	prevPerfMode := v.PerformanceMode
	bad := func(field, val string, allowed []string) bool {
		return q.Has(field) && !slices.Contains(allowed, val)
	}
	if bad("spotifySource", q.Get("spotifySource"), uiSpotifySources) || bad("stemsTarget", q.Get("stemsTarget"), uiStemsTargets) || bad("stemsQuality", q.Get("stemsQuality"), uiStemsQualities) || bad("lang", q.Get("lang"), uiLanguages) || bad("keyboardLayout", q.Get("keyboardLayout"), keyboardLayouts) || bad("waveform", q.Get("waveform"), uiWaveforms) || bad("quality", q.Get("quality"), uiQualities) || bad("neteaseMode", q.Get("neteaseMode"), uiNeteaseModes) || bad("fourDeckRole", q.Get("fourDeckRole"), uiFourDeckRoles) || bad("streamSortRole", q.Get("streamSortRole"), uiStreamSortRoles) || bad("streamSortOrder", q.Get("streamSortOrder"), uiStreamSortOrders) || bad("pioneerFx", q.Get("pioneerFx"), uiPioneerFxModes) || bad("colorFxEngine", q.Get("colorFxEngine"), uiColorFxEngines) || bad("colorFxSlot", q.Get("colorFxSlot"), uiColorFxSlots) || bad("pioneerFxFilter", q.Get("pioneerFxFilter"), uiPioneerFxOverrides) || bad("pioneerFxEcho", q.Get("pioneerFxEcho"), uiPioneerFxOverrides) || bad("pioneerFxWash", q.Get("pioneerFxWash"), uiPioneerFxOverrides) || bad("pioneerFxNoise", q.Get("pioneerFxNoise"), uiPioneerFxOverrides) || bad("pioneerFxReverb", q.Get("pioneerFxReverb"), uiPioneerFxOverrides) || bad("shadowMode", q.Get("shadowMode"), uiShadowModes) || bad("githubMirror", q.Get("githubMirror"), uiGitHubMirrors) || bad("imeMode", q.Get("imeMode"), uiImeModes) || bad("fxTimeMode", q.Get("fxTimeMode"), uiFxTimeModes) || bad("rbLibraryView", q.Get("rbLibraryView"), uiRbLibraryViews) || bad("deckBarAction", q.Get("deckBarAction"), uiDeckBarActions) || bad("trackGain", q.Get("trackGain"), uiTrackGains) || bad("profileLoadMode", q.Get("profileLoadMode"), uiProfileLoadModes) {
		s.uiMu.Unlock()
		s.failUI(w, 400, errors.New("invalid setting"))
		return
	}
	if !padEdit.apply(&v) || !v.updatePerformanceSettings(q) || bad("fanMode", q.Get("fanMode"), uiFanModes) || bad("perfProfile", q.Get("perfProfile"), uiPerfProfiles) ||
		!s.updateLegacyColorFxSlots(&v, q) {
		s.uiMu.Unlock()
		s.failUI(w, 400, errors.New("invalid setting"))
		return
	}
	if q.Get("colorFxSlot") == "per_sweep" && !s.colorFXOnBoard() {
		s.uiMu.Unlock()
		s.failUI(w, 400, errors.New("invalid setting"))
		return
	}
	if q.Has("consoleHttps") || q.Has("console_https") {
		param := q.Get("consoleHttps")
		if !q.Has("consoleHttps") {
			param = q.Get("console_https")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ConsoleHTTPS = b
	}
	if q.Has("engineLighting") || q.Has("engine_lighting") {
		param := q.Get("engineLighting")
		if !q.Has("engineLighting") {
			param = q.Get("engine_lighting")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.EngineLighting = b
	}
	for _, setting := range []struct {
		query, legacy string
		dst           *bool
	}{
		{"soundSwitchQuickAccess", "sound_switch_quick_access", &v.SoundSwitchQuickAccess},
		{"eqModeBadges", "eq_mode_badges", &v.EqModeBadges},
		{"keyShiftPads", "key_shift_pads", &v.KeyShiftPads},
		{"stageLinqRelay", "stagelinq_relay", &v.StageLinqRelay},
		{"imeFuzzy", "ime_fuzzy", &v.ImeFuzzy},
		{"autoGc", "auto_gc", &v.AutoGC},
		{"autoSched", "auto_sched", &v.AutoSched},
		{"playlistButtons", "playlist_buttons", &v.PlaylistButtons},
		{"showStemsSource", "show_stems_source", &v.ShowStemsSource},
	} {
		if q.Has(setting.query) || q.Has(setting.legacy) {
			param := q.Get(setting.query)
			if !q.Has(setting.query) {
				param = q.Get(setting.legacy)
			}
			b, ok := parseBoolParam(param)
			if !ok {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("invalid setting"))
				return
			}
			*setting.dst = b
		}
	}
	if q.Has("githubMirror") {
		v.GitHubMirror = q.Get("githubMirror")
	}
	if q.Has("fanMode") {
		v.FanMode = q.Get("fanMode")
	}
	if q.Has("perfProfile") {
		v.PerfProfile = q.Get("perfProfile")
	}
	if q.Has("imeMode") || q.Has("ime_mode") {
		val := q.Get("imeMode")
		if !q.Has("imeMode") {
			val = q.Get("ime_mode")
		}
		if !slices.Contains(uiImeModes, val) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ImeMode = val
	}
	if q.Has("uiTheme") || q.Has("ui_theme") {
		val := q.Get("uiTheme")
		if !q.Has("uiTheme") {
			val = q.Get("ui_theme")
		}
		norm, ok := normalizeUiTheme(val)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.UiTheme = norm
	}
	if q.Has("bootAnim") || q.Has("boot_anim") {
		val := q.Get("bootAnim")
		if !q.Has("bootAnim") {
			val = q.Get("boot_anim")
		}
		if !slices.Contains(uiBootAnims, val) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BootAnim = val
	}
	if q.Has("keyShiftCue") || q.Has("key_shift_cue") {
		raw := strings.TrimSpace(q.Get("keyShiftCue"))
		if !q.Has("keyShiftCue") {
			raw = strings.TrimSpace(q.Get("key_shift_cue"))
		}
		var cue int
		if strings.EqualFold(raw, "off") {
			cue = 0
		} else {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || n > 8 {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("invalid setting"))
				return
			}
			cue = n
		}
		v.KeyShiftCue = cue
	}
	if q.Has("performanceMode") || q.Has("performance_mode") {
		raw := q.Get("performanceMode")
		if !q.Has("performanceMode") {
			raw = q.Get("performance_mode")
		}
		pm := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiPerformanceModes, pm) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.PerformanceMode = pm
	}
	if q.Has("shadowMode") {
		v.ShadowMode = q.Get("shadowMode")
	}
	if q.Has("rbLibraryView") {
		v.RbLibraryView = q.Get("rbLibraryView")
	}
	if q.Has("verboseLog") {
		b, ok := parseBoolParam(q.Get("verboseLog"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.VerboseLog = b
	}
	if q.Has("fourDeckWaveform") {
		b, ok := parseBoolParam(q.Get("fourDeckWaveform"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FourDeckWaveform = b
		if !b {
			v.PairedView = false // the paired view is a view of the 4-deck layout
			v.ConsoleDecks = false
		}
	}
	if q.Has("consoleLineView") {
		b, ok := parseBoolParam(q.Get("consoleLineView"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ConsoleLineView = b && consoleLineBoards[imagePrefix(deviceCompatible())]
	}
	if q.Has("consoleDecks") {
		b, ok := parseBoolParam(q.Get("consoleDecks"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ConsoleDecks = b && v.FourDeckWaveform && playerBoards[imagePrefix(deviceCompatible())]
	}
	if q.Has("shareDecks") {
		b, ok := parseBoolParam(q.Get("shareDecks"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ShareDecks = b && playerBoards[imagePrefix(deviceCompatible())]
	}
	if q.Has("pairedView") {
		b, ok := parseBoolParam(q.Get("pairedView"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		pairedParamSet, pairedParamVal = true, b
		v.PairedView = false // retired: persisted via active view waveCount in views.json
		if b {
			v.FourDeckWaveform = true
		}
	}
	if q.Has("prolinkWaveform") {
		b, ok := parseBoolParam(q.Get("prolinkWaveform"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ProlinkWaveform = b
	}
	if q.Has("upfaderEcho") {
		b, ok := parseBoolParam(q.Get("upfaderEcho"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.UpfaderEcho = b
	}
	if q.Has("crossfaderReverse") {
		b, ok := parseBoolParam(q.Get("crossfaderReverse"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.CrossfaderReverse = b
	}
	if q.Has("autoTracklist") {
		b, ok := parseBoolParam(q.Get("autoTracklist"))
		if !ok {
			s.uiMu.Unlock()
			fail(w, 400, errors.New("invalid setting"))
			return
		}
		v.AutoTracklist = b
	}
	if q.Has("cueCountdown") {
		b, ok := parseBoolParam(q.Get("cueCountdown"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.CueCountdown = b
	}
	if q.Has("driveProtect") {
		b, ok := parseBoolParam(q.Get("driveProtect"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.DriveProtect = b
	}
	if q.Has("bootFilm") {
		b, ok := parseBoolParam(q.Get("bootFilm"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BootFilm = b
	}
	if q.Has("trackArrows") {
		b, ok := parseBoolParam(q.Get("trackArrows"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.TrackArrows = b
	}
	if q.Has("loudnessOnDrive") {
		b, ok := parseBoolParam(q.Get("loudnessOnDrive"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.LoudnessOnDrive = b
	}
	if q.Has("pauseHiddenWaveforms") {
		b, ok := parseBoolParam(q.Get("pauseHiddenWaveforms"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.PauseHiddenWaveforms = b
	}
	if q.Has("transitionHints") {
		b, ok := parseBoolParam(q.Get("transitionHints"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.TransitionHints = b
	}
	if q.Has("hintSeconds") {
		n, err := strconv.Atoi(strings.TrimSpace(q.Get("hintSeconds")))
		if err != nil || !validHintSeconds(n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.HintSeconds = n
	}
	if q.Has("hintSize") {
		n, err := strconv.Atoi(strings.TrimSpace(q.Get("hintSize")))
		if err != nil || n < 0 || n > 3 {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.HintSize = n
	}
	if q.Has("bpmDecimals") || q.Has("bpm_decimals") {
		param := q.Get("bpmDecimals")
		if !q.Has("bpmDecimals") {
			param = q.Get("bpm_decimals")
		}
		n, err := strconv.Atoi(strings.TrimSpace(param))
		if err != nil || (n != 1 && n != 2) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BpmDecimals = n
	}
	if q.Has("browserDualColumn") {
		b, ok := parseBoolParam(q.Get("browserDualColumn"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BrowserDualColumn = b
	}
	if q.Has("tracklistWaveform") || q.Has("libraryWaveform") {
		param := q.Get("tracklistWaveform")
		if !q.Has("tracklistWaveform") {
			param = q.Get("libraryWaveform")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.TracklistWaveform = b
	}
	if q.Has("tapWaveformToPreview") {
		b, ok := parseBoolParam(q.Get("tapWaveformToPreview"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.TapWaveformToPreview = b
	}
	if q.Has("swapLoopOrder") {
		b, ok := parseBoolParam(q.Get("swapLoopOrder"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.SwapLoopOrder = b
	}
	if q.Has("stemsEqMode") {
		b, ok := parseBoolParam(q.Get("stemsEqMode"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StemsEqMode = b
	}
	if q.Has("stemsEqPast") {
		if !slices.Contains(uiStemsEqPasts, q.Get("stemsEqPast")) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StemsEqPast = q.Get("stemsEqPast")
	}
	if q.Has("stemsComputers") {
		if !slices.Contains(uiStemsComputers, q.Get("stemsComputers")) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StemsComputers = q.Get("stemsComputers")
	}
	if q.Has("stemsHome") {
		if !slices.Contains(uiStemsHomes, q.Get("stemsHome")) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StemsHome = q.Get("stemsHome")
	}
	if q.Has("fxOffOnLoad") {
		b, ok := parseBoolParam(q.Get("fxOffOnLoad"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FxOffOnLoad = b
	}
	if q.Has("readOnlyMedia") {
		mode, ok := parseReadOnlyMedia(q.Get("readOnlyMedia"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ReadOnlyMedia = mode
	}
	if q.Has("profileLoadMode") {
		v.ProfileLoadMode = q.Get("profileLoadMode")
	}
	if q.Has("apfsShadow") || q.Has("apfs_shadow") {
		param := q.Get("apfsShadow")
		if !q.Has("apfsShadow") {
			param = q.Get("apfs_shadow")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.APFSShadow = b
	}
	if q.Has("hotCueParameterStems") {
		b, ok := parseBoolParam(q.Get("hotCueParameterStems"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.HotCueParameterStems = b
	}
	if q.Has("stemsFx") {
		b, ok := parseBoolParam(q.Get("stemsFx"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StemsFX = b
	}
	if q.Has("beatJumpPads") {
		b, ok := parseBoolParam(q.Get("beatJumpPads"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BeatJumpPads = b
	}
	if q.Has("pitchBendBeatJump") {
		b, ok := parseBoolParam(q.Get("pitchBendBeatJump"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.PitchBendBeatJump = b
	}
	if q.Has("fineTempoMode") {
		b, ok := parseBoolParam(q.Get("fineTempoMode"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FineTempoMode = b
	}
	if q.Has("fineTempoRange") {
		n, err := strconv.Atoi(q.Get("fineTempoRange"))
		if err != nil || !slices.Contains(uiFineTempoRanges, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FineTempoRange = n
	}
	if q.Has("restoreBpmOnUnsync") {
		b, ok := parseBoolParam(q.Get("restoreBpmOnUnsync"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.RestoreBpmOnUnsync = b
	}
	if q.Has("glideToOriginal") {
		b, ok := parseBoolParam(q.Get("glideToOriginal"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.GlideToOriginal = b
	}
	if q.Has("glideRate") {
		f, err := strconv.ParseFloat(q.Get("glideRate"), 64)
		if err != nil || !slices.Contains(uiGlideRates, f) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.GlideRate = f
	}
	if len(v.MixstreamFx) != len(uiMixstreamFxDefaults) {
		v.MixstreamFx = slices.Clone(uiMixstreamFxDefaults)
	} else {
		v.MixstreamFx = slices.Clone(v.MixstreamFx)
	}
	if q.Has("mixstreamFx") {
		fx, ok := parseMixstreamFx(q.Get("mixstreamFx"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.MixstreamFx = fx
	}
	for i := range uiMixstreamFxDefaults {
		key := "mixstreamFx" + strconv.Itoa(i+1)
		if q.Has(key) {
			fx := strings.TrimSpace(q.Get(key))
			if !slices.Contains(uiMixstreamFxChoices, fx) {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("invalid setting"))
				return
			}
			v.MixstreamFx[i] = fx
		}
	}
	if q.Has("trackGain") {
		v.TrackGain = q.Get("trackGain") // validated against uiTrackGains above
	}
	if !deviceCapabilities(deviceCompatible()).TrackGain {
		v.TrackGain = uiTrackGainDefault // a model without Track Gain on Load keeps it off, as the jog inversion
	}
	if q.Has("deckBarAction") {
		v.DeckBarAction = q.Get("deckBarAction") // validated against uiDeckBarActions above
	}
	if q.Has("beatFxHidden") {
		hidden, ok := parseBeatFxHidden(q.Get("beatFxHidden"), s.beatFxNames())
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.BeatFxHidden = hidden
	}
	if q.Has("rollHideTriplets") {
		b, ok := parseBoolParam(q.Get("rollHideTriplets"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.RollHideTriplets = b
	}
	if len(v.PadModeSlots) != len(uiPadModeSlotDefaults) {
		v.PadModeSlots = slices.Clone(uiPadModeSlotDefaults)
	} else {
		v.PadModeSlots = slices.Clone(v.PadModeSlots)
	}
	if q.Has("padModeSlots") {
		slots, ok := parsePadModeSlots(q.Get("padModeSlots"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.PadModeSlots = slots
	}
	for i := range uiPadModeSlotDefaults {
		key := "padModeSlot" + strconv.Itoa(i+1)
		if q.Has(key) {
			slot := strings.TrimSpace(q.Get(key))
			if !slices.Contains(uiPadModeSlotChoices, slot) {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("invalid setting"))
				return
			}
			v.PadModeSlots[i] = slot
		}
	}
	if q.Has("customPads") {
		pads, ok := parseCustomPads(q.Get("customPads"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.CustomPads = pads
	}
	if q.Has("customPadsSplit") {
		b, ok := parseBoolParam(q.Get("customPadsSplit"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.CustomPadsSplit = b
	}
	jogSupported := boardCapabilities(imagePrefix(deviceCompatible())).JogWheel && !s.isLegacy504Pack()
	if q.Has("jogInvertLeft") {
		b, ok := parseBoolParam(q.Get("jogInvertLeft"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		if jogSupported {
			v.JogInvertLeft = b
		} else {
			v.JogInvertLeft = false
		}
	}
	if q.Has("jogInvertRight") {
		b, ok := parseBoolParam(q.Get("jogInvertRight"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		if jogSupported {
			v.JogInvertRight = b
		} else {
			v.JogInvertRight = false
		}
	}
	if q.Has("sdHighSpeed") || q.Has("sd_high_speed") {
		param := q.Get("sdHighSpeed")
		if !q.Has("sdHighSpeed") {
			param = q.Get("sd_high_speed")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.SdHighSpeed = b
	}
	if q.Has("syncGuardPct") {
		n, err := strconv.Atoi(q.Get("syncGuardPct"))
		if err != nil || !slices.Contains(uiSyncGuardPcts, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.SyncGuardPct = n
	}
	if q.Has("stagelinqTimeout") {
		n, err := strconv.Atoi(q.Get("stagelinqTimeout"))
		if err != nil || !slices.Contains(uiStagelinqTimeouts, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.StagelinqTimeout = n
	}
	if q.Has("ledBrightness") {
		n, err := strconv.Atoi(q.Get("ledBrightness"))
		if err != nil || n < 20 || n > 100 {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.LedBrightness = n
	}
	if q.Has("uiScale") {
		n, err := strconv.Atoi(q.Get("uiScale"))
		if err != nil || !slices.Contains(uiUIScales, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.UIScale = n
	}
	if q.Has("streamSortRole") {
		v.StreamSortRole = q.Get("streamSortRole")
	}
	if q.Has("streamSortOrder") {
		v.StreamSortOrder = q.Get("streamSortOrder")
	}
	if q.Has("searchFields") || q.Has("search_fields") {
		param := q.Get("searchFields")
		if !q.Has("searchFields") {
			param = q.Get("search_fields")
		}
		fields, ok := parseSearchFields(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.SearchFields = fields
	}
	if q.Has("pioneerFx") {
		v.PioneerFx = q.Get("pioneerFx")
	}
	if q.Has("colorFxSlot") {
		v.ColorFxSlot = q.Get("colorFxSlot")
	}
	for _, t := range uiPioneerFxTypes {
		if key := uiPioneerFxQueryKey(t); q.Has(key) {
			*v.pioneerFxOverride(t) = q.Get(key)
		}
	}
	v.ColorFxSlots = v.legacyColorFxSlots()
	if q.Has("fxTimeMode") {
		v.FxTimeMode = q.Get("fxTimeMode")
	}
	if q.Has("fxTimeMs") {
		n, err := uiFxTimeInteger(q.Get("fxTimeMs"))
		if err != nil || n < 10 || n > 4000 {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FxTimeMs = int(n)
	}
	if q.Has("fxSelectTimeoutMs") {
		n, err := strconv.Atoi(q.Get("fxSelectTimeoutMs"))
		if err != nil || !slices.Contains(uiFxSelectTimeouts, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FxSelectTimeoutMs = n
	}
	if q.Has("fxKnobStep") {
		n, err := strconv.Atoi(q.Get("fxKnobStep"))
		if err != nil || !slices.Contains(uiFxKnobSteps, n) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.FxKnobStep = n
	}
	if q.Has("reverbOffTail") || q.Has("reverb_off_tail") {
		raw := q.Get("reverbOffTail")
		if !q.Has("reverbOffTail") {
			raw = q.Get("reverb_off_tail")
		}
		mode := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiReverbOffTails, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ReverbOffTail = mode
	}
	if q.Has("jogNudgeCurve") || q.Has("jog_nudge_curve") {
		raw := q.Get("jogNudgeCurve")
		if !q.Has("jogNudgeCurve") {
			raw = q.Get("jog_nudge_curve")
		}
		mode := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiJogNudgeCurves, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		board := imagePrefix(deviceCompatible())
		if mode != "stock" && !playerBoards[board] {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("jog nudge curve is only supported on standalone players"))
			return
		}
		v.JogNudgeCurve = mode
	}
	if q.Has("jogNudgeMax") || q.Has("jog_nudge_max") {
		raw := q.Get("jogNudgeMax")
		if !q.Has("jogNudgeMax") {
			raw = q.Get("jog_nudge_max")
		}
		mode := strings.TrimSpace(raw)
		if !slices.Contains(uiJogNudgeMaxes, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		board := imagePrefix(deviceCompatible())
		if mode != "100" && !playerBoards[board] {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("jog max bend is only supported on standalone players"))
			return
		}
		v.JogNudgeMax = mode
	}
	if q.Has("srcMode") || q.Has("src_mode") {
		raw := q.Get("srcMode")
		if !q.Has("srcMode") {
			raw = q.Get("src_mode")
		}
		mode := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiSrcModes, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		board := imagePrefix(deviceCompatible())
		if mode != "sinc" && !playerBoards[board] {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("output resampler choice is only supported on standalone players"))
			return
		}
		v.SrcMode = mode
	}
	if q.Has("trackSound") {
		if !slices.Contains(uiTrackSounds, q.Get("trackSound")) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.TrackSound = q.Get("trackSound")
	}
	var (
		hasBroadcast bool
		bcastOn      bool
	)
	if q.Has("broadcast") || q.Has("broadcastEnabled") {
		param := q.Get("broadcast")
		if !q.Has("broadcast") {
			param = q.Get("broadcastEnabled")
		}
		b, ok := parseBoolParam(param)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		hasBroadcast = true
		bcastOn = b
	}
	var hasInstantStems, instantStemsOn bool
	if q.Has("instantStems") {
		b, ok := parseBoolParam(q.Get("instantStems"))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		hasInstantStems, instantStemsOn = true, b
	}
	if q.Has("lang") {
		v.Language = q.Get("lang")
	}
	if q.Has("keyboardLayout") {
		v.KeyboardLayout = q.Get("keyboardLayout")
	}
	if q.Has("waveform") {
		v.Waveform = q.Get("waveform")
	}
	if q.Has("quality") {
		v.Quality = q.Get("quality")
	}
	if q.Has("fourDeckRole") {
		v.FourDeckRole = q.Get("fourDeckRole")
	}
	if q.Has("spotifySource") {
		v.SpotifySource = q.Get("spotifySource")
	}
	if q.Has("neteaseMode") {
		v.NeteaseMode = q.Get("neteaseMode")
	}
	if q.Has("stemsTarget") {
		v.StemsTarget = q.Get("stemsTarget")
	}
	if q.Has("stemsQuality") {
		v.StemsQuality = q.Get("stemsQuality")
	}
	if q.Has("playhead") {
		f, err := strconv.ParseFloat(q.Get("playhead"), 64)
		if err != nil || !validPlayhead(f) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.Playhead = f
	}
	if q.Has("autoAnalyze") {
		on := q.Get("autoAnalyze")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.AutoAnalyze = on == "1"
	}
	if q.Has("masterLimiter") {
		on := q.Get("masterLimiter")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.MasterLimiter = on == "1"
	}
	if q.Has("analyzePlaylist") {
		on := q.Get("analyzePlaylist")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.AnalyzePlaylist = on == "1"
	}
	if q.Has("autoGain") {
		on := q.Get("autoGain")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.AutoGain = on == "1"
	}
	if err := v.updateSound(q); err != nil {
		s.uiMu.Unlock()
		s.failUI(w, 400, err)
		return
	}
	if err := v.updateAutoMix(q); err != nil {
		s.uiMu.Unlock()
		s.failUI(w, 400, err)
		return
	}
	if q.Has("aiBeatgrid") {
		on := q.Get("aiBeatgrid")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.AIBeatgrid = on == "1"
	}
	if q.Has("analyzer") {
		a := q.Get("analyzer")
		if !slices.Contains(uiAnalyzers, a) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.AIBeatgrid = a == analyzerBeatGridX
	}
	if q.Has("phonoA") || q.Has("phono_a") {
		raw := q.Get("phonoA")
		if !q.Has("phonoA") {
			raw = q.Get("phono_a")
		}
		mode := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiPhonoModes, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		board := imagePrefix(deviceCompatible())
		if mode != "line" && !playerBoards[board] {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("phono output is only supported on standalone players"))
			return
		}
		v.PhonoA = mode
	}
	if q.Has("phonoB") || q.Has("phono_b") {
		raw := q.Get("phonoB")
		if !q.Has("phonoB") {
			raw = q.Get("phono_b")
		}
		mode := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(uiPhonoModes, mode) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		board := imagePrefix(deviceCompatible())
		if mode != "line" && !playerBoards[board] {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("phono output is only supported on standalone players"))
			return
		}
		v.PhonoB = mode
	}
	for i, dk := range []struct {
		camel string
		snake string
		dst   *string
	}{
		{"dvsDeck1", "dvs_deck1", &v.DVSDeck1},
		{"dvsDeck2", "dvs_deck2", &v.DVSDeck2},
		{"dvsDeck3", "dvs_deck3", &v.DVSDeck3},
		{"dvsDeck4", "dvs_deck4", &v.DVSDeck4},
	} {
		if q.Has(dk.camel) || q.Has(dk.snake) {
			raw := q.Get(dk.camel)
			if !q.Has(dk.camel) {
				raw = q.Get(dk.snake)
			}
			mode := strings.ToLower(strings.TrimSpace(raw))
			if !slices.Contains(uiDVSModes, mode) {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("invalid setting"))
				return
			}
			board := imagePrefix(deviceCompatible())
			if mode != uiDVSDefault && board != "" && !boardCapabilities(board).DVS {
				s.uiMu.Unlock()
				s.failUI(w, 400, errors.New("this unit has no input for a turntable that Engine hears by itself"))
				return
			}
			if mode != uiDVSDefault && board != "" && i >= dvsDecks(board) {
				s.uiMu.Unlock()
				if dvsMicBoards[board] {
					s.failUI(w, 400, errors.New("this unit has two inputs for a turntable: AUX for Deck 1, the microphones for Deck 2"))
					return
				}
				s.failUI(w, 400, errors.New("this unit has one input for a turntable, and Deck 1 has it"))
				return
			}
			*dk.dst = mode
		}
	}
	for i, start := range v.dvsStarts() {
		camel, snake := fmt.Sprintf("dvsStart%d", i+1), fmt.Sprintf("dvs_start%d", i+1)
		if !q.Has(camel) && !q.Has(snake) {
			continue
		}
		raw := q.Get(camel)
		if !q.Has(camel) {
			raw = q.Get(snake)
		}
		n, ok := dvsStart(raw)
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		if board := imagePrefix(deviceCompatible()); n != uiDVSStartDefault && board != "" && i >= dvsDecks(board) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("this deck has no input for a turntable"))
			return
		}
		*start = n
	}
	if q.Has("rekordboxShare") {
		if !validRekordboxShare(q.Get("rekordboxShare")) {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.RekordboxShare = strings.TrimSpace(q.Get("rekordboxShare"))
	}
	if q.Has("omniSource") {
		on := q.Get("omniSource")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.OmniSource = on == "1"
	}
	if q.Has("remoteLoad") || q.Has("remote_load") {
		on := q.Get("remoteLoad")
		if !q.Has("remoteLoad") {
			on = q.Get("remote_load")
		}
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.RemoteLoad = on == "1"
	}
	if q.Has("webdav") {
		on := q.Get("webdav")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.WebDAVSwitch = on
		if k, _, _ := serverScopeOf(v.Scope); on == "0" && k == kindWebDAV {
			v.Scope = ""
		}
	}
	if q.Has("nas") {
		on := q.Get("nas")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.NASSwitch = on
		if k, _, _ := serverScopeOf(v.Scope); on == "0" && (k == kindNAS || v.Scope == nasScope) {
			v.Scope = ""
		}
	}
	if q.Has("prolinkShare") {
		on := q.Get("prolinkShare")
		if on != "0" && on != "1" {
			s.uiMu.Unlock()
			s.failUI(w, 400, errors.New("invalid setting"))
			return
		}
		v.ProlinkShare = on == "1"
	}
	if q.Has("sources") {
		list, err := parseUISources(q.Get("sources"))
		if err != nil {
			s.uiMu.Unlock()
			s.failUI(w, 400, err)
			return
		}
		v.Sources = list
	}
	var sourceKeys []string
	for k := range q {
		if strings.HasPrefix(k, "source_") {
			sourceKeys = append(sourceKeys, k)
		}
	}
	slices.Sort(sourceKeys)
	for _, k := range sourceKeys {
		id := strings.TrimPrefix(k, "source_")
		if !slices.Contains(allUIServices, id) {
			s.uiMu.Unlock()
			s.failUI(w, http.StatusBadRequest, errors.New("unknown source: "+id))
			return
		}
		on, ok := parseBoolParam(q.Get(k))
		if !ok {
			s.uiMu.Unlock()
			s.failUI(w, http.StatusBadRequest, errors.New("invalid setting"))
			return
		}
		have := make(map[string]bool, len(v.Sources)+1)
		for _, src := range v.Sources {
			have[src] = true
		}
		if on {
			have[id] = true
		} else {
			delete(have, id)
		}
		next := make([]string, 0, len(have))
		for _, svc := range allUIServices {
			if have[svc] {
				next = append(next, svc)
			}
		}
		v.Sources = next
	}
	if q.Has("scope") {
		want := q.Get("scope")
		if slices.Contains(allUIServices, want) && !slices.Contains(v.Sources, want) {
			s.uiMu.Unlock()
			s.failUI(w, http.StatusConflict, errors.New("source is disabled"))
			return
		}
		v.Scope = want
		if s.tidal != nil { // choosing the source opens it at the top, not inside a folder
			s.tidal.resetRbxNavigation()
		}
	}
	if r.Context().Err() != nil {
		s.uiMu.Unlock()
		return
	}
	// A scene may have waited for a copy/import or other settings write.
	// Do not trust the idle snapshot taken before acquiring uiMu.
	if q.Has("applyScene") && s.anyDeckPlaying() {
		s.uiMu.Unlock()
		s.failUI(w, http.StatusConflict, errPerformanceBusy)
		return
	}
	// Relay settings are written only once every field is known to be valid (#9).
	endMut := s.beginUIMutation()
	if q.Has("relayUrl") || q.Has("deemixPassword") {
		var relay, password *string
		if q.Has("relayUrl") {
			relay = ptrTo(q.Get("relayUrl"))
		}
		if q.Has("deemixPassword") {
			password = ptrTo(q.Get("deemixPassword"))
		}
		if err := s.updateRelayConfigLocked(relay, password); err != nil {
			endMut(false)
			s.uiMu.Unlock()
			s.failUI(w, 500, errors.New("could not save the relay settings"))
			return
		}
	}
	previousVerbose := s.loadUI().VerboseLog
	if q.Has("verboseLog") {
		if err := writeVerboseLog(v.VerboseLog); err != nil {
			endMut(false)
			s.uiMu.Unlock()
			s.failUI(w, 500, errors.New("could not save logging configuration"))
			return
		}
	}
	if slices.Contains(allUIServices, v.Scope) && !slices.Contains(v.Sources, v.Scope) {
		v.Scope = ""
	}
	v.Analyzer = analyzerName(v.AIBeatgrid)
	err := s.saveUI(v, q.Has("prolinkShare"))
	if err == nil && s.isPlayerOrUnmockedBoard() {
		if pairedParamSet {
			if pairedParamVal {
				_ = s.setActiveViewWaveformsLocked(true)
				s.markLinkedViewMigratedLocked()
			} else if v.FourDeckWaveform {
				_ = s.setActiveViewWaveformsLocked(false)
				s.markLinkedViewMigratedLocked()
			}
		} else if q.Has("fourDeckWaveform") && v.FourDeckWaveform {
			s.markLinkedViewMigratedLocked()
		}
	}
	if err != nil && q.Has("verboseLog") {
		_ = writeVerboseLog(previousVerbose)
	}
	// A WebDAV or NAS row switched off cancels its servers' requests still running (a
	// browse, a search, a download): nothing of that kind answers after the switch. Under
	// uiMu, with the save: a search that lists its servers after it finds the kind off,
	// one that listed them before it has its connections cancelled (connectedServers).
	if err == nil && (q.Has("webdav") || q.Has("nas")) {
		s.setPeerLocalTargets(s.localEnabledTargetHashesLocked(v, s.loadNASFileLocked()))
	}
	if err == nil && (q.Get("webdav") == "0" || q.Get("nas") == "0") {
		s.dropServerConns(func(_ string, k serverKind) bool {
			return (k == kindWebDAV && q.Get("webdav") == "0") || (k == kindNAS && q.Get("nas") == "0")
		})
	}
	if err == nil && v.ConsoleHTTPS != prevConsoleHTTPS {
		if herr := s.applyHTTPS(v.ConsoleHTTPS); herr != nil {
			v.ConsoleHTTPS = prevConsoleHTTPS
			_ = s.saveUI(v)
			err = herr
		}
	}
	if err == nil && hasWriteSeq {
		s.uiWriteSeq.record(clientID, writeSeq)
	}
	endMut(false)
	s.uiMu.Unlock()
	if err != nil {
		s.failUI(w, 500, err)
		return
	}
	if q.Has("streamStemsAuto") || q.Has("stream_stems_auto") || v.PerformanceMode != prevPerfMode {
		s.syncStreamStemsAuto()
	}
	if q.Has("webdav") || q.Has("nas") {
		s.notifySharePeers()
	}
	if q.Has("stemsComputers") || q.Has("stemsTarget") {
		s.wakeStemsComputers()
	}
	if v.SdHighSpeed != prevSdHighSpeed && boardCapabilities(imagePrefix(deviceCompatible())).SDHighSpeed {
		if _, serr := s.applySDHighSpeed(v.SdHighSpeed); serr != nil {
			s.uiMu.Lock()
			v.SdHighSpeed = prevSdHighSpeed
			_ = s.saveUI(v)
			s.uiMu.Unlock()
			s.failUI(w, 500, serr)
			return
		}
	}
	if v.PerformanceMode != prevPerfMode {
		s.applyPerformanceModeSideEffects(prevPerfMode, v.PerformanceMode)
	}
	if v.ShadowMode != prevShadowMode {
		// Shadow Deck Mode switches live (#201): answer the held shadow long poll
		// now, in the new mode, instead of after its wait.
		s.shadow.mu.Lock()
		s.shadow.bump()
		s.shadow.mu.Unlock()
	}
	if hasBroadcast {
		if err := s.SetBroadcastEnabled(bcastOn); err != nil {
			s.failUI(w, 400, err)
			return
		}
	}
	if hasInstantStems {
		// After uiMu: the controller reads the Stems target under it. The codes are
		// those of the console's stems/live/config route.
		if err := s.setInstantStems(r.Context(), instantStemsOn); err != nil {
			status := http.StatusServiceUnavailable
			if errors.Is(err, errLiveStemsExternalRequired) {
				status = http.StatusConflict
			}
			s.failUI(w, status, err)
			return
		}
	}
	if q.Get("restart") == "1" && r.Context().Err() == nil {
		if settingsOnlyInRunFallback(s.uiDir()) {
			// #497: /data had no room, so the settings are only in the guard's /run copy. Engine's UI hook reads
			// <ui>/settings.conf when it starts, so a restart would stop playback and change nothing. The reply's
			// settingsUnsaved tells the console to say so.
			log.Printf("stream-sync: settings are only in the /run fallback (storage full); Engine not restarted")
		} else if err := s.restartEngine(); err != nil {
			log.Printf("stream-sync: restart Engine: %v", err)
			s.failUI(w, 500, errors.New("settings saved, but Engine did not restart"))
			return
		}
	}
	s.uiStatus(w, r)
}

// quality is the download quality the owner chose. It applies from the next download.
func (s *Server) quality() string {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().Quality
}

// neteaseDirect reports whether NetEase tracks skip Deemix.
func (s *Server) neteaseDirect() bool {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().NeteaseMode == neteaseOfficial
}

// validPlayhead takes Engine's normalised slider value.
func validPlayhead(f float64) bool { return f >= 0 && f <= 1 }

func ptrTo(v string) *string { return &v }

func (s *Server) restartEngine() error {
	if s.rkbActive() {
		log.Printf("webui: skipping engine.service restart while alternate OS runtime is active")
		return nil
	}
	if s.cfg.RestartEngine != nil {
		return s.cfg.RestartEngine()
	}
	if err := guardHostCommand("systemctl"); err != nil {
		return err
	}
	return exec.Command("systemctl", "restart", "--no-block", "engine.service").Run()
}

func (s *Server) remoteLoadEnabled() bool {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().RemoteLoad
}

func (s *Server) sdHighSpeedRunDir() string {
	if s.cfg.SDHighSpeedRunDir != "" {
		return s.cfg.SDHighSpeedRunDir
	}
	return "/run/enginex"
}

func (s *Server) sdHighSpeedPending(want bool) bool {
	runDir := s.sdHighSpeedRunDir()
	b, err := os.ReadFile(filepath.Join(runDir, "sd-highspeed.state"))
	if err != nil {
		return false
	}
	if strings.TrimSpace(string(b)) != "deferred" {
		return false
	}
	meta, err := os.ReadFile(filepath.Join(runDir, "sd-highspeed.deferred"))
	if err != nil {
		return true
	}
	lines := strings.SplitN(strings.TrimSpace(string(meta)), "\n", 2)
	if len(lines) == 2 && lines[1] != "" {
		if _, err := os.Stat(lines[1]); err != nil && os.IsNotExist(err) {
			return false
		}
	}
	if len(lines) >= 1 && lines[0] != "" {
		if ios, err := os.ReadFile(filepath.Join("/sys/kernel/debug", lines[0], "ios")); err == nil {
			if strings.Contains(string(ios), "sd high-speed") == want {
				return false
			}
		}
	}
	return true
}

// anyDeckPlaying reports whether playback is active OR playback state is unknown
// (fail-closed) so live SD rebinds never fire during unmonitored standalone sets.
func (s *Server) anyDeckPlaying() bool {
	_, confirmedIdle := s.playbackTelemetry()
	return !confirmedIdle
}

func (s *Server) applySDHighSpeed(enabled bool) (bool, error) {
	playing := s.anyDeckPlaying()
	if s.cfg.ApplySDHighSpeed != nil {
		return s.cfg.ApplySDHighSpeed(enabled, playing)
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "enginex-sd-highspeed"))
	}
	candidates = append(candidates, "/data/enginex/bundle/bin/enginex-sd-highspeed", "/usr/local/bin/enginex-sd-highspeed")
	script := ""
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			script = c
			break
		}
	}
	if script == "" || guardHostCommand(script) != nil {
		return false, nil
	}
	want := "0"
	if enabled {
		want = "1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, script, "apply", want)
	env := append(os.Environ(),
		"ENGINEX_UI_DIR="+s.uiDir(),
		"ENGINEX_RUN_ROOT="+s.sdHighSpeedRunDir(),
	)
	if playing {
		env = append(env, "ENGINEX_DECK_PLAYING=1")
	}
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return false, errors.New(msg)
	}
	return s.sdHighSpeedPending(enabled), nil
}

// spotifySource returns the owner's selected matching service for Spotify audio.
func (s *Server) spotifySource() string {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().SpotifySource
}

const dvsStatusMaxAge = 500 * time.Millisecond

var dvsStatusPath = "/run/enginex-dvs.json"

func (s *Server) dvsStatusGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	b, sig := readDVSStatus()
	if last := r.URL.Query().Get("last"); last != "" {
		// The deck's page, which asks again at once: it is answered when something it goes by has changed, or after dvsStatusHold. A reply
		// every 16 ms was so much to throw away that Engine stopped all waveforms again and again to clear its memory (#506).
		for end := time.Now().Add(dvsStatusHold); sig == last && time.Now().Before(end); b, sig = readDVSStatus() {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(dvsStatusLook):
			}
		}
	}
	w.Header().Set("X-DVS-Last", sig)
	_, _ = w.Write(b)
}

const (
	dvsStatusHold = 2 * time.Second // a decoder that is gone is news at once (dvsStatusMaxAge)
	dvsStatusLook = 12 * time.Millisecond
)

// readDVSStatus returns enginex-dvsd's status and, in short, what the deck's page does something about (scDvsDriveDeck, scDvsShowSpeed). The
// position is not in it: with "drive" the hook moves the deck. Without, the page sends the jog's ticks itself and needs every reply: "" never waits.
func readDVSStatus() ([]byte, string) {
	none := []byte(`{"tsMs":0,"rate":0,"captureBound":false,"decks":[]}` + "\n")
	f, err := os.Open(dvsStatusPath)
	if err != nil {
		return none, "none"
	}
	info, statErr := f.Stat()
	b, readErr := io.ReadAll(io.LimitReader(f, 64*1024))
	_ = f.Close()
	if statErr != nil || readErr != nil || len(strings.TrimSpace(string(b))) == 0 || time.Since(info.ModTime()) > dvsStatusMaxAge {
		return none, "none"
	}
	var st struct {
		Missing string `json:"missing"` // what a turntable's input lacks, for the unit's screen
		Decks   []struct {
			Deck, CarrierHz, NeedleSeq    int
			Active, Drive, Heard, Locked  bool
			Speed, NeedleMs, NeedleSkipMs float64
			LeadMs                        float64
			Why                           string // why no place is read from the record, for the unit's screen
		} `json:"decks"`
	}
	if json.Unmarshal(b, &st) != nil {
		return b, ""
	}
	var sig strings.Builder
	for _, d := range st.Decks {
		if !d.Active {
			continue
		}
		if d.CarrierHz != 0 && !d.Drive {
			return b, "" // a record that turns and a hook that does not move the deck
		}
		// A drop counts once its place is known, so "locked" matters only then.
		fmt.Fprintf(&sig, "%d.%d.%t.%t.%d.%t.%.5f%s_", d.Deck, d.CarrierHz, d.Drive, d.Heard, d.NeedleSeq, d.NeedleSeq == 0 || d.Locked, d.Speed, d.Why)
	}
	if sig.Len() == 0 {
		return b, "none"
	}
	return b, sig.String() + st.Missing
}
