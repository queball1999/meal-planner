package plan

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"strings"
	"time"

	"goeat/db"
)

// MaxSides is the most side dishes one meal can have. Generous for a holiday
// table; the cap is there so a runaway form or model cannot flood a plan.
const MaxSides = 8

// maxListedSides caps how many saved side dishes go into the prompt.
const maxListedSides = 40

// sideTag and dessertTag mark a recipe as that kind of dish, so it is never
// picked as somebody's dinner (mealRecipes). Generated ones are given theirs.
const (
	sideTag    = "side"
	dessertTag = db.SlotDessert
)

var (
	// ErrSideOfSide is returned when a side dish is asked to have sides.
	ErrSideOfSide = errors.New("a side dish cannot have sides of its own")
	// ErrTooManySides is returned when a meal already has MaxSides.
	ErrTooManySides = fmt.Errorf("a meal can have at most %d side dishes", MaxSides)
)

// sideKey is the meal a side goes with: a lowercase weekday and a slot.
type sideKey struct{ day, slot string }

// sidePlan is the side dishes a generation owes its meals. Empty unless the
// household asked for some.
type sidePlan struct {
	// open is how many are left to choose, per meal.
	open map[sideKey]int
	// named are the ones asked for by name only: a model has to write them.
	named map[sideKey][]db.MealAsk
	// saved are the ones asked for that are saved recipes: placed by code.
	saved map[sideKey][]db.MealAsk
	// unplaced are asks for a side of a meal this plan does not cover.
	unplaced []string
}

// planSides works out the side dishes wanted: the number set per meal on the
// dialog's first step (db.PlanSlot.Sides), with the sides asked for by name
// (db.MealAsk.Side) counted towards it, or added when it was set to fewer.
// targets is every slot being planned, pinned ones included.
func planSides(weekStart time.Time, targets Targets, slots []db.PlanSlot, asks []db.MealAsk) sidePlan {
	sp := sidePlan{open: map[sideKey]int{}, named: map[sideKey][]db.MealAsk{}, saved: map[sideKey][]db.MealAsk{}}
	for _, s := range slots {
		if s.Sides <= 0 {
			continue
		}
		k := sideKey{weekdayName(s.Date), s.Slot}
		if targets.Has(k.day, k.slot) {
			sp.open[k] = min(s.Sides, MaxSides)
		}
	}

	for _, a := range asks {
		if !a.Side {
			continue
		}
		keys := sideAskMeals(weekStart, targets, a, sp.open)
		if len(keys) == 0 {
			sp.unplaced = append(sp.unplaced, a.Title)
			continue
		}
		for _, k := range keys {
			if len(sp.named[k])+len(sp.saved[k]) >= MaxSides {
				continue
			}
			if a.RecipeID != 0 {
				sp.saved[k] = append(sp.saved[k], a)
			} else {
				sp.named[k] = append(sp.named[k], a)
			}
			if sp.open[k] > 0 {
				sp.open[k]--
			}
		}
	}
	return sp
}

// sideAskMeals is which planned meals an asked-for side goes with. With days
// (or every day) that is each of them; without, it is served once: at the
// first meal still short of sides, else the first that fits.
func sideAskMeals(weekStart time.Time, targets Targets, a db.MealAsk, open map[sideKey]int) []sideKey {
	slots := a.Slots
	if len(slots) == 0 {
		slots = []string{"dinner"}
	}
	var fits []sideKey
	for _, day := range targets.Days(weekStart) {
		if !a.EveryDay && len(a.Days) > 0 && !askOnDay(a, day) {
			continue
		}
		for _, sl := range slots {
			if targets.Has(day, sl) {
				fits = append(fits, sideKey{day, sl})
			}
		}
	}
	if a.EveryDay || len(a.Days) > 0 || len(fits) == 0 {
		return fits
	}
	for _, k := range fits {
		if open[k] > 0 {
			return []sideKey{k}
		}
	}
	return fits[:1]
}

// askOnDay reports whether an ask names day (a lowercase weekday).
func askOnDay(a db.MealAsk, day string) bool {
	for _, d := range a.Days {
		if strings.EqualFold(strings.TrimSpace(d), day) {
			return true
		}
	}
	return false
}

// forModel is how many sides of one meal the model has to come up with.
func (sp sidePlan) forModel(k sideKey) int { return sp.open[k] + len(sp.named[k]) }

// modelCount is forModel over the whole plan.
func (sp sidePlan) modelCount() int {
	n := 0
	for _, c := range sp.open {
		n += c
	}
	for _, a := range sp.named {
		n += len(a)
	}
	return n
}

// keys lists the meals with any side wanted, in week order.
func (sp sidePlan) keys(weekStart time.Time) []sideKey {
	var out []sideKey
	for i := 0; i < 7; i++ {
		day := strings.ToLower(weekStart.AddDate(0, 0, i).Weekday().String())
		for _, sl := range db.MealSlots {
			k := sideKey{day, sl}
			if sp.forModel(k)+len(sp.saved[k]) > 0 {
				out = append(out, k)
			}
		}
	}
	return out
}

// writeSidesPrompt adds the side-dish section to the generation prompt, or
// nothing when the model has none to write. recipes are the household's saved
// side dishes, offered for the ones left open.
func writeSidesPrompt(b *strings.Builder, weekStart time.Time, sp sidePlan, recipes []*db.CatalogRecipe) {
	if sp.modelCount() == 0 {
		return
	}
	b.WriteString("\nSide dishes: the meals listed here are served with side dishes. Return them in a second top-level array, \"sides\", next to \"meals\". " +
		"Each entry has the same fields as a meal (day, slot, title, effort, servings, ingredients, steps, prep_minutes, cook_minutes, tags) with the day and slot of the meal it is served with, and follows the same ingredient rules. " +
		"Sides are NOT meals: do not count them in the number of meals, and do not put them in \"meals\". " +
		"Choose sides that go with that main dish, do not repeat one within a meal, and give no other meal a side:\n")
	for _, k := range sp.keys(weekStart) {
		n := sp.forModel(k)
		if n == 0 {
			continue
		}
		fmt.Fprintf(b, "- %s %s: exactly %d", k.day, k.slot, n)
		for i, a := range sp.named[k] {
			if i == 0 {
				b.WriteString(", which must include: ")
			} else {
				b.WriteString("; ")
			}
			b.WriteString(a.Title + AskNote(a))
		}
		if len(sp.saved[k]) > 0 {
			var have []string
			for _, a := range sp.saved[k] {
				have = append(have, a.Title)
			}
			fmt.Fprintf(b, " (besides %s, already decided - do not return those)", strings.Join(have, ", "))
		}
		b.WriteString("\n")
	}
	if len(recipes) == 0 {
		return
	}
	b.WriteString("The household's saved side dishes - use one where it fits by giving that side only its day, slot, recipe_id and title:\n")
	for i, rc := range recipes {
		if i >= maxListedSides {
			break
		}
		fmt.Fprintf(b, "- [%d] %s\n", rc.ID, rc.Title)
	}
}

// acceptSides keeps the sides a model returned that were asked for and can be
// used, up to the number wanted per meal. One that breaks an allergy or diet
// rule, or is missing what a dish needs, is dropped rather than failing the
// plan: the meal it was for still stands without it.
func acceptSides(sides []GeneratedMeal, sp sidePlan, profile *PreferenceProfile, servings int) []GeneratedMeal {
	var out []GeneratedMeal
	taken := map[sideKey]int{}
	for _, gm := range sides {
		gm.Day = strings.ToLower(strings.TrimSpace(gm.Day))
		gm.Slot = strings.ToLower(strings.TrimSpace(gm.Slot))
		gm.Title = strings.TrimSpace(gm.Title)
		gm.Effort = strings.ToLower(gm.Effort)
		k := sideKey{gm.Day, gm.Slot}
		var why string
		switch {
		case taken[k] >= sp.forModel(k):
			why = "not asked for"
		case gm.Title == "" || len(gm.Ingredients) == 0:
			why = "no title or ingredients"
		default:
			if err := validateSingleMeal(gm, profile); err != nil {
				why = err.Error()
			}
		}
		if why != "" {
			log.Printf("plan: drop side %q for %s %s: %s", gm.Title, gm.Day, gm.Slot, why)
			continue
		}
		if gm.Servings < 1 {
			gm.Servings = servings
		}
		if gm.CookedPortions < gm.Servings {
			gm.CookedPortions = gm.Servings
		}
		if !validEfforts[gm.Effort] {
			gm.Effort = "standard"
		}
		taken[k]++
		out = append(out, gm)
	}
	return out
}

// withTag returns gm with tag among its tags.
func withTag(gm GeneratedMeal, tag string) GeneratedMeal {
	for _, t := range gm.Tags {
		if strings.EqualFold(strings.TrimSpace(t), tag) {
			return gm
		}
	}
	gm.Tags = append(append([]string(nil), gm.Tags...), tag)
	return gm
}

// mainsBySlot is the plan's meals keyed by weekday and slot.
func mainsBySlot(ctx context.Context, store db.Store, planID int64) (map[sideKey]*db.Meal, error) {
	meals, err := store.ListMealsByPlan(ctx, planID)
	if err != nil {
		return nil, fmt.Errorf("list meals: %w", err)
	}
	out := make(map[sideKey]*db.Meal, len(meals))
	for _, m := range meals {
		out[sideKey{weekdayName(m.Day), m.Slot}] = m
	}
	return out, nil
}

// placeSavedSides puts every side asked for as a saved recipe beside its
// meal. With a pool (nil: a model already wrote them) it also fills the ones
// left open from it, each recipe used once, and returns how many it was short.
func placeSavedSides(ctx context.Context, store db.Store, householdID, planID int64, weekStart time.Time, sp sidePlan, pool []*db.CatalogRecipe) (short int) {
	keys := sp.keys(weekStart)
	if len(keys) == 0 {
		return 0
	}
	mains, err := mainsBySlot(ctx, store, planID)
	if err != nil {
		log.Printf("plan: place sides: %v", err)
		return 0
	}
	add := func(main *db.Meal, recipeID int64) bool {
		if _, err := AddSide(ctx, store, SideParams{MealID: main.ID, HouseholdID: householdID, CatalogRecipeID: recipeID}); err != nil {
			log.Printf("plan: side recipe %d with meal %d: %v", recipeID, main.ID, err)
			return false
		}
		return true
	}
	used := map[int64]bool{}
	for _, k := range keys {
		for _, a := range sp.saved[k] {
			used[a.RecipeID] = true
		}
	}
	for _, k := range keys {
		main := mains[k]
		if main == nil {
			continue // the slot itself was left empty
		}
		for _, a := range sp.saved[k] {
			add(main, a.RecipeID)
		}
		if pool == nil {
			continue
		}
		want := sp.open[k]
		for _, rc := range pool {
			if want == 0 {
				break
			}
			if used[rc.ID] {
				continue
			}
			used[rc.ID] = true
			if add(main, rc.ID) {
				want--
			}
		}
		short += want
	}
	return short
}

// RecipeSuits reports whether a saved recipe is tagged for a slot, or as a
// side dish for "side".
func RecipeSuits(rc *db.CatalogRecipe, slot string) bool { return recipeSlotTags(rc)[slot] }

// mealRecipes is the saved recipes that can be a meal: not those tagged only
// as a side dish, nor - unless the plan has desserts - only as a dessert.
func mealRecipes(all []*db.CatalogRecipe, desserts bool) []*db.CatalogRecipe {
	var out []*db.CatalogRecipe
	for _, rc := range all {
		tags := recipeSlotTags(rc)
		tagged := len(tags) > 0
		delete(tags, sideTag)
		if !desserts {
			delete(tags, dessertTag)
		}
		if len(tags) > 0 || !tagged {
			out = append(out, rc)
		}
	}
	return out
}

// sideRecipes is the saved recipes tagged as side dishes, shuffled so the same
// ones do not lead every week. Never nil.
func sideRecipes(all []*db.CatalogRecipe, rnd *rand.Rand) []*db.CatalogRecipe {
	out := []*db.CatalogRecipe{}
	for _, rc := range all {
		if recipeSlotTags(rc)[sideTag] {
			out = append(out, rc)
		}
	}
	shuffle := rand.Shuffle
	if rnd != nil {
		shuffle = rnd.Shuffle
	}
	shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

// SideParams says which saved recipe is served beside which meal.
type SideParams struct {
	MealID          int64
	HouseholdID     int64
	CatalogRecipeID int64
}

// sideMain loads and checks the meal a side is being added to.
func sideMain(ctx context.Context, store db.Store, mealID int64) (*db.Meal, error) {
	main, err := store.GetMealByID(ctx, mealID)
	if err != nil {
		return nil, fmt.Errorf("get meal: %w", err)
	}
	if main == nil {
		return nil, fmt.Errorf("meal %d not found", mealID)
	}
	if main.SideOfMealID != nil {
		return nil, ErrSideOfSide
	}
	sides, err := store.ListSidesByMeal(ctx, mealID)
	if err != nil {
		return nil, fmt.Errorf("list sides: %w", err)
	}
	if len(sides) >= MaxSides {
		return nil, ErrTooManySides
	}
	return main, nil
}

// AddSide serves a saved recipe beside a meal, scaled to feed as many as the
// meal does. It is a meal of its own in every way that matters to shopping and
// headcount (MaterializeRecipe); it just does not take up a slot.
func AddSide(ctx context.Context, store db.Store, p SideParams) (*MaterializeResult, error) {
	main, err := sideMain(ctx, store, p.MealID)
	if err != nil {
		return nil, err
	}
	return MaterializeRecipe(ctx, store, MaterializeParams{
		PlanID: main.PlanID, HouseholdID: p.HouseholdID, CatalogRecipeID: p.CatalogRecipeID,
		Date: main.Day, Slot: main.Slot, Portions: float64(main.Servings), SideOf: main.ID,
	})
}

// WriteSide is AddSide for a dish that is not a saved recipe yet: it is filed
// in the household's recipes first, as WriteMeal does.
func WriteSide(ctx context.Context, store db.Store, householdID, mealID int64, gm GeneratedMeal) (*WriteMealResult, error) {
	main, err := sideMain(ctx, store, mealID)
	if err != nil {
		return nil, err
	}
	gm, err = checkWrittenMeal(ctx, store, householdID, gm, float64(main.Servings))
	if err != nil {
		return nil, err
	}
	recipeID, created, err := ensureGeneratedRecipe(ctx, store, householdID, withTag(gm, sideTag))
	if err != nil {
		return nil, fmt.Errorf("save recipe: %w", err)
	}
	res, err := AddSide(ctx, store, SideParams{MealID: mealID, HouseholdID: householdID, CatalogRecipeID: recipeID})
	if err != nil {
		return nil, err
	}
	return &WriteMealResult{MaterializeResult: res, RecipeID: recipeID, Reused: !created}, nil
}

// swapSide is SwapMeal for a side dish: the new one is served with the same
// meal, for as many. Nothing eats a side's leftovers, so there is nothing else
// to settle.
func swapSide(ctx context.Context, store db.Store, old *db.Meal, p SwapParams) (*SwapResult, error) {
	res, err := MaterializeRecipe(ctx, store, MaterializeParams{
		PlanID: old.PlanID, HouseholdID: p.HouseholdID, CatalogRecipeID: p.CatalogRecipeID,
		Date: old.Day, Slot: old.Slot, Portions: float64(old.Servings), SideOf: *old.SideOfMealID,
	})
	if err != nil {
		return nil, err
	}
	if err := store.DeleteMeal(ctx, old.ID); err != nil {
		return nil, fmt.Errorf("remove old side: %w", err)
	}
	return &SwapResult{MaterializeResult: res, OldTitle: old.Title}, nil
}
