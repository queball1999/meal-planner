package plan

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"goeat/db"
)

// Pin is a slot decided before anything is generated: a saved recipe the
// household asked for at every one of its slots (db.MealAsk.EveryDay), or on
// named days (db.MealAsk.Days). It is written straight onto the plan
// (MaterializeRecipe) and never asked of the model, so "eggs every breakfast"
// can't come back as six different dishes.
type Pin struct {
	Date     string // YYYY-MM-DD
	Slot     string
	RecipeID int64
	Title    string
}

// PinAsks pins every ask that is a saved recipe with slots and either days or
// every day: each targeted day of those gets it in each of those slots. It
// returns the pins and the targets left for everything else. An ask that pins
// nothing (no recipe, no day, or none of its slots ticked) is left for
// AskPlacement. An ask for named days is placed before an every-day one, so
// "pancakes on Sunday" beats "eggs every breakfast" that Sunday.
func PinAsks(weekStart time.Time, targets Targets, asks []db.MealAsk) ([]Pin, Targets) {
	var pins []Pin
	rest := targets
	for _, everyDay := range []bool{false, true} {
		for _, a := range asks {
			if !AskPinned(a) || a.EveryDay != everyDay {
				continue
			}
			for i := 0; i < 7; i++ {
				d := weekStart.AddDate(0, 0, i)
				day := strings.ToLower(d.Weekday().String())
				if !a.EveryDay && !askOnDay(a, day) {
					continue
				}
				for _, sl := range a.Slots {
					sl = strings.ToLower(sl)
					if !rest.Has(day, sl) {
						continue
					}
					pins = append(pins, Pin{Date: d.Format("2006-01-02"), Slot: sl, RecipeID: a.RecipeID, Title: a.Title})
					rest = rest.Without(day, sl)
				}
			}
		}
	}
	return pins, rest
}

// AskPinned reports whether PinAsks places a (by code, not by the model). A
// side dish is not a pin - see planSides.
func AskPinned(a db.MealAsk) bool {
	return a.RecipeID != 0 && !a.Side && (a.EveryDay || len(a.Days) > 0) && len(a.Slots) > 0
}

// AskPlacement is how an ask's slots and days read in a prompt line: ""
// (anywhere), " - serve it for dinner", " - serve it for breakfast or lunch",
// " - serve it for dinner on friday", or the every-day form " - serve it at
// every breakfast in this plan".
func AskPlacement(a db.MealAsk) string {
	if a.EveryDay && len(a.Slots) > 0 {
		return " - serve it at every " + strings.Join(a.Slots, " and every ") + " in this plan"
	}
	if len(a.Slots) == 0 && len(a.Days) == 0 {
		return ""
	}
	out := " - serve it"
	if len(a.Slots) > 0 {
		// With days it goes in each slot named, as PinAsks places a recipe.
		join := " or "
		if len(a.Days) > 0 {
			join = " and "
		}
		out += " for " + strings.Join(a.Slots, join)
	}
	switch len(a.Days) {
	case 0:
	case 1:
		out += " on " + a.Days[0]
	default:
		out += " on every one of these days: " + strings.Join(a.Days, ", ")
	}
	return out
}

// AskNote is an ask's note as a prompt suffix, "" for none.
func AskNote(a db.MealAsk) string {
	if n := strings.TrimSpace(a.Note); n != "" {
		return " - household's note: " + n
	}
	return ""
}

// materializePins writes pins onto planID, each scaled to its day.
func materializePins(ctx context.Context, store db.Store, householdID, planID int64, pins []Pin, fallbackPortions float64) (placed int) {
	for _, p := range pins {
		portions := fallbackPortions
		if day, _ := store.GetPlanDay(ctx, planID, p.Date); day != nil && day.Portions > 0 {
			portions = day.Portions
		}
		if _, err := MaterializeRecipe(ctx, store, MaterializeParams{
			PlanID: planID, HouseholdID: householdID, CatalogRecipeID: p.RecipeID,
			Date: p.Date, Slot: p.Slot, Portions: portions,
		}); err != nil {
			log.Printf("plan: pin recipe %d to %s %s: %v", p.RecipeID, p.Date, p.Slot, err)
			continue
		}
		placed++
	}
	return placed
}

// pinLines is pins as prompt lines for the "already decided" list.
func pinLines(pins []Pin) []string {
	out := make([]string, 0, len(pins))
	for _, p := range pins {
		out = append(out, fmt.Sprintf("%s %s: %s (already decided)", weekdayName(p.Date), p.Slot, p.Title))
	}
	return out
}
