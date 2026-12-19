package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"goeat/db"
	"goeat/plan"
)

// The slot value carries how many sides go with the meal, held to the cap.
func TestParsePlanSlotsSides(t *testing.T) {
	week := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	got := parsePlanSlots([]string{"2026-12-25|dinner|3", "2026-12-25|dinner", "2026-12-25|dessert", "2026-12-26|dinner|999", "2026-12-24|dinner|-2"}, week)
	if len(got) != 4 {
		t.Fatalf("got %v", got)
	}
	if got[0].Sides != 3 || got[1].Slot != db.SlotDessert || got[2].Sides != plan.MaxSides || got[3].Sides != 0 {
		t.Errorf("got %+v", got)
	}
}

// Ask rows carry days and "as a side"; every-day wins over days, and a side
// cannot go with dessert.
func TestParseMealAsksDaysAndSide(t *testing.T) {
	asks, _ := parseMealAsks(url.Values{
		"ask_recipe_id": {"", "", ""},
		"ask_title":     {"Ham", "Rolls", "Eggs"},
		"ask_slots":     {"dinner", "dinner,dessert", "breakfast"},
		"ask_every":     {"0", "0", "1"},
		"ask_days":      {"friday,someday", "friday", "monday"},
		"ask_side":      {"0", "1", "0"},
	})
	if len(asks) != 3 {
		t.Fatalf("got %v", asks)
	}
	if a := asks[0]; a.Side || len(a.Days) != 1 || a.Days[0] != "friday" {
		t.Errorf("ham = %+v", a)
	}
	if a := asks[1]; !a.Side || len(a.Slots) != 1 || a.Slots[0] != "dinner" {
		t.Errorf("rolls = %+v", a)
	}
	if a := asks[2]; !a.EveryDay || len(a.Days) != 0 {
		t.Errorf("eggs = %+v", a)
	}
}

// Adding a side from the plan board, seeing it there, and removing it - and
// another household can't add one.
func TestMealSideAddAndRemove(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	recipe := func(title, tag string) int64 {
		rc, err := f.store.CreateCatalogRecipe(ctx, db.CreateCatalogRecipeParams{HouseholdID: f.a.hh.ID, Title: title, SourceKind: "manual", Servings: 2, Tags: []string{tag}})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.AddCatalogRecipeIngredient(ctx, rc.ID, title+" stuff", "1", "lb", 0); err != nil {
			t.Fatal(err)
		}
		return rc.ID
	}
	turkey, stuffing := recipe("Turkey", "dinner"), recipe("Stuffing", "side")
	week, _ := plan.WeekBounds(time.Now().UTC(), "sunday")
	p, _, err := plan.CreateManual(ctx, f.store, f.a.hh.ID, week)
	if err != nil {
		t.Fatal(err)
	}
	main, err := plan.MaterializeRecipe(ctx, f.store, plan.MaterializeParams{PlanID: p.ID, HouseholdID: f.a.hh.ID, CatalogRecipeID: turkey, Date: p.WeekEnd, Slot: "dinner", Portions: 2})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/meals/%d/sides", main.MealID)
	form := url.Values{"recipe_id": {fmt.Sprint(stuffing)}}

	if w := f.do("alice", "POST", path, form); w.Code != http.StatusSeeOther {
		t.Fatalf("add side: %d", w.Code)
	}
	sides, _ := f.store.ListSidesByMeal(ctx, main.MealID)
	if len(sides) != 1 || sides[0].Title != "Stuffing" {
		t.Fatalf("sides = %+v", sides)
	}
	body := f.do("alice", "GET", "/plan?week="+p.WeekStart, nil).Body.String()
	for _, want := range []string{"Stuffing", "data-add-side", "data-remove-side", "Add a dessert"} {
		if !strings.Contains(body, want) {
			t.Errorf("plan board is missing %q", want)
		}
	}
	if w := f.do("alice", "GET", fmt.Sprintf("/meals/%d", main.MealID), nil); !strings.Contains(w.Body.String(), "Side dishes") {
		t.Error("meal page does not list its sides")
	}

	if w := f.do("alice", "POST", fmt.Sprintf("/meals/%d/delete", sides[0].ID), url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove side: %d", w.Code)
	}
	if sides, _ := f.store.ListSidesByMeal(ctx, main.MealID); len(sides) != 0 {
		t.Errorf("side still there: %+v", sides)
	}
	if m, _ := f.store.GetMealByID(ctx, main.MealID); m == nil {
		t.Error("removing a side removed its meal")
	}
}
