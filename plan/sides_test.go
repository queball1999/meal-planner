package plan

import (
	"context"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"goeat/db"
	"goeat/llm"
)

// cannedGenerator returns one fixed plan and remembers the prompt.
type cannedGenerator struct {
	plan       GeneratedPlan
	lastPrompt string
}

func (g *cannedGenerator) ProviderName() string { return "fake" }
func (g *cannedGenerator) ModelName() string    { return "fake-model" }
func (g *cannedGenerator) Generate(ctx context.Context, req llm.GenerateRequest) (llm.GenerateResponse, error) {
	g.lastPrompt = req.Prompt
	raw, _ := json.Marshal(g.plan)
	return llm.GenerateResponse{Content: string(raw)}, nil
}

func dish(day, slot, title, ingredient string) GeneratedMeal {
	return GeneratedMeal{
		Day: day, Slot: slot, Title: title, Effort: "standard", Servings: 2, CookedPortions: 2,
		Ingredients: []GeneratedIngredient{{Name: ingredient, Quantity: 1, Unit: "lb"}},
		Steps:       []string{"Cook it."},
	}
}

func sideTitles(t *testing.T, store db.Store, mealID int64) []string {
	t.Helper()
	sides, err := store.ListSidesByMeal(context.Background(), mealID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range sides {
		out = append(out, s.Title)
	}
	return out
}

func mealAt(t *testing.T, store db.Store, planID int64, date, slot string) *db.Meal {
	t.Helper()
	meals, _ := store.ListMealsByPlan(context.Background(), planID)
	for _, m := range meals {
		if m.Day == date && m.Slot == slot {
			return m
		}
	}
	return nil
}

// A holiday dinner: the ham is a saved recipe picked for Friday, with three
// sides - one saved, one named, one left open - and a dessert. Only what the
// model has to write is asked of it, and extras it adds are dropped.
func TestGenerateHolidayDinner(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	ham := addRecipe(t, store, hhID, "Glazed Ham", "dinner")
	mash := addRecipe(t, store, hhID, "Mashed Potatoes", "side")
	fri := testWeek.AddDate(0, 0, (5-int(testWeek.Weekday())+7)%7).Format("2006-01-02")

	gen := &cannedGenerator{plan: GeneratedPlan{
		Meals: []GeneratedMeal{dish("friday", "dessert", "Pecan Pie", "pecans")},
		Sides: []GeneratedMeal{
			dish("friday", "dinner", "Cranberry Sauce", "cranberries"),
			dish("friday", "dinner", "Green Beans", "green beans"),
			dish("friday", "dinner", "One Too Many", "corn"),
			dish("monday", "dinner", "Nobody Asked", "corn"),
		},
	}}
	req := &db.PlanRequest{
		Slots: []db.PlanSlot{{Date: fri, Slot: "dinner", Sides: 3}, {Date: fri, Slot: "dessert"}},
		Asks: []db.MealAsk{
			{RecipeID: ham.ID, Title: ham.Title, Slots: []string{"dinner"}, Days: []string{"friday"}},
			{RecipeID: mash.ID, Title: mash.Title, Slots: []string{"dinner"}, Days: []string{"friday"}, Side: true},
			{Title: "cranberry sauce", Side: true},
		},
	}
	planID, err := GenerateForWeek(ctx, store, gen, hhID, testWeek, testWeek, nil, nil, nil, nil, nil, req)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, want := range []string{"Return exactly 1 meals", "friday: dessert", "friday dinner: exactly 2, which must include: cranberry sauce", "Mashed Potatoes, already decided"} {
		if !strings.Contains(gen.lastPrompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}

	meals, _ := store.ListMealsByPlan(ctx, planID)
	if len(meals) != 2 {
		t.Fatalf("plan has %d meals, want the ham and the pie (sides are not meals)", len(meals))
	}
	main := mealAt(t, store, planID, fri, "dinner")
	if main == nil || main.Title != ham.Title {
		t.Fatalf("friday dinner = %+v, want the ham", main)
	}
	got := strings.Join(sideTitles(t, store, main.ID), ", ")
	if got != "Cranberry Sauce, Green Beans, Mashed Potatoes" {
		t.Errorf("sides = %s", got)
	}
	// Everything on the table is on the shopping list.
	ings, _ := store.ListIngredientsByPlan(ctx, planID)
	names := map[string]bool{}
	for _, ing := range ings {
		names[ing.Name] = true
	}
	for _, want := range []string{"cranberries", "green beans", "pecans"} {
		if !names[want] {
			t.Errorf("%s is not being bought", want)
		}
	}
}

// Nobody asked for desserts or sides, so nothing mentions them: the prompt is
// the plain one and a week without them reviews as complete.
func TestDessertsAndSidesAreOffByDefault(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	gen := &fakeGenerator{titlePrefix: "First"}
	planID, err := generateTestWeek(ctx, store, gen, hhID, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := FullTargets([]string{"monday"}).Count(); n != 3 {
		t.Errorf("a full day targets %d meals, want 3", n)
	}
	if sides, _ := store.ListSidesByPlan(ctx, planID); len(sides) != 0 {
		t.Errorf("plan has %d sides nobody asked for", len(sides))
	}
	meals, _ := store.ListMealsByPlan(ctx, planID)
	days, _ := store.ListPlanDays(ctx, planID)
	p, _ := store.GetPlanByID(ctx, planID)
	for _, is := range ReviewPlan(p, meals, days, "") {
		if is.Slot == db.SlotDessert {
			t.Errorf("review wants a dessert: %s", is)
		}
	}
}

// Without a model, desserts and sides come from recipes tagged as such, those
// never become a dinner, and what can't be found is reported.
func TestFillDessertsAndSides(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	addRecipe(t, store, hhID, "Roast", "dinner")
	addRecipe(t, store, hhID, "Brownies", "dessert")
	addRecipe(t, store, hhID, "Slaw", "side dish")
	mon, tue := testWeek.AddDate(0, 0, 1).Format("2006-01-02"), testWeek.AddDate(0, 0, 2).Format("2006-01-02")

	res, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, &db.PlanRequest{Slots: []db.PlanSlot{
		{Date: mon, Slot: "dinner", Sides: 2}, {Date: mon, Slot: "dessert"}, {Date: tue, Slot: "dinner"},
	}}, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatal(err)
	}
	if m := mealAt(t, store, res.PlanID, mon, "dessert"); m == nil || m.Title != "Brownies" {
		t.Errorf("monday dessert = %+v", m)
	}
	main := mealAt(t, store, res.PlanID, mon, "dinner")
	if main == nil || main.Title != "Roast" {
		t.Fatalf("monday dinner = %+v", main)
	}
	if got := sideTitles(t, store, main.ID); len(got) != 1 || got[0] != "Slaw" || res.SidesShort != 1 {
		t.Errorf("sides = %v, short %d; want Slaw and 1 short", got, res.SidesShort)
	}
	if m := mealAt(t, store, res.PlanID, tue, "dinner"); m != nil {
		t.Errorf("tuesday dinner = %q, want it left empty", m.Title)
	}
}

// A side follows its meal: through a headcount change, a move, a skip, a swap
// and a regenerate that keeps the meal - and goes when the meal goes.
func TestSidesFollowTheirMeal(t *testing.T) {
	ctx := context.Background()
	store, hhID := newGenerateTestStore(t)
	roast := addRecipe(t, store, hhID, "Roast", "dinner")
	ham := addRecipe(t, store, hhID, "Ham", "dinner")
	slaw := addRecipe(t, store, hhID, "Slaw", "side")
	rolls := addRecipe(t, store, hhID, "Rolls", "side")
	p, _, err := CreateManual(ctx, store, hhID, testWeek)
	if err != nil {
		t.Fatal(err)
	}
	mon, wed := testWeek.AddDate(0, 0, 1).Format("2006-01-02"), testWeek.AddDate(0, 0, 3).Format("2006-01-02")
	main, err := MaterializeRecipe(ctx, store, MaterializeParams{PlanID: p.ID, HouseholdID: hhID, CatalogRecipeID: roast.ID, Date: mon, Slot: "dinner", Portions: 2})
	if err != nil {
		t.Fatal(err)
	}
	side, err := AddSide(ctx, store, SideParams{MealID: main.MealID, HouseholdID: hhID, CatalogRecipeID: slaw.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddSide(ctx, store, SideParams{MealID: side.MealID, HouseholdID: hhID, CatalogRecipeID: rolls.ID}); err != ErrSideOfSide {
		t.Errorf("side of a side: err = %v", err)
	}

	before, _ := store.ListIngredientsByMeal(ctx, side.MealID)
	if _, err := store.ScaleMealsForDay(ctx, p.ID, mon, 8); err != nil {
		t.Fatal(err)
	}
	after, _ := store.ListIngredientsByMeal(ctx, side.MealID)
	if after[0].Quantity != before[0].Quantity*4 {
		t.Errorf("side quantity %v -> %v for 2 -> 8 people", before[0].Quantity, after[0].Quantity)
	}

	if _, err := MoveMeal(ctx, store, MoveParams{MealID: main.MealID, Date: wed, Slot: "lunch"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := store.GetMealByID(ctx, side.MealID); m.Day != wed || m.Slot != "lunch" {
		t.Errorf("side is on %s %s after its meal moved", m.Day, m.Slot)
	}
	if _, err := MoveMeal(ctx, store, MoveParams{MealID: side.MealID, Date: mon, Slot: "dinner"}); err != ErrMoveSide {
		t.Errorf("moving a side: err = %v", err)
	}

	if err := store.SetMealStatus(ctx, main.MealID, db.DaySkipped); err != nil {
		t.Fatal(err)
	}
	if ings, _ := store.ListIngredientsByPlan(ctx, p.ID); len(ings) != 0 {
		t.Errorf("a skipped meal still buys %d ingredients", len(ings))
	}
	_ = store.SetMealStatus(ctx, main.MealID, db.DayCooking)

	swapped, err := SwapMeal(ctx, store, SwapParams{MealID: main.MealID, HouseholdID: hhID, CatalogRecipeID: ham.ID, Portions: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := sideTitles(t, store, swapped.MealID); len(got) != 1 || got[0] != "Slaw" {
		t.Errorf("sides after swapping the main = %v", got)
	}
	if _, err := SwapMeal(ctx, store, SwapParams{MealID: side.MealID, HouseholdID: hhID, CatalogRecipeID: rolls.ID}); err != nil {
		t.Fatal(err)
	}
	if got := sideTitles(t, store, swapped.MealID); len(got) != 1 || got[0] != "Rolls" {
		t.Errorf("sides after swapping the side = %v", got)
	}

	res, err := FillFromRecipes(ctx, store, hhID, testWeek, testWeek, &db.PlanRequest{Slots: []db.PlanSlot{{Date: mon, Slot: "dinner"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	kept := mealAt(t, store, res.PlanID, wed, "lunch")
	if kept == nil {
		t.Fatal("wednesday lunch was not kept")
	}
	if got := sideTitles(t, store, kept.ID); len(got) != 1 || got[0] != "Rolls" {
		t.Errorf("sides of a kept meal = %v", got)
	}

	if err := store.DeleteMeal(ctx, kept.ID); err != nil {
		t.Fatal(err)
	}
	if sides, _ := store.ListSidesByPlan(ctx, res.PlanID); len(sides) != 0 {
		t.Errorf("%d sides left with no meal", len(sides))
	}
}

// A recipe picked for a named day beats one picked for every day, there only.
func TestPinAsksNamedDayBeatsEveryDay(t *testing.T) {
	asks := []db.MealAsk{
		{RecipeID: 1, Title: "Eggs", Slots: []string{"breakfast"}, EveryDay: true},
		{RecipeID: 2, Title: "Pancakes", Slots: []string{"breakfast"}, Days: []string{"sunday"}},
	}
	pins, rest := PinAsks(testWeek, FullTargets([]string{"saturday", "sunday"}), asks)
	got := map[string]string{}
	for _, p := range pins {
		got[weekdayName(p.Date)] = p.Title
	}
	if got["sunday"] != "Pancakes" || got["saturday"] != "Eggs" || rest.Count() != 4 {
		t.Errorf("pins = %v, %d left", got, rest.Count())
	}
	if line := AskPlacement(db.MealAsk{Slots: []string{"dinner"}, Days: []string{"friday"}}); line != " - serve it for dinner on friday" {
		t.Errorf("placement = %q", line)
	}
}
