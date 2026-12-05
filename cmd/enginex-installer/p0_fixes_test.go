package main

import (
	"context"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/installer/proto"
	"github.com/Cd1s/EngineX-OS/internal/installer/proto/fastboot"
	"github.com/Cd1s/EngineX-OS/internal/installer/usb"
)

type partMockDev struct {
	reply func(cmd string) string
	resp  string
}

func (d *partMockDev) Info() usb.DeviceInfo                   { return usb.DeviceInfo{} }
func (d *partMockDev) Close() error                           { return nil }
func (d *partMockDev) ClearHalt(context.Context, uint8) error { return nil }
func (d *partMockDev) Control(context.Context, uint8, uint8, uint16, uint16, []byte) (int, error) {
	return 0, nil
}
func (d *partMockDev) WriteBulk(_ context.Context, _ uint8, b []byte) (int, error) {
	d.resp = d.reply(string(b))
	return len(b), nil
}
func (d *partMockDev) ReadBulk(_ context.Context, _ uint8, b []byte) (int, error) {
	return copy(b, d.resp), nil
}

func TestDataPartitionFallsBackOnPartitionNotFound(t *testing.T) {
	dev := &partMockDev{reply: func(cmd string) string {
		switch cmd {
		case "getvar:partition-size:data":
			return "FAILunknown partition 'data'"
		case "getvar:partition-size:userdata":
			return "OKAY0x20000000"
		default:
			return "FAILunexpected " + cmd
		}
	}}
	eps := proto.Endpoints{In: 0x81, Out: 0x01, MaxPacketSize: 512}
	cl, err := fastboot.New(dev, eps)
	if err != nil {
		t.Fatal(err)
	}

	// Non-JC11S decks (SCLIVE4/JP21, JP20, NH08S, etc.) must fall back to userdata on unknown partition.
	part, size, err := dataPartition(context.Background(), cl)
	if err != nil {
		t.Fatalf("dataPartition failed on unknown partition 'data': %v", err)
	}
	if part != "userdata" || size != 0x20000000 {
		t.Fatalf("dataPartition = (%q, 0x%x), want (userdata, 0x20000000)", part, size)
	}

	// JC11S must NEVER fall back to userdata.
	if _, err := jc11sDataPartition(context.Background(), cl); err == nil || !strings.Contains(err.Error(), "refusing userdata fallback") {
		t.Fatalf("jc11sDataPartition = %v, want userdata refusal", err)
	}
}
