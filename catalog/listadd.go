package catalog

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"

	"goeat/db"
	"goeat/pricing"
)

// ListAdd is something a person wants on the shopping list that no recipe
// called for.
type ListAdd struct {
	Name       string
	Quantity   float64 // 0 means 1
	Unit       string  // "" means each
	PriceCents int64   // for one Unit; 0 means not known
}

// AddToList puts an item on the household's shopping list. The line belongs
// to the household, not to a meal plan (db.ShoppingListItem.Added), so it
// needs no plan to exist and no plan change touches it.
//
// The name is linked to a catalog item like any ingredient's, which is what
// puts it in the right aisle and lets a saved package price fill in the cost.
// No price source is asked for one: this answers a button press.
func AddToList(ctx context.Context, store db.Store, householdID int64, a ListAdd) (*db.ShoppingListItem, error) {
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, fmt.Errorf("name an item to add")
	}
	if a.Quantity <= 0 {
		a.Quantity = 1
	}
	unit := strings.TrimSpace(a.Unit)
	if unit == "" {
		unit = "each"
	}

	line := db.CreateShoppingListItemParams{
		HouseholdID:    householdID,
		DisplayName:    name,
		BuyQuantity:    a.Quantity,
		PackSize:       1,
		NeedQuantity:   a.Quantity,
		PurchaseUnit:   unit,
		UnitPriceCents: a.PriceCents,
		LineTotalCents: int64(math.Round(float64(a.PriceCents) * a.Quantity)),
		PriceSource:    "manual",
		Confidence:     pricing.ConfidenceManual,
	}
	item, err := EnsureItem(ctx, store, householdID, name)
	if err != nil {
		// An unlinked line is still a line; losing the item is worse.
		log.Printf("add to list: link %q: %v", name, err)
	}
	if item != nil {
		line.ItemID = &item.ID
	}
	if a.PriceCents <= 0 {
		line.PriceSource, line.Confidence = "estimate", pricing.ConfidenceEstimate
		if item != nil {
			priceFromPackage(ctx, store, item.ID, &line)
		}
	}
	return store.CreateShoppingListItem(ctx, line)
}

// priceFromPackage prices a line from how the item is already known to be sold
// - the preferred store's package if it has one, else the first that fits.
func priceFromPackage(ctx context.Context, store db.Store, itemID int64, line *db.CreateShoppingListItemParams) {
	pkgs, err := store.ListPackagesForItem(ctx, itemID)
	if err != nil {
		log.Printf("add to list: packages for item %d: %v", itemID, err)
		return
	}
	conv, _ := store.ListConversionsForItem(ctx, itemID)
	done := false
	for _, pkg := range pkgs {
		if pkg.PriceCents <= 0 || (done && !pkg.Preferred) {
			continue
		}
		size, ok := pricing.Convert(pkg.AmountPerPackage, pkg.PurchaseUnit, line.PurchaseUnit, conv)
		amount, packUnit := pkg.AmountPerPackage, pkg.PurchaseUnit
		if !ok || size <= 0 {
			if pricing.CanonUnit(line.PurchaseUnit) != "each" {
				continue
			}
			// "1 milk" against a gallon jug: one of it is one package.
			size, amount, packUnit = 1, 1, "each"
		}
		packs := pricing.PacksNeeded(line.NeedQuantity, size)
		storeID := pkg.StoreID
		line.StoreID = &storeID
		line.PackSize = size
		line.PackAmount, line.PackUnit = amount, packUnit
		line.BuyQuantity = float64(packs) * size
		line.UnitPriceCents = pkg.PriceCents
		line.LineTotalCents = pkg.PriceCents * int64(packs)
		line.PriceSource, line.Confidence = "cache", pricing.ConfidenceCached
		done = true
		if pkg.Preferred {
			return
		}
	}
}
