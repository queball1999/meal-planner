package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// A thumbs-up saves the meal to Recipes only when the "Save to your
// recipes?" prompt said yes (default setting: ask).
func TestMealLikeSavesRecipeOnlyWhenAsked(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	m := f.a.meal

	w := f.do("alice", "POST", fmt.Sprintf("/meals/%d/feedback", m.ID), url.Values{"rating": {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("like status = %d", w.Code)
	}
	if got, _ := f.store.GetCatalogRecipeByTitle(ctx, f.a.hh.ID, m.Title); got != nil {
		t.Fatalf("a plain like saved %q to Recipes", m.Title)
	}

	w = f.do("alice", "POST", fmt.Sprintf("/meals/%d/feedback", m.ID), url.Values{"rating": {"1"}, "save_recipe": {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("like+save status = %d", w.Code)
	}
	rc, _ := f.store.GetCatalogRecipeByTitle(ctx, f.a.hh.ID, m.Title)
	if rc == nil {
		t.Fatalf("like+save didn't file %q in Recipes", m.Title)
	}
	after, _ := f.store.GetMealByID(ctx, m.ID)
	if after.CatalogRecipeID == nil || *after.CatalogRecipeID != rc.ID {
		t.Errorf("meal not linked to the saved recipe: %v", after.CatalogRecipeID)
	}
}

// Another household's meal can't be saved into Recipes by id.
func TestMealSaveRecipeForeignMeal(t *testing.T) {
	f := newRBACFixture(t)
	if w := f.do("alice", "POST", fmt.Sprintf("/meals/%d/save-recipe", f.b.meal.ID), nil); w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}
