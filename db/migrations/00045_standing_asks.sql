-- +goose Up

-- standing_asks is the household's "every week" meal rules: JSON array of
-- db.MealAsk ({recipe_id?, title, note, slots[], every_day}). The generate
-- dialog preloads them, its "Remember every week" toggle writes them, and
-- Preferences lists them. Example: {"title":"Eggs","slots":["breakfast"],
-- "every_day":true}.
ALTER TABLE preferences ADD COLUMN standing_asks TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE preferences DROP COLUMN standing_asks;
