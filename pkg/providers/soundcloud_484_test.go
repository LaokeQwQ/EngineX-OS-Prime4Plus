package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeSCJWT(exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body, _ := json.Marshal(map[string]any{"sub": "42", "exp": exp.Unix()})
	pay := base64.RawURLEncoding.EncodeToString(body)
	return hdr + "." + pay + ".sig484secret"
}

func TestSoundCloudTokenNormalizationAndJWTExpiry(t *testing.T) {
	now := time.Now()
	future := makeSCJWT(now.Add(time.Hour))
	past := makeSCJWT(now.Add(-time.Hour))

	if got := NormalizeSoundCloudToken(` "OAuth ` + future + `" `); got != future {
		t.Fatalf("NormalizeSoundCloudToken(OAuth) = %q, want %q", got, future)
	}
	if got := NormalizeSoundCloudToken("Bearer " + future); got != future {
		t.Fatalf("NormalizeSoundCloudToken(Bearer) = %q, want %q", got, future)
	}
	if exp, isJWT := SoundCloudJWTExpiry("2-123456-7890-abcdef"); isJWT || !exp.IsZero() {
		t.Fatalf("legacy token reported as JWT: exp=%v isJWT=%v", exp, isJWT)
	}
	if SoundCloudTokenExpired("2-123456-7890-abcdef", now) {
		t.Fatal("legacy non-JWT token must not report locally expired")
	}
	if SoundCloudTokenExpired(future, now) {
		t.Fatal("unexpired JWT reported expired")
	}
	if !SoundCloudTokenExpired(past, now) {
		t.Fatal("expired JWT reported unexpired")
	}
}

// #484: Recorded SoundCloud api-v2 responses for Go+ (DRM-encrypted HLS and playable unencrypted AAC),
// free track, SNIP preview, and expired JWT (both HTTP 401 and anonymous SNIP fallback).
func TestSoundCloud484MediaDiagnosticsAndCases(t *testing.T) {
	const (
		cid      = "11223344556677889900aabbccddeeff"
		secretTA = "secret-ta-value-484"
	)
	validJWT := makeSCJWT(time.Now().Add(2 * time.Hour))
	expiredJWT := makeSCJWT(time.Now().Add(-2 * time.Hour))
	var scrapeCalls atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			scrapeCalls.Add(1)
			io.WriteString(w, `<script src="`+srv.URL+`/app.js"></script>`)
			return
		case "/app.js":
			io.WriteString(w, `client_id:"`+cid+`"`)
			return
		case "/cdn/enc.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"https://cdn.example/key?token=secretkey\"\n#EXTINF:10,\nseg0.ts\n")
			return
		case "/cdn/hq.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:10,\nseg0.m4s\n")
			return
		}
		switch r.URL.Path {
		case "/me":
			if r.Header.Get("Authorization") != "OAuth "+validJWT {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":"invalid_token","error_description":"token expired"}`)
				return
			}
			io.WriteString(w, `{"id":42,"subscriptions":[{"product":{"id":"consumer-high-tier"}}]}`)
		case "/tracks/1": // Free track
			io.WriteString(w, `{"policy":"ALLOW","access":"playable","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/free","snipped":false,"quality":"sq","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/media/free":
			io.WriteString(w, `{"url":"`+srv.URL+`/cdn/free.mp3?Signature=sig"}`)
		case "/tracks/2": // Go+ track with only DRM-encrypted HLS + SNIP preview
			io.WriteString(w, `{"policy":"ALLOW","access":"playable","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/ctr","snipped":false,"quality":"hq","preset":"aac_256k","format":{"protocol":"ctr-encrypted-hls","mime_type":"audio/mp4; codecs=\"mp4a.40.2\""}},
				{"url":"`+srv.URL+`/media/aes","snipped":false,"quality":"sq","format":{"protocol":"hls","mime_type":"audio/mpeg"}},
				{"url":"`+srv.URL+`/media/snip","snipped":true,"quality":"sq","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/media/aes":
			io.WriteString(w, `{"url":"`+srv.URL+`/cdn/enc.m3u8?Signature=sig"}`)
		case "/tracks/3": // Go+ track with unencrypted hq AAC 256k HLS
			if r.Header.Get("Authorization") != "OAuth "+validJWT {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, `{"policy":"ALLOW","access":"playable","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/hq","snipped":false,"quality":"hq","preset":"aac_256k","format":{"protocol":"hls","mime_type":"audio/mp4; codecs=\"mp4a.40.2\""}}
			]}}`)
		case "/media/hq":
			io.WriteString(w, `{"url":"`+srv.URL+`/cdn/hq.m3u8?Signature=sig"}`)
		case "/tracks/4": // SNIP preview track
			io.WriteString(w, `{"policy":"SNIP","access":"preview","track_authorization":"`+secretTA+`","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/snip","snipped":true,"quality":"sq","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		case "/tracks/5": // Expired JWT returns HTTP 401 JSON
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid_token","error_description":"token expired for https://api-v2.soundcloud.com/tracks/5?oauth_token=`+expiredJWT+`"}`)
		case "/tracks/6": // Expired JWT ignored on public endpoint -> returns SNIP
			io.WriteString(w, `{"policy":"SNIP","access":"preview","media":{"transcodings":[
				{"url":"`+srv.URL+`/media/snip","snipped":true,"quality":"sq","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}
			]}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	scWebMu.Lock()
	scWebIDs[srv.URL] = scWebIDEntry{id: cid, fetchedAt: time.Now()}
	scWebMu.Unlock()
	t.Cleanup(func() {
		scWebMu.Lock()
		delete(scWebIDs, srv.URL)
		scWebMu.Unlock()
	})

	ctx := context.Background()
	scValid := &SoundCloud{WebURL: srv.URL, SiteURL: srv.URL, Token: validJWT}

	// HasGoPlus recognizes api-v2's "subscriptions" field as well as consumer_subscription(s).
	if !scValid.HasGoPlus(ctx) {
		t.Fatal("HasGoPlus did not recognize subscriptions[].product.id=consumer-high-tier")
	}

	// 1. Free track succeeds.
	if m, err := scValid.Media(ctx, "1", false); err != nil || m.Ext != "mp3" || len(m.URLs) != 1 {
		t.Fatalf("free track: m=%+v err=%v", m, err)
	}

	// 2. Go+ DRM-encrypted track fails cleanly with ErrSoundCloudEncryptedStream (wrapping ErrNoFullStream).
	_, err := scValid.Media(ctx, "2", false)
	if !errors.Is(err, ErrSoundCloudEncryptedStream) || !errors.Is(err, ErrNoFullStream) {
		t.Fatalf("Go+ encrypted err = %v, want ErrSoundCloudEncryptedStream & ErrNoFullStream", err)
	}
	var scErr *SoundCloudMediaError
	if !errors.As(err, &scErr) || !scErr.EncryptedHLS || scErr.Policy != "ALLOW" || len(scErr.Transcodings) != 3 {
		t.Fatalf("Go+ encrypted diagnostics = %+v", scErr)
	}
	summary := scErr.LogSummary()
	for _, secret := range []string{validJWT, secretTA, cid, srv.URL, "secretkey"} {
		if strings.Contains(summary, secret) {
			t.Errorf("LogSummary leaked %q: %s", secret, summary)
		}
	}

	// 3. Go+ unencrypted HQ AAC 256k track succeeds with valid JWT.
	if m, err := scValid.Media(ctx, "3", false); err != nil || m.Ext != "mp4" || len(m.URLs) != 2 {
		t.Fatalf("Go+ unencrypted HQ track: m=%+v err=%v", m, err)
	}

	// 4. SNIP preview fails with ErrNoFullStream (not encrypted, not expired).
	_, err = (&SoundCloud{WebURL: srv.URL, SiteURL: srv.URL}).Media(ctx, "4", false)
	if !errors.Is(err, ErrNoFullStream) || errors.Is(err, ErrSoundCloudEncryptedStream) || errors.Is(err, ErrSoundCloudTokenExpired) {
		t.Fatalf("SNIP err = %v", err)
	}
	if !errors.As(err, &scErr) || scErr.Policy != "SNIP" || scErr.Access != "preview" {
		t.Fatalf("SNIP diagnostics = %+v", scErr)
	}

	// 5a. Expired JWT + HTTP 401 does NOT waste a client_id scrape retry and scrubs secrets from upstream_error.
	scExpired := &SoundCloud{WebURL: srv.URL, SiteURL: srv.URL, Token: expiredJWT}
	scrapeCalls.Store(0)
	_, err = scExpired.Media(ctx, "5", false)
	if !errors.Is(err, ErrSoundCloudTokenExpired) || !errors.Is(err, StatusError(http.StatusUnauthorized)) {
		t.Fatalf("expired 401 err = %v, want ErrSoundCloudTokenExpired & StatusError(401)", err)
	}
	if scrapeCalls.Load() != 0 {
		t.Fatalf("expired JWT triggered %d pointless client_id scrape retries, want 0", scrapeCalls.Load())
	}
	if !errors.As(err, &scErr) || scErr.HTTPStatus != 401 || !scErr.TokenExpired || !strings.Contains(scErr.UpstreamError, "invalid_token") {
		t.Fatalf("expired 401 diagnostics = %+v", scErr)
	}
	summary = scErr.LogSummary()
	for _, secret := range []string{expiredJWT, "sig484secret", srv.URL, "https://api-v2.soundcloud.com"} {
		if strings.Contains(summary, secret) {
			t.Errorf("expired LogSummary leaked %q: %s", secret, summary)
		}
	}

	// 5b. Expired JWT when upstream falls back to SNIP still reports ErrSoundCloudTokenExpired.
	_, err = scExpired.Media(ctx, "6", false)
	if !errors.Is(err, ErrSoundCloudTokenExpired) {
		t.Fatalf("expired SNIP fallback err = %v, want ErrSoundCloudTokenExpired", err)
	}
	if !errors.As(err, &scErr) || !scErr.TokenExpired || scErr.Policy != "SNIP" {
		t.Fatalf("expired SNIP fallback diagnostics = %+v", scErr)
	}
}
