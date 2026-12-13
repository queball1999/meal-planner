package web

import (
	"testing"
	"time"
)

// The calendar step's slot=DATE|SLOT values: anything outside the week,
// malformed, an unknown slot, or a repeat is dropped.
func TestParsePlanSlots(t *testing.T) {
	week := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) // Sun - Sat Dec 19
	got := parsePlanSlots([]string{
		"2026-12-14|dinner",
		"2026-12-14|dinner", // repeat
		"2026-12-19|breakfast",
		"2026-12-20|lunch",  // next week
		"2026-12-12|lunch",  // last week
		"2026-12-15|brunch", // unknown slot
		"2026-12-15",        // no slot
		"not-a-date|lunch",
	}, week)
	if len(got) != 2 {
		t.Fatalf("got %d slots (%v), want 2", len(got), got)
	}
	if got[0].Date != "2026-12-14" || got[0].Slot != "dinner" || got[1].Date != "2026-12-19" || got[1].Slot != "breakfast" {
		t.Errorf("got %v", got)
	}
}
