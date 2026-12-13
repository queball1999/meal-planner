package web

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"goeat/catalog"
	"goeat/db"
	"goeat/middleware"
	"goeat/pricing"
)

// pantryRow adds the catalog item's photo to a pantry row for display - a
// pantry list of dozens of ingredients reads a lot faster with a thumbnail per
// row than with names alone, matching the catalog and recipe lists.
type pantryRow struct {
	*db.PantryItem
	ImageURL string
}

type pantryPageData struct {
	Items    []pantryRow
	FilterQ  string
	Filtered bool
	Page     Pagination
	// Total is every pantry row in the household, filter or not - what
	// "Delete all" deletes.
	Total int
}

func (s *Server) handlePantryPage(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, _ := s.store.FilterPantryItems(ctx, hh.ID, q)
	total := len(items)
	if q != "" {
		all, _ := s.store.ListPantryItems(ctx, hh.ID)
		total = len(all)
	}
	items, page := paginate(r, items)

	// One catalog read for the whole page rather than a lookup per row.
	catalogItems, _ := s.store.ListItems(ctx, hh.ID)
	itemsByID := make(map[int64]*db.Item, len(catalogItems))
	for _, it := range catalogItems {
		itemsByID[it.ID] = it
	}
	rows := make([]pantryRow, len(items))
	for i, pi := range items {
		var linked *db.Item
		if pi.ItemID != nil {
			linked = itemsByID[*pi.ItemID]
		}
		// Viewing the pantry list is "viewing these items directly" - queue an
		// immediate fetch for whichever ones are missing a photo, same as the
		// items catalog page and an item's own detail page already do. Only
		// the page actually shown (post-pagination via `items` above), not
		// every pantry row in the household.
		s.lazyFetchItemImage(ctx, linked)
		rows[i] = pantryRow{PantryItem: pi, ImageURL: itemImageURL(linked)}
	}

	s.render(w, r, "pantry", pantryPageData{Items: rows, FilterQ: q, Filtered: q != "", Page: page, Total: total})
}

func (s *Server) handlePantryAdd(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}

	rawName := strings.TrimSpace(r.FormValue("name"))
	if rawName == "" {
		s.setNotify(w, NotifyDanger, "Ingredient name is required.")
		http.Redirect(w, r, "/pantry", http.StatusSeeOther)
		return
	}

	qtyStr := strings.TrimSpace(r.FormValue("quantity"))
	qty, _ := strconv.ParseFloat(qtyStr, 64)
	if qty <= 0 {
		qty = 1
	}
	unit := strings.TrimSpace(r.FormValue("unit"))
	if unit == "" {
		unit = "each"
	}

	normalized := pricing.Normalize(rawName)
	pi, err := s.store.CreatePantryItem(r.Context(), db.CreatePantryItemParams{
		HouseholdID:    hh.ID,
		Name:           rawName,
		NormalizedTerm: normalized,
		QuantityOnHand: qty,
		Unit:           unit,
	})
	if err != nil {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Error saving pantry item: %v", err))
	} else {
		linkPantryItem(r, s.store, hh.ID, pi)
		s.setNotify(w, NotifySuccess, fmt.Sprintf("%q added to pantry.", rawName))
	}
	http.Redirect(w, r, "/pantry", http.StatusSeeOther)
}

// handlePantryUpdate sets one pantry row's quantity and/or unit - the inline
// -/+ buttons and unit dropdown on the Pantry page. Fields left out keep their
// current value. Replies with JSON so the page can update in place; zero is
// allowed (an emptied row stays as a known item).
func (s *Server) handlePantryUpdate(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResPantryItem, id) {
		return
	}
	ctx := r.Context()

	var cur *db.PantryItem
	if all, lerr := s.store.ListPantryItems(ctx, hh.ID); lerr == nil {
		for _, pi := range all {
			if pi.ID == id {
				cur = pi
				break
			}
		}
	}
	if cur == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "item not found"})
		return
	}

	qty, unit := cur.QuantityOnHand, cur.Unit
	if raw := strings.TrimSpace(r.FormValue("quantity")); raw != "" {
		v, perr := strconv.ParseFloat(raw, 64)
		if perr != nil || v < 0 || v > 1e6 || math.IsNaN(v) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Quantity must be a number, zero or more."})
			return
		}
		qty = pricing.Round2(v)
	}
	if u := strings.TrimSpace(r.FormValue("unit")); u != "" {
		unit = u
	}

	if err := s.store.UpdatePantryItem(ctx, db.UpdatePantryItemParams{ID: id, QuantityOnHand: qty, Unit: unit}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "couldn't save that change"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "quantity": qty, "unit": unit})
}

func (s *Server) handlePantryDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResPantryItem, id) {
		return
	}
	err = s.store.DeletePantryItem(r.Context(), id)
	// The generate dialog deletes rows in place with fetch and wants to know
	// it worked; the Pantry page's form posts still get the redirect.
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		if err != nil {
			log.Printf("pantry delete %d: %v", id, err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "couldn't delete that item"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	http.Redirect(w, r, "/pantry", http.StatusSeeOther)
}

// handlePantryBulk deletes the pantry rows ticked on the Pantry page. Each id
// is checked against the active household (HouseholdOwns); one that isn't
// ours is skipped, not an error, so a stale tab can't fail the whole batch.
//
//	POST /pantry/bulk  {action=delete, ids...}
func (s *Server) handlePantryBulk(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	back := pantryReturnURL(r)
	if err := r.ParseForm(); err != nil || r.FormValue("action") != "delete" {
		s.setNotify(w, NotifyDanger, "That isn't something that can be done to pantry items.")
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
		if ok, err := s.store.HouseholdOwns(ctx, hh.ID, db.ResPantryItem, id); err != nil || !ok {
			continue
		}
		if err := s.store.DeletePantryItem(ctx, id); err != nil {
			log.Printf("pantry bulk delete: item %d: %v", id, err)
			continue
		}
		deleted++
	}
	if deleted == 0 {
		s.setNotify(w, NotifyWarning, "No pantry items were deleted.")
	} else {
		s.setNotify(w, NotifySuccess, fmt.Sprintf("Deleted %d pantry %s.", deleted, pluralize(deleted, "item", "items")))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// handlePantryPurge empties the household's pantry, for starting the week's
// stock count over.
//
//	POST /pantry/purge
func (s *Server) handlePantryPurge(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if err := s.store.DeleteAllPantryItemsForHousehold(r.Context(), hh.ID); err != nil {
		log.Printf("pantry purge household=%d: %v", hh.ID, err)
		s.setNotify(w, NotifyDanger, "Couldn't empty the pantry. Try again.")
	} else {
		s.setNotify(w, NotifySuccess, "Pantry emptied.")
	}
	http.Redirect(w, r, "/pantry", http.StatusSeeOther)
}

// pantryReturnURL sends a bulk action back to the filtered page it came from
// (same rule as recipesReturnURL).
func pantryReturnURL(r *http.Request) string {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Path != "/pantry" || ref.RawQuery == "" {
		return "/pantry"
	}
	return "/pantry?" + ref.RawQuery
}

// handlePantryStock is called from the shopping list when a user wants to move
// a checked item into the pantry. It marks the shopping list item in_pantry and
// upserts a pantry_item with the bought quantity.
func (s *Server) handlePantryStock(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Error(w, "no household", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResPantryItem, id) {
		return
	}
	ctx := r.Context()

	// Load shopping list item to get display name + quantity.
	plan, _ := s.store.GetLatestPlan(ctx, hh.ID)
	if plan == nil {
		http.Error(w, "no plan", http.StatusNotFound)
		return
	}
	items, _ := s.store.ListShoppingListItems(ctx, plan.ID)
	var target *db.ShoppingListItem
	for _, item := range items {
		if item.ID == id {
			target = item
			break
		}
	}
	if target == nil {
		http.Error(w, "item not found", http.StatusNotFound)
		return
	}

	_ = s.store.MarkShoppingListItemInPantry(ctx, id, true)

	normalized := pricing.Normalize(target.DisplayName)
	pi, _ := s.store.CreatePantryItem(ctx, db.CreatePantryItemParams{
		HouseholdID:    hh.ID,
		Name:           target.DisplayName,
		NormalizedTerm: normalized,
		// BuyQuantity is already the total amount in purchase units (costing
		// stores packs x pack_size), so multiplying by the pack size again
		// stocked the pantry with several times what was bought.
		QuantityOnHand: target.BuyQuantity,
		Unit:           target.PurchaseUnit,
	})
	linkPantryItem(r, s.store, hh.ID, pi)

	w.WriteHeader(http.StatusNoContent)
}

// linkPantryItem ensures a catalog item for a freshly upserted pantry row and
// records the item_id. Best-effort: catalog linkage never blocks a pantry save.
func linkPantryItem(r *http.Request, store db.Store, householdID int64, pi *db.PantryItem) {
	if pi == nil {
		return
	}
	it, err := catalog.EnsureItem(r.Context(), store, householdID, pi.Name)
	if err != nil || it == nil {
		return
	}
	id := it.ID
	_ = store.SetPantryItemItem(r.Context(), pi.ID, &id)
}
