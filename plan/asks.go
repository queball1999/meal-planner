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
// household asked for at every one of its slots (db.MealAsk.EveryDay). It is
// written straight onto the plan (MaterializeRecipe) and never asked of the
// model, so "eggs every breakfast" can't come back as six different dishes.
type Pin struct {
	Date     string // YYYY-MM-DD
	Slot     string
	RecipeID int64
	Title    string
}

// PinAsks pins every ask that is a saved recipe, every day, with slots: each
// targeted day gets it in each of those slots. It returns the pins and the
// targets left for everything else. An ask that pins nothing (no recipe, not
// every day, or none of its slots ticked) is left for AskLines.
func PinAsks(weekStart time.Time, targets Targets, asks []db.MealAsk) ([]Pin, Targets) {
	var pins []Pin
	rest := targets
	for _, a := range asks {
		if !AskPinned(a) {
			continue
		}
		for i := 0; i < 7; i++ {
			d := weekStart.AddDate(0, 0, i)
			day := strings.ToLower(d.Weekday().String())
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
	return pins, rest
}

// AskPinned reports whether PinAsks places a (by code, not by the model).
func AskPinned(a db.MealAsk) bool {
	return a.RecipeID != 0 && a.EveryDay && len(a.Slots) > 0
}

// AskPlacement is how an ask's slots read in a prompt line: "" (anywhere),
// " - serve it for dinner", " - serve it for breakfast or lunch", or the
// every-day form " - serve it at every breakfast in this plan".
func AskPlacement(a db.MealAsk) string {
	if len(a.Slots) == 0 {
		return ""
	}
	slots := strings.Join(a.Slots, " or ")
	if a.EveryDay {
		return " - serve it at every " + strings.Join(a.Slots, " and every ") + " in this plan"
	}
	return " - serve it for " + slots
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
