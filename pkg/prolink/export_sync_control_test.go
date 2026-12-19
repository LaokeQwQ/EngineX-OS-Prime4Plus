package prolink

import (
	"encoding/binary"
	"testing"
)

func TestApplySyncControlUpdatesDeck(t *testing.T) {
	r := &exportRun{player: 4, deck: ExportDeck{Number: 4}, decks: []ExportDeck{{Number: 4}}}
	packet := make([]byte, 0x2c)
	packet[0x27] = 4
	binary.BigEndian.PutUint32(packet[0x28:], 0x10)
	r.applySyncControlLocked(packet)
	if !r.deck.Sync || !r.decks[0].Sync {
		t.Fatalf("SYNC_ON did not update deck: deck=%+v peers=%+v", r.deck, r.decks)
	}
	binary.BigEndian.PutUint32(packet[0x28:], 0x20)
	r.applySyncControlLocked(packet)
	if r.deck.Sync || r.decks[0].Sync {
		t.Fatalf("SYNC_OFF left sync enabled: deck=%+v peers=%+v", r.deck, r.decks)
	}
	binary.BigEndian.PutUint32(packet[0x28:], 0x01)
	r.applySyncControlLocked(packet)
	if !r.deck.Master || !r.decks[0].Master {
		t.Fatalf("BECOME_MASTER did not update deck: deck=%+v peers=%+v", r.deck, r.decks)
	}
}
