package usb

import "testing"

func TestDedupDarwinVenturaIntelUsesLegacyEntry(t *testing.T) {
	for _, withAlias := range []bool{false, true} {
		legacyID := uint64(0x100000d1d)
		host := darwinDeviceCandidate{RegistryID: 0x100000d1b, VID: 0x15e4, PID: 0xd007, Location: "0x14610000"}
		if withAlias {
			host.LegacyRegistryID = legacyID
		}
		got := dedupDarwinCandidates([]darwinDeviceCandidate{
			{RegistryID: legacyID, VID: 0x15e4, PID: 0xd007, Location: "0x14610000", FromLegacyClass: true},
			host,
		})
		if len(got) != 1 || got[0].RegistryID != legacyID {
			t.Fatalf("withAlias=%v: retained %#v", withAlias, got)
		}
	}
}

func TestDedupDarwinAppleSiliconSameRegistryID(t *testing.T) {
	got := dedupDarwinCandidates([]darwinDeviceCandidate{
		{RegistryID: 0x1234, VID: 0x15e4, PID: 0xd007, Location: "0x14610000", FromLegacyClass: true},
		{RegistryID: 0x1234, VID: 0x15e4, PID: 0xd007, Location: "0x14610000"},
	})
	if len(got) != 1 || got[0].RegistryID != 0x1234 {
		t.Fatalf("retained %#v", got)
	}
}

func TestDedupDarwinHostFallbackIsKept(t *testing.T) {
	got := dedupDarwinCandidates([]darwinDeviceCandidate{
		{RegistryID: 0x1234, VID: 0x15e4, PID: 0xd007, Location: "0x14610000"},
	})
	if len(got) != 1 || got[0].RegistryID != 0x1234 {
		t.Fatalf("retained %#v", got)
	}
}

func TestDedupDarwinDifferentPortsRemainAmbiguous(t *testing.T) {
	got := dedupDarwinCandidates([]darwinDeviceCandidate{
		{RegistryID: 1, VID: 0x15e4, PID: 0xd007, Location: "0x14610000", FromLegacyClass: true},
		{RegistryID: 2, VID: 0x15e4, PID: 0xd007, Location: "0x14620000", FromLegacyClass: true},
	})
	if len(got) != 2 {
		t.Fatalf("retained %#v", got)
	}
}

func TestDedupDarwinSameClassNeverCollapses(t *testing.T) {
	got := dedupDarwinCandidates([]darwinDeviceCandidate{
		{RegistryID: 1, VID: 0x15e4, PID: 0xd007, Location: "0x14610000", FromLegacyClass: true},
		{RegistryID: 2, VID: 0x15e4, PID: 0xd007, Location: "0x14610000", FromLegacyClass: true},
	})
	if len(got) != 2 {
		t.Fatalf("retained %#v", got)
	}
}

func TestDedupDarwinEmptyLocationNeverCollapses(t *testing.T) {
	got := dedupDarwinCandidates([]darwinDeviceCandidate{
		{RegistryID: 1, VID: 0x15e4, PID: 0xd007, FromLegacyClass: true},
		{RegistryID: 2, VID: 0x15e4, PID: 0xd007},
	})
	if len(got) != 2 {
		t.Fatalf("retained %#v", got)
	}
}

func TestDarwinDedupAliasesHostMirror(t *testing.T) {
	in := []darwinDeviceCandidate{
		{RegistryID: 10, VID: 1, PID: 2, Location: "0x10", FromLegacyClass: true},
		{RegistryID: 20, VID: 1, PID: 2, Location: "0x10", LegacyRegistryID: 10},
	}
	kept := dedupDarwinCandidates(in)
	aliases := darwinDedupAliases(in, kept)
	if aliases[20] != 10 {
		t.Fatalf("aliases=%v", aliases)
	}
}
