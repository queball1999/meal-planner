package web

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func askForm(remember string) url.Values {
	return url.Values{
		"week":          {""},
		"asks_present":  {"1"},
		"ask_recipe_id": {"", ""},
		"ask_title":     {"Eggs", "Tacos"},
		"ask_slots":     {"breakfast", "dinner,brunch"},
		"ask_every":     {"1", "0"},
		"ask_note":      {"scrambled", ""},
		"ask_remember":  {remember, "0"},
	}
}

// Ask rows parse index-aligned; unknown slots are dropped.
func TestParseMealAsks(t *testing.T) {
	asks, remember := parseMealAsks(askForm("1"))
	if len(asks) != 2 || len(remember) != 2 {
		t.Fatalf("got %d asks / %d flags, want 2/2", len(asks), len(remember))
	}
	if a := asks[0]; a.Title != "Eggs" || !a.EveryDay || len(a.Slots) != 1 || a.Note != "scrambled" || !remember[0] {
		t.Errorf("first ask = %+v remember=%v", a, remember[0])
	}
	if a := asks[1]; len(a.Slots) != 1 || a.Slots[0] != "dinner" || a.EveryDay || remember[1] {
		t.Errorf("second ask = %+v remember=%v", a, remember[1])
	}
}

// "Remember every week" writes the household's standing rules - for an
// owner. An editor's generate still runs, but the rules are left alone.
func TestGenerateRemembersStandingAsksForOwnersOnly(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()

	if w := f.do("alice", "POST", "/plan/generate", askForm("1")); w.Code != http.StatusSeeOther {
		t.Fatalf("editor generate status = %d", w.Code)
	}
	if p, _ := f.store.GetPreferences(ctx, f.a.hh.ID); len(p.StandingAsks) != 0 {
		t.Fatalf("an editor's generate saved %d standing rules", len(p.StandingAsks))
	}

	if w := f.do("olga", "POST", "/plan/generate", askForm("1")); w.Code != http.StatusSeeOther {
		t.Fatalf("owner generate status = %d", w.Code)
	}
	p, _ := f.store.GetPreferences(ctx, f.a.hh.ID)
	if len(p.StandingAsks) != 1 || p.StandingAsks[0].Title != "Eggs" || !p.StandingAsks[0].EveryDay {
		t.Fatalf("standing rules = %+v, want just Eggs every breakfast", p.StandingAsks)
	}

	// Unticking it on the next generate removes it.
	f.do("olga", "POST", "/plan/generate", askForm("0"))
	if p, _ := f.store.GetPreferences(ctx, f.a.hh.ID); len(p.StandingAsks) != 0 {
		t.Errorf("standing rules = %+v after unticking, want none", p.StandingAsks)
	}
}
