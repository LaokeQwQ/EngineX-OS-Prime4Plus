package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// 0.21.9: retired icons stay known (rules keep drawing them) but are hidden in the picker and leave Recent.
func TestIconsRetired(t *testing.T) {
	for id := range iconRetired {
		if !iconByID[id] || cleanIcon(id) != id {
			t.Fatalf("%s must stay a known icon", id)
		}
	}
	if got := cleanRecent([]string{"penguin", "fire", "carrot"}); strings.Join(got, ",") != "fire" {
		t.Fatalf("recent: %v", got)
	}
	b, _ := json.Marshal(iconsServed())
	var l []map[string]any
	json.Unmarshal(b, &l)
	n := 0
	for _, d := range l {
		if d["hidden"] == true {
			n++
		}
	}
	if len(l) != len(iconDefs) || n != len(iconRetired) {
		t.Fatalf("served %d icons, %d hidden", len(l), n)
	}
}
