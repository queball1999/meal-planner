package plan

import (
	"context"
	"math/rand"
	"testing"

	"goeat/db"
)

func addRecipe(t *testing.T, store db.Store, hhID int64, title string, tags ...string) *db.CatalogRecipe {
	t.Helper()
	ctx := context.Background()
	rc, err := store.CreateCatalogRecipe(ctx, db.CreateCatalogRecipeParams{
		HouseholdID: hhID, Title: title, SourceKind: "manual", Servings: 2, Tags: tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddCatalogRecipeIngredient(ctx, rc.ID, "rice", "1", "cup", 0); err != nil {
		t.Fatal(err)
	}
	if err := store.AddCatalogRecipeStep(ctx, rc.ID, 0, "Cook it."); err != nil {
		t.Fatal(err)
	}
	return rc
}

// Without an LLM the ticked slots are filled from saved recipes: a picked
// recipe goes in first, a recipe tagged "breakfast" lands at breakfast, and
// nothing goes in a slot that wasn't ticked.
func TestFillFromRecipes(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	pancakes := addRecipe(t, store, hhID, "Pancakes", "breakfast")
	chili := addRecipe(t, store, hhID, "Chili")
	addRecipe(t, store, hhID, "Tacos")

	mon := testWeek.AddDate(0, 0, 1).Format("2006-01-02")
	tue := testWeek.AddDate(0, 0, 2).Format("2006-01-02")
	req := &db.PlanRequest{
		Recipes: []db.PlanRequestRecipe{{ID: chili.ID, Title: chili.Title}},
		Slots: []db.PlanSlot{
			{Date: mon, Slot: "breakfast"}, {Date: mon, Slot: "dinner"}, {Date: tue, Slot: "dinner"},
		},
	}
	res, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, req, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	if res.Filled != 3 || res.Empty != 0 {
		t.Fatalf("filled %d, empty %d; want 3, 0", res.Filled, res.Empty)
	}
	meals, _ := store.ListMealsByPlan(ctx, res.PlanID)
	got := map[string]string{}
	for _, m := range meals {
		got[m.Day+"|"+m.Slot] = m.Title
		if m.CatalogRecipeID == nil {
			t.Errorf("%s %s isn't linked to its recipe", m.Day, m.Slot)
		}
	}
	if len(got) != 3 {
		t.Fatalf("plan has meals %v, want exactly the 3 ticked slots", got)
	}
	if got[mon+"|breakfast"] != pancakes.Title {
		t.Errorf("breakfast = %q, want the breakfast-tagged %q", got[mon+"|breakfast"], pancakes.Title)
	}
	if got[mon+"|dinner"] != chili.Title {
		t.Errorf("first dinner = %q, want the picked %q", got[mon+"|dinner"], chili.Title)
	}
	if got[tue+"|dinner"] != "Tacos" {
		t.Errorf("second dinner = %q, want Tacos (pancakes are breakfast-only)", got[tue+"|dinner"])
	}
}

// No saved recipes: nothing to plan with, and no plan is created.
func TestFillFromRecipesNoRecipes(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	if _, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, nil, nil); err != ErrNoRecipes {
		t.Fatalf("err = %v, want ErrNoRecipes", err)
	}
	if p, _ := store.GetPlanByWeekStart(ctx, hhID, testWeek.Format("2006-01-02")); p != nil {
		t.Errorf("a plan was created with nothing in it")
	}
}

// Without a model, a named meal ("eggs", every breakfast) is matched to the
// saved recipe whose title contains it, and pinned like a pick.
func TestFillMatchesNamedAskToRecipe(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	eggs := addRecipe(t, store, hhID, "Scrambled Eggs")
	addRecipe(t, store, hhID, "Eggs Benedict with Smoked Salmon")
	addRecipe(t, store, hhID, "Chili")

	mon := testWeek.AddDate(0, 0, 1).Format("2006-01-02")
	tue := testWeek.AddDate(0, 0, 2).Format("2006-01-02")
	req := &db.PlanRequest{
		Slots: []db.PlanSlot{{Date: mon, Slot: "breakfast"}, {Date: tue, Slot: "breakfast"}},
		Asks: []db.MealAsk{
			{Title: "eggs", Slots: []string{"breakfast"}, EveryDay: true},
			{Title: "Unicorn Toast"},
		},
	}
	res, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, req, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	meals, _ := store.ListMealsByPlan(ctx, res.PlanID)
	if len(meals) != 2 {
		t.Fatalf("got %d meals, want 2", len(meals))
	}
	for _, m := range meals {
		if m.Title != eggs.Title {
			t.Errorf("%s breakfast = %q, want %q", m.Day, m.Title, eggs.Title)
		}
	}
	if len(res.Unmatched) != 1 || res.Unmatched[0] != "Unicorn Toast" {
		t.Errorf("unmatched = %v, want [Unicorn Toast]", res.Unmatched)
	}
}

// With leftovers welcome, a recipe that makes more than the day's people is
// cooked whole, and its spare portions become the next day's lunch instead
// of another recipe - one leftover meal a day per batch.
func TestFillUsesBatchSurplusForLeftovers(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t) // 2 people, leftovers on by default
	lasagna, err := store.CreateCatalogRecipe(ctx, db.CreateCatalogRecipeParams{HouseholdID: hhID, Title: "Lasagna", SourceKind: "manual", Servings: 6})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.AddCatalogRecipeIngredient(ctx, lasagna.ID, "noodles", "600", "g", 0)
	addRecipe(t, store, hhID, "Tacos")

	mon := testWeek.AddDate(0, 0, 1).Format("2006-01-02")
	tue := testWeek.AddDate(0, 0, 2).Format("2006-01-02")
	req := &db.PlanRequest{
		Recipes: []db.PlanRequestRecipe{{ID: lasagna.ID, Title: lasagna.Title}},
		Slots:   []db.PlanSlot{{Date: mon, Slot: "dinner"}, {Date: tue, Slot: "lunch"}, {Date: tue, Slot: "dinner"}},
	}
	res, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, req, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatal(err)
	}
	if res.Leftovers != 1 || res.Filled != 3 {
		t.Fatalf("filled %d (%d leftovers), want 3 with 1 leftover", res.Filled, res.Leftovers)
	}
	meals, _ := store.ListMealsByPlan(ctx, res.PlanID)
	by := map[string]*db.Meal{}
	for _, m := range meals {
		by[m.Day+"|"+m.Slot] = m
	}
	src := by[mon+"|dinner"]
	if src == nil || src.Title != "Lasagna" || src.Servings != 2 || src.CookedPortions != 6 {
		t.Fatalf("Mon dinner = %+v, want Lasagna for 2 cooking the whole 6", src)
	}
	if ings, _ := store.ListIngredientsByMeal(ctx, src.ID); len(ings) != 1 || ings[0].Quantity != 600 {
		t.Errorf("lasagna noodles = %v, want the whole recipe's 600", ings[0].Quantity)
	}
	lunch := by[tue+"|lunch"]
	if lunch == nil || !lunch.IsLeftover || lunch.LeftoverSourceMealID == nil || *lunch.LeftoverSourceMealID != src.ID {
		t.Errorf("Tue lunch = %+v, want the lasagna's leftovers", lunch)
	}
	if d := by[tue+"|dinner"]; d == nil || d.Title != "Tacos" {
		t.Errorf("Tue dinner = %+v, want Tacos (one leftover meal a day)", d)
	}
	deps, _ := store.ListLeftoversSourcedFromMeal(ctx, src.ID)
	if spare := SpareLeftovers(src, deps); spare != 2 {
		t.Errorf("spare = %d, want 2 still uneaten", spare)
	}
}
