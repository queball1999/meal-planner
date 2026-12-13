package plan

import (
	"context"
	"strings"
	"testing"

	"goeat/db"
)

// "Eggs every breakfast": a saved recipe asked for every day at a slot goes
// in each ticked breakfast, by code. When that covers every ticked slot the
// model isn't asked at all (failingGenerator would fail the run).
func TestPinnedEveryDayAskSkipsModel(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	eggs := addRecipe(t, store, hhID, "Scrambled Eggs", "breakfast")

	var slots []db.PlanSlot
	for i := 1; i <= 3; i++ {
		slots = append(slots, db.PlanSlot{Date: testWeek.AddDate(0, 0, i).Format("2006-01-02"), Slot: "breakfast"})
	}
	req := &db.PlanRequest{
		Slots: slots,
		Asks:  []db.MealAsk{{RecipeID: eggs.ID, Title: eggs.Title, Slots: []string{"breakfast"}, EveryDay: true}},
	}
	planID, err := GenerateForWeek(ctx, store, failingGenerator{}, hhID, testWeek, testWeek, nil, nil, nil, nil, nil, req)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	meals, _ := store.ListMealsByPlan(ctx, planID)
	if len(meals) != 3 {
		t.Fatalf("plan has %d meals, want the 3 ticked breakfasts", len(meals))
	}
	for _, m := range meals {
		if m.Slot != "breakfast" || m.Title != eggs.Title {
			t.Errorf("%s %s = %q, want %q", m.Day, m.Slot, m.Title, eggs.Title)
		}
	}
}

// Pinned slots leave the model's target set, and are listed to it as
// already decided.
func TestPinnedAskNarrowsModelTargets(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	eggs := addRecipe(t, store, hhID, "Scrambled Eggs")

	var slots []db.PlanSlot
	for i := 0; i < 7; i++ {
		d := testWeek.AddDate(0, 0, i).Format("2006-01-02")
		slots = append(slots, db.PlanSlot{Date: d, Slot: "breakfast"}, db.PlanSlot{Date: d, Slot: "dinner"})
	}
	gen := &slotGenerator{slot: "dinner", titlePrefix: "Dinner"}
	req := &db.PlanRequest{
		Slots: slots,
		Asks:  []db.MealAsk{{RecipeID: eggs.ID, Title: eggs.Title, Slots: []string{"breakfast"}, EveryDay: true}},
	}
	planID, err := GenerateForWeek(ctx, store, gen, hhID, testWeek, testWeek, nil, nil, nil, nil, nil, req)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	meals, _ := store.ListMealsByPlan(ctx, planID)
	if len(meals) != 14 {
		t.Fatalf("plan has %d meals, want 7 pinned breakfasts + 7 dinners", len(meals))
	}
	for _, want := range []string{"Return exactly 7 meals", "breakfast: Scrambled Eggs (already decided)"} {
		if !strings.Contains(gen.lastPrompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}
