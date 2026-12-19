package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"goeat/db"
)

// Targets is which meal slots a generation fills: lowercase day name
// ("monday") -> slot ("dinner") -> true. It is what the generate dialog's
// calendar step ticks; nil means "every slot of the days being planned", the
// behaviour from before the calendar existed.
type Targets map[string]map[string]bool

// FullTargets is breakfast, lunch and dinner on each of days (lowercase day
// names). Desserts are only ever planned when ticked.
func FullTargets(days []string) Targets {
	t := make(Targets, len(days))
	for _, d := range days {
		slots := map[string]bool{}
		for _, s := range db.RegularSlots {
			slots[s] = true
		}
		t[strings.ToLower(d)] = slots
	}
	return t
}

// TargetsFromSlots turns the dialog's ticked slots into Targets for the week
// starting weekStart. A slot on a date outside that week, or an unknown slot
// name, is dropped.
func TargetsFromSlots(weekStart time.Time, slots []db.PlanSlot) Targets {
	start := weekStart.Format("2006-01-02")
	end := weekStart.AddDate(0, 0, 6).Format("2006-01-02")
	t := Targets{}
	for _, s := range slots {
		slot := strings.ToLower(strings.TrimSpace(s.Slot))
		if !validSlots[slot] || s.Date < start || s.Date > end {
			continue
		}
		d, err := time.Parse("2006-01-02", s.Date)
		if err != nil {
			continue
		}
		day := strings.ToLower(d.Weekday().String())
		if t[day] == nil {
			t[day] = map[string]bool{}
		}
		t[day][slot] = true
	}
	return t
}

// Count is how many meals the targets ask for.
func (t Targets) Count() int {
	n := 0
	for _, slots := range t {
		n += len(slots)
	}
	return n
}

// Has reports whether day/slot is targeted.
func (t Targets) Has(day, slot string) bool {
	return t[strings.ToLower(day)][strings.ToLower(slot)]
}

// Full reports whether every targeted day has breakfast, lunch and dinner and
// nothing else - a plan the old "these days, every meal" prompt already
// describes.
func (t Targets) Full() bool {
	for _, slots := range t {
		if len(slots) != len(db.RegularSlots) || slots[db.SlotDessert] {
			return false
		}
	}
	return true
}

// HasDessert reports whether any dessert is targeted.
func (t Targets) HasDessert() bool {
	for _, slots := range t {
		if slots[db.SlotDessert] {
			return true
		}
	}
	return false
}

// Days is the targeted days in the order they fall in the week starting at
// weekStart.
func (t Targets) Days(weekStart time.Time) []string {
	var out []string
	for i := 0; i < 7; i++ {
		day := strings.ToLower(weekStart.AddDate(0, 0, i).Weekday().String())
		if len(t[day]) > 0 {
			out = append(out, day)
		}
	}
	return out
}

// Lines is the targets as prompt lines in week order: "monday: lunch, dinner".
func (t Targets) Lines(weekStart time.Time) []string {
	var out []string
	for _, day := range t.Days(weekStart) {
		var slots []string
		for _, s := range db.MealSlots {
			if t[day][s] {
				slots = append(slots, s)
			}
		}
		out = append(out, day+": "+strings.Join(slots, ", "))
	}
	return out
}

// Without returns a copy of t minus day/slot.
func (t Targets) Without(day, slot string) Targets {
	out := make(Targets, len(t))
	for d, slots := range t {
		for s := range slots {
			if d == day && s == slot {
				continue
			}
			if out[d] == nil {
				out[d] = map[string]bool{}
			}
			out[d][s] = true
		}
	}
	return out
}

// keptMeals is what a targeted regenerate keeps of the week's current plan:
// every meal in a slot the calendar didn't tick, in date/slot order. It is
// read before the new plan row exists. lines are prompt-ready ("monday
// dinner: Weeknight Chili") for the meals the new plan must not repeat
// (leftovers and meals not being cooked are left out of those).
func keptMeals(ctx context.Context, store db.Store, householdID int64, weekStart time.Time, targets Targets) (kept []*db.Meal, lines []string, titles map[string]bool) {
	cur, err := store.GetPlanByWeekStart(ctx, householdID, weekStart.Format("2006-01-02"))
	if err != nil || cur == nil {
		return nil, nil, nil
	}
	meals, err := store.ListMealsByPlan(ctx, cur.ID)
	if err != nil {
		log.Printf("plan: list meals to keep from plan %d: %v", cur.ID, err)
		return nil, nil, nil
	}
	titles = map[string]bool{}
	for _, m := range meals {
		day := weekdayName(m.Day)
		if targets.Has(day, m.Slot) {
			continue
		}
		kept = append(kept, m)
		if m.IsLeftover || (m.Status != "" && m.Status != db.DayCooking) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s", day, m.Slot, m.Title))
		titles[strings.ToLower(strings.TrimSpace(m.Title))] = true
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Day != kept[j].Day {
			return kept[i].Day < kept[j].Day
		}
		return slotOrder[kept[i].Slot] < slotOrder[kept[j].Slot]
	})
	return kept, lines, titles
}

// copyMeals writes meals (from the plan being replaced) onto planID as they
// are - title, servings, steps, ingredients, status, lock, recipe link, side
// dishes - so a regenerate of some slots leaves the others exactly as the household had
// them. A leftovers meal is re-pointed at the copy of its source when that
// was copied too, and kept as a leftover with no source otherwise. Failures
// are logged per meal: one bad row shouldn't lose the rest of the week.
func copyMeals(ctx context.Context, store db.Store, planID int64, meals []*db.Meal) {
	newID := make(map[int64]int64, len(meals))
	for _, m := range meals {
		id := copyMeal(ctx, store, planID, m, nil)
		if id == 0 {
			continue
		}
		newID[m.ID] = id
		sides, err := store.ListSidesByMeal(ctx, m.ID)
		if err != nil {
			log.Printf("plan: keep sides of meal %d: %v", m.ID, err)
		}
		for _, sd := range sides {
			copyMeal(ctx, store, planID, sd, &id)
		}
	}
	for _, m := range meals {
		if !m.IsLeftover || newID[m.ID] == 0 {
			continue
		}
		var src *int64
		if m.LeftoverSourceMealID != nil {
			if id, ok := newID[*m.LeftoverSourceMealID]; ok {
				src = &id
			}
		}
		if err := store.UpdateMealLeftover(ctx, newID[m.ID], true, src); err != nil {
			log.Printf("plan: keep leftover meal %d: %v", m.ID, err)
		}
	}
}

// copyMeal is copyMeals for one row, as a side of sideOf when set. It returns
// the copy's id, 0 when it could not be made.
func copyMeal(ctx context.Context, store db.Store, planID int64, m *db.Meal, sideOf *int64) int64 {
	cp, err := store.CreateMeal(ctx, db.CreateMealParams{
		PlanID: planID, Day: m.Day, Slot: m.Slot, Title: m.Title, Effort: m.Effort,
		Servings: m.Servings, CookedPortions: m.CookedPortions, AIRunID: m.AIRunID,
		CatalogRecipeID: m.CatalogRecipeID, SideOfMealID: sideOf,
	})
	if err != nil {
		log.Printf("plan: keep meal %d (%s %s): %v", m.ID, m.Day, m.Slot, err)
		return 0
	}

	if mr, err := store.GetMealRecipe(ctx, m.ID); err == nil && mr != nil {
		steps := mr.StepsJSON
		if steps == "" {
			b, _ := json.Marshal([]string{})
			steps = string(b)
		}
		if err := store.CreateMealRecipe(ctx, db.CreateMealRecipeParams{MealID: cp.ID, StepsJSON: steps, Servings: mr.Servings}); err != nil {
			log.Printf("plan: keep meal %d steps: %v", m.ID, err)
		}
	}
	ings, _ := store.ListIngredientsByMeal(ctx, m.ID)
	for _, ing := range ings {
		if err := store.CreateMealIngredient(ctx, db.CreateMealIngredientParams{
			MealID: cp.ID, Name: ing.Name, Quantity: ing.Quantity, Unit: ing.Unit,
			NormalizedTerm: ing.NormalizedTerm, ItemID: ing.ItemID, EstPriceCents: ing.EstPriceCents,
		}); err != nil {
			log.Printf("plan: keep meal %d ingredient %q: %v", m.ID, ing.Name, err)
		}
	}
	if m.Status != "" && m.Status != db.DayCooking {
		_ = store.SetMealStatus(ctx, cp.ID, m.Status)
	}
	if m.Locked {
		_ = store.UpdateMealLocked(ctx, cp.ID, true)
	}
	return cp.ID
}
