package web

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"goeat/catalog"
	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
	"goeat/pricing"
)

// shoppingStoreGroup groups shopping list items under one store heading.
type shoppingStoreGroup struct {
	StoreName     string
	SubtotalLabel string
	Items         []shoppingLineItem
}

// shoppingLineItem is one row in the shopping list display.
type shoppingLineItem struct {
	ID          int64
	DisplayName string
	BuyLabel    string // what the recipes need: "4" | "1.5 lb"
	PackLabel   string // what that means at the store: "buy 2 × 1 lb"; "" when the same thing
	PriceLabel  string // per pack: "$2.49 / lb" | "$4.49 / 9 oz"
	TotalLabel  string // "$4.98"
	TotalCents  int64  // raw line total, for client-side spend recalculation
	BadgeClass  string // "badge-live" | "badge-cached" | "badge-manual" | "badge-estimate"
	BadgeText   string // "Live" | "Cached" | "Manual" | "Estimated"
	Checked     bool
	Meals       []mealTag // which meal(s) this line was pulled from, deduped, color-coded

	// InPantry is the "I already have this" state: the line is kept on the
	// list for reference but is not something to buy, so it is excluded from
	// the estimated total and skipped by the Home Assistant sync. Distinct
	// from Checked, which means "picked up on this trip".
	InPantry bool
	// The raw numbers behind BuyLabel (need, stock unit), so the have-it
	// dialog can prefill the quantity it will stock the pantry with.
	BuyQuantity float64
	Unit        string

	// LinkState is "linked" (green) or "unmatched" (yellow); LinkLabel is the
	// chip's tooltip. See lineLinkState.
	LinkState string
	LinkLabel string

	// Added is an item someone put on the list themselves. It gets a remove
	// button; a recipe's line does not, since a rebuild would bring it back.
	Added bool

	// PantryNote explains a quantity the pantry reduced ("1 lb already in your
	// pantry"). Empty when the pantry contributed nothing. Without it a line
	// that quietly shrank reads as a bug in the plan.
	PantryNote string

	// PriceVerdict is "good price" / "above usual" when this line's price is
	// notably off that item's own past prices at the same store, and empty
	// otherwise. Most prices are ordinary, and a badge on every line says
	// nothing - silence is the common case by design.
	PriceVerdict      string
	PriceVerdictClass string

	// Pending is true for a skeleton row pricing.SeedShoppingList wrote before
	// pricing (a live scrape or AI lookup per ingredient) has gotten to it -
	// the template renders these as a loading placeholder instead of a price.
	Pending bool
}

// mealTag is one pill on a shopping-list line naming a meal it belongs to.
// ColorClass is a stable hash of the title, so the same meal always gets the
// same color everywhere it appears on the list. MealID is the id of the meal
// the pill refers to, used by hovercard.js to show a preview on hover. Count
// is how many meals on the plan share this title (the same dish made on
// several days) - they collapse into one pill reading "Title x N", and
// MealID is then the first of them.
type mealTag struct {
	Title      string
	ColorClass string
	MealID     int64
	Count      int
}

// mealColorClass picks a pill color from the meal title deterministically, so
// repeated views (and different lines that share a meal) get a consistent
// color. It is the shared 8-hue palette every other color-scanned column uses
// - see web/pills.go.
func mealColorClass(title string) string {
	return hueClass(title)
}

type shoppingListPageData struct {
	HasPlan bool
	// HasItems is whether there is anything to show. It can be true with no
	// plan: added items do not need one.
	HasItems bool
	// CanAdd offers the "add an item" form: any list that is not a past
	// week's record, to anyone who may edit.
	CanAdd          bool
	PlanID          int64
	WeekStart       string
	TotalLabel      string // estimated total
	BudgetLabel     string
	OverBudget      bool
	Groups          []shoppingStoreGroup
	UnassignedItems []shoppingLineItem
	HALastSync      string // "5m ago" etc, from the ha_sync_map timestamps; "" if never
	ReadOnly        bool   // viewing a past/other week via ?week= or ?plan_id= - no editing

	// ActualLabel is the dollar amount of checked (bought) items. Shown
	// alongside TotalLabel so the user can see "estimated vs actual" on the
	// shopping list page itself.
	ActualLabel string
	// EstimatedLabel is the full estimated total (same as TotalLabel, kept
	// for clarity in the template).
	EstimatedLabel string

	// Pricing is true while any line is still a pending skeleton row - plan
	// generation marks the plan ready and returns before pricing (a live
	// scrape or AI lookup per ingredient) has resolved anything, so the tab
	// polls and re-renders itself while this is true. See
	// pricing.SeedShoppingList / ResolvePricing.
	Pricing bool
}

// haLastSyncLabel returns a short "5m ago"-style phrase for the most recent
// push or pull to Home Assistant for this household, or "" if it has never
// synced. Read from ha_sync_map, which is the only record of when a sync ran.
func (s *Server) haLastSyncLabel(ctx context.Context, householdID int64) string {
	rows, err := s.store.ListHASyncRows(ctx, householdID)
	if err != nil || len(rows) == 0 {
		return ""
	}
	var latest time.Time
	for _, row := range rows {
		for _, ts := range []string{row.LastPushedAt, row.LastPulledAt} {
			if ts == "" {
				continue
			}
			if t, perr := time.Parse(time.RFC3339Nano, ts); perr == nil && t.After(latest) {
				latest = t
			}
		}
	}
	if latest.IsZero() {
		return ""
	}
	return humaniseSince(time.Since(latest))
}

// handleShoppingListRedirect keeps the old /list URL working - the shopping
// list now lives as a tab on /plan.
func (s *Server) handleShoppingListRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/plan/list", http.StatusMovedPermanently)
}

// buildShoppingListView assembles the shopping-list view model for the /plan
// "Shopping list" tab. p is whichever plan handlePlanPage already resolved
// (the latest one, or a specific past week from ?week=/?plan_id=) so the two
// tabs always agree on which week they're showing; readOnly disables every
// control that would mutate it - a past week's list is a record, not a cart.
//
// past is true for a week that is over (or an archived plan), which shows only
// what was on its list then. Any other week also shows the items people added
// themselves, and does so with no plan at all. It is separate from readOnly
// because a viewer reads the current list read-only, added items included.
func (s *Server) buildShoppingListView(ctx context.Context, hh *db.Household, p *db.Plan, readOnly, past bool) shoppingListPageData {
	if p != nil && p.Status == "generating" {
		p = nil
	}
	hasPlan := p != nil
	if p == nil {
		p = &db.Plan{}
	}

	rawItems, err := s.store.ListShoppingList(ctx, hh.ID, p.ID, !past)
	if err != nil {
		log.Printf("shopping list for household %d: %v", hh.ID, err)
	}
	// Lines priced before need_quantity existed get it filled in once, so the
	// list can say "4" bananas rather than the pack-rounded "7.69".
	if !readOnly && hasPlan {
		pricing.BackfillNeed(ctx, s.store, hh.ID, p.ID, rawItems)
	}
	stores, _ := s.store.ListStores(ctx, hh.ID)
	mealTitles, _ := s.store.ListMealTitlesByIngredientID(ctx, p.ID)

	prefs, _ := s.store.GetPreferences(ctx, hh.ID)
	unitSystem := prefs.UnitSystem

	storeMap := make(map[int64]string, len(stores))
	for _, gs := range stores {
		storeMap[gs.ID] = gs.Name
	}

	// The catalog, keyed by id, so each line can say whether it resolves to a
	// real item or only to an auto-created placeholder. One query for the whole
	// list rather than a lookup per line.
	catalogItems, _ := s.store.ListItems(ctx, hh.ID)
	itemsByID := make(map[int64]*db.Item, len(catalogItems))
	for _, it := range catalogItems {
		itemsByID[it.ID] = it
	}
	verdicts := s.priceVerdicts(ctx, rawItems)

	// A user-requested stop (plan.StopPricing) can outlive the page view that
	// triggered it - the background run may still be winding down a slow
	// provider call the canceled context can't interrupt any faster. Treat
	// every line as resolved rather than showing "still pricing" again (with
	// its rows back in the loading-skeleton state) just because that request
	// beat the background goroutine to the next render.
	stopped := plan.IsPricingStopped(p.ID)
	// A reprice counts as pricing from the moment it is requested, before it
	// has seeded its pending rows.
	stillPricing := !stopped && s.isRepricing(p.ID)
	for _, item := range rawItems {
		if stopped {
			item.Pending = false
			continue
		}
		if item.Pending {
			stillPricing = true
		}
	}

	// Group items by store.
	groupIndex := make(map[int64]int)
	var groups []shoppingStoreGroup
	var unassigned []shoppingLineItem

	for _, item := range rawItems {
		line := buildLineItem(item, mealTitles, itemsByID, verdicts, unitSystem)
		if item.StoreID == nil {
			unassigned = append(unassigned, line)
			continue
		}
		sid := *item.StoreID
		if i, ok := groupIndex[sid]; ok {
			groups[i].Items = append(groups[i].Items, line)
		} else {
			groupIndex[sid] = len(groups)
			groups = append(groups, shoppingStoreGroup{
				StoreName: storeMap[sid],
				Items:     []shoppingLineItem{line},
			})
		}
	}

	total, storeSubs := summarizeLines(rawItems)
	for i, g := range groups {
		var sid int64
		for k, v := range groupIndex {
			if v == i {
				sid = k
				break
			}
		}
		groups[i].SubtotalLabel = fmt.Sprintf("$%.2f", float64(storeSubs[sid])/100)
		_ = g
	}

	// Compute actual spending from checked items.
	actualCents := int64(0)
	for _, item := range rawItems {
		if item.Checked && !item.InPantry && !item.Pending {
			actualCents += item.LineTotalCents
		}
	}

	return shoppingListPageData{
		HasPlan:         hasPlan,
		HasItems:        len(rawItems) > 0,
		CanAdd:          !readOnly && !past,
		PlanID:          p.ID,
		WeekStart:       p.WeekStart,
		TotalLabel:      fmt.Sprintf("$%.2f", float64(total)/100),
		EstimatedLabel:  fmt.Sprintf("$%.2f", float64(total)/100),
		ActualLabel:     fmt.Sprintf("$%.2f", float64(actualCents)/100),
		BudgetLabel:     fmt.Sprintf("$%.0f", float64(p.BudgetCents)/100),
		OverBudget:      total > p.BudgetCents && total > 0,
		Groups:          groups,
		UnassignedItems: unassigned,
		HALastSync:      s.haLastSyncLabel(ctx, hh.ID),
		ReadOnly:        readOnly,
		Pricing:         stillPricing,
	}
}

// summarizeLines adds up what the trip will cost, in total and per store.
//
// The total used to be read from plan.total_cents, which only UpdatePlanTotal
// writes - so every other path that changes a price (the pencil editor, a
// headcount rescale, the unpriced-list fallback) left it stale, and a list
// full of priced lines reported "$0.00 estimated total". Summing the current
// lines cannot go stale by construction.
//
// A line marked "I already have this" is excluded: it stays on the list for
// reference but is not being bought, so counting it would overstate the trip.
func summarizeLines(items []*db.ShoppingListItem) (total int64, byStore map[int64]int64) {
	byStore = make(map[int64]int64)
	for _, item := range items {
		if item.InPantry {
			continue
		}
		total += item.LineTotalCents
		if item.StoreID != nil {
			byStore[*item.StoreID] += item.LineTotalCents
		}
	}
	return total, byStore
}

func buildLineItem(item *db.ShoppingListItem, mealTitleByIngredient map[int64]db.MealRef, itemsByID map[int64]*db.Item, verdicts map[int64]priceFlag, unitSystem string) shoppingLineItem {
	var linked *db.Item
	if item.ItemID != nil {
		linked = itemsByID[*item.ItemID]
	}

	// Quantities are stored in the item's stock unit (costing.go reconciles
	// every pack into it), so labels read in that unit - not PurchaseUnit,
	// which is only the store's word for a pack ("bag", "lb") and was what
	// made a 907 g buy render as "907 lb".
	qtyUnit := lineStockUnit(item, linked)
	needQty := lineNeed(item)
	buyLabel := displayQtyLabel(needQty, qtyUnit, unitSystem)
	packLabel := linePackLabel(item, needQty, qtyUnit)
	priceLabel := linePriceLabel(item)
	totalLabel := fmt.Sprintf("$%.2f", float64(item.LineTotalCents)/100)

	badgeClass, badgeText := confidenceBadge(item.Confidence)

	state := lineLinkState(linked)
	label := "Not matched to a known item yet - click to pick one"
	if state == "linked" {
		label = "Linked to " + linked.Name
	}

	return shoppingLineItem{
		ID:                item.ID,
		DisplayName:       item.DisplayName,
		BuyLabel:          buyLabel,
		PackLabel:         packLabel,
		PriceLabel:        priceLabel,
		TotalLabel:        totalLabel,
		TotalCents:        item.LineTotalCents,
		BadgeClass:        badgeClass,
		BadgeText:         badgeText,
		Checked:           item.Checked,
		Meals:             mealTagsFor(item.MealIngredientRefs, mealTitleByIngredient),
		InPantry:          item.InPantry,
		BuyQuantity:       pricing.Round2(needQty),
		Unit:              qtyUnit,
		LinkState:         state,
		LinkLabel:         label,
		Added:             item.Added,
		PantryNote:        pantryNote(item),
		PriceVerdict:      verdicts[item.ID].Label,
		PriceVerdictClass: verdicts[item.ID].Class,
		Pending:           item.Pending,
	}
}

// priceFlag is one line's verdict against its own price history.
type priceFlag struct {
	Label string
	Class string
}

// priceVerdicts judges each priced line against that item's past prices at the
// same store.
//
// Same store only. Two shops' prices for the same thing are not comparable, so
// "cheap" measured against a blend of them would be noise dressed as a signal
// - a line at a premium grocer would read as expensive purely for being there.
//
// Lines with no item, no store, or no price are skipped: there is nothing to
// compare them against, and guessing is worse than saying nothing.
func (s *Server) priceVerdicts(ctx context.Context, lines []*db.ShoppingListItem) map[int64]priceFlag {
	out := map[int64]priceFlag{}
	// One history read per (item, store), not per line - a list routinely has
	// several lines from the same shop.
	type key struct{ item, store int64 }
	cache := map[key][]float64{}

	for _, ln := range lines {
		if ln.ItemID == nil || ln.StoreID == nil || ln.UnitPriceCents <= 0 {
			continue
		}
		k := key{*ln.ItemID, *ln.StoreID}
		prior, ok := cache[k]
		if !ok {
			entries, err := s.store.ListPriceHistory(ctx, k.item, k.store)
			if err != nil {
				cache[k] = nil
				continue
			}
			for _, e := range entries {
				prior = append(prior, unitPrice(e.PriceCents, e.AmountPerPackage))
			}
			cache[k] = prior
		}

		current := unitPrice(ln.UnitPriceCents, ln.PackSize)
		if label, class := priceVerdict(current, prior); label != "" {
			out[ln.ID] = priceFlag{Label: label, Class: class}
		}
	}
	return out
}

// pantryNote renders what the household's own stock covered on this line.
//
// Two different sentences on purpose: a line the pantry covered entirely is
// not being bought at all, and saying "2 lb already in your pantry" next to a
// quantity of zero invites the reader to work out the subtraction themselves.
func pantryNote(item *db.ShoppingListItem) string {
	if item.PantryQtyUsed <= 0 {
		return ""
	}
	unit := item.PurchaseUnit
	if unit == "" {
		unit = "on hand"
	}
	if item.InPantry {
		return fmt.Sprintf("all %s %s already in your pantry", pricing.FormatQty(item.PantryQtyUsed), unit)
	}
	note := fmt.Sprintf("%s %s already in your pantry", pricing.FormatQty(item.PantryQtyUsed), unit)
	// The quantity beside this note is what the recipes need in all, so say
	// what is left to buy rather than leave the subtraction to the reader.
	if left := item.NeedQuantity - item.PantryQtyUsed; left > 0 {
		note += fmt.Sprintf(", %s to buy", pricing.FormatQty(pricing.Round2(left)))
	}
	return note
}

// mealTagsFor resolves a shopping-list line's meal_ingredient_refs (a JSON
// []int64 of meal_ingredient ids, not meal ids) to the distinct meals they
// came from, in first-seen order. Each tag carries the meal's own id (not the
// ingredient ref) so hovercard.js fetches the right recipe. Meals that share
// a title collapse into one tag with a Count.
func mealTagsFor(refsJSON string, mealTitleByIngredient map[int64]db.MealRef) []mealTag {
	if refsJSON == "" || len(mealTitleByIngredient) == 0 {
		return nil
	}
	var refs []int64
	if err := json.Unmarshal([]byte(refsJSON), &refs); err != nil {
		return nil
	}
	seen := make(map[int64]bool, len(refs))
	byTitle := make(map[string]int, len(refs)) // normalized title -> index in tags
	var tags []mealTag
	for _, id := range refs {
		ref, ok := mealTitleByIngredient[id]
		if !ok || ref.Title == "" || seen[ref.MealID] {
			continue
		}
		seen[ref.MealID] = true
		key := strings.ToLower(strings.TrimSpace(ref.Title))
		if i, dup := byTitle[key]; dup {
			tags[i].Count++
			continue
		}
		byTitle[key] = len(tags)
		tags = append(tags, mealTag{Title: ref.Title, ColorClass: mealColorClass(ref.Title), MealID: ref.MealID, Count: 1})
	}
	return tags
}

func confidenceBadge(conf string) (class, text string) {
	switch conf {
	case "live":
		return "badge-live", "Live"
	case "cached":
		return "badge-cached", "Cached"
	case "manual":
		return "badge-manual", "Manual"
	case "scrape":
		return "badge-cached", "Scraped"
	default:
		return "badge-estimate", "Estimated"
	}
}

// handleShoppingListExport streams the current shopping list as a downloadable
// CSV (the only format for now; ?format is accepted for forward compat).
func (s *Server) handleShoppingListExport(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	p, items := s.listForRequest(ctx, hh, r)
	if p.ID == 0 && len(items) == 0 {
		http.Error(w, "nothing on the list", http.StatusNotFound)
		return
	}
	week := p.WeekStart
	if week == "" {
		week = time.Now().UTC().Format("2006-01-02")
	}
	stores, _ := s.store.ListStores(ctx, hh.ID)
	storeName := map[int64]string{}
	for _, gs := range stores {
		storeName[gs.ID] = gs.Name
	}
	itemsByID := map[int64]*db.Item{}
	if catalogItems, _ := s.store.ListItems(ctx, hh.ID); catalogItems != nil {
		for _, it := range catalogItems {
			itemsByID[it.ID] = it
		}
	}
	prefs, _ := s.store.GetPreferences(ctx, hh.ID)

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="shopping-list-%s.csv"`, week))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Store", "Item", "Buy quantity", "Unit", "Line total", "Checked"})
	for _, it := range items {
		store := "Unassigned"
		if it.StoreID != nil {
			if n := storeName[*it.StoreID]; n != "" {
				store = n
			}
		}
		checked := ""
		if it.Checked {
			checked = "yes"
		}
		// Same stock-unit / preferred-system treatment the on-screen list gets.
		var linked *db.Item
		if it.ItemID != nil {
			linked = itemsByID[*it.ItemID]
		}
		qtyUnit := lineStockUnit(it, linked)
		qty, unit := displayQtyUnit(lineNeed(it), qtyUnit, prefs.UnitSystem)
		_ = cw.Write([]string{
			store,
			it.DisplayName,
			pricing.FormatQty(qty),
			unit,
			fmt.Sprintf("%.2f", float64(it.LineTotalCents)/100),
			checked,
		})
	}
	cw.Flush()
}

func (s *Server) handleShoppingListCheck(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResShoppingItem, id) {
		return
	}
	checked := r.FormValue("checked") == "1"
	if err := s.store.CheckShoppingListItem(r.Context(), id, checked); err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	if checked {
		s.settleAdded(r, id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// settleAdded files an added item under the plan whose list it was just dealt
// with on (the request's ?week=, else the current one). Without it the item
// would drop off the list on the next load, and its cost off the week's spend.
// No plan, or one already over, leaves it where it is.
func (s *Server) settleAdded(r *http.Request, id int64) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		return
	}
	p, past := s.resolvePlanWeek(r.Context(), hh, r)
	if p == nil || past || p.Status == "generating" {
		return
	}
	if err := s.store.SettleAddedItem(r.Context(), id, p.ID); err != nil {
		log.Printf("settle added item %d on plan %d: %v", id, p.ID, err)
	}
}

// listForRequest is the list a request is about, the same one the shopping
// list tab shows for it: the plan's lines plus the added items. The plan is
// never nil; its ID is 0 when there is none.
func (s *Server) listForRequest(ctx context.Context, hh *db.Household, r *http.Request) (*db.Plan, []*db.ShoppingListItem) {
	p, past := s.resolvePlanWeek(ctx, hh, r)
	if p == nil || p.Status == "generating" {
		p = &db.Plan{}
	}
	items, err := s.store.ListShoppingList(ctx, hh.ID, p.ID, !past)
	if err != nil {
		log.Printf("shopping list for household %d: %v", hh.ID, err)
	}
	return p, items
}

// handleShoppingListAdd puts something no recipe called for on the list. It
// belongs to the household, not the plan: no meal changes, and no reprice or
// regenerate touches it (catalog.AddToList).
//
//	POST /list/items
func (s *Server) handleShoppingListAdd(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Type what to add first."})
		return
	}
	if len([]rune(name)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "That name is too long."})
		return
	}
	qty := 1.0
	if raw := strings.TrimSpace(r.FormValue("quantity")); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || !(v > 0 && v <= 100000) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Enter a quantity above 0."})
			return
		}
		qty = v
	}
	line, err := catalog.AddToList(r.Context(), s.store, hh.ID, catalog.ListAdd{
		Name: name, Quantity: qty, Unit: r.FormValue("unit"),
	})
	if err != nil {
		log.Printf("list add %q: %v", name, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "Couldn't add that."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": line.ID, "message": "Added " + name + "."})
}

// handleShoppingListRemove takes an added item off the list. A recipe's line
// is refused: the next rebuild would put it straight back.
//
//	POST /list/{id}/delete
func (s *Server) handleShoppingListRemove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
		return
	}
	if !s.owns(w, r, db.ResShoppingItem, id) {
		return
	}
	err = s.store.DeleteAddedItem(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "That comes from a recipe. Mark it as already have, or change the meal."})
		return
	}
	if err != nil {
		log.Printf("list remove %d: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "Couldn't remove that."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleShoppingListHave toggles a line's "I already have this" state.
//
// This is a different thing from the check-off box next to it. Checked means
// "picked this up on the trip"; already-have means "it is in the cupboard, do
// not buy it" - so an already-have line drops out of the estimated total and
// is skipped by the Home Assistant sync, while a checked one still counts.
//
// Turning it on also stocks the pantry, because saying you have something and
// then not having it recorded anywhere is how the pantry drifts out of date.
// The quantity comes from the request, defaulting to the amount the line was
// going to buy.
//
// It only creates a pantry row that is *missing*. CreatePantryItem's upsert
// adds to an existing quantity, so re-ticking a line the user already tracks
// would silently inflate their stock every time.
func (s *Server) handleShoppingListHave(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
		return
	}
	if !s.owns(w, r, db.ResShoppingItem, id) {
		return
	}
	have := r.FormValue("have") == "1"
	ctx := r.Context()

	if err := s.store.MarkShoppingListItemInPantry(ctx, id, have); err != nil {
		log.Printf("list have: mark %d: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "couldn't save that"})
		return
	}
	// A line marked "have" is not bought, so the plan's stored total (shown on
	// the dashboard and plan header) changes with it. The list itself sums its
	// lines live; this keeps everything else in step without a reprice.
	if row, _ := s.store.GetShoppingListItem(ctx, id); row != nil && !row.Added {
		if _, terr := pricing.RecomputePlanTotal(ctx, s.store, row.PlanID); terr != nil {
			log.Printf("list have: recompute total for plan %d: %v", row.PlanID, terr)
		}
	}
	if !have {
		// Un-ticking does not take anything back out of the pantry: you did
		// have it, and how much is left is the pantry page's business.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "have": false})
		return
	}

	line, _ := s.loadOwnedShoppingListItem(ctx, hh, id)
	if line == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "have": true})
		return
	}

	// Default to what the recipes need, in the item's own unit - not the
	// pack-rounded buy quantity under the store's pack word, which stocked
	// the pantry with "907 oz" of a 32 oz tub of yogurt.
	var linked *db.Item
	if line.ItemID != nil {
		linked, _ = s.store.GetItem(ctx, *line.ItemID)
	}
	need := lineNeed(line)
	qty := need
	if raw := strings.TrimSpace(r.FormValue("quantity")); raw != "" {
		if q, perr := strconv.ParseFloat(raw, 64); perr == nil && q > 0 {
			qty = q
		}
	}
	unit := strings.TrimSpace(r.FormValue("unit"))
	if unit == "" {
		unit = lineStockUnit(line, linked)
	}

	// Having some of it is not having it: 3 eggs against 23 needed leaves 20
	// to buy. The line stays on the list, the pantry is told what there is,
	// and a rescale takes that off what the line buys. Only judged when the
	// amount is in the line's own unit, the one the dialog offers.
	partial := qty < need && pricing.CanonUnit(unit) == pricing.CanonUnit(lineStockUnit(line, linked))
	if partial {
		if err := s.store.MarkShoppingListItemInPantry(ctx, id, false); err != nil {
			log.Printf("list have: unmark %d: %v", id, err)
		}
	} else if line.Added {
		s.settleAdded(r, id)
	}
	// rescale brings the line in step with the pantry, in the background. An
	// added item is no part of the plan being rescaled, so it is cut down to
	// what is left here.
	rescale := func() {
		if !line.Added {
			s.repriceInBackground(line.PlanID, hh, true)
			return
		}
		buy, total := need-qty, line.LineTotalCents
		if pricing.PacksBought(line) > 0 {
			packs := pricing.PacksNeeded(buy, line.PackSize)
			buy, total = float64(packs)*line.PackSize, line.UnitPriceCents*int64(packs)
		} else if line.BuyQuantity > 0 {
			total = int64(math.Round(float64(total) * buy / line.BuyQuantity))
		}
		if err := s.store.UpdateShoppingListItemQuantity(ctx, id, need, buy, line.PackSize, total, qty, false); err != nil {
			log.Printf("list have: cut down added item %d: %v", id, err)
		}
	}
	toBuy := pricing.FormatQty(pricing.Round2(need - qty))

	term := pricing.Normalize(line.DisplayName)
	existing, _ := s.store.GetPantryItemByTerm(ctx, hh.ID, term)
	if existing != nil {
		// An existing row is corrected, never added to (the upsert below
		// would): down or up to the amount just given for part of a line, and
		// only up for a whole one - saying "I have this" is no reason to
		// throw away stock the pantry counts beyond it.
		var conv []*db.UnitConversion
		if line.ItemID != nil {
			conv, _ = s.store.ListConversionsForItem(ctx, *line.ItemID)
		}
		inRowUnit, ok := qty, true
		if existing.Unit != "" && pricing.CanonUnit(existing.Unit) != pricing.CanonUnit(unit) {
			inRowUnit, ok = pricing.Convert(qty, unit, existing.Unit, conv)
		}
		changed := false
		if ok && inRowUnit > 0 && (inRowUnit > existing.QuantityOnHand || (partial && inRowUnit != existing.QuantityOnHand)) {
			if err := s.store.UpdatePantryItem(ctx, db.UpdatePantryItemParams{
				ID: existing.ID, QuantityOnHand: inRowUnit, Unit: existing.Unit,
			}); err != nil {
				log.Printf("list have: update pantry row %d: %v", existing.ID, err)
			} else {
				changed = true
			}
		}
		switch {
		case partial:
			rescale()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "have": false, "partial": true, "pantry": "existing",
				"message": fmt.Sprintf("Your pantry has %s %s of %s - %s still to buy.", pricing.FormatQty(qty), unit, existing.Name, toBuy),
			})
		case changed:
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "have": true, "pantry": "existing",
				"message": fmt.Sprintf("Your pantry now has %s %s of %s.", pricing.FormatQty(qty), unit, existing.Name),
			})
		default:
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "have": true, "pantry": "existing",
				"message": fmt.Sprintf("%s is already in your pantry - quantity left as it was.", existing.Name),
			})
		}
		return
	}

	pi, cerr := s.store.CreatePantryItem(ctx, db.CreatePantryItemParams{
		HouseholdID:    hh.ID,
		Name:           line.DisplayName,
		NormalizedTerm: term,
		QuantityOnHand: qty,
		Unit:           unit,
	})
	if cerr != nil {
		log.Printf("list have: stock pantry for %d: %v", id, cerr)
		// The line is marked either way; only the pantry write failed.
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "have": true, "pantry": "failed",
			"message": "Marked as already have, but couldn't add it to the pantry.",
		})
		return
	}
	linkPantryItem(r, s.store, hh.ID, pi)

	if partial {
		rescale()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "have": false, "partial": true, "pantry": "added",
			"message": fmt.Sprintf("Added %s %s of %s to your pantry - %s still to buy.", pricing.FormatQty(qty), unit, line.DisplayName, toBuy),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "have": true, "pantry": "added",
		"message": fmt.Sprintf("Added %s %s of %s to your pantry.", pricing.FormatQty(qty), unit, line.DisplayName),
	})
}

// ── Manual price editor (pencil icon on the shopping list) ──────────────────

type shoppingPriceStoreOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type shoppingPriceHistoryRow struct {
	PriceLabel string `json:"price_label"`
	RecordedBy string `json:"recorded_by"`
	RecordedAt string `json:"recorded_at"`
}

type shoppingPriceModalResp struct {
	OK               bool                       `json:"ok"`
	Error            string                     `json:"error,omitempty"`
	DisplayName      string                     `json:"display_name"`
	StoreID          int64                      `json:"store_id"`
	Stores           []shoppingPriceStoreOption `json:"stores"`
	PriceDollars     string                     `json:"price_dollars"`
	AmountPerPackage float64                    `json:"amount_per_package"`
	PurchaseUnit     string                     `json:"purchase_unit"`
	History          []shoppingPriceHistoryRow  `json:"history"`
}

// loadOwnedShoppingListItem returns the shopping-list line for id, or nil when
// it doesn't exist or belongs to a different household.
func (s *Server) loadOwnedShoppingListItem(ctx context.Context, hh *db.Household, id int64) (*db.ShoppingListItem, error) {
	line, err := s.store.GetShoppingListItem(ctx, id)
	if err != nil || line == nil {
		return nil, err
	}
	owned, err := s.store.HouseholdOwns(ctx, hh.ID, db.ResShoppingItem, id)
	if err != nil || !owned {
		return nil, err
	}
	return line, nil
}

// resolveLineItemID returns the catalog item already linked to a shopping list
// line, falling back to a term lookup for lines priced before items existed.
func (s *Server) resolveLineItemID(ctx context.Context, hh *db.Household, line *db.ShoppingListItem) int64 {
	if line.ItemID != nil {
		return *line.ItemID
	}
	if it, _ := s.store.GetItemByTerm(ctx, hh.ID, pricing.Normalize(line.DisplayName)); it != nil {
		return it.ID
	}
	return 0
}

// handleShoppingItemPriceGet serves the pencil-icon modal's current values plus
// recent price_history for the (item, store) pair.
func (s *Server) handleShoppingItemPriceGet(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, shoppingPriceModalResp{Error: "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, shoppingPriceModalResp{Error: "bad id"})
		return
	}
	ctx := r.Context()
	line, err := s.loadOwnedShoppingListItem(ctx, hh, id)
	if err != nil || line == nil {
		writeJSON(w, http.StatusNotFound, shoppingPriceModalResp{Error: "not found"})
		return
	}

	stores, _ := s.store.ListStores(ctx, hh.ID)
	resp := shoppingPriceModalResp{
		OK:           true,
		DisplayName:  line.DisplayName,
		PurchaseUnit: line.PurchaseUnit,
	}
	for _, gs := range stores {
		resp.Stores = append(resp.Stores, shoppingPriceStoreOption{ID: gs.ID, Name: gs.Name})
	}
	switch {
	case line.StoreID != nil:
		resp.StoreID = *line.StoreID
	case len(stores) > 0:
		resp.StoreID = stores[0].ID
	}

	if itemID := s.resolveLineItemID(ctx, hh, line); itemID != 0 && resp.StoreID != 0 {
		if pkg, _ := s.store.GetItemStorePackage(ctx, itemID, resp.StoreID); pkg != nil {
			resp.PriceDollars = fmt.Sprintf("%.2f", float64(pkg.PriceCents)/100)
			resp.AmountPerPackage = pkg.AmountPerPackage
			resp.PurchaseUnit = pkg.PurchaseUnit
		}
		hist, _ := s.store.ListPriceHistory(ctx, itemID, resp.StoreID)
		for _, h := range hist {
			resp.History = append(resp.History, shoppingPriceHistoryRow{
				PriceLabel: fmt.Sprintf("$%.2f / %s", float64(h.PriceCents)/100, h.PurchaseUnit),
				RecordedBy: h.RecordedBy,
				RecordedAt: inAppTZ(h.RecordedAt).Format("Jan 2, 2006 3:04pm"),
			})
		}
	}
	if resp.AmountPerPackage <= 0 {
		if line.PackSize > 0 {
			resp.AmountPerPackage = line.PackSize
		} else {
			resp.AmountPerPackage = 1
		}
	}
	if resp.PriceDollars == "" && line.UnitPriceCents > 0 {
		resp.PriceDollars = fmt.Sprintf("%.2f", float64(line.UnitPriceCents)/100)
	}
	if resp.PurchaseUnit == "" {
		resp.PurchaseUnit = "each"
	}
	writeJSON(w, http.StatusOK, resp)
}

// weightUnitFamily and volumeUnitFamily are the units the quick-conversions
// popup offers alongside whatever unit a line is already in - the two
// families a home cook actually swaps between, so a "2 lb" line offers
// oz/g/kg rather than also trying to express it in cups.
var (
	weightUnitFamily = []string{"g", "kg", "oz", "lb"}
	volumeUnitFamily = []string{"tsp", "tbsp", "fl-oz", "cup", "ml", "l", "pint", "quart", "gallon"}
)

// quickConversion is one row in the conversions popup.
type quickConversion struct {
	Label string `json:"label"`
}

// quickConversions expresses qty/unit in every other unit of its family
// (weight or volume - a count-like unit such as "each" or "package" has no
// family and gets nothing back). extra carries this item's own conversions
// (e.g. "1 each = 50 g") layered on top of the builtin metric/imperial graph.
func quickConversions(qty float64, unit string, extra []*db.UnitConversion) []quickConversion {
	u := pricing.CanonUnit(unit)
	family := weightUnitFamily
	inFamily := false
	for _, f := range family {
		if f == u {
			inFamily = true
			break
		}
	}
	if !inFamily {
		family = volumeUnitFamily
		for _, f := range family {
			if f == u {
				inFamily = true
				break
			}
		}
	}
	if !inFamily {
		return nil
	}

	var out []quickConversion
	for _, target := range family {
		if target == u {
			continue
		}
		converted, ok := pricing.Convert(qty, unit, target, extra)
		if !ok || converted <= 0 {
			continue
		}
		out = append(out, quickConversion{Label: qtyLabel(converted, target)})
	}
	return out
}

// handleShoppingItemConversions serves the ruler-icon popup's quick
// conversions for one shopping-list line - "2 lb" hovered/tapped shows
// "32 oz", "907 g", "0.91 kg" alongside it.
//
//	GET /list/{id}/conversions
func (s *Server) handleShoppingItemConversions(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
		return
	}
	ctx := r.Context()
	line, err := s.loadOwnedShoppingListItem(ctx, hh, id)
	if err != nil || line == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}

	unit := line.PurchaseUnit
	qty := line.BuyQuantity
	itemID := s.resolveLineItemID(ctx, hh, line)
	var extra []*db.UnitConversion
	if itemID != 0 {
		if it, _ := s.store.GetItem(ctx, itemID); it != nil {
			unit = lineStockUnit(line, it)
		}
		extra, _ = s.store.ListConversionsForItem(ctx, itemID)
	}

	resp := map[string]any{"ok": true, "qty": qtyLabel(qty, unit)}
	if qty > 0 && unit != "" {
		resp["conversions"] = quickConversions(qty, unit, extra)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleShoppingItemPriceSet saves a manually entered price for the item this
// line resolves to (creating the catalog item on first use), records it to
// price_history via UpsertItemStorePackage, and patches the line itself so the
// shopping list reflects it without a full re-price of the plan.
func (s *Server) handleShoppingItemPriceSet(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
		return
	}
	ctx := r.Context()
	line, err := s.loadOwnedShoppingListItem(ctx, hh, id)
	if err != nil || line == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}

	var body struct {
		StoreID          int64   `json:"store_id"`
		PriceDollars     string  `json:"price_dollars"`
		AmountPerPackage float64 `json:"amount_per_package"`
		PurchaseUnit     string  `json:"purchase_unit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad request body"})
		return
	}
	if body.StoreID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "choose a store"})
		return
	}
	if !s.owns(w, r, db.ResStore, body.StoreID) {
		return
	}
	priceCents := parseDollarsToCents(body.PriceDollars)
	if priceCents <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "enter a positive price"})
		return
	}
	amt := body.AmountPerPackage
	if amt <= 0 {
		amt = 1
	}
	unit := strings.TrimSpace(body.PurchaseUnit)
	if unit == "" {
		unit = "each"
	}

	item, err := s.store.GetItem(ctx, s.resolveLineItemID(ctx, hh, line))
	if err != nil || item == nil {
		item, err = catalog.EnsureItem(ctx, s.store, hh.ID, line.DisplayName)
	}
	if err != nil || item == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not resolve item"})
		return
	}

	user := ""
	if u := middleware.UserFromCtx(r); u != nil {
		user = u.Username
	}
	if err := s.store.UpsertItemStorePackage(ctx, db.UpsertItemStorePackageParams{
		ItemID:           item.ID,
		StoreID:          body.StoreID,
		PurchaseUnit:     unit,
		AmountPerPackage: amt,
		PriceCents:       priceCents,
		UpdatedBy:        user,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not save price"})
		return
	}

	// Re-derive this line's pack size in the item's stock unit so future
	// display stays consistent with the costing chain's own math (§6.4).
	conv, _ := s.store.ListConversionsForItem(ctx, item.ID)
	packSize, ok := pricing.Convert(amt, unit, lineStockUnit(line, item), conv)
	if !ok || packSize <= 0 {
		packSize = amt
	}
	needed := line.BuyQuantity
	purchaseUnit := unit
	var packAmount float64
	var packUnit string
	if line.Added {
		// Its quantity stays in the unit it was added in, with the package
		// kept beside it - and is worked out from what was asked for, not from
		// an earlier price's rounding up to whole packs.
		needed = line.NeedQuantity - line.PantryQtyUsed
		purchaseUnit = line.PurchaseUnit
		packAmount, packUnit = amt, unit
	}
	if needed <= 0 {
		needed = packSize
	}
	packs := pricing.PacksNeeded(needed, packSize)

	storeID := body.StoreID
	itemID := item.ID
	if err := s.store.UpdateShoppingListItemPrice(ctx, db.UpdateShoppingListItemPriceParams{
		ID:             line.ID,
		StoreID:        &storeID,
		ItemID:         &itemID,
		BuyQuantity:    float64(packs) * packSize,
		PackSize:       packSize,
		PurchaseUnit:   purchaseUnit,
		PackAmount:     packAmount,
		PackUnit:       packUnit,
		UnitPriceCents: priceCents,
		LineTotalCents: priceCents * int64(packs),
		PriceSource:    "manual",
		Confidence:     pricing.ConfidenceManual,
		PantryQtyUsed:  line.PantryQtyUsed,
		InPantry:       line.InPantry,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not update shopping list line"})
		return
	}

	updated, _ := s.store.GetShoppingListItem(ctx, line.ID)
	storeName := ""
	if stores, _ := s.store.ListStores(ctx, hh.ID); stores != nil {
		for _, gs := range stores {
			if gs.ID == body.StoreID {
				storeName = gs.Name
				break
			}
		}
	}
	resp := map[string]any{"ok": true, "store_name": storeName}
	if updated != nil {
		mealTitles, _ := s.store.ListMealTitlesByIngredientID(ctx, updated.PlanID)
		// Only this line's own item is needed here, not the whole catalog.
		itemsByID := map[int64]*db.Item{}
		if updated.ItemID != nil {
			if it, _ := s.store.GetItem(ctx, *updated.ItemID); it != nil {
				itemsByID[it.ID] = it
			}
		}
		prefs, _ := s.store.GetPreferences(ctx, hh.ID)
		resp["line"] = buildLineItem(updated, mealTitles, itemsByID, s.priceVerdicts(ctx, []*db.ShoppingListItem{updated}), prefs.UnitSystem)
	}
	writeJSON(w, http.StatusOK, resp)
}
