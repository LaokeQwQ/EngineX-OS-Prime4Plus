package webui

import (
	_ "embed"
	"io"
	"net/http"
)

// This page is public, like /boot-status. No marker contents, report bytes or
// credentials enter the HTML. Recovery actions stay in the signed-in console.
//
//go:embed boot_error.html
var bootErrorPage string

func serveBootError(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; connect-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:")
	io.WriteString(w, bootErrorPage)
}
