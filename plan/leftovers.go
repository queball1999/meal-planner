package plan

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"goeat/db"
)

var slotOrder = map[string]int{
	"breakfast": 0,
	"lunch":     1,
	"dinner":    2,
	"dessert":   3,
}

// leftoverMaxDayGap is how many days a batch-cooked surplus stays edible: a
// meal is only linked to an earlier one when they are on the same day or
// consecutive days. Spec §4.3 is "the next day's lunch or dinner".
const leftoverMaxDayGap = 1

// sameCourse reports whether leftovers of a meal in one slot can be planned
// into another without being asked: spare cheesecake is tomorrow's dessert, not
// tomorrow's lunch, and spare chili is not a dessert.
func sameCourse(a, b string) bool { return (a == db.SlotDessert) == (b == db.SlotDessert) }

// PlanLeftovers ties each meal the model titled as leftovers back to the
// nearest earlier meal that actually cooked a surplus (§5.6), so the "this
// meal feeds another one" UI has a real parent to point at.
//
// The title (db.IsLeftoverTitle) is the only source of truth for *which*
// meals are leftovers - the prompt (BuildPrompt, §4.6) asks the model to
// "note in the title when a meal is intentional leftovers". Matching on
// cooked_portions vs servings alone was marking every next-day lunch as a
// leftover the moment any earlier meal had a couple of spare portions, which
// is what a household batch-cooking dinner "just in case" does routinely. No-op when
// tolerance is false. Breakfast is never eligible, matching the prompt (nobody
// plans last night's stir-fry for breakfast) even if the model's title
// suggests otherwise.
func PlanLeftovers(ctx context.Context, store db.Store, planID int64, tolerance bool) error {
	if !tolerance {
		return nil
	}

	meals, err := store.ListMealsByPlan(ctx, planID)
	if err != nil {
		return fmt.Errorf("leftovers: list meals: %w", err)
	}

	// Walk meals in chronological order (date, then slot).
	sort.Slice(meals, func(i, j int) bool {
		if meals[i].Day != meals[j].Day {
			return meals[i].Day < meals[j].Day
		}
		return slotOrder[meals[i].Slot] < slotOrder[meals[j].Slot]
	})

	// The week's first day cooks nothing else to have leftovers from - the
	// plan starts fresh. Guards against the model titling a first-day meal
	// as leftovers anyway (BuildPrompt tells it not to; this is the backstop).
	var firstDay string
	if len(meals) > 0 {
		firstDay = meals[0].Day
	}

	type surplusEntry struct {
		sourceMealID int64
		slot         string
		day          time.Time
		portions     int
	}
	var pool []surplusEntry

	// dropStale removes surplus entries too old to still be eaten by a meal on
	// `day`, so a Monday batch-cook cannot reach across the whole week.
	dropStale := func(day time.Time) {
		kept := pool[:0]
		for _, e := range pool {
			if day.Sub(e.day) <= leftoverMaxDayGap*24*time.Hour {
				kept = append(kept, e)
			}
		}
		pool = kept
	}

	for _, m := range meals {
		day, derr := time.Parse("2006-01-02", m.Day)
		if derr != nil {
			// A meal with an unparseable day cannot be placed on the timeline;
			// leave it alone rather than mis-linking it.
			continue
		}
		dropStale(day)

		wantsLeftover := m.Slot != "breakfast" && m.Day != firstDay && db.IsLeftoverTitle(m.Title)

		if wantsLeftover {
			// Tie it to the nearest still-warm surplus, if one exists. The
			// model's own portion math does not always line up exactly with
			// its title, so a titled leftover meal is still marked even when
			// no matching surplus can be found - the title is authoritative;
			// the source link is best-effort on top of it.
			var srcID *int64
			for i := range pool {
				if !sameCourse(pool[i].slot, m.Slot) {
					continue
				}
				id := pool[i].sourceMealID
				srcID = &id
				pool[i].portions -= m.Servings
				if pool[i].portions <= 0 {
					pool = append(pool[:i], pool[i+1:]...)
				}
				break
			}
			if !m.IsLeftover || m.LeftoverSourceMealID == nil || srcID == nil || *m.LeftoverSourceMealID != *srcID {
				if err := store.UpdateMealLeftover(ctx, m.ID, true, srcID); err != nil {
					return fmt.Errorf("leftovers: mark meal %d: %w", m.ID, err)
				}
			}
			continue
		}

		// Not titled as leftovers - clear a stale flag a previous, looser
		// version of this heuristic may have left behind.
		if m.IsLeftover {
			if err := store.UpdateMealLeftover(ctx, m.ID, false, nil); err != nil {
				return fmt.Errorf("leftovers: clear stale flag on meal %d: %w", m.ID, err)
			}
		}

		// This meal's own surplus, if any, is available to a later titled
		// leftover meal.
		if m.CookedPortions > m.Servings {
			pool = append(pool, surplusEntry{
				sourceMealID: m.ID,
				slot:         m.Slot,
				day:          day,
				portions:     m.CookedPortions - m.Servings,
			})
		}
	}

	return nil
}

// ReconcileLeftovers makes every meal that feeds leftovers cook what it has
// to: its own servings plus the servings of each leftover meal eating from
// it. It runs after anything that can change those numbers - a day's
// headcount, a leftover added or removed, a swap, a regenerate - so a plan
// never promises leftovers the cooking won't make.
//
// A meal short of what its leftovers need grows (ingredients with it). One
// cooking more than its own batch and its leftovers need shrinks back - the
// extra a removed leftover meal added doesn't stay on the shopping list. A
// meal's own batch (a recipe kept at its full yield, a generated batch-cook)
// is never cut: that surplus is spare portions, shown on the plan.
//
// Leftover meals that are skipped or eaten out eat nothing; a source that is
// itself skipped is left alone (Correct meal plan reports that).
func ReconcileLeftovers(ctx context.Context, store db.Store, planID int64) (changed int, err error) {
	meals, err := store.ListMealsByPlan(ctx, planID)
	if err != nil {
		return 0, fmt.Errorf("reconcile leftovers: %w", err)
	}
	eaten := map[int64]int{}
	for _, m := range meals {
		if m.IsLeftover && m.LeftoverSourceMealID != nil && cooking(m) {
			eaten[*m.LeftoverSourceMealID] += m.Servings
		}
	}
	for _, m := range meals {
		if m.IsLeftover || !cooking(m) {
			continue
		}
		need := m.Servings + eaten[m.ID]
		own := OwnBatch(m)
		target := m.CookedPortions
		switch {
		case need > m.CookedPortions:
			target = need
		case m.CookedPortions > max(own, need):
			target = max(own, need)
		}
		if target == m.CookedPortions {
			continue
		}
		if err := store.SetMealCooked(ctx, m.ID, target); err != nil {
			return changed, fmt.Errorf("reconcile leftovers: meal %d: %w", m.ID, err)
		}
		changed++
	}
	return changed, nil
}

// OwnBatch is what a meal cooks for itself at today's servings: its
// as-created batch ratio (cooked over servings) applied to its servings,
// never less than its servings.
func OwnBatch(m *db.Meal) int {
	own := m.Servings
	if m.BaseServings > 0 && m.BaseCookedPortions > m.BaseServings {
		ratio := int(math.Round(float64(m.BaseCookedPortions) * float64(m.Servings) / float64(m.BaseServings)))
		own = max(own, ratio)
	}
	return own
}

// SpareLeftovers is the portions a meal cooks that nobody is down to eat:
// cooked minus its own servings minus its leftover meals' servings. dependents
// is every leftover meal sourced from it.
func SpareLeftovers(m *db.Meal, dependents []*db.Meal) int {
	spare := m.CookedPortions - m.Servings
	for _, d := range dependents {
		if cooking(d) {
			spare -= d.Servings
		}
	}
	return max(0, spare)
}

func cooking(m *db.Meal) bool { return m.Status == "" || m.Status == db.DayCooking }

// LeftoverOffer is a dinner cooking spare portions nobody is down to eat,
// and the empty lunch the day after that could eat them.
type LeftoverOffer struct {
	Source *db.Meal
	Date   string // the lunch's day, YYYY-MM-DD
	Spare  int    // portions the dinner cooks that nobody is eating yet
}

// LeftoverOffers finds the spare portions a plan cooks that could be next
// day's lunch (spec §4.3), for asking the household whether to plan them.
// It looks past which meals were ticked for generation on purpose: a week
// planned with lunches unticked still has a dinner's extra portions sitting
// in the fridge, and that lunch is where they belong.
//
// An offer needs a cooking dinner with spare portions, a next day inside the
// plan (weekEnd) and not before today, that day being cooked, and its lunch
// slot empty. Lunches already holding a meal are never offered - accepting
// must not replace anything.
func LeftoverOffers(meals []*db.Meal, days []*db.PlanDay, weekEnd, today string) []LeftoverOffer {
	dayOff := map[string]bool{}
	for _, d := range days {
		if d.Status != "" && d.Status != db.DayCooking {
			dayOff[d.Date] = true
		}
	}
	taken := map[string]bool{}
	deps := map[int64][]*db.Meal{}
	for _, m := range meals {
		taken[m.Day+"|"+m.Slot] = true
		if m.IsLeftover && m.LeftoverSourceMealID != nil {
			deps[*m.LeftoverSourceMealID] = append(deps[*m.LeftoverSourceMealID], m)
		}
	}

	var out []LeftoverOffer
	for _, m := range meals {
		if m.Slot != "dinner" || m.IsLeftover || db.IsLeftoverTitle(m.Title) || !cooking(m) || dayOff[m.Day] {
			continue
		}
		spare := SpareLeftovers(m, deps[m.ID])
		if spare <= 0 {
			continue
		}
		day, err := time.Parse("2006-01-02", m.Day)
		if err != nil {
			continue
		}
		next := day.AddDate(0, 0, 1).Format("2006-01-02")
		if next > weekEnd || next < today || dayOff[next] || taken[next+"|lunch"] {
			continue
		}
		out = append(out, LeftoverOffer{Source: m, Date: next, Spare: spare})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}
