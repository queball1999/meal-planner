package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"goeat/db"
	"goeat/plan"
	"goeat/pricing"
)

func waitReprice(t *testing.T, f *rbacFixture, planID int64) {
	t.Helper()
	for i := 0; f.srv.isRepricing(planID); i++ {
		if i > 500 {
			t.Fatal("reprice did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func addItem(t *testing.T, f *rbacFixture, form url.Values) int64 {
	t.Helper()
	w := f.do("alice", "POST", "/list/items", form)
	var d struct {
		OK bool  `json:"ok"`
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || !d.OK {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	return d.ID
}

// The fixture's only plan is long over, so the current week has none: an item
// can still be added, shown, shopped, exported and removed.
func TestAddedItemNeedsNoPlan(t *testing.T) {
	f := newRBACFixture(t)
	id := addItem(t, f, url.Values{"name": {"Paper towels"}, "quantity": {"2"}, "unit": {"package"}})

	for _, path := range []string{"/plan/list", "/plan/list/fragment", "/list/shop", "/list/export"} {
		for _, user := range []string{"alice", "vera"} {
			if w := f.do(user, "GET", path, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Paper towels") {
				t.Errorf("%s as %s: %d, item missing", path, user, w.Code)
			}
		}
	}
	if w := f.do("alice", "GET", "/plan/list?week=2026-09-27", nil); strings.Contains(w.Body.String(), "Paper towels") {
		t.Error("an open item leaked onto a past week's list")
	}

	// Ticked with no plan to file it under, it stays in view.
	f.do("alice", "POST", fmt.Sprintf("/list/%d/check", id), url.Values{"checked": {"1"}})
	if w := f.do("alice", "GET", "/list/shop", nil); !strings.Contains(w.Body.String(), "instore-row--checked") {
		t.Error("ticked item vanished from shopping mode")
	}

	if w := f.do("vera", "POST", "/list/items", url.Values{"name": {"x"}}); w.Code != http.StatusForbidden {
		t.Errorf("viewer add: %d, want 403", w.Code)
	}
	if w := f.do("bob", "POST", fmt.Sprintf("/list/%d/delete", id), nil); w.Code == http.StatusOK {
		t.Error("another household removed the item")
	}
	if w := f.do("alice", "POST", fmt.Sprintf("/list/%d/delete", id), nil); w.Code != http.StatusOK {
		t.Errorf("remove: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []url.Values{{"name": {" "}}, {"name": {"x"}, "quantity": {"-1"}}, {"name": {"x"}, "quantity": {"NaN"}}} {
		if w := f.do("alice", "POST", "/list/items", bad); w.Code != http.StatusBadRequest {
			t.Errorf("add %v: %d, want 400", bad, w.Code)
		}
	}
}

// Nothing that happens to a plan touches an added item, and an added item
// never shows up in what the plan is costed on.
func TestAddedItemSurvivesPlanChanges(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	start, _ := plan.WeekBounds(time.Now().UTC(), f.srv.cfg.WeekStartDay)
	newPlan := func() *db.Plan {
		t.Helper()
		p, err := f.store.CreatePlan(ctx, db.CreatePlanParams{HouseholdID: f.a.hh.ID, WeekStart: start.Format("2006-01-02"),
			WeekEnd: start.AddDate(0, 0, 6).Format("2006-01-02"), BudgetCents: 10000})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.UpdatePlanStatus(ctx, p.ID, "ready"); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := newPlan()
	m, err := f.store.CreateMeal(ctx, db.CreateMealParams{PlanID: p.ID, Day: p.WeekStart, Slot: "dinner", Title: "Eggs", Effort: "quick", Servings: 2, CookedPortions: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.CreateMealIngredient(ctx, db.CreateMealIngredientParams{MealID: m.ID, Name: "eggs", Quantity: 4, Unit: "each", NormalizedTerm: pricing.Normalize("eggs")}); err != nil {
		t.Fatal(err)
	}
	if _, err := pricing.EnsureShoppingList(ctx, f.store, p.ID, f.a.hh); err != nil {
		t.Fatal(err)
	}

	// Eggs of their own, beside the recipe's: two separate lines.
	open := addItem(t, f, url.Values{"name": {"eggs"}, "quantity": {"12"}})
	bought := addItem(t, f, url.Values{"name": {"Candles"}})
	f.do("alice", "POST", fmt.Sprintf("/list/%d/check", bought), url.Values{"checked": {"1"}})

	has := func(planID int64) map[int64]bool {
		t.Helper()
		rows, err := f.store.ListShoppingList(ctx, f.a.hh.ID, planID, true)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64]bool{}
		for _, r := range rows {
			out[r.ID] = true
		}
		return out
	}

	if w := f.do("alice", "POST", "/plan/list/rebuild", nil); w.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", w.Code, w.Body.String())
	}
	waitReprice(t, f, p.ID)
	if _, err := pricing.SeedShoppingList(ctx, f.store, p.ID, f.a.hh); err != nil { // a full reprice's wipe
		t.Fatal(err)
	}
	if got := has(p.ID); !got[open] || !got[bought] || len(got) != 3 {
		t.Errorf("after rebuild and reprice: %v, want both added items and the recipe's eggs", got)
	}
	planLines, _ := f.store.ListShoppingListItems(ctx, p.ID)
	if len(planLines) != 1 || planLines[0].NeedQuantity != 4 {
		t.Errorf("plan lines = %+v, want just the recipe's 4 eggs", planLines)
	}
	if w := f.do("alice", "POST", fmt.Sprintf("/list/%d/delete", planLines[0].ID), nil); w.Code != http.StatusConflict {
		t.Errorf("removing a recipe line: %d, want 409", w.Code)
	}

	// Regenerated, then deleted: still to buy. The bought one stays with the
	// week it was bought in.
	next := newPlan()
	if got := has(next.ID); !got[open] || got[bought] {
		t.Errorf("on a new plan: %v, want only the open item carried over", got)
	}
	for _, id := range []int64{p.ID, next.ID} {
		if err := f.store.DeletePlan(ctx, f.a.hh.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := has(0); !got[open] || len(got) != 1 {
		t.Errorf("after deleting the plans: %v, want the open item", got)
	}
}

// Having some of an added item leaves the rest to buy, and a price set on one
// keeps its own unit.
func TestAddedItemHaveAndPrice(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	id := addItem(t, f, url.Values{"name": {"toilet rolls"}, "quantity": {"12"}})

	r := f.doJSON("alice", fmt.Sprintf("/list/%d/price", id),
		fmt.Sprintf(`{"store_id":%d,"price_dollars":"5.00","amount_per_package":6,"purchase_unit":"each"}`, f.a.store.ID))
	if r.Code != http.StatusOK {
		t.Fatalf("price: %d %s", r.Code, r.Body.String())
	}
	ln, _ := f.store.GetShoppingListItem(ctx, id)
	if ln.LineTotalCents != 1000 || ln.PurchaseUnit != "each" || linePackLabel(ln, 12, "each") != "buy 2 packs of 6" {
		t.Errorf("priced line = %+v", ln)
	}

	w := f.do("alice", "POST", fmt.Sprintf("/list/%d/have", id), url.Values{"have": {"1"}, "quantity": {"8"}, "unit": {"each"}})
	if !strings.Contains(w.Body.String(), "4 still to buy") {
		t.Errorf("have: %s", w.Body.String())
	}
	ln, _ = f.store.GetShoppingListItem(ctx, id)
	if ln.InPantry || ln.PantryQtyUsed != 8 || ln.LineTotalCents != 500 {
		t.Errorf("after having 8: %+v, want one pack left to buy", ln)
	}

	// The next one added is priced from that package without being asked.
	again, _ := f.store.GetShoppingListItem(ctx, addItem(t, f, url.Values{"name": {"toilet rolls"}, "quantity": {"6"}}))
	if again.LineTotalCents != 500 || again.StoreID == nil || *again.StoreID != f.a.store.ID {
		t.Errorf("known price not used: %+v", again)
	}
}

func (f *rbacFixture) doJSON(user, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(f.cookies[user])
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}
