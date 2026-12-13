package plan

import (
	"testing"

	"goeat/db"
)

func TestLeftoverOffers(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	meals := []*db.Meal{
		// Mon dinner cooks 6 for 2: 4 spare, Tue lunch is empty -> offered.
		{ID: 1, Day: "2026-12-07", Slot: "dinner", Title: "Chili", Servings: 2, CookedPortions: 6},
		// Tue dinner cooks 4 for 2, but Wed lunch already eats 2 of it -> no spare.
		{ID: 2, Day: "2026-12-08", Slot: "dinner", Title: "Stew", Servings: 2, CookedPortions: 4},
		{ID: 3, Day: "2026-12-09", Slot: "lunch", Title: "Leftover Stew", Servings: 2, CookedPortions: 2, IsLeftover: true, LeftoverSourceMealID: id(2)},
		// Wed dinner spare, but Thu lunch is taken -> not offered (never replace).
		{ID: 4, Day: "2026-12-09", Slot: "dinner", Title: "Curry", Servings: 2, CookedPortions: 4},
		{ID: 5, Day: "2026-12-10", Slot: "lunch", Title: "Salad", Servings: 2, CookedPortions: 2},
		// Thu dinner spare, but Fri is eating out -> not offered.
		{ID: 6, Day: "2026-12-10", Slot: "dinner", Title: "Pasta", Servings: 2, CookedPortions: 4},
		// Fri dinner spare, but skipped itself -> not offered.
		{ID: 7, Day: "2026-12-11", Slot: "dinner", Title: "Tacos", Servings: 2, CookedPortions: 4, Status: db.DaySkipped},
		// Sat (last day) dinner spare: Sun is outside the plan -> not offered.
		{ID: 8, Day: "2026-12-12", Slot: "dinner", Title: "Roast", Servings: 2, CookedPortions: 4},
		// Spare lunch (not a dinner) -> not offered.
		{ID: 9, Day: "2026-12-07", Slot: "lunch", Title: "Soup", Servings: 2, CookedPortions: 4},
	}
	days := []*db.PlanDay{{Date: "2026-12-11", Status: db.DayEatingOut}}

	got := LeftoverOffers(meals, days, "2026-12-12", "2026-12-06")
	if len(got) != 1 {
		t.Fatalf("got %d offers, want 1: %+v", len(got), got)
	}
	if got[0].Source.ID != 1 || got[0].Date != "2026-12-08" || got[0].Spare != 4 {
		t.Errorf("offer = source %d on %s spare %d, want source 1 on 2026-12-08 spare 4", got[0].Source.ID, got[0].Date, got[0].Spare)
	}

	// A lunch day already in the past is not offered.
	if got := LeftoverOffers(meals, days, "2026-12-12", "2026-12-09"); len(got) != 0 {
		t.Errorf("past lunch offered: %+v", got)
	}
}
