package broadcast

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPCMReaderDiscardsReplacedFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pcm")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	p := pcmReader{f: reader, fifo: true}
	if _, err := writer.Write([]byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if got := p.read(); len(got) != 0 || p.n != 3 {
		t.Fatalf("partial frame: returned %v, retained %d bytes", got, p.n)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if got := p.read(); len(got) != 0 || p.f != reader || p.n != 0 {
		t.Fatal("writer EOF on the same FIFO should only drop the partial frame")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if got := p.read(); len(got) != 0 || p.f != nil || p.n != 0 {
		t.Fatal("replacement FIFO left the capture loop holding the old inode")
	}

	// The capture loop retries OpenFile on the next pass when the reader is nil.
	p.f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.f.Close()
	writer2, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer2.Close()
	frame := []byte{9, 8, 7, 6}
	if _, err := writer2.Write(frame); err != nil {
		t.Fatal(err)
	}
	if got := p.read(); !bytes.Equal(got, frame) {
		t.Fatalf("new FIFO: got %v, want %v", got, frame)
	}
}
