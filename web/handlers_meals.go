package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
)

type mealPageData struct {
	Meal        *db.Meal
	Recipe      *db.MealRecipe
	Steps       []string
	Ingredients []*db.MealIngredient
	SourceMeal  *db.Meal // non-nil when IsLeftover
	SideOf      *db.Meal // the meal this is a side dish of, nil for a meal
	Sides       []*db.Meal
	PlanID      int64
	WeekStart   string
	Feedback    int    // -1, 0, or 1 for current user's rating
	ImageURL    string // "" when no matching recipe photo - see handleMealCard's own note
	CatalogID   int64  // matching catalog recipe id, 0 if none - lets the page link/upload to it
	// AskSave puts "Save to your recipes?" on the thumbs-up (see
	// calendarSlot.AskSave); CanSave shows the "Save to recipes" button.
	AskSave bool
	CanSave bool
}

func (s *Server) handleMealDetail(w http.ResponseWriter, r *http.Request) {
	mealID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad meal id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResMeal, mealID) {
		return
	}
	ctx := r.Context()

	meal, err := s.store.GetMealByID(ctx, mealID)
	if err != nil || meal == nil {
		http.NotFound(w, r)
		return
	}

	recipe, _ := s.store.GetMealRecipe(ctx, mealID)
	ingredients, _ := s.store.ListIngredientsByMeal(ctx, mealID)

	var steps []string
	if recipe != nil && recipe.StepsJSON != "" {
		_ = json.Unmarshal([]byte(recipe.StepsJSON), &steps)
	}

	var sourceMeal *db.Meal
	if meal.IsLeftover && meal.LeftoverSourceMealID != nil {
		sourceMeal, _ = s.store.GetMealByID(ctx, *meal.LeftoverSourceMealID)
	}

	var sideOf *db.Meal
	if meal.SideOfMealID != nil {
		sideOf, _ = s.store.GetMealByID(ctx, *meal.SideOfMealID)
	}
	sides, _ := s.store.ListSidesByMeal(ctx, meal.ID)

	plan, _ := s.store.GetPlanByID(ctx, meal.PlanID)
	weekStart := ""
	if plan != nil {
		weekStart = plan.WeekStart
	}

	// A meal has no image or catalog page of its own, but every generated meal
	// is saved to the recipe catalog under the same title, and that row can
	// have a photo and a "View recipe" destination. Same loose title match
	// handleMealCard uses for the hover preview.
	imageURL := ""
	var catalogID int64
	var askSave bool
	if hh := middleware.HouseholdFromCtx(r); hh != nil {
		if prefs, _ := s.store.GetPreferences(ctx, hh.ID); prefs != nil {
			askSave = db.NormalizeSaveAIRecipes(prefs.SaveAIRecipes) == db.SaveAIRecipesAsk
		}
		rc, _ := s.store.GetCatalogRecipeByTitle(ctx, hh.ID, meal.Title)
		if meal.CatalogRecipeID != nil {
			if linked, _ := s.store.GetCatalogRecipe(ctx, *meal.CatalogRecipeID); linked != nil && linked.HouseholdID == hh.ID {
				rc = linked
			}
		}
		if rc != nil {
			catalogID = rc.ID
			if rc.ImagePath != "" {
				imageURL = "/recipe-images/" + rc.ImagePath
			}
		}
	}

	s.render(w, r, "meal", mealPageData{
		Meal:        meal,
		Recipe:      recipe,
		Steps:       steps,
		Ingredients: ingredients,
		SourceMeal:  sourceMeal,
		SideOf:      sideOf,
		Sides:       sides,
		PlanID:      meal.PlanID,
		WeekStart:   weekStart,
		ImageURL:    imageURL,
		CatalogID:   catalogID,
		CanSave:     catalogID == 0 && !meal.IsLeftover,
		AskSave:     askSave && catalogID == 0 && !meal.IsLeftover,
	})
}

func (s *Server) handleMealFeedback(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	mealID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad meal id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResMeal, mealID) {
		return
	}
	ctx := r.Context()

	meal, err := s.store.GetMealByID(ctx, mealID)
	if err != nil || meal == nil {
		http.NotFound(w, r)
		return
	}

	ratingStr := r.FormValue("rating")
	rating, _ := strconv.Atoi(ratingStr)
	if rating != 1 && rating != -1 {
		http.Error(w, "rating must be 1 or -1", http.StatusBadRequest)
		return
	}

	mID := mealID
	_, _ = s.store.CreateFeedback(ctx, db.CreateFeedbackParams{
		HouseholdID: hh.ID,
		MealID:      &mID,
		Title:       meal.Title,
		Rating:      rating,
	})

	label := "Feedback saved."
	if rating == 1 {
		label = fmt.Sprintf("Liked %q - we'll include more meals like this.", meal.Title)
		// The thumbs-up's "Save to your recipes?" said yes, or the household
		// saves every new dish anyway.
		save := r.FormValue("save_recipe") == "1"
		if !save && meal.CatalogRecipeID == nil {
			if prefs, _ := s.store.GetPreferences(ctx, hh.ID); prefs != nil {
				save = db.NormalizeSaveAIRecipes(prefs.SaveAIRecipes) == db.SaveAIRecipesAlways
			}
		}
		if save && !meal.IsLeftover {
			if _, created, err := plan.SaveMealAsRecipe(ctx, s.store, hh.ID, meal); err != nil {
				log.Printf("meal feedback: save meal %d as recipe: %v", meal.ID, err)
			} else if created {
				label = fmt.Sprintf("Liked %q and saved it to your recipes.", meal.Title)
			}
		}
	} else {
		label = fmt.Sprintf("Disliked %q - we'll avoid similar meals.", meal.Title)
	}
	s.setNotify(w, NotifySuccess, label)
	http.Redirect(w, r, mealReturnURL(r, mealID), http.StatusSeeOther)
}

// mealReturnURL sends a meal action back to the plan page it was taken from
// (the like buttons on a plan card), or to the meal's own page.
func mealReturnURL(r *http.Request, mealID int64) string {
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Path == "/plan" {
		if ref.RawQuery != "" {
			return "/plan?" + ref.RawQuery
		}
		return "/plan"
	}
	return fmt.Sprintf("/meals/%d", mealID)
}

// handleMealSaveRecipe files a planned meal in Recipes - the meal page's
// "Save to recipes" (plan.SaveMealAsRecipe).
//
//	POST /meals/{id}/save-recipe
func (s *Server) handleMealSaveRecipe(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	mealID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad meal id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResMeal, mealID) {
		return
	}
	ctx := r.Context()
	meal, err := s.store.GetMealByID(ctx, mealID)
	if err != nil || meal == nil {
		http.NotFound(w, r)
		return
	}
	_, created, err := plan.SaveMealAsRecipe(ctx, s.store, hh.ID, meal)
	switch {
	case errors.Is(err, plan.ErrLeftoverNotRecipe):
		s.setNotify(w, NotifyWarning, "Leftovers are another meal eaten again - save that meal instead.")
	case err != nil:
		log.Printf("meal save recipe: meal %d: %v", mealID, err)
		s.setNotify(w, NotifyDanger, "Couldn't save that recipe. Try again.")
	case created:
		s.setNotify(w, NotifySuccess, fmt.Sprintf("Saved %q to your recipes.", meal.Title))
	default:
		s.setNotify(w, NotifyInfo, fmt.Sprintf("%q is already in your recipes - this meal now follows it.", meal.Title))
	}
	http.Redirect(w, r, mealReturnURL(r, mealID), http.StatusSeeOther)
}

func (s *Server) handleMealLock(w http.ResponseWriter, r *http.Request) {
	mealID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad meal id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResMeal, mealID) {
		return
	}
	locked := r.FormValue("locked") == "1"
	ctx := r.Context()
	_ = s.store.UpdateMealLocked(ctx, mealID, locked)
	// Back to the board the meal is on, which need not be the newest plan's.
	dest := "/plan"
	if meal, _ := s.store.GetMealByID(ctx, mealID); meal != nil {
		if p, _ := s.store.GetPlanByID(ctx, meal.PlanID); p != nil {
			dest = planURL(p)
		}
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
