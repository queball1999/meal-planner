package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// mealColumns is a meals row (aliased m) in the order scanMeal reads it.
const mealColumns = `m.id, m.plan_id, m.day, m.slot, m.title, m.effort, m.servings,
		       m.cooked_portions, m.base_servings, m.base_cooked_portions,
		       m.is_leftover, m.leftover_source_meal_id,
		       m.locked, m.ai_run_id, m.status, m.catalog_recipe_id, m.side_of_meal_id`

// mealSlotOrder sorts meals (aliased m) by where in the day they fall.
const mealSlotOrder = `CASE m.slot WHEN 'breakfast' THEN 0 WHEN 'lunch' THEN 1 WHEN 'dinner' THEN 2 ELSE 3 END`

const insertMealSQL = `
		INSERT INTO meals
		  (plan_id, day, slot, title, effort, servings, cooked_portions,
		   base_servings, base_cooked_portions, ai_run_id, catalog_recipe_id, side_of_meal_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// insertMealArgs are insertMealSQL's values. A freshly created meal is by
// definition unscaled, so its base yield is whatever it was generated with
// (00017). Everything that later rescales a day's portions reads those
// columns, never the live ones.
func insertMealArgs(p CreateMealParams) []any {
	return []any{
		p.PlanID, p.Day, p.Slot, p.Title, p.Effort,
		p.Servings, p.CookedPortions,
		p.Servings, p.CookedPortions, p.AIRunID, p.CatalogRecipeID, p.SideOfMealID,
	}
}

func (s *store) CreateMeal(ctx context.Context, p CreateMealParams) (*Meal, error) {
	res, err := s.db.ExecContext(ctx, insertMealSQL, insertMealArgs(p)...)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.getMealByID(ctx, id)
}

// listMeals runs a query selecting mealColumns.
func (s *store) listMeals(ctx context.Context, query string, args ...any) ([]*Meal, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Meal
	for rows.Next() {
		m, err := scanMeal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListMealsByPlan returns the plan's meals in date and slot order, at most one
// per slot. Side dishes are not among them - see ListSidesByPlan.
func (s *store) ListMealsByPlan(ctx context.Context, planID int64) ([]*Meal, error) {
	return s.listMeals(ctx, `
		SELECT `+mealColumns+`
		FROM meals m WHERE m.plan_id = ? AND m.side_of_meal_id IS NULL
		ORDER BY m.day, `+mealSlotOrder, planID)
}

// ListMealsByHouseholdRange returns every meal scheduled between from and to
// (inclusive, YYYY-MM-DD) across the household's active plans. Used by the
// dashboard calendar, which spans weeks/months rather than a single plan.
//
// ⚠️ Excludes canceled plans. A regenerate creates a new plan row for the
// same week and cancels the old one (CancelOtherPlansForWeek) rather than
// deleting its meals, so without this filter the calendar widget showed both
// the old and the new plan's meals stacked on the same days.
func (s *store) ListMealsByHouseholdRange(ctx context.Context, householdID int64, from, to string) ([]*Meal, error) {
	return s.listMeals(ctx, `
		SELECT `+mealColumns+`
		FROM meals m
		JOIN plans p ON p.id = m.plan_id
		WHERE p.household_id = ? AND p.canceled = 0 AND m.day >= ? AND m.day <= ?
		  AND m.side_of_meal_id IS NULL
		ORDER BY m.day, `+mealSlotOrder, householdID, from, to)
}

// SetMealCatalogRecipe records which saved recipe a meal is made from, or
// clears the link with nil when the meal's content stops being that recipe's
// (00043_meal_catalog_recipe.sql).
func (s *store) SetMealCatalogRecipe(ctx context.Context, mealID int64, recipeID *int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE meals SET catalog_recipe_id = ? WHERE id = ?`, recipeID, mealID)
	return err
}

// ListMealsByCatalogRecipe returns the meals made from one saved recipe on
// the household's active plans that end on or after fromDate (YYYY-MM-DD) -
// the meals an edit to that recipe has to reach.
//
// Canceled plans are left out for the same reason as in
// ListMealsByHouseholdRange, and so are leftover meals: they carry no
// ingredients of their own. Side dishes are included: one is as much a copy
// of its recipe as a main is. The household join keeps a link from crossing
// tenants even if a row were ever written wrong.
func (s *store) ListMealsByCatalogRecipe(ctx context.Context, recipeID int64, fromDate string) ([]*Meal, error) {
	return s.listMeals(ctx, `
		SELECT `+mealColumns+`
		FROM meals m
		JOIN plans p ON p.id = m.plan_id
		JOIN catalog_recipes cr ON cr.id = m.catalog_recipe_id
		WHERE m.catalog_recipe_id = ? AND cr.household_id = p.household_id
		  AND p.canceled = 0 AND p.week_end >= ? AND m.is_leftover = 0
		ORDER BY m.day, `+mealSlotOrder, recipeID, fromDate)
}

func (s *store) UpdateMealLocked(ctx context.Context, mealID int64, locked bool) error {
	v := 0
	if locked {
		v = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE meals SET locked = ? WHERE id = ?`, v, mealID)
	return err
}

func (s *store) GetMealByID(ctx context.Context, mealID int64) (*Meal, error) {
	return s.getMealByID(ctx, mealID)
}

func (s *store) UpdateMealLeftover(ctx context.Context, mealID int64, isLeftover bool, sourceMealID *int64) error {
	v := 0
	if isLeftover {
		v = 1
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE meals SET is_leftover = ?, leftover_source_meal_id = ? WHERE id = ?`,
		v, sourceMealID, mealID,
	)
	return err
}

func (s *store) UpdateMealTitle(ctx context.Context, mealID int64, title, effort string, servings, cookedPortions int) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE meals SET title = ?, effort = ?, servings = ?, cooked_portions = ? WHERE id = ?`,
		title, effort, servings, cookedPortions, mealID,
	)
	return err
}

func (s *store) DeleteMealIngredients(ctx context.Context, mealID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM meal_ingredients WHERE meal_id = ?`, mealID)
	return err
}

func (s *store) getMealByID(ctx context.Context, mealID int64) (*Meal, error) {
	return scanMeal(s.db.QueryRowContext(ctx, `
		SELECT `+mealColumns+`
		FROM meals m WHERE m.id = ?`, mealID))
}

// SetMealStatus sets one meal's own cooking status - "skip this meal" /
// "eating out" from the meal-card icons, independent of any other meal that
// day. Validated against the same vocabulary as the day-level status
// (ValidDayStatus, db/models.go) since the two share it.
func (s *store) SetMealStatus(ctx context.Context, mealID int64, status string) error {
	if !ValidDayStatus(status) {
		return fmt.Errorf("unknown meal status %q", status)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE meals SET status = ? WHERE id = ?`, status, mealID)
	return err
}

// scanner is satisfied by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

func scanMeal(sc scanner) (*Meal, error) {
	var m Meal
	var isLeftover int
	var locked int
	err := sc.Scan(
		&m.ID, &m.PlanID, &m.Day, &m.Slot, &m.Title, &m.Effort,
		&m.Servings, &m.CookedPortions,
		&m.BaseServings, &m.BaseCookedPortions,
		&isLeftover, &m.LeftoverSourceMealID,
		&locked, &m.AIRunID, &m.Status, &m.CatalogRecipeID, &m.SideOfMealID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.IsLeftover = isLeftover == 1
	m.Locked = locked == 1
	return &m, nil
}

// DeleteMeal removes one meal and everything hanging off it.
//
// meal_recipes and meal_ingredients cascade (00004_plans.sql), but
// leftover_source_meal_id does not: it is a plain reference, so deleting a
// meal that some later day was eating leftovers from would leave that day
// pointing at a row that no longer exists. Those references are cleared first,
// turning any such meal back into an ordinary one rather than a dangling
// leftover.
//
// The meal's side dishes go with it.
//
// It all runs in one transaction so a failure cannot leave half of it done.
func (s *store) DeleteMeal(ctx context.Context, mealID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := deleteMealTx(ctx, tx, mealID); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteMealTx(ctx context.Context, tx *sql.Tx, mealID int64) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE meals SET is_leftover = 0, leftover_source_meal_id = NULL
		WHERE leftover_source_meal_id = ?`, mealID); err != nil {
		return err
	}
	// The recipe, ingredients and sides cascade, but only on a connection with
	// foreign keys on, which a pool does not promise. Left behind, a side
	// would keep its ingredients on the shopping list with no meal to show
	// for them, so it all goes by name.
	const self = `(SELECT id FROM meals WHERE id = ?1 OR side_of_meal_id = ?1)`
	for _, q := range []string{
		`DELETE FROM meal_ingredients WHERE meal_id IN ` + self,
		`DELETE FROM meal_recipes WHERE meal_id IN ` + self,
		`DELETE FROM meals WHERE side_of_meal_id = ?1`,
		`DELETE FROM meals WHERE id = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, q, mealID); err != nil {
			return err
		}
	}
	return nil
}

// SetMealBaseline records a meal's current amounts as its as-created baseline
// (00017): base_servings, base_cooked_portions, and every ingredient's
// base_quantity.
//
// ScaleMealsForDay always rescales from these, never from the current values,
// which is what makes repeated headcount changes idempotent. A meal created
// outside plan generation - materialised from a saved recipe - is written at
// whatever the day needed at the time, so that amount is its baseline; without
// this call its base columns stay 0 and the first rescale would find nothing
// to scale from and skip the meal entirely.
func (s *store) SetMealBaseline(ctx context.Context, mealID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE meals
		SET base_servings = servings, base_cooked_portions = cooked_portions
		WHERE id = ?`, mealID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE meal_ingredients SET base_quantity = quantity WHERE meal_id = ?`, mealID); err != nil {
		return err
	}
	return tx.Commit()
}

// ScaleMealFromBaseline sets every ingredient of one meal to factor times its
// baseline amount, leaving the baseline itself alone - ScaleMealsForDay's
// ingredient step for a single meal.
func (s *store) ScaleMealFromBaseline(ctx context.Context, mealID int64, factor float64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE meal_ingredients SET quantity = ROUND(base_quantity * ?, 3)
		WHERE meal_id = ?`, factor, mealID)
	return err
}

// MoveMeal relocates a meal to another day and/or slot within its own plan.
//
// Whatever already occupies the destination is swapped into the mover's old
// place rather than being overwritten. A move that silently deleted the meal
// it landed on would be the single most destructive thing the assistant could
// do by misreading a day name, and a swap is almost always what was meant
// anyway ("move taco night to Friday" wants Friday's meal to go somewhere).
//
// Returns the displaced meal's title, or "" when the destination was empty.
func (s *store) MoveMeal(ctx context.Context, mealID int64, day, slot string) (displaced string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var planID int64
	var fromDay, fromSlot string
	if err := tx.QueryRowContext(ctx,
		`SELECT plan_id, day, slot FROM meals WHERE id = ?`, mealID).
		Scan(&planID, &fromDay, &fromSlot); err != nil {
		return "", err
	}
	if fromDay == day && fromSlot == slot {
		return "", nil
	}

	var otherID int64
	var otherTitle string
	switch err := tx.QueryRowContext(ctx,
		`SELECT id, title FROM meals WHERE plan_id = ? AND day = ? AND slot = ? AND side_of_meal_id IS NULL`,
		planID, day, slot).Scan(&otherID, &otherTitle); {
	case err == nil:
		displaced = otherTitle
	case errors.Is(err, sql.ErrNoRows):
		// Destination is empty; nothing to displace.
	default:
		return "", err
	}

	// A swap needs three writes, not two. UNIQUE(plan_id, day, slot) is checked
	// per row as each UPDATE runs, so moving the displaced meal into the
	// mover's place first collides with the mover, which is still sitting
	// there. Parking it on a sentinel day frees both squares before either
	// real move happens. `day` is unconstrained TEXT (00004_plans.sql), and the
	// sentinel never escapes this transaction.
	if otherID != 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE meals SET day = ? WHERE id = ?`, "moving-"+fromDay, otherID); err != nil {
			return "", err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE meals SET day = ?, slot = ? WHERE id = ?`, day, slot, mealID); err != nil {
		return "", err
	}
	if otherID != 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE meals SET day = ?, slot = ? WHERE id = ?`, fromDay, fromSlot, otherID); err != nil {
			return "", err
		}
	}
	// Each meal's sides go where it went.
	if _, err := tx.ExecContext(ctx, `
		UPDATE meals
		SET day  = (SELECT main.day  FROM meals main WHERE main.id = meals.side_of_meal_id),
		    slot = (SELECT main.slot FROM meals main WHERE main.id = meals.side_of_meal_id)
		WHERE side_of_meal_id IN (?, ?)`, mealID, otherID); err != nil {
		return "", err
	}
	return displaced, tx.Commit()
}

// ExtendMealCooked makes a meal cook `extra` more portions than it does now,
// for a later meal that will eat them as leftovers. Servings stay as they are;
// cooked_portions and every ingredient grow in proportion.
//
// The base columns (00017) grow by the same factor, so a later headcount
// change, which rescales from the base, keeps the extra instead of quietly
// scaling it away.
func (s *store) ExtendMealCooked(ctx context.Context, mealID int64, extra int) error {
	if extra < 1 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var servings, cooked int
	if err := tx.QueryRowContext(ctx,
		`SELECT servings, cooked_portions FROM meals WHERE id = ?`, mealID).
		Scan(&servings, &cooked); err != nil {
		return err
	}
	if cooked < servings {
		cooked = servings
	}
	if cooked < 1 {
		cooked = 1
	}
	factor := float64(cooked+extra) / float64(cooked)

	if _, err := tx.ExecContext(ctx, `
		UPDATE meals
		SET cooked_portions = ?,
		    base_cooked_portions = CAST(ROUND(
		        CASE WHEN base_cooked_portions > 0 THEN base_cooked_portions ELSE ? END * ?) AS INTEGER)
		WHERE id = ?`, cooked+extra, cooked, factor, mealID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE meal_ingredients
		SET quantity = ROUND(quantity * ?, 3), base_quantity = ROUND(base_quantity * ?, 3)
		WHERE meal_id = ?`, factor, factor, mealID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetMealCooked makes a meal cook exactly cooked portions, scaling its
// ingredients to match from the baseline (base_quantity covers
// base_cooked_portions). Unlike ExtendMealCooked the baseline is left alone,
// so a later call can bring it back down - plan.ReconcileLeftovers sets it to
// what the meal's own eaters plus its leftover meals need, every time the
// plan changes.
func (s *store) SetMealCooked(ctx context.Context, mealID int64, cooked int) error {
	if cooked < 1 {
		cooked = 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var baseCooked int
	if err := tx.QueryRowContext(ctx,
		`SELECT CASE WHEN base_cooked_portions > 0 THEN base_cooked_portions ELSE cooked_portions END FROM meals WHERE id = ?`,
		mealID).Scan(&baseCooked); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meals SET cooked_portions = ? WHERE id = ?`, cooked, mealID); err != nil {
		return err
	}
	if baseCooked > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE meal_ingredients
			SET quantity = ROUND(base_quantity * ?, 3)
			WHERE meal_id = ? AND base_quantity > 0`, float64(cooked)/float64(baseCooked), mealID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
