package prolink_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

func TestNFSServerExportsProcedure(t *testing.T) {
	var avail atomic.Bool
	avail.Store(true)
	s := &prolink.NFSServer{Root: t.TempDir(), Available: avail.Load}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	c := &prolink.NFSClient{IP: net.IPv4(127, 0, 0, 1), Portmap: s.PortmapPort(), Timeout: time.Second}
	exports, err := c.Exports(t.Context())
	if err != nil {
		t.Fatalf("Exports: %v", err)
	}
	if len(exports) != 1 || exports[0].Dir != "/C/" || exports[0].UTF8 {
		t.Fatalf("Exports = %+v, want single UTF-16LE /C/", exports)
	}

	avail.Store(false)
	exports, err = c.Exports(t.Context())
	if err != nil {
		t.Fatalf("Exports when unavailable: %v", err)
	}
	if len(exports) != 0 {
		t.Fatalf("Exports when unavailable = %+v, want empty", exports)
	}
}

func TestNFSClientExportsAndUTF8Lookup(t *testing.T) {
	encodeUTF16 := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		b := make([]byte, 2*len(u))
		for i, v := range u {
			binary.LittleEndian.PutUint16(b[2*i:], v)
		}
		return b
	}
	putU32 := func(buf *bytes.Buffer, v uint32) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], v)
		buf.Write(b[:])
	}
	putOpaque := func(buf *bytes.Buffer, data []byte) {
		putU32(buf, uint32(len(data)))
		buf.Write(data)
		buf.Write(make([]byte, (4-len(data)%4)%4))
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	port := uint32(conn.LocalAddr().(*net.UDPAddr).Port)

	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			r := bytes.NewReader(buf[:n])
			var hdr [6]uint32
			for i := range hdr {
				_ = binary.Read(r, binary.BigEndian, &hdr[i])
			}
			// Skip auth cred + verf.
			for range 2 {
				var fl, ln uint32
				_ = binary.Read(r, binary.BigEndian, &fl)
				_ = binary.Read(r, binary.BigEndian, &ln)
				_, _ = r.Seek(int64((ln+3)&^3), 1)
			}
			var out bytes.Buffer
			putU32(&out, hdr[0]) // xid
			putU32(&out, 1)      // REPLY
			putU32(&out, 0)      // MSG_ACCEPTED
			putU32(&out, 0)      // AUTH_NULL
			putU32(&out, 0)
			putU32(&out, 0) // SUCCESS
			prog, proc := hdr[3], hdr[5]
			switch {
			case prog == 100000 && proc == 3: // GETPORT
				putU32(&out, port)
			case prog == 100005 && proc == 5: // MOUNTPROC_EXPORT
				// Entry 1: UTF-16LE "/J/"
				putU32(&out, 1)
				putOpaque(&out, encodeUTF16("/J/"))
				putU32(&out, 1)
				putOpaque(&out, []byte("192.168.1.0/24"))
				putU32(&out, 0)
				// Entry 2: UTF-8 "C:/"
				putU32(&out, 1)
				putOpaque(&out, []byte("C:/"))
				putU32(&out, 0)
				// End
				putU32(&out, 0)
			case prog == 100005 && proc == 1: // MNT
				var ln uint32
				_ = binary.Read(r, binary.BigEndian, &ln)
				raw := make([]byte, ln)
				_, _ = r.Read(raw)
				if string(raw) == "C:/" {
					putU32(&out, 0)
					fh := make([]byte, 32)
					fh[0] = 1
					out.Write(fh)
				} else {
					putU32(&out, 13) // NFSERR_ACCES
				}
			case prog == 100003 && proc == 4: // LOOKUP
				fh := make([]byte, 32)
				_, _ = r.Read(fh)
				var ln uint32
				_ = binary.Read(r, binary.BigEndian, &ln)
				raw := make([]byte, ln)
				_, _ = r.Read(raw)
				if string(raw) == "track.mp3" {
					putU32(&out, 0)
					fh[0] = 2
					out.Write(fh)
					attr := make([]byte, 68)
					binary.BigEndian.PutUint32(attr[20:], 12345)
					binary.BigEndian.PutUint32(attr[52:], 1700000000)
					out.Write(attr)
				} else {
					putU32(&out, 2)
				}
			}
			_, _ = conn.WriteToUDP(out.Bytes(), addr)
		}
	}()
	t.Cleanup(func() { conn.Close(); <-done })

	c := &prolink.NFSClient{IP: net.IPv4(127, 0, 0, 1), Portmap: int(port), Timeout: time.Second}
	exports, err := c.Exports(t.Context())
	if err != nil {
		t.Fatalf("Exports: %v", err)
	}
	if len(exports) != 2 {
		t.Fatalf("len(exports) = %d, want 2: %+v", len(exports), exports)
	}
	if exports[0].Dir != "/J/" || exports[0].UTF8 || len(exports[0].Groups) != 1 || exports[0].Groups[0] != "192.168.1.0/24" {
		t.Fatalf("export[0] = %+v", exports[0])
	}
	if exports[1].Dir != "C:/" || !exports[1].UTF8 {
		t.Fatalf("export[1] = %+v", exports[1])
	}

	// Rejecting "/" returns typed NFSMountError(13).
	_, _, err = c.Lookup(t.Context(), "/", "/track.mp3")
	var me *prolink.NFSMountError
	if !errors.As(err, &me) || me.Status != 13 || me.Export != "/" {
		t.Fatalf("Lookup / err = %v, want NFSMountError(13)", err)
	}

	// UTF-8 mode mounts "C:/" and looks up "track.mp3".
	c.UTF8 = true
	_, info, err := c.Lookup(t.Context(), "C:/", "/track.mp3")
	if err != nil || info.Size != 12345 || info.MTime != 1700000000 {
		t.Fatalf("UTF-8 Lookup = %+v, %v", info, err)
	}
}
