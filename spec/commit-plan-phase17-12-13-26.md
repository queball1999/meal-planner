# Phase 17 — Planning control, no-LLM parity, friendlier UI (2026-12-13)

Goal: the household decides exactly which meals get planned, can pin notes to
meals ("eggs every breakfast"), and can run the whole app without an LLM.
The recipe catalog only keeps what the household actually wants.

## Decisions (asked 2026-12-13)

- **AI meals no longer flood Recipes.** Household setting `save_ai_recipes`:
  `always` | `ask` (default) | `never`. `ask` saves nothing at generation;
  thumbs-up on an unsaved meal asks "Save to your recipes?". The generate
  dialog's review step shows the setting and can override it for one plan.
- **Meal notes: both.** Each ask in the generate dialog (picked recipe or typed
  line) can carry a note and target slots (Breakfast / Lunch / Dinner, every
  day or once). "Remember every week" copies it into the household's standing
  rules, which preload into every later dialog and are editable in Preferences.
- **Style:** illustrated empty states, a colour + icon per meal slot used
  everywhere, and the Recipes page as an image card grid.

## Design notes

- **Targets, not scope.** The dialog's new first step is a week calendar of
  day × slot toggles. What is ticked is the generation's target set
  (`db.PlanRequest.Slots`). Every existing meal of that week that is *not*
  targeted is carried into the new plan unchanged, so "dinners only" keeps
  the hand-entered breakfasts. This replaces the old "whole week / remaining
  days" radio, whose remaining-days mode dropped the earlier days from the
  new plan. No `Slots` (auto-plan, old callers) means every slot from
  `fromDate` on, exactly as before.
- **Every-day asks of a saved recipe are placed by code**, not by the model:
  the recipe is materialized into each targeted slot it names and those slots
  leave the LLM's target set. Works the same with or without an LLM.
- **No LLM:** the same dialog runs. Targets are filled from the picked
  recipes first (in the slots they name), then from saved recipes (a recipe
  tagged with the slot name is preferred for that slot). Typed lines must be
  links (imported) or are ignored with a visible note. Generation is
  synchronous; no progress page.
- **Recipe links in the typed box** are imported in the browser as they are
  pasted (POST /plan/recipe-new, which already imports without an LLM) and
  turn into picked-recipe chips.

## Commits

1. **Pantry: select rows, bulk delete, delete all.** Checkbox column + bulk bar
   (same pattern as Recipes), `POST /pantry/bulk`, `POST /pantry/purge`. Generate
   dialog step "Already have": "Replace my pantry with this list" tick purges
   before saving the rows. Status: done (uncommitted, 2026-12-13)
2. **Shop view shows recipe tags per item.** Reuses `mealTagsFor`.
   Status: done (uncommitted, 2026-12-13)
3. **`save_ai_recipes` setting + 👍 "Save to your recipes?".** Migration 00044,
   Preferences toggle, `persistPlan` honours it, `POST /meals/{id}/save-recipe`.
   Status: done (uncommitted, 2026-12-13)
4. **Calendar step: choose days and meals to plan.** Mark-all / per-slot / per-day
   buttons; targets + carry-over in `plan.generate`; `Validate` checks targets.
   Status: done (uncommitted, 2026-12-13)
5. **Plan without an LLM.** Dialog shown with no LLM; `plan.FillFromRecipes`.
   Audit of other LLM-only paths. Status: done (uncommitted, 2026-12-13)
6. **Meal notes, slot chips, standing rules.** Migration 00045
   (`preferences.standing_asks`), Preferences section, prompt + fill support.
   Status: done (uncommitted, 2026-12-13)
7. **Paste recipe links into "type meals you want".** Status: done (uncommitted, 2026-12-13)
8. **Friendlier UI.** Slot identity, SVG empty states, recipe card grid.
   Status: done (uncommitted, 2026-12-13)
