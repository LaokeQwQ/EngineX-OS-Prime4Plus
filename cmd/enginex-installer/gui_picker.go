package main

import (
    "context"
    "errors"
    "os/exec"
    "runtime"
    "strings"
)

func pickLocalFile(ctx context.Context, kind string) (string, bool, bool, error) {
    prompt := "Choose an EngineX package"
    if kind == "image" { prompt = "Choose an official firmware image" }
    switch runtime.GOOS {
    case "darwin":
        script := `POSIX path of (choose file with prompt "` + prompt + `")`
        out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput()
        if err != nil { if strings.Contains(string(out), "-128") { return "", true, false, nil }; return "", false, false, err }
        return strings.TrimSpace(string(out)), false, false, nil
    case "windows":
        filter := "All files (*.*)|*.*"; if kind == "image" { filter = "Firmware images (*.img)|*.img|All files (*.*)|*.*" } else if kind == "bundle" { filter = "EngineX packages (*.img;*.tar.gz)|*.img;*.tar.gz|All files (*.*)|*.*" }
        ps := `$o=New-Object System.Windows.Forms.OpenFileDialog; $o.Filter='` + filter + `'; if($o.ShowDialog() -eq 'OK'){[Console]::Write($o.FileName)}`
        out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-Command", "Add-Type -AssemblyName System.Windows.Forms; "+ps).CombinedOutput(); if err != nil { return "", false, false, err }; p := strings.TrimSpace(string(out)); return p, p == "", false, nil
    default:
        for _, tool := range []string{"zenity", "kdialog"} {
            if _, err := exec.LookPath(tool); err != nil { continue }
            var cmd *exec.Cmd; if tool == "zenity" { cmd = exec.CommandContext(ctx, tool, "--file-selection", "--title="+prompt) } else { cmd = exec.CommandContext(ctx, tool, "--getopenfilename", "", "*.img *.tar.gz") }
            out, err := cmd.Output(); if err == nil { p := strings.TrimSpace(string(out)); return p, p == "", false, nil }; if ctx.Err() != nil { return "", false, false, ctx.Err() }
        }
        return "", false, true, errors.New("no native file picker is installed")
    }
}
