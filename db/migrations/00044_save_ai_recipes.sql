-- +goose Up

-- save_ai_recipes decides what happens to a dish plan generation invents:
--   'always' - filed in the household's Recipes as it is generated (the old
--              behaviour, which filled Recipes with dishes nobody cooks again)
--   'ask'    - not filed; a thumbs-up on the meal offers to save it (default)
--   'never'  - not filed, and a thumbs-up doesn't ask
-- A meal made from an already-saved recipe is always linked to it either way.
ALTER TABLE preferences ADD COLUMN save_ai_recipes TEXT NOT NULL DEFAULT 'ask'
    CHECK(save_ai_recipes IN ('always','ask','never'));

-- +goose Down
ALTER TABLE preferences DROP COLUMN save_ai_recipes;
