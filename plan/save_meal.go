package plan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"goeat/db"
)

// ErrLeftoverNotRecipe is returned for a leftovers meal: it eats another
// meal's surplus, so there is no recipe of its own to keep.
var ErrLeftoverNotRecipe = errors.New("a leftovers meal has no recipe of its own to save")

// SaveMealAsRecipe files a planned meal in the household's Recipes - the
// thumbs-up "Save to your recipes?" and the meal page's "Save to recipes".
// Generation no longer files every dish it invents (db.SaveAIRecipesAsk), so
// this is how one the household liked gets kept.
//
// The recipe is written at the meal's as-generated yield (BaseServings /
// BaseCookedPortions, BaseQuantity), not at whatever a day's headcount
// rescaled it to, so it reads like the dish that was planned. A meal already
// linked to a recipe, or whose title is already a saved recipe, is linked to
// that one and nothing is written (created is false).
func SaveMealAsRecipe(ctx context.Context, store db.Store, householdID int64, meal *db.Meal) (id int64, created bool, err error) {
	if meal.IsLeftover || db.IsLeftoverTitle(meal.Title) {
		return 0, false, ErrLeftoverNotRecipe
	}
	if meal.CatalogRecipeID != nil {
		if cr, _ := store.GetCatalogRecipe(ctx, *meal.CatalogRecipeID); cr != nil && cr.HouseholdID == householdID {
			return cr.ID, false, nil
		}
	}

	gm := GeneratedMeal{Title: meal.Title, Servings: meal.BaseServings, CookedPortions: meal.BaseCookedPortions}
	// Tagged for what it is, so it is never picked as somebody's dinner.
	switch {
	case meal.SideOfMealID != nil:
		gm = withTag(gm, sideTag)
	case meal.Slot == db.SlotDessert:
		gm = withTag(gm, dessertTag)
	}
	if gm.Servings < 1 {
		gm.Servings = meal.Servings
	}
	if gm.CookedPortions < 1 {
		gm.CookedPortions = meal.CookedPortions
	}

	if mr, rerr := store.GetMealRecipe(ctx, meal.ID); rerr == nil && mr != nil && mr.StepsJSON != "" {
		_ = json.Unmarshal([]byte(mr.StepsJSON), &gm.Steps)
	}
	ings, err := store.ListIngredientsByMeal(ctx, meal.ID)
	if err != nil {
		return 0, false, fmt.Errorf("list ingredients: %w", err)
	}
	for _, ing := range ings {
		qty := ing.BaseQuantity
		if qty <= 0 {
			qty = ing.Quantity
		}
		gm.Ingredients = append(gm.Ingredients, GeneratedIngredient{Name: ing.Name, Quantity: qty, Unit: ing.Unit})
	}

	id, created, err = ensureGeneratedRecipe(ctx, store, householdID, gm)
	if err != nil {
		return 0, false, err
	}
	if id != 0 {
		if err := store.SetMealCatalogRecipe(ctx, meal.ID, &id); err != nil {
			return id, created, fmt.Errorf("link meal: %w", err)
		}
	}
	return id, created, nil
}
