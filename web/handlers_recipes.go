package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
	"goeat/recipes"
	"goeat/video"
)

// ── Recipe import (§5.7) ──────────────────────────────────────────────────────

type recipeImportPageData struct {
	Video videoImportState
	Share shareTargetState
	// URL prefills the import field - a link shared from the phone
	// (/recipes/share).
	URL string
}

func (s *Server) handleRecipeImportPage(w http.ResponseWriter, r *http.Request) {
	data := recipeImportPageData{Video: s.videoImportState(), Share: s.shareAvailability(r)}
	if u := strings.TrimSpace(r.URL.Query().Get("url")); u != "" {
		if p, err := url.ParseRequestURI(u); err == nil && (p.Scheme == "http" || p.Scheme == "https") {
			data.URL = u
		}
	}
	s.render(w, r, "recipe_import", data)
}

func (s *Server) handleRecipeImport(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}

	rawURL := strings.TrimSpace(r.FormValue("url"))
	if rawURL == "" {
		s.setNotify(w, NotifyDanger, "Please enter a URL.")
		http.Redirect(w, r, "/recipes/import", http.StatusSeeOther)
		return
	}
	if _, err := url.ParseRequestURI(rawURL); err != nil {
		s.setNotify(w, NotifyDanger, "Invalid URL.")
		http.Redirect(w, r, "/recipes/import", http.StatusSeeOther)
		return
	}
	if cr, err := recipes.FindBySource(r.Context(), s.store, hh.ID, rawURL); err == nil && cr != nil {
		s.openDuplicate(w, r, cr.ID)
		return
	}
	if video.IsVideoURL(rawURL) {
		s.startVideoImport(w, r, hh.ID, rawURL)
		return
	}

	id, err := recipes.Import(r.Context(), s.store, hh.ID, rawURL, s.imageDir)
	var dup *recipes.DuplicateError
	if errors.As(err, &dup) {
		s.openDuplicate(w, r, dup.ID)
		return
	}
	if err != nil {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Import failed: %v", err))
		http.Redirect(w, r, "/recipes/import", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
}

// openDuplicate sends an import of an already-imported recipe to the copy the
// household has, instead of saving a second one.
func (s *Server) openDuplicate(w http.ResponseWriter, r *http.Request, id int64) {
	s.setNotify(w, NotifyInfo, "This recipe is already in your recipes - here it is. Delete it first if you want a fresh import.")
	http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
}

func (s *Server) handleRecipeImportManual(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		s.setNotify(w, NotifyDanger, "Recipe title is required.")
		http.Redirect(w, r, "/recipes/import", http.StatusSeeOther)
		return
	}

	servings, _ := strconv.Atoi(r.FormValue("servings"))
	if servings <= 0 {
		servings = 4
	}
	prepMin, _ := strconv.Atoi(r.FormValue("prep_minutes"))
	cookMin, _ := strconv.Atoi(r.FormValue("cook_minutes"))

	rawIngs := strings.TrimSpace(r.FormValue("ingredients"))
	var ings []string
	for _, line := range strings.Split(rawIngs, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			ings = append(ings, line)
		}
	}

	rawSteps := strings.TrimSpace(r.FormValue("steps"))
	var steps []string
	for _, line := range strings.Split(rawSteps, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			steps = append(steps, line)
		}
	}

	tagsRaw := strings.TrimSpace(r.FormValue("tags"))
	var tags []string
	for _, t := range strings.Split(tagsRaw, ",") {
		t = strings.TrimSpace(t)
		if t != "" {
			tags = append(tags, t)
		}
	}

	id, err := recipes.SaveManual(r.Context(), s.store, hh.ID, db.CreateCatalogRecipeParams{
		HouseholdID: hh.ID,
		Title:       title,
		Servings:    servings,
		PrepMinutes: prepMin,
		CookMinutes: cookMin,
		Tags:        tags,
	}, ings, steps)
	if err != nil {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Could not save recipe: %v", err))
		http.Redirect(w, r, "/recipes/import", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
}

// ── Recipe catalog list & detail (§5.7) ──────────────────────────────────────

type recipesPageData struct {
	Recipes   []*db.CatalogRecipe
	FilterQ   string
	FilterTag string
	FilterSrc string
	Filtered  bool
	Page      Pagination
	// View is "cards" (the default) or "list"; CardsURL/ListURL switch it
	// and keep the filters.
	View     string
	CardsURL string
	ListURL  string
}

// recipesViewCookie remembers the Recipes page's cards/list choice.
const recipesViewCookie = "goeat_recipes_view"

func (s *Server) handleRecipesPage(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	tag := strings.TrimSpace(r.URL.Query().Get("tag"))
	src := strings.TrimSpace(r.URL.Query().Get("source"))

	filtered := q != "" || tag != "" || src != ""
	var list []*db.CatalogRecipe
	if filtered {
		list, _ = s.store.FilterCatalogRecipes(r.Context(), hh.ID, db.CatalogRecipeFilter{Q: q, Tag: tag, Source: src})
	} else {
		list, _ = s.store.ListCatalogRecipes(r.Context(), hh.ID)
	}
	list = db.ExcludeLeftoverRecipes(list)

	list, page := paginate(r, list)

	// ?view= switches and is remembered; otherwise the remembered choice,
	// else cards.
	view := r.URL.Query().Get("view")
	if view == "cards" || view == "list" {
		http.SetCookie(w, &http.Cookie{Name: recipesViewCookie, Value: view, Path: "/recipes",
			MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	} else if c, err := r.Cookie(recipesViewCookie); err == nil && (c.Value == "list" || c.Value == "cards") {
		view = c.Value
	} else {
		view = "cards"
	}
	viewURL := func(v string) string {
		qs := r.URL.Query()
		qs.Set("view", v)
		qs.Del("page")
		return "/recipes?" + qs.Encode()
	}

	s.render(w, r, "recipes", recipesPageData{
		View:      view,
		CardsURL:  viewURL("cards"),
		ListURL:   viewURL("list"),
		Recipes:   list,
		Page:      page,
		FilterQ:   q,
		FilterTag: tag,
		FilterSrc: src,
		Filtered:  filtered,
	})
}

type recipeDetailPageData struct {
	Recipe      *db.CatalogRecipe
	Ingredients []*db.CatalogRecipeIngredient
	Steps       []*db.CatalogRecipeStep
}

func (s *Server) handleRecipeDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResRecipe, id) {
		return
	}
	// ?already: a video import (a background job, so no response to set the
	// notice on) found the recipe was imported before.
	if r.URL.Query().Has("already") {
		s.openDuplicate(w, r, id)
		return
	}
	ctx := r.Context()

	cr, err := s.store.GetCatalogRecipe(ctx, id)
	if err != nil || cr == nil {
		http.NotFound(w, r)
		return
	}
	ings, _ := s.store.ListCatalogRecipeIngredients(ctx, id)
	steps, _ := s.store.ListCatalogRecipeSteps(ctx, id)

	s.render(w, r, "recipe", recipeDetailPageData{Recipe: cr, Ingredients: ings, Steps: steps})
}

func (s *Server) handleRecipeDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResRecipe, id) {
		return
	}
	_ = s.store.DeleteCatalogRecipe(r.Context(), id)
	http.Redirect(w, r, recipesReturnURL(r), http.StatusSeeOther)
}

// recipesReturnURL is where a delete goes back to: the recipes list as it was
// being looked at - same filters, same page - when that is where the request
// came from, and the plain list otherwise (the detail page's own Delete).
func recipesReturnURL(r *http.Request) string {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Path != "/recipes" || ref.RawQuery == "" {
		return "/recipes"
	}
	return "/recipes?" + ref.RawQuery
}

// handleRecipesBulk applies one action to every recipe ticked on the recipes
// list. "delete" is the only action so far.
//
//	POST /recipes/bulk  action=delete  ids=1&ids=2
//
// Each id is checked against the household on its own: one that is not this
// household's recipe is skipped, not an error for the rest.
func (s *Server) handleRecipesBulk(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.setNotify(w, NotifyDanger, "Could not read form data.")
		http.Redirect(w, r, "/recipes", http.StatusSeeOther)
		return
	}
	back := recipesReturnURL(r)
	if r.FormValue("action") != "delete" {
		s.setNotify(w, NotifyDanger, "That isn't something that can be done to recipes.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	ctx := r.Context()
	deleted := 0
	for _, idStr := range r.Form["ids"] {
		id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
		if err != nil {
			continue
		}
		rc, err := s.store.GetCatalogRecipe(ctx, id)
		if err != nil || rc == nil || rc.HouseholdID != hh.ID {
			continue
		}
		if err := s.store.DeleteCatalogRecipe(ctx, id); err != nil {
			log.Printf("recipes bulk delete: recipe %d: %v", id, err)
			continue
		}
		deleted++
	}

	if deleted == 0 {
		s.setNotify(w, NotifyWarning, "No recipes were deleted.")
	} else {
		s.setNotify(w, NotifySuccess, fmt.Sprintf("Deleted %d %s.", deleted, pluralize(deleted, "recipe", "recipes")))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// handleRecipeEdit rewrites a recipe's fields plus its ingredient and step
// lists from the edit form on the detail page.
func (s *Server) handleRecipeEdit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResRecipe, id) {
		return
	}
	ctx := r.Context()

	cr, err := s.store.GetCatalogRecipe(ctx, id)
	if err != nil || cr == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.setNotify(w, NotifyDanger, "Could not read form data.")
		http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
		return
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = cr.Title
	}
	servings, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("servings")))
	prep, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("prep_minutes")))
	cook, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("cook_minutes")))

	var tags []string
	for _, t := range strings.Split(r.FormValue("tags"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}

	if err := s.store.UpdateCatalogRecipe(ctx, db.UpdateCatalogRecipeParams{
		ID:          cr.ID,
		Title:       title,
		Servings:    servings,
		PrepMinutes: prep,
		CookMinutes: cook,
		Tags:        tags,
	}); err != nil {
		s.setNotify(w, NotifyDanger, "Could not save recipe.")
		http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
		return
	}

	ings := splitLines(r.FormValue("ingredients"))
	steps := splitLines(r.FormValue("steps"))
	if err := recipes.ReplaceContent(ctx, s.store, cr.ID, ings, steps); err != nil {
		s.setNotify(w, NotifyWarning, fmt.Sprintf("Recipe saved, but ingredients/steps failed: %v", err))
	} else {
		s.setNotify(w, NotifySuccess, "Recipe updated."+s.syncRecipeToPlans(ctx, cr.ID))
	}
	http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
}

// syncRecipeToPlans carries a just-changed recipe onto the meals made from it
// (plan.SyncRecipeMeals) and refreshes the shopping list of every plan that
// cooks one. Returns what to add to the "saved" notice, "" when no current
// or upcoming plan uses the recipe.
func (s *Server) syncRecipeToPlans(ctx context.Context, recipeID int64) string {
	res, err := plan.SyncRecipeMeals(ctx, s.store, recipeID, time.Now().Format("2006-01-02"))
	if err != nil {
		log.Printf("recipe %d: sync to plans: %v", recipeID, err)
	}
	if res == nil || len(res.PlanIDs) == 0 {
		if err != nil {
			return " Planned meals using it could not be updated."
		}
		return ""
	}
	for _, planID := range res.PlanIDs {
		s.refreshShoppingList(ctx, planID)
	}
	if err != nil {
		return " Some planned meals using it could not be updated."
	}
	return fmt.Sprintf(" %d planned %s now %s it. The shopping list is updating.",
		res.Meals, pluralize(res.Meals, "meal", "meals"), pluralize(res.Meals, "uses", "use"))
}

// refreshShoppingList brings one plan's shopping list in line with its meals
// after their ingredients changed under it.
func (s *Server) refreshShoppingList(ctx context.Context, planID int64) {
	p, err := s.store.GetPlanByID(ctx, planID)
	if err != nil || p == nil {
		return
	}
	hh, err := s.store.GetHousehold(ctx, p.HouseholdID)
	if err != nil || hh == nil {
		return
	}
	// Quantity-only: lines that are already priced keep their price and are
	// rescaled, an ingredient the edit added is priced fresh (or written as an
	// estimate with no price sources), and one it removed is dropped
	// (pricing.RescaleShoppingList).
	s.repriceInBackground(planID, hh, true)
}

// handleRecipeReimport re-fetches the source page and replaces the recipe's
// ingredients and steps - repairs recipes imported before the parser fix.
func (s *Server) handleRecipeReimport(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResRecipe, id) {
		return
	}
	if err := recipes.Refresh(r.Context(), s.store, id, s.imageDir); err != nil {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Re-import failed: %v", err))
	} else {
		s.setNotify(w, NotifySuccess, "Recipe re-imported from source."+s.syncRecipeToPlans(r.Context(), id))
	}
	http.Redirect(w, r, fmt.Sprintf("/recipes/%d", id), http.StatusSeeOther)
}

// handleRecipeImageReplace accepts either an uploaded file or an image URL and
// swaps the recipe's image, deleting the previous file.
func (s *Server) handleRecipeImageReplace(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResRecipe, id) {
		return
	}
	ctx := r.Context()

	cr, err := s.store.GetCatalogRecipe(ctx, id)
	if err != nil || cr == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil && r.MultipartForm == nil {
		_ = r.ParseForm()
	}

	// A caller off the catalog page returns there; a meal page attaching a
	// photo to its matching catalog recipe wants to land back on itself.
	dest := fmt.Sprintf("/recipes/%d", id)
	if rt := r.FormValue("redirect_to"); rt != "" {
		dest = rt
	}

	// "remove" wins over any supplied source.
	if r.FormValue("remove") == "1" {
		if err := s.store.ClearCatalogRecipeImage(ctx, id); err != nil {
			s.setNotify(w, NotifyDanger, "Could not remove image.")
		} else {
			recipes.RemoveImage(s.imageDir, cr.ImagePath)
			s.setNotify(w, NotifySuccess, "Image removed.")
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}

	var newName string
	if f, fh, ferr := r.FormFile("image_file"); ferr == nil {
		defer f.Close()
		data, rerr := io.ReadAll(io.LimitReader(f, 8<<20))
		if rerr != nil {
			s.setNotify(w, NotifyDanger, "Could not read the uploaded file.")
			http.Redirect(w, r, dest, http.StatusSeeOther)
			return
		}
		newName, err = recipes.SaveImageBytes(s.imageDir, fh.Filename, data)
	} else if raw := strings.TrimSpace(r.FormValue("image_url")); raw != "" {
		newName, err = recipes.DownloadImage(ctx, raw, s.imageDir)
	} else {
		s.setNotify(w, NotifyDanger, "Choose a file or paste an image URL.")
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	if err != nil {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Image failed: %v", err))
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}

	if err := s.store.UpdateCatalogRecipe(ctx, db.UpdateCatalogRecipeParams{
		ID:          cr.ID,
		Title:       cr.Title,
		Servings:    cr.Servings,
		PrepMinutes: cr.PrepMinutes,
		CookMinutes: cr.CookMinutes,
		Tags:        cr.Tags,
		ImagePath:   newName,
	}); err != nil {
		s.setNotify(w, NotifyDanger, "Could not save the new image.")
		recipes.RemoveImage(s.imageDir, newName)
	} else {
		if cr.ImagePath != "" && cr.ImagePath != newName {
			recipes.RemoveImage(s.imageDir, cr.ImagePath)
		}
		s.setNotify(w, NotifySuccess, "Image updated.")
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// splitLines turns a textarea value into trimmed, non-empty lines.
func splitLines(v string) []string {
	var out []string
	for _, line := range strings.Split(v, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// handleRecipeImageServe serves images from the runtime imageDir.
func (s *Server) handleRecipeImageServe(w http.ResponseWriter, r *http.Request) {
	s.serveHouseholdImage(w, r, s.imageDir, db.ImageRecipe)
}
