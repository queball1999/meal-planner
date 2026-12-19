-- +goose Up

-- Items a person adds to the shopping list themselves ("paper towels") are
-- not part of any meal plan: they must outlive a reprice, a regenerate and a
-- deleted plan, and must be addable with no plan at all. So a line now belongs
-- to a plan, to a household, or to both:
--
--   household_id NULL               a line worked out from a plan's recipes
--   household_id set, plan_id NULL  an added item, still to buy
--   household_id set, plan_id set   an added item, settled (bought or already
--                                   had) while shopping for that plan, which is
--                                   the week its cost counts towards
--
-- SQLite cannot drop NOT NULL from plan_id in place, hence the rebuild.
-- Nothing holds a foreign key to this table.
CREATE TABLE shopping_list_items_new (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    plan_id              INTEGER REFERENCES plans(id) ON DELETE CASCADE,
    household_id         INTEGER REFERENCES households(id) ON DELETE CASCADE,
    store_id             INTEGER REFERENCES stores(id) ON DELETE SET NULL,
    item_id              INTEGER REFERENCES items(id) ON DELETE SET NULL,
    meal_ingredient_refs TEXT    NOT NULL DEFAULT '[]',
    display_name         TEXT    NOT NULL DEFAULT '',
    buy_quantity         REAL    NOT NULL DEFAULT 0,
    pack_size            REAL    NOT NULL DEFAULT 1,
    purchase_unit        TEXT    NOT NULL DEFAULT '',
    unit_price_cents     INTEGER NOT NULL DEFAULT 0,
    line_total_cents     INTEGER NOT NULL DEFAULT 0,
    price_source         TEXT    NOT NULL DEFAULT 'estimate'
                                 CHECK(price_source IN ('live','cache','manual','scrape','estimate')),
    confidence           TEXT    NOT NULL DEFAULT 'estimate'
                                 CHECK(confidence IN ('live','cached','manual','scrape','estimate')),
    checked              INTEGER NOT NULL DEFAULT 0,
    in_pantry            INTEGER NOT NULL DEFAULT 0,
    pantry_qty_used      REAL    NOT NULL DEFAULT 0,
    pending              INTEGER NOT NULL DEFAULT 0,
    pack_amount          REAL    NOT NULL DEFAULT 0,
    pack_unit            TEXT    NOT NULL DEFAULT '',
    need_quantity        REAL    NOT NULL DEFAULT 0,
    CHECK (plan_id IS NOT NULL OR household_id IS NOT NULL)
);

-- Lines already added by hand (the catalog's "Add to list", the assistant) are
-- the ones with no ingredient refs; recipe lines always carry a JSON array.
-- They stay on the plan they were added to, so months-old ones do not all
-- reappear on today's list.
INSERT INTO shopping_list_items_new
    (id, plan_id, household_id, store_id, item_id, meal_ingredient_refs, display_name,
     buy_quantity, pack_size, purchase_unit, unit_price_cents, line_total_cents,
     price_source, confidence, checked, in_pantry, pantry_qty_used, pending,
     pack_amount, pack_unit, need_quantity)
SELECT s.id, s.plan_id,
       CASE WHEN s.meal_ingredient_refs = '' THEN p.household_id END,
       s.store_id, s.item_id, s.meal_ingredient_refs, s.display_name,
       s.buy_quantity, s.pack_size, s.purchase_unit, s.unit_price_cents, s.line_total_cents,
       s.price_source, s.confidence, s.checked, s.in_pantry, s.pantry_qty_used, s.pending,
       s.pack_amount, s.pack_unit, s.need_quantity
FROM shopping_list_items s JOIN plans p ON p.id = s.plan_id;

DROP TABLE shopping_list_items;
ALTER TABLE shopping_list_items_new RENAME TO shopping_list_items;
CREATE INDEX idx_shopping_list_items_plan ON shopping_list_items(plan_id);
CREATE INDEX idx_shopping_list_items_household ON shopping_list_items(household_id);

-- +goose Down

-- Added items with no plan have nowhere to go in the old shape.
DELETE FROM shopping_list_items WHERE plan_id IS NULL;
DROP INDEX idx_shopping_list_items_household;
DROP INDEX idx_shopping_list_items_plan;
ALTER TABLE shopping_list_items RENAME TO shopping_list_items_old;
CREATE TABLE shopping_list_items (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    plan_id              INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
    store_id             INTEGER REFERENCES stores(id) ON DELETE SET NULL,
    meal_ingredient_refs TEXT    NOT NULL DEFAULT '[]',
    display_name         TEXT    NOT NULL DEFAULT '',
    buy_quantity         REAL    NOT NULL DEFAULT 0,
    pack_size            REAL    NOT NULL DEFAULT 1,
    purchase_unit        TEXT    NOT NULL DEFAULT '',
    unit_price_cents     INTEGER NOT NULL DEFAULT 0,
    line_total_cents     INTEGER NOT NULL DEFAULT 0,
    price_source         TEXT    NOT NULL DEFAULT 'estimate'
                                 CHECK(price_source IN ('live','cache','manual','scrape','estimate')),
    confidence           TEXT    NOT NULL DEFAULT 'estimate'
                                 CHECK(confidence IN ('live','cached','manual','scrape','estimate')),
    checked              INTEGER NOT NULL DEFAULT 0,
    in_pantry            INTEGER NOT NULL DEFAULT 0,
    item_id              INTEGER REFERENCES items(id) ON DELETE SET NULL,
    pantry_qty_used      REAL    NOT NULL DEFAULT 0,
    pending              INTEGER NOT NULL DEFAULT 0,
    pack_amount          REAL    NOT NULL DEFAULT 0,
    pack_unit            TEXT    NOT NULL DEFAULT '',
    need_quantity        REAL    NOT NULL DEFAULT 0
);
INSERT INTO shopping_list_items
    (id, plan_id, store_id, meal_ingredient_refs, display_name, buy_quantity, pack_size,
     purchase_unit, unit_price_cents, line_total_cents, price_source, confidence, checked,
     in_pantry, item_id, pantry_qty_used, pending, pack_amount, pack_unit, need_quantity)
SELECT id, plan_id, store_id, meal_ingredient_refs, display_name, buy_quantity, pack_size,
       purchase_unit, unit_price_cents, line_total_cents, price_source, confidence, checked,
       in_pantry, item_id, pantry_qty_used, pending, pack_amount, pack_unit, need_quantity
FROM shopping_list_items_old;
DROP TABLE shopping_list_items_old;
