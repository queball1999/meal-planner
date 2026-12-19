package web

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"goeat/db"
	"goeat/llm"
	"goeat/middleware"
)

// checkboxOption holds a single checkbox state for the template.
type checkboxOption struct {
	Value   string
	Label   string
	Checked bool
}

// hintRow extends MealSlotHint with a display label for the template.
type hintRow struct {
	*db.MealSlotHint
	SlotLabel string
}

type preferencesPageData struct {
	Members           []memberRow
	PortionPresets    []portionPreset
	TotalPortions     float64
	Hints             []hintRow
	DietTagOptions    []checkboxOption
	CuisineOptions    []checkboxOption
	AllergiesCSV      string
	DislikesCSV       string
	LeftoverTolerance bool
	UnitSystem        string // "as-is" | "metric" | "imperial"
	SaveAIRecipes     string // db.SaveAIRecipes*
	StandingAsks      []standingRow
	HasLLM            bool
}

// standingRow is one "every week" rule as Preferences lists it.
type standingRow struct {
	Index int
	db.MealAsk
	Where string // "Every breakfast", "Dinner", "Any meal"
}

func standingRows(asks []db.MealAsk) []standingRow {
	out := make([]standingRow, 0, len(asks))
	for i, a := range asks {
		where := "Any meal, once a week"
		labels := make([]string, len(a.Slots))
		for j, sl := range a.Slots {
			labels[j] = strings.ToLower(slotLabels[sl])
		}
		days := make([]string, len(a.Days))
		for j, d := range a.Days {
			days[j] = strings.ToUpper(d[:1]) + d[1:]
		}
		switch {
		case a.Side:
			with := "dinner"
			if len(labels) > 0 {
				with = strings.Join(labels, " and ")
			}
			where = "Side dish with " + with
			if a.EveryDay {
				where = "Side dish with every " + strings.Join(labels, " and every ")
			} else if len(days) > 0 {
				where += " on " + strings.Join(days, ", ")
			}
		case len(days) > 0 && !a.EveryDay:
			where = strings.Join(days, ", ")
			if len(labels) > 0 {
				where += ", for " + strings.Join(labels, " and ")
			}
		case len(a.Slots) > 0:
			if a.EveryDay {
				where = "Every " + strings.Join(labels, " and every ")
			} else {
				where = "Once a week, for " + strings.Join(labels, " or ")
			}
		}
		out = append(out, standingRow{Index: i, MealAsk: a, Where: where})
	}
	return out
}

var dietTagDefs = []struct{ value, label string }{
	{"vegetarian", "Vegetarian"},
	{"vegan", "Vegan"},
	{"pescatarian", "Pescatarian"},
	{"keto", "Keto"},
	{"low-carb", "Low-carb"},
	{"gluten-free", "Gluten-free"},
}

var cuisineDefs = []string{
	"Italian", "Mexican", "Thai", "Chinese", "Japanese",
	"Indian", "Mediterranean", "American", "French", "Korean",
}

var slotLabels = map[string]string{
	"breakfast": "Breakfast",
	"lunch":     "Lunch",
	"dinner":    "Dinner",
	"dessert":   "Dessert",
}

func buildPreferencesPageData(prefs *db.Preferences, allergies []string, hints []*db.MealSlotHint, members []*db.HouseholdMember, hasLLM bool) preferencesPageData {
	// Diet tag checkboxes
	tagSet := sliceToSet(prefs.DietTags)
	tagOpts := make([]checkboxOption, len(dietTagDefs))
	for i, d := range dietTagDefs {
		tagOpts[i] = checkboxOption{Value: d.value, Label: d.label, Checked: tagSet[d.value]}
	}

	// Cuisine checkboxes
	cuisineSet := sliceToSet(prefs.Cuisines)
	cuisineOpts := make([]checkboxOption, len(cuisineDefs))
	for i, c := range cuisineDefs {
		cuisineOpts[i] = checkboxOption{Value: c, Label: c, Checked: cuisineSet[c]}
	}

	// Hint rows with display labels
	rows := make([]hintRow, len(hints))
	for i, h := range hints {
		rows[i] = hintRow{MealSlotHint: h, SlotLabel: slotLabels[h.Slot]}
	}

	return preferencesPageData{
		Members:           memberRows(members),
		PortionPresets:    portionPresets,
		TotalPortions:     totalPortions(members),
		Hints:             rows,
		DietTagOptions:    tagOpts,
		CuisineOptions:    cuisineOpts,
		AllergiesCSV:      strings.Join(allergies, ", "),
		DislikesCSV:       strings.Join(prefs.Dislikes, ", "),
		LeftoverTolerance: prefs.LeftoverTolerance,
		UnitSystem:        prefs.UnitSystem,
		SaveAIRecipes:     db.NormalizeSaveAIRecipes(prefs.SaveAIRecipes),
		StandingAsks:      standingRows(prefs.StandingAsks),
		HasLLM:            hasLLM,
	}
}

func sliceToSet(ss []string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		m[s] = true
	}
	return m
}

func (s *Server) handlePreferencesPage(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()

	prefs, _ := s.store.GetPreferences(ctx, hh.ID)
	allergies, _ := s.store.ListAllergies(ctx, hh.ID)
	hints, _ := s.store.GetMealSlotHints(ctx, hh.ID)
	members, _ := s.store.ListHouseholdMembers(ctx, hh.ID)

	s.render(w, r, "preferences", buildPreferencesPageData(prefs, allergies, hints, members, s.llmGen() != nil))
}

// handlePreferences saves all preference data and optionally parses free-text
// descriptions via the configured LLM (§4.1).
func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	u := middleware.UserFromCtx(r)

	if err := r.ParseForm(); err != nil {
		s.setNotify(w, NotifyDanger, "Could not read form data.")
		http.Redirect(w, r, "/preferences", http.StatusSeeOther)
		return
	}

	// ── Structured preferences ──────────────────────────────────────────────
	dietTags := r.Form["diet_tags"]
	cuisines := r.Form["cuisines"]
	dislikes := splitTrimmed(r.FormValue("dislikes"))
	leftover := r.FormValue("leftover_tolerance") == "1"

	unitSystem := r.FormValue("unit_system")
	switch unitSystem {
	case "metric", "imperial", "as-is":
	default:
		unitSystem = "as-is"
	}

	if err := s.store.UpsertPreferences(ctx, db.UpsertPreferencesParams{
		HouseholdID:       hh.ID,
		DietTags:          dietTags,
		Cuisines:          cuisines,
		Dislikes:          dislikes,
		LeftoverTolerance: leftover,
		UnitSystem:        unitSystem,
		SaveAIRecipes:     db.NormalizeSaveAIRecipes(r.FormValue("save_ai_recipes")),
	}); err != nil {
		log.Printf("preferences: upsert: %v", err)
		s.setNotify(w, NotifyDanger, "Could not save preferences. Please try again.")
		http.Redirect(w, r, "/preferences", http.StatusSeeOther)
		return
	}

	// ── Allergies ───────────────────────────────────────────────────────────
	allergyTerms := splitTrimmed(r.FormValue("allergies"))
	if err := s.store.SetAllergies(ctx, hh.ID, allergyTerms); err != nil {
		log.Printf("preferences: set allergies: %v", err)
	}

	// ── Meal slot hints (free-text + effort) ────────────────────────────────
	parsed := false
	for _, slot := range db.MealSlots {
		rawText := strings.TrimSpace(r.FormValue("hint_" + slot))
		effort := r.FormValue("effort_" + slot)
		if effort == "" {
			effort = "standard"
		}

		parsedJSON := "null"

		if rawText != "" && s.llmGen() != nil {
			var err error
			parsedJSON, _, _, err = llm.ParseMealDescription(ctx, s.llmGen(), slot, rawText)
			if err != nil {
				log.Printf("preferences: parse %s: %v", slot, err)
			} else if parsedJSON != "null" {
				parsed = true
				if u != nil {
					id := u.ID
					s.logEvent(r, &id, "parse_meal_description", "meal_slot_hint", slot, "")
				}
			}
		}

		if err := s.store.UpsertMealSlotHint(ctx, db.UpsertMealSlotHintParams{
			HouseholdID: hh.ID,
			Slot:        slot,
			RawText:     rawText,
			ParsedJSON:  parsedJSON,
			Effort:      effort,
		}); err != nil {
			log.Printf("preferences: upsert slot hint %s: %v", slot, err)
		}
	}

	msg := "Preferences saved."
	if parsed {
		msg = "Preferences saved and meal descriptions parsed."
	}
	s.setNotify(w, NotifySuccess, msg)
	if u != nil {
		id := u.ID
		s.logEvent(r, &id, "update_preferences", "household", fmt.Sprintf("%d", hh.ID), "")
	}
	http.Redirect(w, r, "/preferences", http.StatusSeeOther)
}

// splitTrimmed splits a comma-separated string and trims whitespace.
func splitTrimmed(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// handleStandingAskAdd adds one "every week" rule from Preferences.
//
//	POST /preferences/standing/add  {standing_title, standing_slot..., standing_every, standing_note}
func (s *Server) handleStandingAskAdd(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	_ = r.ParseForm()
	a := db.MealAsk{
		Title: truncateRunes(strings.TrimSpace(r.FormValue("standing_title")), 120),
		Note:  truncateRunes(strings.TrimSpace(r.FormValue("standing_note")), 300),
	}
	for _, sl := range r.Form["standing_slot"] {
		if _, ok := slotLabels[sl]; ok {
			a.Slots = append(a.Slots, sl)
		}
	}
	a.EveryDay = r.FormValue("standing_every") == "1" && len(a.Slots) > 0
	if a.Title == "" {
		s.setNotify(w, NotifyWarning, "Name the meal for the rule, e.g. Eggs.")
		http.Redirect(w, r, "/preferences#standing-heading", http.StatusSeeOther)
		return
	}
	prefs, _ := s.store.GetPreferences(r.Context(), hh.ID)
	asks := append(prefs.StandingAsks, a)
	if len(asks) > maxMealAsks {
		s.setNotify(w, NotifyWarning, "That's as many weekly rules as a plan can take.")
		http.Redirect(w, r, "/preferences#standing-heading", http.StatusSeeOther)
		return
	}
	if err := s.store.SetStandingAsks(r.Context(), hh.ID, asks); err != nil {
		log.Printf("preferences: add standing ask: %v", err)
		s.setNotify(w, NotifyDanger, "Couldn't save that rule. Try again.")
	} else {
		s.setNotify(w, NotifySuccess, "Added "+a.Title+" to your weekly rules.")
	}
	http.Redirect(w, r, "/preferences#standing-heading", http.StatusSeeOther)
}

// handleStandingAskDelete removes the i-th "every week" rule.
//
//	POST /preferences/standing/delete  {i}
func (s *Server) handleStandingAskDelete(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	i, err := strconv.Atoi(r.FormValue("i"))
	prefs, _ := s.store.GetPreferences(r.Context(), hh.ID)
	if err != nil || i < 0 || i >= len(prefs.StandingAsks) {
		http.Redirect(w, r, "/preferences#standing-heading", http.StatusSeeOther)
		return
	}
	asks := append(append([]db.MealAsk{}, prefs.StandingAsks[:i]...), prefs.StandingAsks[i+1:]...)
	if err := s.store.SetStandingAsks(r.Context(), hh.ID, asks); err != nil {
		log.Printf("preferences: delete standing ask: %v", err)
		s.setNotify(w, NotifyDanger, "Couldn't remove that rule. Try again.")
	}
	http.Redirect(w, r, "/preferences#standing-heading", http.StatusSeeOther)
}
