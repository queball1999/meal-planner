-- +goose Up

-- Two additions to what a day can hold, both optional:
--
--   dessert  a fourth slot. Nothing plans one unless asked, and a day without
--            one is not missing anything (plan.ReviewPlan).
--   sides    dishes served with a meal - the stuffing and potatoes beside a
--            holiday turkey. A side is a meals row of its own, with its own
--            ingredients, steps and recipe link, so the shopping list, pricing
--            and headcount scaling treat it like any other dish. It carries its
--            main's day and slot, and side_of_meal_id says whose side it is.
--
-- So the slot CHECK grows, and "one meal per slot" becomes "one main per slot".
-- SQLite can change neither in place, hence the rebuild.
--
-- Dropping the old meals table deletes its children through their ON DELETE
-- CASCADE when foreign keys are on, and goose runs this in a transaction, where
-- they cannot be switched off. So meal_recipes and meal_ingredients are set
-- aside first and put back, ids unchanged (the shopping list refers to them).
CREATE TABLE mig47_recipes AS SELECT * FROM meal_recipes;
CREATE TABLE mig47_ingredients AS SELECT * FROM meal_ingredients;
DELETE FROM meal_recipes;
DELETE FROM meal_ingredients;

CREATE TABLE meals_new (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    plan_id                 INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
    day                     TEXT    NOT NULL,  -- ISO date YYYY-MM-DD
    slot                    TEXT    NOT NULL CHECK(slot IN ('breakfast','lunch','dinner','dessert')),
    title                   TEXT    NOT NULL DEFAULT '',
    effort                  TEXT    NOT NULL DEFAULT 'standard'
                                    CHECK(effort IN ('quick','standard','elaborate')),
    servings                INTEGER NOT NULL DEFAULT 2,
    cooked_portions         INTEGER NOT NULL DEFAULT 2,
    is_leftover             INTEGER NOT NULL DEFAULT 0,
    leftover_source_meal_id INTEGER REFERENCES meals_new(id),
    locked                  INTEGER NOT NULL DEFAULT 0,
    ai_run_id               INTEGER REFERENCES ai_runs(id),
    base_servings           INTEGER NOT NULL DEFAULT 0,
    base_cooked_portions    INTEGER NOT NULL DEFAULT 0,
    status                  TEXT    NOT NULL DEFAULT 'cooking',
    catalog_recipe_id       INTEGER,
    side_of_meal_id         INTEGER REFERENCES meals_new(id) ON DELETE CASCADE
);

-- References that point at nothing are cleared rather than copied: they would
-- fail the insert, and mean nothing.
INSERT INTO meals_new
    (id, plan_id, day, slot, title, effort, servings, cooked_portions, is_leftover,
     leftover_source_meal_id, locked, ai_run_id, base_servings, base_cooked_portions,
     status, catalog_recipe_id)
SELECT m.id, m.plan_id, m.day, m.slot, m.title, m.effort, m.servings, m.cooked_portions, m.is_leftover,
       CASE WHEN m.leftover_source_meal_id IN
            (SELECT s.id FROM meals s JOIN plans sp ON sp.id = s.plan_id)
            THEN m.leftover_source_meal_id END,
       m.locked,
       CASE WHEN m.ai_run_id IN (SELECT id FROM ai_runs) THEN m.ai_run_id END,
       m.base_servings, m.base_cooked_portions, m.status, m.catalog_recipe_id
FROM meals m JOIN plans p ON p.id = m.plan_id;

-- Keep counting ids from where the old table was: meal_feedback and plan
-- history hold meal ids with no foreign key, and must not match a new meal.
UPDATE sqlite_sequence
SET seq = (SELECT o.seq FROM sqlite_sequence o WHERE o.name = 'meals')
WHERE name = 'meals_new' AND EXISTS (SELECT 1 FROM sqlite_sequence o WHERE o.name = 'meals');

DROP TABLE meals;
ALTER TABLE meals_new RENAME TO meals;

CREATE UNIQUE INDEX idx_meals_main_slot ON meals(plan_id, day, slot) WHERE side_of_meal_id IS NULL;
CREATE INDEX idx_meals_side_of ON meals(side_of_meal_id);
CREATE INDEX idx_meals_catalog_recipe ON meals(catalog_recipe_id);

INSERT INTO meal_recipes SELECT * FROM mig47_recipes WHERE meal_id IN (SELECT id FROM meals);
INSERT INTO meal_ingredients SELECT * FROM mig47_ingredients WHERE meal_id IN (SELECT id FROM meals);
DROP TABLE mig47_recipes;
DROP TABLE mig47_ingredients;

-- Preferences: what the household likes for dessert, for when one is planned.
CREATE TABLE meal_slot_hints_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    slot         TEXT    NOT NULL CHECK(slot IN ('breakfast','lunch','dinner','dessert')),
    raw_text     TEXT    NOT NULL DEFAULT '',
    parsed_json  TEXT    NOT NULL DEFAULT 'null',
    effort       TEXT    NOT NULL DEFAULT 'standard'
                         CHECK(effort IN ('quick','standard','elaborate')),
    updated_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(household_id, slot)
);
INSERT INTO meal_slot_hints_new (id, household_id, slot, raw_text, parsed_json, effort, updated_at)
SELECT id, household_id, slot, raw_text, parsed_json, effort, updated_at
FROM meal_slot_hints WHERE household_id IN (SELECT id FROM households);
DROP TABLE meal_slot_hints;
ALTER TABLE meal_slot_hints_new RENAME TO meal_slot_hints;

-- +goose Down

-- Desserts and sides have nowhere to go in the old shape.
DELETE FROM meal_recipes WHERE meal_id IN (SELECT id FROM meals WHERE slot = 'dessert' OR side_of_meal_id IS NOT NULL);
DELETE FROM meal_ingredients WHERE meal_id IN (SELECT id FROM meals WHERE slot = 'dessert' OR side_of_meal_id IS NOT NULL);
CREATE TABLE mig47_recipes AS SELECT * FROM meal_recipes;
CREATE TABLE mig47_ingredients AS SELECT * FROM meal_ingredients;
DELETE FROM meal_recipes;
DELETE FROM meal_ingredients;
CREATE TABLE meals_old (
    id                      INTEGER PRIMARY KEY AUTOINCREMENT,
    plan_id                 INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
    day                     TEXT    NOT NULL,
    slot                    TEXT    NOT NULL CHECK(slot IN ('breakfast','lunch','dinner')),
    title                   TEXT    NOT NULL DEFAULT '',
    effort                  TEXT    NOT NULL DEFAULT 'standard'
                                    CHECK(effort IN ('quick','standard','elaborate')),
    servings                INTEGER NOT NULL DEFAULT 2,
    cooked_portions         INTEGER NOT NULL DEFAULT 2,
    is_leftover             INTEGER NOT NULL DEFAULT 0,
    leftover_source_meal_id INTEGER REFERENCES meals_old(id),
    locked                  INTEGER NOT NULL DEFAULT 0,
    ai_run_id               INTEGER REFERENCES ai_runs(id),
    base_servings           INTEGER NOT NULL DEFAULT 0,
    base_cooked_portions    INTEGER NOT NULL DEFAULT 0,
    status                  TEXT    NOT NULL DEFAULT 'cooking',
    catalog_recipe_id       INTEGER,
    UNIQUE(plan_id, day, slot)
);
INSERT INTO meals_old
    (id, plan_id, day, slot, title, effort, servings, cooked_portions, is_leftover,
     leftover_source_meal_id, locked, ai_run_id, base_servings, base_cooked_portions,
     status, catalog_recipe_id)
SELECT id, plan_id, day, slot, title, effort, servings, cooked_portions, is_leftover,
       CASE WHEN leftover_source_meal_id IN
            (SELECT id FROM meals WHERE slot <> 'dessert' AND side_of_meal_id IS NULL)
            THEN leftover_source_meal_id END,
       locked, ai_run_id, base_servings, base_cooked_portions, status, catalog_recipe_id
FROM meals WHERE slot <> 'dessert' AND side_of_meal_id IS NULL;
UPDATE sqlite_sequence
SET seq = (SELECT o.seq FROM sqlite_sequence o WHERE o.name = 'meals')
WHERE name = 'meals_old' AND EXISTS (SELECT 1 FROM sqlite_sequence o WHERE o.name = 'meals');
DROP TABLE meals;
ALTER TABLE meals_old RENAME TO meals;
CREATE INDEX idx_meals_catalog_recipe ON meals(catalog_recipe_id);
INSERT INTO meal_recipes SELECT * FROM mig47_recipes;
INSERT INTO meal_ingredients SELECT * FROM mig47_ingredients;
DROP TABLE mig47_recipes;
DROP TABLE mig47_ingredients;

CREATE TABLE meal_slot_hints_old (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    slot         TEXT    NOT NULL CHECK(slot IN ('breakfast','lunch','dinner')),
    raw_text     TEXT    NOT NULL DEFAULT '',
    parsed_json  TEXT    NOT NULL DEFAULT 'null',
    effort       TEXT    NOT NULL DEFAULT 'standard'
                         CHECK(effort IN ('quick','standard','elaborate')),
    updated_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE(household_id, slot)
);
INSERT INTO meal_slot_hints_old SELECT * FROM meal_slot_hints WHERE slot <> 'dessert';
DROP TABLE meal_slot_hints;
ALTER TABLE meal_slot_hints_old RENAME TO meal_slot_hints;
