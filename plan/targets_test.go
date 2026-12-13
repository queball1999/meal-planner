package plan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"goeat/db"
	"goeat/llm"
)

// slotGenerator returns one meal per day for slot only, and remembers the
// last user prompt it was sent.
type slotGenerator struct {
	slot, titlePrefix string
	lastPrompt        string
}

func (g *slotGenerator) ProviderName() string { return "fake" }
func (g *slotGenerator) ModelName() string    { return "fake-model" }
func (g *slotGenerator) Generate(ctx context.Context, req llm.GenerateRequest) (llm.GenerateResponse, error) {
	g.lastPrompt = req.Prompt
	var meals []GeneratedMeal
	for _, day := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		meals = append(meals, GeneratedMeal{
			Day: day, Slot: g.slot, Title: g.titlePrefix + " " + day,
			Effort: "quick", Servings: 2, CookedPortions: 2,
			Ingredients: []GeneratedIngredient{{Name: "rice", Quantity: 1, Unit: "cup"}},
			Steps:       []string{"Cook it."},
		})
	}
	raw, _ := json.Marshal(GeneratedPlan{Meals: meals})
	return llm.GenerateResponse{Content: string(raw)}, nil
}

// Ticking only the dinners plans only the dinners: the model is asked for 7
// meals, and the week's breakfasts and lunches are carried onto the new plan
// unchanged.
func TestGenerateTargetsKeepsUntickedMeals(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)

	if _, err := generateTestWeek(ctx, store, &fakeGenerator{titlePrefix: "First"}, hhID, nil, nil, nil); err != nil {
		t.Fatalf("first generate: %v", err)
	}

	var slots []db.PlanSlot
	for i := 0; i < 7; i++ {
		slots = append(slots, db.PlanSlot{Date: testWeek.AddDate(0, 0, i).Format("2006-01-02"), Slot: "dinner"})
	}
	gen := &slotGenerator{slot: "dinner", titlePrefix: "Dinner"}
	planID, err := GenerateForWeek(ctx, store, gen, hhID, testWeek, testWeek, nil, nil, nil, nil, nil, &db.PlanRequest{Slots: slots})
	if err != nil {
		t.Fatalf("dinners-only generate: %v", err)
	}

	meals, _ := store.ListMealsByPlan(ctx, planID)
	if len(meals) != 21 {
		t.Fatalf("new plan has %d meals, want 21 (7 new dinners + 14 kept)", len(meals))
	}
	for _, m := range meals {
		want := "First "
		if m.Slot == "dinner" {
			want = "Dinner "
		}
		if !strings.HasPrefix(m.Title, want) {
			t.Errorf("%s %s = %q, want a %q meal", m.Day, m.Slot, m.Title, want)
		}
	}
	if ings, _ := store.ListIngredientsByMeal(ctx, meals[0].ID); len(ings) != 1 {
		t.Errorf("kept meal has %d ingredients, want its 1 copied over", len(ings))
	}
	for _, want := range []string{"ONLY the meals listed", "Return exactly 7 meals", "kept as they are"} {
		if !strings.Contains(gen.lastPrompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

// A reply with a meal in a slot nobody ticked is rejected.
func TestValidateTargetsRejectsUntickedSlot(t *testing.T) {
	gp := GeneratedPlan{Meals: []GeneratedMeal{{
		Day: "monday", Slot: "lunch", Title: "X", Effort: "quick", Servings: 2,
		Ingredients: []GeneratedIngredient{{Name: "rice", Quantity: 1, Unit: "cup"}}, Steps: []string{"a"},
	}}}
	want := Targets{"monday": {"dinner": true}}
	if err := ValidateTargets(gp, &PreferenceProfile{}, want); err == nil {
		t.Fatal("a lunch was accepted when only dinner was asked for")
	}
}
