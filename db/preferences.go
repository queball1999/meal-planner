package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

func (s *store) UpsertPreferences(ctx context.Context, p UpsertPreferencesParams) error {
	diet, _ := json.Marshal(p.DietTags)
	cuisines, _ := json.Marshal(p.Cuisines)
	dislikes, _ := json.Marshal(p.Dislikes)
	lt := 0
	if p.LeftoverTolerance {
		lt = 1
	}
	unitSystem := p.UnitSystem
	if unitSystem == "" {
		unitSystem = "as-is"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO preferences (household_id, diet_tags, cuisines, dislikes, leftover_tolerance, unit_system, save_ai_recipes, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		 ON CONFLICT(household_id) DO UPDATE SET
		     diet_tags          = excluded.diet_tags,
		     cuisines           = excluded.cuisines,
		     dislikes           = excluded.dislikes,
		     leftover_tolerance = excluded.leftover_tolerance,
		     unit_system        = excluded.unit_system,
		     save_ai_recipes    = excluded.save_ai_recipes,
		     updated_at         = excluded.updated_at`,
		p.HouseholdID, string(diet), string(cuisines), string(dislikes), lt, unitSystem, NormalizeSaveAIRecipes(p.SaveAIRecipes))
	if err != nil {
		return fmt.Errorf("upsert preferences: %w", err)
	}
	return nil
}

func (s *store) GetPreferences(ctx context.Context, householdID int64) (*Preferences, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, household_id, diet_tags, cuisines, dislikes, leftover_tolerance, unit_system, save_ai_recipes, standing_asks, updated_at
		   FROM preferences WHERE household_id = ?`, householdID)

	var p Preferences
	var dietJSON, cuisinesJSON, dislikesJSON, unitSystem, saveAI, standingJSON, updatedAt string
	var lt int
	err := row.Scan(&p.ID, &p.HouseholdID, &dietJSON, &cuisinesJSON, &dislikesJSON, &lt, &unitSystem, &saveAI, &standingJSON, &updatedAt)
	if err != nil {
		// No row → return zero-value defaults.
		p.HouseholdID = householdID
		p.LeftoverTolerance = true
		p.UnitSystem = "as-is"
		p.SaveAIRecipes = SaveAIRecipesAsk
		return &p, nil
	}

	_ = json.Unmarshal([]byte(dietJSON), &p.DietTags)
	_ = json.Unmarshal([]byte(cuisinesJSON), &p.Cuisines)
	_ = json.Unmarshal([]byte(dislikesJSON), &p.Dislikes)
	p.LeftoverTolerance = lt != 0
	p.UnitSystem = unitSystem
	p.SaveAIRecipes = NormalizeSaveAIRecipes(saveAI)
	_ = json.Unmarshal([]byte(standingJSON), &p.StandingAsks)
	if p.UnitSystem == "" {
		p.UnitSystem = "as-is"
	}
	p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &p, nil
}

// SetStandingAsks replaces the household's "every week" meal rules. It only
// touches that column, so it never resets the rest of the preferences; a
// household with no preferences row yet gets one with defaults.
func (s *store) SetStandingAsks(ctx context.Context, householdID int64, asks []MealAsk) error {
	if asks == nil {
		asks = []MealAsk{}
	}
	raw, err := json.Marshal(asks)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO preferences (household_id, standing_asks, updated_at)
		 VALUES (?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		 ON CONFLICT(household_id) DO UPDATE SET
		     standing_asks = excluded.standing_asks,
		     updated_at    = excluded.updated_at`,
		householdID, string(raw))
	if err != nil {
		return fmt.Errorf("set standing asks: %w", err)
	}
	return nil
}
