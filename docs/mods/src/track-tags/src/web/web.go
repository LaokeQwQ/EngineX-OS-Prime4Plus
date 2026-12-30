// Package web is the little HTTP/1.1 that the helper needs: a server for the deck's own page (loopback only) and a
// client for EngineX on the same machine. Go's net/http brings TLS, HTTP/2 and more, about 4 MiB per helper, and
// EngineX takes 16 MiB for a whole mod (0.27.0). There is no TLS, HTTP/2, redirect, cookie or streamed answer here.
package web

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
)

const maxHead = 1 << 20 // first line + headers, as net/http

var (
	errHeadSize = errors.New("headers too large")
	errHead     = errors.New("malformed HTTP message")
	errCoding   = errors.New("unsupported transfer encoding")
)

var statusText = map[int]string{
	200: "OK", 400: "Bad Request", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed", 409: "Conflict",
	422: "Unprocessable Entity", 431: "Request Header Fields Too Large", 500: "Internal Server Error",
	501: "Not Implemented", 503: "Service Unavailable",
}

// Header holds a message's headers by lower-case name. One that came more than once has its values joined with ", ".
type Header map[string]string

func (h Header) Get(name string) string { return h[strings.ToLower(name)] }

// has: is word one of the comma-separated values of this header?
func (h Header) has(name, word string) bool {
	for _, v := range strings.Split(h.Get(name), ",") {
		if strings.EqualFold(strings.TrimSpace(v), word) {
			return true
		}
	}
	return false
}

// readLine reads one line without its line end, taking its length off *left.
func readLine(br *bufio.Reader, left *int) (string, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		if *left -= len(part); *left < 0 {
			return "", errHeadSize
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if err == io.EOF && len(line) > 0 {
				err = io.ErrUnexpectedEOF
			}
			return "", err
		}
		return strings.TrimSuffix(string(line[:len(line)-1]), "\r"), nil
	}
}

func token(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7f || strings.IndexByte(`"(),/:;<=>?@[\]{}`, c) >= 0 {
			return false
		}
	}
	return s != ""
}

// readHead reads the first line and the headers.
func readHead(br *bufio.Reader) (first string, h Header, err error) {
	left := maxHead
	if first, err = readLine(br, &left); err != nil {
		return "", nil, err
	}
	h = Header{}
	for {
		line, err := readLine(br, &left)
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return "", nil, err
		}
		if line == "" {
			return first, h, nil
		}
		name, val, ok := strings.Cut(line, ":")
		if !ok || !token(name) || strings.ContainsAny(val, "\x00\r") {
			return "", nil, errHead
		}
		name, val = strings.ToLower(name), strings.Trim(val, " \t")
		if old, twice := h[name]; twice {
			val = old + ", " + val
		}
		h[name] = val
	}
}

// body gives the reader for a message's body; without a length or chunks it is whatever none gives.
func body(br *bufio.Reader, h Header, none io.Reader) (io.Reader, error) {
	te, chunks := h["transfer-encoding"]
	cl, sized := h["content-length"]
	switch {
	case chunks && !strings.EqualFold(te, "chunked"):
		return nil, errCoding
	case chunks && sized:
		return nil, errHead
	case chunks:
		return &chunked{br: br}, nil
	case sized:
		n, err := strconv.ParseUint(cl, 10, 63)
		if err != nil {
			return nil, errHead
		}
		return &sizedBody{br: br, left: int64(n)}, nil
	}
	return none, nil
}

// sizedBody reads exactly left bytes: a connection that ends sooner is an error, not a short body.
type sizedBody struct {
	br   *bufio.Reader
	left int64
}

func (b *sizedBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		return 0, io.EOF
	}
	n, err := b.br.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// chunked reads a body sent in chunks.
type chunked struct {
	br   *bufio.Reader
	left uint64 // of this chunk
	open bool   // inside a chunk, its line end still to come
	err  error
}

func (c *chunked) Read(p []byte) (int, error) {
	if c.err != nil || len(p) == 0 {
		return 0, c.err
	}
	if c.left == 0 {
		if c.err = c.next(); c.err != nil {
			return 0, c.err
		}
	}
	n, err := c.br.Read(p[:min(uint64(len(p)), c.left)])
	c.left -= uint64(n)
	if err != nil {
		c.err = cut(err)
	}
	return n, c.err
}

// next goes to the next chunk; io.EOF after the last one.
func (c *chunked) next() error {
	left := 4096
	if c.open {
		if end, err := readLine(c.br, &left); err != nil {
			return cut(err)
		} else if end != "" {
			return errHead
		}
	}
	line, err := readLine(c.br, &left)
	if err != nil {
		return cut(err)
	}
	size, _, _ := strings.Cut(line, ";")
	if c.left, err = strconv.ParseUint(strings.TrimSpace(size), 16, 63); err != nil {
		c.left = 0
		return errHead
	}
	if c.open = c.left > 0; c.open {
		return nil
	}
	for left = maxHead; ; { // headers after the last chunk: nobody needs them
		if line, err = readLine(c.br, &left); err != nil {
			return cut(err)
		}
		if line == "" {
			return io.EOF
		}
	}
}

// cut: inside a message, the end of the connection is an error.
func cut(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
