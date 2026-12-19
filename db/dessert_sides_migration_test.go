package db

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

// Upgrading a database that already has plans must keep every meal, its
// steps, its ingredients (same ids - the shopping list refers to them) and
// its leftover link, although 00047 drops and rebuilds the meals table.
func TestMigration47KeepsExistingMeals(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := st.(*store)
	goose.SetBaseFS(migrationsFS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(s.db, "migrations", 46); err != nil {
		t.Fatalf("migrate to 46: %v", err)
	}
	if _, err := s.db.Exec(`
		INSERT INTO households (id, name) VALUES (1, 'H');
		INSERT INTO plans (id, household_id, week_start, week_end) VALUES (1, 1, '2026-12-20', '2026-12-26');
		INSERT INTO meals (id, plan_id, day, slot, title, status) VALUES (5, 1, '2026-12-21', 'dinner', 'Chili', 'skipped');
		INSERT INTO meals (id, plan_id, day, slot, title, is_leftover, leftover_source_meal_id)
			VALUES (6, 1, '2026-12-22', 'lunch', 'Leftover Chili', 1, 5);
		INSERT INTO meals (id, plan_id, day, slot, title) VALUES (9, 1, '2026-12-23', 'lunch', 'Gone');
		DELETE FROM meals WHERE id = 9;
		INSERT INTO meal_recipes (meal_id, steps_json) VALUES (5, '["Cook."]');
		INSERT INTO meal_ingredients (id, meal_id, name, quantity, unit) VALUES (77, 5, 'beans', 2, 'can');
		INSERT INTO meal_slot_hints (household_id, slot, raw_text) VALUES (1, 'dinner', 'tacos');
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ctx := context.Background()
	check := func(when string) {
		t.Helper()
		var meals, recipes, ing, src, hints int
		var status string
		row := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM meals), (SELECT COUNT(*) FROM meal_recipes WHERE meal_id = 5),
			(SELECT id FROM meal_ingredients WHERE meal_id = 5), (SELECT leftover_source_meal_id FROM meals WHERE id = 6),
			(SELECT status FROM meals WHERE id = 5), (SELECT COUNT(*) FROM meal_slot_hints WHERE raw_text = 'tacos')`)
		if err := row.Scan(&meals, &recipes, &ing, &src, &status, &hints); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if meals != 2 || recipes != 1 || ing != 77 || src != 5 || status != "skipped" || hints != 1 {
			t.Errorf("%s: meals=%d recipes=%d ingredient=%d source=%d status=%q hints=%d", when, meals, recipes, ing, src, status, hints)
		}
		rows, err := s.db.Query(`PRAGMA foreign_key_check`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() {
			t.Errorf("%s: foreign key violations", when)
		}
	}

	if err := s.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	check("after up")

	m, err := s.CreateMeal(ctx, CreateMealParams{PlanID: 1, Day: "2026-12-21", Slot: SlotDessert, Title: "Pie", Effort: "quick", Servings: 2, CookedPortions: 2})
	if err != nil {
		t.Fatalf("create dessert: %v", err)
	}
	if m.ID <= 9 {
		t.Errorf("new meal id %d reuses a deleted one", m.ID)
	}
	main := int64(5)
	for range 2 {
		if _, err := s.CreateMeal(ctx, CreateMealParams{PlanID: 1, Day: "2026-12-21", Slot: "dinner", Title: "Rolls", Effort: "quick", Servings: 2, CookedPortions: 2, SideOfMealID: &main}); err != nil {
			t.Fatalf("create side: %v", err)
		}
	}
	if _, err := s.CreateMeal(ctx, CreateMealParams{PlanID: 1, Day: "2026-12-21", Slot: "dinner", Title: "Second main", Effort: "quick"}); err == nil {
		t.Error("two mains in one slot were allowed")
	}

	if err := goose.DownTo(s.db, "migrations", 46); err != nil {
		t.Fatalf("down: %v", err)
	}
	check("after down")
}
