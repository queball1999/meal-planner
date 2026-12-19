package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
)

// handleMealSideAdd serves a saved recipe beside a meal - a meal card's "Add a
// side". It is scaled to the meal and goes on the shopping list; removing it
// again is handleMealDelete with the side's own id.
//
//	POST /meals/{id}/sides  {recipe_id}
func (s *Server) handleMealSideAdd(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	meal, p := s.loadOwnedMeal(r, hh, id)
	if meal == nil {
		http.NotFound(w, r)
		return
	}
	recipeID, err := strconv.ParseInt(r.FormValue("recipe_id"), 10, 64)
	if err != nil {
		s.setNotify(w, NotifyDanger, "Pick a recipe first.")
		http.Redirect(w, r, planURL(p), http.StatusSeeOther)
		return
	}

	res, err := plan.AddSide(r.Context(), s.store, plan.SideParams{
		MealID: meal.ID, HouseholdID: hh.ID, CatalogRecipeID: recipeID,
	})
	switch {
	case errors.Is(err, plan.ErrTooManySides):
		s.setNotify(w, NotifyWarning, fmt.Sprintf("%s already has %d side dishes, the most a meal can have.", meal.Title, plan.MaxSides))
	case err != nil:
		log.Printf("meal side %d: %v", meal.ID, err)
		s.setNotify(w, NotifyDanger, "Couldn't add that side dish.")
	default:
		// New food to buy, so a full reprice like a filled slot.
		s.repriceInBackground(p.ID, hh, false)
		msg := fmt.Sprintf("%s added as a side with %s, scaled to %d servings.", res.Title, meal.Title, res.Servings)
		if meal.Status != "" && meal.Status != db.DayCooking {
			msg += " That meal isn't being cooked, so nothing was added to the shopping list."
		} else {
			msg += " The shopping list is updating."
		}
		s.setNotify(w, NotifySuccess, msg)
	}
	http.Redirect(w, r, planURL(p), http.StatusSeeOther)
}
