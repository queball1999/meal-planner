package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"goeat/db"
	"goeat/pricing"
)

func addPantry(t *testing.T, store db.Store, hh *db.Household, name string) *db.PantryItem {
	t.Helper()
	pi, err := store.CreatePantryItem(context.Background(), db.CreatePantryItemParams{
		HouseholdID: hh.ID, Name: name, NormalizedTerm: pricing.Normalize(name), QuantityOnHand: 1, Unit: "each",
	})
	if err != nil {
		t.Fatal(err)
	}
	return pi
}

// Bulk delete removes the ticked rows of the active household only: an id
// from another household is skipped, not deleted.
func TestPantryBulkDeleteSkipsForeignRows(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	eggs := addPantry(t, f.store, f.a.hh, "eggs")
	milk := addPantry(t, f.store, f.a.hh, "milk")
	keep := addPantry(t, f.store, f.a.hh, "rice")
	foreign := addPantry(t, f.store, f.b.hh, "flour")

	w := f.do("alice", "POST", "/pantry/bulk", url.Values{
		"action": {"delete"},
		"ids":    {fmt.Sprint(eggs.ID), fmt.Sprint(milk.ID), fmt.Sprint(foreign.ID)},
	})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	left, _ := f.store.ListPantryItems(ctx, f.a.hh.ID)
	if len(left) != 1 || left[0].ID != keep.ID {
		t.Errorf("household A pantry = %d rows, want only rice", len(left))
	}
	other, _ := f.store.ListPantryItems(ctx, f.b.hh.ID)
	if len(other) != 1 {
		t.Errorf("household B lost its pantry row to A's bulk delete")
	}
}

// Delete all empties the active household's pantry and nobody else's; a
// viewer can't do it.
func TestPantryPurge(t *testing.T) {
	f := newRBACFixture(t)
	ctx := context.Background()
	addPantry(t, f.store, f.a.hh, "eggs")
	addPantry(t, f.store, f.a.hh, "milk")
	addPantry(t, f.store, f.b.hh, "flour")

	if w := f.do("vera", "POST", "/pantry/purge", nil); w.Code != http.StatusForbidden {
		t.Errorf("viewer purge status = %d, want 403", w.Code)
	}
	if w := f.do("alice", "POST", "/pantry/purge", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if left, _ := f.store.ListPantryItems(ctx, f.a.hh.ID); len(left) != 0 {
		t.Errorf("household A has %d pantry rows after purge, want 0", len(left))
	}
	if other, _ := f.store.ListPantryItems(ctx, f.b.hh.ID); len(other) != 1 {
		t.Errorf("household B pantry = %d rows, want 1", len(other))
	}
}
