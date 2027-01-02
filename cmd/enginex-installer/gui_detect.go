package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/installer/usb"
)

type guiModel struct {
	Code       string `json:"code"`
	Prefix     string `json:"prefix"`
	Name       string `json:"name"`
	Hint       string `json:"hint"`
	Generation int    `json:"generation"`
}
type guiUSBDevice struct {
	VIDPID           string `json:"vidPid"`
	Product          string `json:"product"`
	Model            string `json:"model"`
	Board            string `json:"board"`
	Generation       int    `json:"generation"`
	Interfaces       int    `json:"interfaces"`
	UpdateCandidates int    `json:"updateCandidates"`
	Mode             string `json:"mode"`
	Ready            bool   `json:"ready"`
}
type guiLANDevice struct {
	IP         string `json:"ip"`
	Name       string `json:"name"`
	Board      string `json:"board"`
	UIBoard    string `json:"uiBoard"`
	Model      string `json:"model"`
	Generation int    `json:"generation"`
	FromEAAS   bool   `json:"fromEAAS"`
	Conflict   bool   `json:"conflict"`
	ConsoleURL string `json:"consoleURL"`
}
type guiLocalFile struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Model string `json:"model"`
	Kind  string `json:"kind"`
}
type detectResult struct {
	Version        string         `json:"version"`
	OS             string         `json:"os"`
	Arch           string         `json:"arch"`
	WorkDir        string         `json:"workDir"`
	USBDevices     []guiUSBDevice `json:"usbDevices"`
	LANDevices     []guiLANDevice `json:"lanDevices"`
	AmbiguousUSB   bool           `json:"ambiguousUSB"`
	AmbiguousMsg   string         `json:"ambiguousMsg"`
	LocalFiles     []guiLocalFile `json:"localFiles"`
	DiagnosticText string         `json:"diagnosticText"`
	Models         []guiModel     `json:"models"`
}

func supportedModels() []guiModel {
	var out []guiModel
	for code, m := range gen2Boards {
		hint := "gen2_fastboot"
		if code == "jp24" || code == "rmz2" {
			hint = "gen2_az"
		}
		out = append(out, guiModel{code, m.Prefix, m.Name, hint, 2})
	}
	for code, m := range gen1Boards {
		hint := "gen1_aio"
		if strings.HasPrefix(code, "jp") {
			hint = "gen1_sc"
		}
		out = append(out, guiModel{code, m.Prefix, m.Name, hint, 1})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Generation != out[j].Generation {
			return out[i].Generation > out[j].Generation
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func guiModels() []guiModel {
	models := supportedModels()
	if !primeInstaller() {
		return models
	}
	for _, m := range models {
		if m.Code == "jc11s" {
			return []guiModel{m}
		}
	}
	return nil
}

func detectSnapshot(ctx context.Context, o *options) detectResult {
	o.defaults()
	r := detectResult{Version: guiVersion(), OS: runtime.GOOS, Arch: runtime.GOARCH, WorkDir: o.WorkDir, Models: guiModels()}
	devices, usbErr := o.enumerateUSB(ctx)
	if usbErr == nil {
		for _, d := range devices {
			id := fmtUSB(d.VID, d.PID)
			if id == "15e4:e008" {
				continue
			}
			board := gen2USB[id]
			if board == "" {
				board = gen1USB[id]
			}
			m, gen2, known := lookupBoard(board)
			if !known && id != azID && id != azPrime4G2ID && id != "18d1:4ee0" && !strings.HasPrefix(id, "2207:") {
				continue
			}
			c := updateCandidates([]usb.DeviceInfo{d})
			gen := 0
			if m.Name != "" {
				gen = 1
				if gen2 {
					gen = 2
				}
			}
			r.USBDevices = append(r.USBDevices, guiUSBDevice{VIDPID: id, Product: d.Product, Model: m.Name, Board: board, Generation: gen, Interfaces: len(d.Interfaces), UpdateCandidates: len(c), Mode: usbMode(id), Ready: known && len(c) == 1})
		}
	}
	r.AmbiguousUSB = updateCandidateCount(r.USBDevices) > 1
	if r.AmbiguousUSB {
		r.AmbiguousMsg = "More than one update interface was found; connect only the deck you want to install."
	}
	decks := discover(ctx, o)
	for _, d := range decks {
		r.LANDevices = append(r.LANDevices, guiLANEntry(d))
	}
	r.LocalFiles = findLocalFiles(o)

	// A second hardware scan costs a full discovery window and can describe
	// a different set of devices than the one shown in the same snapshot.
	var b bytes.Buffer
	writeDetection(&b, devices, decks)
	if usbErr != nil {
		fmt.Fprintln(&b, "USB:", usbErr)
	}
	r.DiagnosticText = b.String()
	return r
}

func guiLANEntry(d deck) guiLANDevice {
	// A console-only board is a display hint, not a StageLinQ identity.
	code := d.Board
	if code == "" {
		code = d.UIBoard
	}
	m, gen2, known := lookupBoard(code)
	gen := 0
	if gen2 {
		gen = 2
	} else if known {
		gen = 1
	}
	return guiLANDevice{
		IP: d.IP, Name: d.Name, Board: d.Board, UIBoard: d.UIBoard,
		Model: m.Name, Generation: gen, FromEAAS: d.FromEAAS,
		Conflict:   d.Board != "" && d.UIBoard != "" && d.Board != d.UIBoard,
		ConsoleURL: "http://" + d.IP + ":8080",
	}
}

func findLocalFiles(o *options) []guiLocalFile {
	var dirs []string
	if exe, err := installerExecutable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	dirs = append(dirs, o.WorkDir)
	models := make(map[string]guiModel)
	for _, m := range guiModels() {
		models[m.Prefix] = m
	}
	var files []guiLocalFile
	// Read each absolute directory once. ReadDir already returns unique names
	// within it; identical file names in different directories must stay visible.
	seenDirs := make(map[string]bool)
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		key := abs
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seenDirs[key] {
			continue
		}
		seenDirs[key] = true
		entries, _ := os.ReadDir(abs)
		// ReadDir is sorted by name. Show r04 before r03 for matching images.
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			n := e.Name()
			prefix, _, _ := strings.Cut(n, "-")
			m, ok := models[prefix]
			if !ok {
				continue
			}
			var kind string
			switch {
			case isGen2UpdateImgName(n, prefix):
				kind = "image"
			case m.Generation == 2 && isGen2BundleName(n, prefix):
				kind = "bundle"
			default:
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				continue
			}
			files = append(files, guiLocalFile{Name: n, Path: filepath.Join(abs, n), Size: info.Size(), Model: m.Name, Kind: kind})
		}
	}
	return files
}

func fmtUSB(v, p uint16) string { return fmt.Sprintf("%04x:%04x", v, p) }
func usbMode(id string) string {
	if id == azID || id == azPrime4G2ID {
		return "Firmware Update Mode"
	}
	return "Fastboot / USB"
}
func updateCandidateCount(devices []guiUSBDevice) int {
	var count int
	for _, d := range devices {
		count += d.UpdateCandidates
	}
	return count
}
