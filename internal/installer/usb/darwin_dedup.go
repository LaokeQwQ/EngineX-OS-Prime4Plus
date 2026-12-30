package usb

// darwinDeviceCandidate is the platform-neutral part of an IOKit device record.
// The Darwin backend sees the same physical attachment through both the legacy
// and host IOKit class names on some macOS versions.
type darwinDeviceCandidate struct {
	RegistryID       uint64
	LegacyRegistryID uint64
	VID              uint16
	PID              uint16
	Location         string
	Product          string
	Serial           string
	// FromLegacyClass is true for the IOUSBDevice pass and false for the
	// IOUSBHostDevice pass. The legacy pass is deliberately kept first.
	FromLegacyClass bool
}

func sameDarwinAttachment(a, b darwinDeviceCandidate) bool {
	return a.VID == b.VID && a.PID == b.PID && a.Location != "" && a.Location == b.Location
}

// dedupDarwinCandidates removes only the mirror produced by a legacy/host
// class pair. Two records from the same class are never coalesced: they may be
// two real devices on the same hub and must remain visible as ambiguous.
func dedupDarwinCandidates(in []darwinDeviceCandidate) []darwinDeviceCandidate {
	kept := make([]darwinDeviceCandidate, 0, len(in))
	for _, candidate := range in {
		duplicate := false
		for _, previous := range kept {
			if previous.RegistryID == candidate.RegistryID {
				duplicate = true
				break
			}
			if !candidate.FromLegacyClass && previous.FromLegacyClass &&
				(candidate.LegacyRegistryID == previous.RegistryID || sameDarwinAttachment(candidate, previous)) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			kept = append(kept, candidate)
		}
	}
	return kept
}

// darwinDedupAliases maps a skipped host-class registry ID to the retained
// legacy-class registry ID. It lets interface enumeration use the retained
// attachment even when an interface's parent is the host-class mirror.
func darwinDedupAliases(in, kept []darwinDeviceCandidate) map[uint64]uint64 {
	aliases := make(map[uint64]uint64)
	for _, candidate := range in {
		retained := false
		for _, item := range kept {
			if item.RegistryID == candidate.RegistryID {
				retained = true
				break
			}
		}
		if retained || candidate.FromLegacyClass {
			continue
		}
		for _, item := range kept {
			if item.FromLegacyClass && (candidate.LegacyRegistryID == item.RegistryID || sameDarwinAttachment(candidate, item)) {
				aliases[candidate.RegistryID] = item.RegistryID
				break
			}
		}
	}
	return aliases
}
