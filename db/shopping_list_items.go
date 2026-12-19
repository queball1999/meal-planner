package db

import (
	"context"
	"database/sql"
	"errors"
)

func (s *store) CreateShoppingListItem(ctx context.Context, p CreateShoppingListItemParams) (*ShoppingListItem, error) {
	var planID, householdID interface{}
	if p.PlanID != 0 {
		planID = p.PlanID
	}
	if p.HouseholdID != 0 {
		householdID = p.HouseholdID
	}
	var storeID interface{}
	if p.StoreID != nil {
		storeID = *p.StoreID
	}
	var itemID interface{}
	if p.ItemID != nil {
		itemID = *p.ItemID
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO shopping_list_items
			(plan_id, household_id, store_id, item_id, meal_ingredient_refs, display_name,
			 buy_quantity, pack_size, purchase_unit,
			 unit_price_cents, line_total_cents, price_source, confidence,
			 pantry_qty_used, in_pantry, pending, need_quantity, pack_amount, pack_unit)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		planID, householdID, storeID, itemID, p.MealIngredientRefs, p.DisplayName,
		p.BuyQuantity, p.PackSize, p.PurchaseUnit,
		p.UnitPriceCents, p.LineTotalCents, p.PriceSource, p.Confidence,
		p.PantryQtyUsed, boolInt(p.InPantry), boolInt(p.Pending), p.NeedQuantity,
		p.PackAmount, p.PackUnit,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	item := &ShoppingListItem{
		ID:                 id,
		PlanID:             p.PlanID,
		Added:              p.HouseholdID != 0,
		StoreID:            p.StoreID,
		ItemID:             p.ItemID,
		MealIngredientRefs: p.MealIngredientRefs,
		DisplayName:        p.DisplayName,
		BuyQuantity:        p.BuyQuantity,
		PackSize:           p.PackSize,
		PurchaseUnit:       p.PurchaseUnit,
		UnitPriceCents:     p.UnitPriceCents,
		LineTotalCents:     p.LineTotalCents,
		PriceSource:        p.PriceSource,
		Confidence:         p.Confidence,
		PantryQtyUsed:      p.PantryQtyUsed,
		InPantry:           p.InPantry,
		Pending:            p.Pending,
		NeedQuantity:       p.NeedQuantity,
		PackAmount:         p.PackAmount,
		PackUnit:           p.PackUnit,
	}
	return item, nil
}

// shoppingItemColumns is what scanShoppingItem reads, in order.
const shoppingItemColumns = `id, COALESCE(plan_id, 0), household_id IS NOT NULL, store_id, item_id,
	meal_ingredient_refs, display_name, buy_quantity, pack_size, purchase_unit,
	unit_price_cents, line_total_cents, price_source, confidence, checked, in_pantry,
	pantry_qty_used, pending, pack_amount, pack_unit, need_quantity`

func scanShoppingItem(scan func(...any) error) (*ShoppingListItem, error) {
	var item ShoppingListItem
	var added, checked, inPantry, pending int
	if err := scan(
		&item.ID, &item.PlanID, &added, &item.StoreID, &item.ItemID,
		&item.MealIngredientRefs, &item.DisplayName, &item.BuyQuantity, &item.PackSize, &item.PurchaseUnit,
		&item.UnitPriceCents, &item.LineTotalCents, &item.PriceSource, &item.Confidence, &checked, &inPantry,
		&item.PantryQtyUsed, &pending, &item.PackAmount, &item.PackUnit, &item.NeedQuantity,
	); err != nil {
		return nil, err
	}
	item.Added = added != 0
	item.Checked = checked != 0
	item.InPantry = inPantry != 0
	item.Pending = pending != 0
	return &item, nil
}

func (s *store) queryShoppingItems(ctx context.Context, where string, args ...any) ([]*ShoppingListItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+shoppingItemColumns+`
		FROM shopping_list_items WHERE `+where+`
		ORDER BY store_id, display_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*ShoppingListItem
	for rows.Next() {
		item, err := scanShoppingItem(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListShoppingListItems returns only the lines a plan's recipes produced. It
// is what pricing, rescaling and budget repair work on, so nothing a person
// added to the list can be repriced, dropped or counted against the meals.
// Anything that shows or shops the list wants ListShoppingList instead.
func (s *store) ListShoppingListItems(ctx context.Context, planID int64) ([]*ShoppingListItem, error) {
	return s.queryShoppingItems(ctx, `plan_id = ? AND household_id IS NULL`, planID)
}

// ListShoppingList returns the whole list to shop from: the plan's lines, the
// added items settled on that plan, and - when withOpen is set - every added
// item the household has still to buy. withOpen is false for a past plan,
// whose list is a record. planID 0 means no plan: just the added items, with
// the ticked ones kept in view since there is no plan for them to settle on.
func (s *store) ListShoppingList(ctx context.Context, householdID, planID int64, withOpen bool) ([]*ShoppingListItem, error) {
	switch {
	case planID == 0 && !withOpen:
		return nil, nil
	case planID == 0:
		return s.queryShoppingItems(ctx, `household_id = ? AND plan_id IS NULL`, householdID)
	case !withOpen:
		return s.queryShoppingItems(ctx, `plan_id = ?`, planID)
	}
	return s.queryShoppingItems(ctx,
		`plan_id = ? OR (household_id = ? AND plan_id IS NULL AND checked = 0 AND in_pantry = 0)`,
		planID, householdID)
}

func (s *store) GetShoppingListItem(ctx context.Context, id int64) (*ShoppingListItem, error) {
	item, err := scanShoppingItem(s.db.QueryRowContext(ctx,
		`SELECT `+shoppingItemColumns+` FROM shopping_list_items WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

// SettleAddedItem ties an added item that was just bought (or turned out to be
// in the cupboard) to the plan being shopped for, so it stays visible on that
// week's list and its cost counts towards that week. Does nothing to a recipe
// line or to an added item that is still open. Un-ticking undoes it - see
// CheckShoppingListItem.
func (s *store) SettleAddedItem(ctx context.Context, id, planID int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE shopping_list_items SET plan_id = ?
		WHERE id = ? AND household_id IS NOT NULL AND (checked = 1 OR in_pantry = 1)`, planID, id)
	return err
}

// DeleteAddedItem removes an item a person added. ErrNotFound when the line
// does not exist or came from a recipe: those follow the meal plan.
func (s *store) DeleteAddedItem(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM shopping_list_items WHERE id = ? AND household_id IS NOT NULL`, id)
	if err != nil {
		return err
	}
	return oneRow(res)
}

// UpdateShoppingListItemPrice rewrites one line's resolved store/item, buy
// quantity, price, confidence, and pantry deduction in place - a manual price
// edit (pantry fields passed through unchanged by the caller) or one step of
// CostPlan's per-item pricing pass turning a pending skeleton row into a
// priced one. Always clears `pending`: this method only ever writes a
// resolved price, never a placeholder.
func (s *store) UpdateShoppingListItemPrice(ctx context.Context, p UpdateShoppingListItemPriceParams) error {
	var storeID, itemID interface{}
	if p.StoreID != nil {
		storeID = *p.StoreID
	}
	if p.ItemID != nil {
		itemID = *p.ItemID
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE shopping_list_items
		SET store_id = ?, item_id = ?, buy_quantity = ?, pack_size = ?, purchase_unit = ?,
		    unit_price_cents = ?, line_total_cents = ?, price_source = ?, confidence = ?,
		    pantry_qty_used = ?, in_pantry = ?, pending = 0, pack_amount = ?, pack_unit = ?
		WHERE id = ?`,
		storeID, itemID, p.BuyQuantity, p.PackSize, p.PurchaseUnit,
		p.UnitPriceCents, p.LineTotalCents, p.PriceSource, p.Confidence,
		p.PantryQtyUsed, boolInt(p.InPantry), p.PackAmount, p.PackUnit, p.ID)
	return err
}

// UpdateShoppingListItemQuantity rescales an already-priced line for a new
// required quantity (guest count or meal-skip change) without touching its
// resolved price/source/confidence/store - see
// pricing.RescaleShoppingList, which is the only caller. Unlike
// UpdateShoppingListItemPrice this never asked a provider for anything.
func (s *store) UpdateShoppingListItemQuantity(ctx context.Context, id int64, needQuantity, buyQuantity, packSize float64, lineTotalCents int64, pantryQtyUsed float64, inPantry bool) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE shopping_list_items
		SET need_quantity = ?, buy_quantity = ?, pack_size = ?, line_total_cents = ?,
		    pantry_qty_used = ?, in_pantry = ?
		WHERE id = ?`,
		needQuantity, buyQuantity, packSize, lineTotalCents, pantryQtyUsed, boolInt(inPantry), id)
	return err
}

// SetShoppingListItemNeed records a line's recipe requirement on its own -
// pricing.BackfillNeed filling in lines written before need_quantity existed.
func (s *store) SetShoppingListItemNeed(ctx context.Context, id int64, needQuantity float64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE shopping_list_items SET need_quantity = ? WHERE id = ?`, needQuantity, id)
	return err
}

// CheckShoppingListItem ticks or un-ticks a line. An added item that ends up
// neither ticked nor "already have" lets go of the plan it was settled on: it
// is back to being something to buy, whichever week that happens in.
// MarkShoppingListItemInPantry does the same.
func (s *store) CheckShoppingListItem(ctx context.Context, id int64, checked bool) error {
	v := 0
	if checked {
		v = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE shopping_list_items SET checked = ?,
		plan_id = CASE WHEN household_id IS NOT NULL AND ? = 0 AND in_pantry = 0 THEN NULL ELSE plan_id END
		WHERE id = ?`, v, v, id)
	return err
}

// DeleteShoppingListItems clears a plan's recipe lines ahead of a rebuild.
// Items a person added are not the plan's to clear.
func (s *store) DeleteShoppingListItems(ctx context.Context, planID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM shopping_list_items WHERE plan_id = ? AND household_id IS NULL`, planID)
	return err
}

// DeleteAllShoppingListItemsForHousehold clears every shopping-list line for
// a household, generated or added, across every plan (Settings → Danger zone), plus the
// Home Assistant sync mapping (self-heals: re-added on the next push) and
// each affected plan's cached total, which would otherwise still show a
// price for a now-empty list. Plans and meals themselves are untouched.
func (s *store) DeleteAllShoppingListItemsForHousehold(ctx context.Context, householdID int64) error {
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM shopping_list_items
		WHERE household_id = ? OR plan_id IN (SELECT id FROM plans WHERE household_id = ?)`,
		householdID, householdID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE plans SET total_cents = 0, confidence_summary = '' WHERE household_id = ?`, householdID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ha_sync_map WHERE household_id = ?`, householdID)
	return err
}

func (s *store) MarkShoppingListItemInPantry(ctx context.Context, id int64, inPantry bool) error {
	v := 0
	if inPantry {
		v = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE shopping_list_items SET in_pantry = ?,
		plan_id = CASE WHEN household_id IS NOT NULL AND ? = 0 AND checked = 0 THEN NULL ELSE plan_id END
		WHERE id = ?`, v, v, id)
	return err
}

// SetShoppingListItemItem repoints one shopping-list line at a catalog item.
// Used when a person confirms what an unmatched line actually means.
func (s *store) SetShoppingListItemItem(ctx context.Context, id int64, itemID *int64) error {
	var iid any
	if itemID != nil {
		iid = *itemID
	}
	_, err := s.db.ExecContext(ctx, `UPDATE shopping_list_items SET item_id = ? WHERE id = ?`, iid, id)
	return err
}

// DeleteShoppingListItem removes one line.
//
// Note this is a *manual* removal, and a re-price rebuilds the list from the
// plan's ingredients - so a line that came from a recipe will come back. The
// way to say "we already have this" permanently is in_pantry, not deletion.
func (s *store) DeleteShoppingListItem(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM shopping_list_items WHERE id = ?`, id)
	return err
}

// boolInt renders a Go bool for SQLite's integer booleans.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
