package db

import "context"

// Sides are meals rows with side_of_meal_id set (00047). Every query that
// means "the meal in this slot" leaves them out; these are the ones that ask
// for them.

// ListSidesByPlan returns every side dish on a plan, in the order each meal's
// were added.
func (s *store) ListSidesByPlan(ctx context.Context, planID int64) ([]*Meal, error) {
	return s.listMeals(ctx, `
		SELECT `+mealColumns+`
		FROM meals m WHERE m.plan_id = ? AND m.side_of_meal_id IS NOT NULL
		ORDER BY m.id`, planID)
}

// ListSidesByMeal returns the side dishes served with one meal.
func (s *store) ListSidesByMeal(ctx context.Context, mealID int64) ([]*Meal, error) {
	return s.listMeals(ctx, `
		SELECT `+mealColumns+`
		FROM meals m WHERE m.side_of_meal_id = ?
		ORDER BY m.id`, mealID)
}

// ReplaceMeal creates a meal in the slot oldID holds and removes oldID, which
// must be in that slot. The old meal's sides stay, served with the new one:
// swapping the turkey for a ham should not throw away the potatoes. Leftover
// meals that ate the old one are unhooked, as DeleteMeal does.
func (s *store) ReplaceMeal(ctx context.Context, oldID int64, p CreateMealParams) (*Meal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Parked on a sentinel day, as in MoveMeal, so both can exist while the
	// sides change hands.
	if _, err := tx.ExecContext(ctx,
		`UPDATE meals SET day = 'replacing-' || day WHERE id = ?`, oldID); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, insertMealSQL, insertMealArgs(p)...)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE meals SET side_of_meal_id = ? WHERE side_of_meal_id = ?`, id, oldID); err != nil {
		return nil, err
	}
	if err := deleteMealTx(ctx, tx, oldID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getMealByID(ctx, id)
}
