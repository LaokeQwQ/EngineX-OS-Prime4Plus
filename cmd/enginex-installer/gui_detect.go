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
		if code == "jc11s" {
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
func detectSnapshot(ctx context.Context, o *options) detectResult {
	o.defaults()
	r := detectResult{Version: installerVersion, OS: runtime.GOOS, Arch: runtime.GOARCH, WorkDir: o.WorkDir, Models: supportedModels()}
	if ds, err := o.enumerateUSB(ctx); err == nil {
		for _, d := range ds {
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
	for _, d := range discover(ctx, o) {
		m, gen2, ok := lookupBoard(d.Board)
		gen := 0
		if m.Name != "" {
			gen = 1
			if gen2 {
				gen = 2
			}
		}
		r.LANDevices = append(r.LANDevices, guiLANDevice{IP: d.IP, Name: d.Name, Board: d.Board, UIBoard: d.UIBoard, Model: m.Name, Generation: gen, FromEAAS: d.FromEAAS, Conflict: d.Board != "" && d.UIBoard != "" && d.Board != d.UIBoard, ConsoleURL: "http://" + d.IP + ":8080"})
		if !ok {
			_ = m
		}
	}
	r.LocalFiles = findLocalFiles(o)
	var b bytes.Buffer
	cp := *o
	cp.Out = &b
	_ = detectOnly(ctx, &cp)
	r.DiagnosticText = b.String()
	return r
}
func findLocalFiles(o *options) []guiLocalFile {
	var files []guiLocalFile
	dirs := []string{o.WorkDir}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			n := e.Name()
			kind := ""
			if strings.HasSuffix(n, "-Update.img") {
				kind = "image"
			} else if strings.HasSuffix(n, "-Data-Bundle.tar.gz") {
				kind = "bundle"
			} else {
				continue
			}
			info, err := e.Info()
			if seen[n] || err != nil || !info.Mode().IsRegular() {
				continue
			}
			seen[n] = true
			files = append(files, guiLocalFile{Name: n, Path: filepath.Join(dir, n), Size: info.Size(), Model: prefixModel(n), Kind: kind})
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
func prefixModel(n string) string {
	for _, m := range supportedModels() {
		if strings.HasPrefix(n, m.Prefix+"-") {
			return m.Name
		}
	}
	return ""
}
func updateCandidateCount(devices []guiUSBDevice) int {
	var count int
	for _, d := range devices {
		count += d.UpdateCandidates
	}
	return count
}
