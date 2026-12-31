package main

import (
    "fmt"
    "os/exec"
    "path/filepath"
    "runtime"
)

func openGUIWindow(rawURL string) error {
    var candidates []string
    switch runtime.GOOS {
    case "windows":
        candidates = []string{"msedge.exe", "chrome.exe"}
    case "darwin":
        candidates = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"}
    default:
        candidates = []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"}
    }
    for _, c := range candidates {
        path := c
        if !filepath.IsAbs(c) { if p, err := exec.LookPath(c); err == nil { path = p } else { continue } }
        if err := exec.Command(path, "--app="+rawURL, "--window-size=1120,780").Start(); err == nil { return nil }
    }
    var cmd *exec.Cmd
    switch runtime.GOOS { case "windows": cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL); case "darwin": cmd = exec.Command("open", rawURL); default: cmd = exec.Command("xdg-open", rawURL) }
    if err := cmd.Start(); err != nil { return fmt.Errorf("open installer window: %w", err) }; return nil
}
