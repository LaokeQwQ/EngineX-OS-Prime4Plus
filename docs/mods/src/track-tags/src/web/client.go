package web

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Do sends one request to a plain http:// address and returns the answer with at most limit bytes of its body.
// A body that is cut off comes back with what there was of it, without an error: the status is known by then.
// Each request has its own connection. status is as sent ("409 Conflict"). Redirects aren't followed.
func Do(method, addr, contentType string, send []byte, wait time.Duration, limit int64) (code int, status string, got []byte, err error) {
	u, err := url.Parse(addr)
	if err != nil {
		return 0, "", nil, err
	}
	if u.Scheme != "http" || u.Host == "" {
		return 0, "", nil, fmt.Errorf("not an http address: %s", addr)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	end := time.Now().Add(wait)
	nc, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), wait)
	if err != nil {
		return 0, "", nil, err
	}
	defer nc.Close()
	_ = nc.SetDeadline(end)
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: track-tags\r\nConnection: close\r\n", method, u.RequestURI(), u.Host)
	if send != nil {
		fmt.Fprintf(&b, "Content-Type: %s\r\nContent-Length: %d\r\n", contentType, len(send))
	}
	b.WriteString("\r\n")
	b.Write(send)
	// A server may answer (refuse) before it has read everything: its answer counts more than our write error.
	_, sendErr := nc.Write(b.Bytes())
	br := bufio.NewReader(nc)
	for {
		first, h, err := readHead(br)
		if err != nil {
			if sendErr != nil {
				err = sendErr
			}
			return 0, "", nil, cut(err)
		}
		proto, rest, _ := strings.Cut(first, " ")
		num, _, _ := strings.Cut(rest, " ")
		if code, err = strconv.Atoi(num); err != nil || len(num) != 3 || !strings.HasPrefix(proto, "HTTP/1.") {
			return 0, "", nil, errHead
		}
		if code < 200 { // "100 Continue": the real answer follows
			continue
		}
		r := io.Reader(strings.NewReader(""))
		if method != "HEAD" && code != 204 && code != 304 {
			if r, err = body(br, h, br); err != nil {
				return 0, "", nil, err
			}
		}
		got, _ = io.ReadAll(io.LimitReader(r, limit))
		return code, strings.TrimSpace(rest), got, nil
	}
}
