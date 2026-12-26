//go:build !linux

package usb4ch

import "net"

func setUDPAudioQoS(_ *net.UDPConn) {}

func boostProcessNice(_ int) {}
