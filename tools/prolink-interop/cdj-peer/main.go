// cdj-peer is a computed CDJ-3000 for the sandboxes, never shipped: it announces itself on the
// Pro DJ Link ports of one address and gives out a folder as the rekordbox stick in its USB port,
// over the same NFS a player speaks. No Pioneer code, file or capture is in it.
//
//	cdj-peer -ip 169.254.20.2 -root <folder with PIONEER/rekordbox/export.pdb> [-number 3]
package main

import (
	"encoding/binary"
	"flag"
	"log"
	"net"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

func packet(kind byte, size, nameAt int, number byte) []byte {
	b := make([]byte, size)
	copy(b, "Qspt1WmJOL")
	b[10] = kind
	copy(b[nameAt:nameAt+20], "CDJ-3000")
	b[nameAt+20] = 1
	if nameAt == 12 {
		b[0x21] = 2
		binary.BigEndian.PutUint16(b[0x22:], uint16(size))
		b[0x24] = number
	} else {
		b[0x21] = number
		binary.BigEndian.PutUint16(b[0x22:], uint16(size-0x24))
	}
	return b
}

func keepalive(number byte, ip net.IP) []byte {
	b := packet(6, 54, 12, number)
	b[0x25] = 1
	copy(b[0x26:], []byte{2, 0, 0, 0, 0, 2})
	copy(b[0x2c:], ip.To4())
	b[0x30], b[0x34], b[0x35] = 2, 1, 0x64
	return b
}

func status(number byte) []byte { // no track on its deck, a stick in its USB port
	b := packet(0x0a, 0x200, 11, number)
	b[0x20], b[0x24] = 6, number
	b[0x6a], b[0x73] = 4, 4
	copy(b[0x7c:], "3.22")
	b[0x89] = 0x80
	binary.BigEndian.PutUint16(b[0x92:], 0xffff)
	b[0xb6] = 1
	return b
}

func main() {
	address := flag.String("ip", "169.254.20.2", "this player's address")
	root := flag.String("root", "", "the stick")
	number := flag.Int("number", 3, "player number")
	flag.Parse()
	ip := net.ParseIP(*address).To4()
	nfs := &prolink.NFSServer{Root: *root}
	if err := nfs.Listen(net.JoinHostPort(*address, "111")); err != nil {
		log.Fatal(err)
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: 50000})
	if err != nil {
		log.Fatal(err)
	}
	var everyone net.IP
	interfaces, _ := net.InterfaceAddrs()
	for _, a := range interfaces {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			everyone = append(net.IP(nil), n.IP.To4()...)
			mask := n.Mask[len(n.Mask)-4:]
			for i := range everyone {
				everyone[i] |= ^mask[i]
			}
		}
	}
	log.Printf("CDJ-3000 #%d at %s, telling %s", *number, ip, everyone)
	for range time.Tick(time.Second) {
		if _, err := c.WriteToUDP(keepalive(byte(*number), ip), &net.UDPAddr{IP: everyone, Port: 50000}); err != nil {
			log.Print(err)
		}
		_, _ = c.WriteToUDP(status(byte(*number)), &net.UDPAddr{IP: everyone, Port: 50002})
	}
}
