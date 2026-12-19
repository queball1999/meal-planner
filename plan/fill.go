package plan

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"strings"
	"time"

	"goeat/db"
)

// FillResult is what FillFromRecipes did.
type FillResult struct {
	PlanID int64
	Filled int // slots given a saved recipe
	Empty  int // ticked slots left empty: not enough saved recipes
	Kept   int // meals carried over from the plan this one replaces
	// Leftovers is how many of Filled eat an earlier meal's spare portions.
	Leftovers int
	// Unmatched are named meals ("Eggs") no saved recipe's title matched, so
	// nothing could be planned for them without a model.
	Unmatched []string
	// SidesShort is how many side dishes were wanted but could not be found
	// among the saved recipes tagged as sides.
	SidesShort int
}

// ErrNoRecipes is returned when the household has no saved recipe the plan
// could use, so there is nothing to fill a slot with.
var ErrNoRecipes = errors.New("no saved recipes to plan with")

// FillFromRecipes is plan generation without an LLM: the generate dialog's
// ticked slots (req.Slots; every slot from fromDate on when empty) are filled
// from the household's saved recipes. Recipes picked in the dialog go in
// first, then the rest come from every saved recipe that fits the household
// (usableRecipes: allergies, diet, nothing disliked), each used at most once
// a week. A recipe tagged for a slot ("breakfast", "lunch", "dinner") is
// preferred for that slot; a dessert only takes recipes tagged as one, and
// side dishes come from those tagged "side". Typed asks need a model and are ignored here.
//
// Like a generated plan, this replaces the week's plan (the old one is
// canceled and kept in history) and carries over every meal in a slot that
// wasn't ticked. Slots left over when the recipes run out stay empty, to be
// filled by hand.
func FillFromRecipes(ctx context.Context, store db.Store, householdID int64, weekStart, fromDate time.Time, req *db.PlanRequest, rnd *rand.Rand) (*FillResult, error) {
	hh, err := store.GetHousehold(ctx, householdID)
	if err != nil || hh == nil {
		return nil, fmt.Errorf("household not configured: %v", err)
	}
	profile, err := Resolve(ctx, store, householdID)
	if err != nil {
		return nil, fmt.Errorf("resolve preferences: %w", err)
	}
	if rnd == nil {
		rnd = rand.New(rand.NewSource(time.Now().UnixNano()))
	}

	targets := FullTargets(daysFrom(weekStart, fromDate))
	if req != nil && len(req.Slots) > 0 {
		targets = TargetsFromSlots(weekStart, req.Slots)
	}
	if targets.Count() == 0 {
		return nil, errors.New("no meals in that week were picked to plan")
	}

	kept, _, keptTitles := keptMeals(ctx, store, householdID, weekStart, targets)
	if req == nil || len(req.Slots) == 0 {
		// The old remaining-days behaviour: nothing is carried over.
		kept, keptTitles = nil, nil
	}

	// A named meal with no recipe behind it ("Eggs") is matched to a saved
	// recipe by title - there is no model here to write one.
	var asks []db.MealAsk
	var unmatched []string
	if req != nil {
		all, _ := store.ListCatalogRecipes(ctx, householdID)
		all = db.ExcludeLeftoverRecipes(all)
		for _, a := range req.Asks {
			if a.RecipeID == 0 {
				if rc := matchRecipeTitle(all, a.Title); rc != nil {
					a.RecipeID, a.Title = rc.ID, rc.Title
				} else {
					unmatched = append(unmatched, a.Title)
					continue
				}
			}
			asks = append(asks, a)
		}
	}
	sides := planSides(weekStart, targets, reqSlots(req), asks)
	unmatched = append(unmatched, sides.unplaced...)
	var pins []Pin
	pins, targets = PinAsks(weekStart, targets, asks)

	// Picked recipes, each with the slots its ask named (none: any).
	picked := map[int64]bool{}
	var first []*db.CatalogRecipe
	firstSlots := map[int64][]string{}
	firstDays := map[int64]db.MealAsk{}
	if req != nil {
		for _, p := range pins {
			picked[p.RecipeID] = true
		}
		var ids []int64
		for _, a := range asks {
			if a.Side {
				picked[a.RecipeID] = true
				continue
			}
			if a.RecipeID != 0 && !AskPinned(a) {
				ids = append(ids, a.RecipeID)
				firstSlots[a.RecipeID] = a.Slots
				firstDays[a.RecipeID] = a
			}
		}
		for _, rc := range req.Recipes {
			ids = append(ids, rc.ID)
		}
		for _, id := range ids {
			cr, err := store.GetCatalogRecipe(ctx, id)
			if err != nil || cr == nil || cr.HouseholdID != householdID || picked[cr.ID] {
				continue
			}
			picked[cr.ID] = true
			first = append(first, cr)
		}
	}
	pool, err := usableRecipes(ctx, store, householdID, profile, picked)
	if err != nil {
		return nil, fmt.Errorf("list saved recipes: %w", err)
	}
	sidePool := sideRecipes(pool, rnd)
	pool = mealRecipes(pool, targets.HasDessert())
	rnd.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	fresh := pool[:0]
	for _, rc := range pool {
		if !keptTitles[strings.ToLower(strings.TrimSpace(rc.Title))] {
			fresh = append(fresh, rc)
		}
	}
	if len(first) == 0 && len(fresh) == 0 && len(pins) == 0 {
		return nil, ErrNoRecipes
	}

	// Slots in week order, so "first come" means earliest in the week.
	type slotRef struct{ date, slot string }
	var open []slotRef
	for i := 0; i < 7; i++ {
		d := weekStart.AddDate(0, 0, i)
		day := strings.ToLower(d.Weekday().String())
		for _, sl := range db.MealSlots {
			if targets.Has(day, sl) {
				open = append(open, slotRef{d.Format("2006-01-02"), sl})
			}
		}
	}
	assign := map[slotRef]*db.CatalogRecipe{}
	// place puts rc in its best free slot scoring at least min: 3 a slot it
	// is tagged for, 2 a lunch/dinner for an untagged recipe, 1 a breakfast
	// for one (dinner recipes rarely make a breakfast), 0 a slot it is
	// tagged against, or a dessert it isn't tagged as. Earliest slot wins a tie.
	place := func(rc *db.CatalogRecipe, min int) bool {
		tags := recipeSlotTags(rc)
		if want := firstSlots[rc.ID]; len(want) > 0 {
			// The household said where it goes: that beats any tag.
			tags = map[string]bool{}
			for _, sl := range want {
				tags[strings.ToLower(sl)] = true
			}
		}
		best, bestScore := -1, -1
		for i, s := range open {
			if assign[s] != nil {
				continue
			}
			if a := firstDays[rc.ID]; len(a.Days) > 0 && !askOnDay(a, weekdayName(s.date)) {
				continue
			}
			score := 0
			switch {
			case tags[s.slot]:
				score = 3
			case len(tags) > 0 || s.slot == db.SlotDessert:
				score = 0
			case s.slot == "breakfast":
				score = 1
			default:
				score = 2
			}
			if score > bestScore {
				best, bestScore = i, score
			}
		}
		if best < 0 || bestScore < min {
			return false
		}
		assign[open[best]] = rc
		return true
	}
	// What was picked always goes in. Then slot-tagged recipes take their
	// own slots, before untagged ones fill what's left.
	for _, rc := range first {
		place(rc, 0)
	}
	for _, rc := range fresh {
		if recipeHasSlotTag(rc) {
			place(rc, 3)
		}
	}
	for _, rc := range fresh {
		if !recipeHasSlotTag(rc) {
			place(rc, 1)
		}
	}

	week := weekStart.Format("2006-01-02")
	p, err := store.CreatePlan(ctx, db.CreatePlanParams{
		HouseholdID: householdID,
		WeekStart:   week,
		WeekEnd:     weekStart.AddDate(0, 0, 6).Format("2006-01-02"),
		BudgetCents: hh.WeeklyBudgetCents,
	})
	if err != nil {
		return nil, fmt.Errorf("create plan: %w", err)
	}
	if req != nil {
		if err := store.SetPlanRequest(ctx, p.ID, *req); err != nil {
			log.Printf("plan: fill: save request for plan %d: %v", p.ID, err)
		}
	}
	if err := store.CancelOtherPlansForWeek(ctx, householdID, week, p.ID); err != nil {
		log.Printf("plan: fill: cancel superseded plans: %v", err)
	}
	seedPlanDays(ctx, store, p.ID, weekStart, hh.HouseholdSize, profile.Members)

	res := &FillResult{PlanID: p.ID, Kept: len(kept), Unmatched: unmatched}
	portions := float64(profile.TotalPortions(hh.HouseholdSize))
	placed := materializePins(ctx, store, householdID, p.ID, pins, portions)
	res.Filled += placed
	res.Empty += len(pins) - placed
	// Walk the open slots in week order. With leftovers welcome, a lunch or
	// dinner recipe keeps its whole batch (KeepYield) and what it makes
	// beyond the day's people is offered to the next ticked lunch or dinner
	// within leftoverMaxDayGap - eaten as leftovers instead of cooking
	// another recipe. A recipe that loses its slot that way goes to the next
	// slot with none; a picked recipe never gives its slot up.
	type surplus struct {
		mealID int64
		day    time.Time
		slot   string
		spare  int
		fedOn  string // the last date it fed a leftover meal: one a day
	}
	var batches []surplus
	var spareRecipes []*db.CatalogRecipe
	isFirst := map[int64]bool{}
	for _, rc := range first {
		isFirst[rc.ID] = true
	}
	tolerance := profile.LeftoverTolerance
	for _, s := range open {
		dayPortions := portions
		if day, _ := store.GetPlanDay(ctx, p.ID, s.date); day != nil && day.Portions > 0 {
			dayPortions = day.Portions
		}
		rc := assign[s]
		date, _ := time.Parse("2006-01-02", s.date)

		if tolerance && s.slot != "breakfast" && (rc == nil || !isFirst[rc.ID]) {
			need := max(1, int(math.Round(dayPortions)))
			used := false
			for i := range batches {
				if batches[i].spare < need || batches[i].fedOn == s.date || !sameCourse(batches[i].slot, s.slot) ||
					date.Sub(batches[i].day) > leftoverMaxDayGap*24*time.Hour {
					continue
				}
				if _, err := AddLeftoverMeal(ctx, store, LeftoverParams{
					PlanID: p.ID, SourceMealID: batches[i].mealID, Date: s.date, Slot: s.slot, Portions: dayPortions,
				}); err != nil {
					log.Printf("plan: fill %s %s with leftovers of meal %d: %v", s.date, s.slot, batches[i].mealID, err)
					break
				}
				batches[i].spare -= need
				batches[i].fedOn = s.date
				used = true
				break
			}
			if used {
				if rc != nil {
					spareRecipes = append(spareRecipes, rc)
				}
				res.Filled++
				res.Leftovers++
				continue
			}
		}

		for i := range spareRecipes {
			if rc != nil {
				break
			}
			// A dessert slot only takes a dessert, and the other way round.
			if recipeSlotTags(spareRecipes[i])[dessertTag] == (s.slot == db.SlotDessert) {
				rc = spareRecipes[i]
				spareRecipes = append(spareRecipes[:i], spareRecipes[i+1:]...)
				break
			}
		}
		if rc == nil {
			res.Empty++
			continue
		}
		mr, err := MaterializeRecipe(ctx, store, MaterializeParams{
			PlanID: p.ID, HouseholdID: householdID, CatalogRecipeID: rc.ID,
			Date: s.date, Slot: s.slot, Portions: dayPortions,
			KeepYield: tolerance && s.slot != "breakfast",
		})
		if err != nil {
			log.Printf("plan: fill %s %s with recipe %d: %v", s.date, s.slot, rc.ID, err)
			res.Empty++
			continue
		}
		res.Filled++
		if mr.Cooked > mr.Servings {
			batches = append(batches, surplus{mealID: mr.MealID, day: date, slot: s.slot, spare: mr.Cooked - mr.Servings})
		}
	}
	res.SidesShort = placeSavedSides(ctx, store, householdID, p.ID, weekStart, sides, sidePool)
	copyMeals(ctx, store, p.ID, kept)
	if _, err := ReconcileLeftovers(ctx, store, p.ID); err != nil {
		log.Printf("plan: fill: %v", err)
	}

	if err := store.UpdatePlanStatus(ctx, p.ID, "ready"); err != nil {
		return res, fmt.Errorf("update plan status: %w", err)
	}
	return res, nil
}

// reqSlots is a request's ticked slots; nil without a request.
func reqSlots(req *db.PlanRequest) []db.PlanSlot {
	if req == nil {
		return nil
	}
	return req.Slots
}

// slotTags maps a recipe tag onto the slot it suggests, or onto sideTag for a
// side dish, which fits none.
var slotTags = map[string]string{
	"breakfast": "breakfast", "brunch": "breakfast",
	"lunch":  "lunch",
	"dinner": "dinner", "supper": "dinner", "main": "dinner", "main course": "dinner", "entree": "dinner",
	"dessert": dessertTag, "desserts": dessertTag,
	sideTag: sideTag, "sides": sideTag, "side dish": sideTag, "side dishes": sideTag, "side-dish": sideTag,
}

func recipeSlotTags(rc *db.CatalogRecipe) map[string]bool {
	out := map[string]bool{}
	for _, t := range rc.Tags {
		if sl, ok := slotTags[strings.ToLower(strings.TrimSpace(t))]; ok {
			out[sl] = true
		}
	}
	return out
}

// recipeHasSlotTag reports whether rc names any slot at all - one that does
// is kept out of the others (pancakes don't become dinner).
func recipeHasSlotTag(rc *db.CatalogRecipe) bool { return len(recipeSlotTags(rc)) > 0 }

// matchRecipeTitle finds the saved recipe a typed meal name means: the same
// title (any case), else the shortest title containing it as whole words
// ("eggs" -> "Scrambled Eggs" rather than "Eggs Benedict with Smoked
// Salmon"). nil when nothing matches.
func matchRecipeTitle(all []*db.CatalogRecipe, name string) *db.CatalogRecipe {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return nil
	}
	var best *db.CatalogRecipe
	for _, rc := range all {
		title := strings.ToLower(strings.TrimSpace(rc.Title))
		if title == want {
			return rc
		}
		if strings.Contains(" "+title+" ", " "+want+" ") && (best == nil || len(rc.Title) < len(best.Title)) {
			best = rc
		}
	}
	return best
}
