package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"goeat/catalog"
	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
	"goeat/pricing"
	"goeat/recipes"
	"goeat/video"
)

// calendarSlot holds one cell in the calendar grid, a day by a slot.
type calendarSlot struct {
	MealID     int64
	Title      string
	Effort     string
	Servings   int
	Cost       string
	Locked     bool
	IsLeftover bool
	IsEmpty    bool
	// AskSave puts "Save to your recipes?" on the thumbs-up: the meal isn't
	// in Recipes and the household's setting is db.SaveAIRecipesAsk.
	AskSave bool
	// Leftovers, for the card: Cooked is the portions it makes; Spare the
	// ones nobody is down to eat yet (plan.SpareLeftovers); Feeds the slots
	// eating its leftovers ("Tue lunch"); From the meal a leftovers card eats
	// ("Mon dinner").
	Cooked int
	Spare  int
	Feeds  []string
	From   string
	// Status is "cooking" | "eating_out" | "skipped" (db.Meal.Status) - the
	// meal-card icons. Meaningless when IsEmpty.
	Status string
	// Sides are the dishes served with the meal.
	Sides []calendarSide
	// CanAddSide is false once the meal has plan.MaxSides of them.
	CanAddSide bool
}

// calendarSide is one side dish on a meal card.
type calendarSide struct {
	MealID int64
	Title  string
}

// calendarDay holds one column in the calendar grid.
type calendarDay struct {
	Date       string // YYYY-MM-DD
	DateLabel  string // "Mon Jan 2"
	Headcount  int
	Guests     int             // non-household people eating that day, part of Headcount
	GuestSlots map[string]bool // slots the guests eat; empty means every slot

	Slots map[string]calendarSlot // keyed by db.MealSlots

	// Status is "cooking" | "eating_out" | "skipped"; StatusLabel is how it
	// reads in the day header. A non-cooking day contributes nothing to the
	// shopping list.
	Status      string
	StatusLabel string
	// EatingIDs is which household members are down to eat that day, used to
	// pre-tick the people picker.
	EatingIDs map[int64]bool
}

type planPageData struct {
	HasPlan           bool
	PlanID            int64
	WeekStart         string
	WeekEnd           string
	BudgetLabel       string
	TotalLabel        string
	OverBudget        bool
	ConfidenceSummary string
	Days              []calendarDay
	Members           []*db.HouseholdMember // household people picker; empty falls back to a headcount box
	HasLLM            bool
	ReadOnly          bool   // true when viewing a past or canceled plan
	Canceled          bool   // true when viewing a plan superseded by a regenerate
	Status            string // "ready" | "generating" | "error" - effective, reconciled

	Tab  string                // "plan" (calendar) | "list" (shopping list)
	List *shoppingListPageData // populated when Tab == "list"

	// Sub-tab links, carrying over the current ?week=/?plan_id= selector so
	// switching tabs keeps the same week or historic plan in view.
	PlanTabURL string
	ListTabURL string

	// Week-nav toolbar (mirrors the dashboard calendar widget). Prev/Next step
	// the viewed week by 7 days; Today jumps back to the live week. The links
	// carry ?week=<start> so resolvePlanForRequest picks that week's plan.
	WeekNavPrevURL  string
	WeekNavNextURL  string
	WeekNavTodayURL string
	WeekNavTitle    string // "Sep 6 – Sep 12"

	// TodayMidWeek is true when today isn't the live week's first day. The
	// must-include modal's regenerate button (shown only when !ReadOnly, i.e.
	// always the live week here) uses it to offer "whole week or just the
	// remaining days" - see dashPageData.TodayMidWeek for the same flag on
	// the dashboard.
	TodayMidWeek bool

	// ViewedWeek is the start (YYYY-MM-DD) of the week the toolbar is showing,
	// plan or no plan - what "Generate" and "Plan it myself" on the empty
	// state act on. CanPlanWeek is false for a week that has already ended.
	ViewedWeek  string
	CanPlanWeek bool
	// ViewedMidWeek is TodayMidWeek narrowed to the viewed week: true only
	// when that week is the live one and today is not its first day.
	ViewedMidWeek bool

	// LeftoverOffers is set right after a plan is generated
	// (?leftovers=offer): dinners cooking spare portions whose next-day lunch
	// is empty - even a lunch that wasn't ticked for planning. The page asks
	// whether to add them (POST /plan/leftovers/add).
	LeftoverOffers []leftoverOfferView
}

// leftoverOfferView is one plan.LeftoverOffer as the plan page's
// "Leftovers detected" dialog shows it.
type leftoverOfferView struct {
	SourceID    int64
	SourceTitle string
	SourceDay   string // "Mon"
	Date        string // the lunch's day, YYYY-MM-DD
	DateLabel   string // "Tue"
	Spare       int    // portions nobody is eating yet
	Needs       int    // portions the lunch feeds
	Extra       int    // more the dinner cooks to cover it; 0 when the spare is enough
}

// weekNav holds the plan page's week-switcher links, computed once so the
// empty-state and full render paths stay in sync.
type weekNav struct {
	prev, next, today, title string
}

// buildWeekNav derives the toolbar links for the week starting at weekStart,
// anchored to basePath ("/plan" or "/plan/list") so stepping weeks keeps you
// on whichever sub-tab you were viewing instead of always bouncing to the
// calendar. The links carry ?week=<start> so resolvePlanForRequest resolves
// that week's plan; a week with no plan renders the empty state, which is the
// right answer.
//
// today must carry its own explicit ?week=<todayWeekStart> rather than just
// linking to the bare basePath: with no ?week= param at all, the page falls
// back to whichever plan GetLatestPlan resolves to (the most recently
// *generated* plan, not necessarily the current week's), so a bare link back
// to basePath could silently re-land on the same stale week instead of
// actually navigating to today.
func buildWeekNav(weekStart, todayWeekStart time.Time, basePath string) weekNav {
	weekEnd := weekStart.AddDate(0, 0, 6)
	return weekNav{
		prev:  basePath + "?week=" + weekStart.AddDate(0, 0, -7).Format("2006-01-02"),
		next:  basePath + "?week=" + weekStart.AddDate(0, 0, 7).Format("2006-01-02"),
		today: basePath + "?week=" + todayWeekStart.Format("2006-01-02"),
		title: weekStart.Format("Jan 2") + " – " + weekEnd.Format("Jan 2"),
	}
}

// planTabURL points a sub-tab link (Plan / Shopping list) at path while
// carrying over whichever selector (?plan_id= or ?week=) the current request
// used, so switching tabs keeps the same week or historic plan in view
// instead of silently dropping back to the latest one.
func planTabURL(r *http.Request, path string) string {
	if id := r.URL.Query().Get("plan_id"); id != "" {
		return path + "?plan_id=" + url.QueryEscape(id)
	}
	if week := r.URL.Query().Get("week"); week != "" {
		return path + "?week=" + url.QueryEscape(week)
	}
	return path
}

// planBasePath is the sub-tab's own path, used to anchor week-nav links so
// they stay on the tab the user is viewing.
func planBasePath(tab string) string {
	if tab == "list" {
		return "/plan/list"
	}
	return "/plan"
}

// planTab returns the requested sub-tab, defaulting to the calendar.
func planTab(r *http.Request) string {
	if r.URL.Path == "/plan/list" || r.URL.Query().Get("tab") == "list" {
		return "list"
	}
	return "plan"
}

// planNavSlug maps a plan sub-tab to the header nav key so exactly one nav
// item highlights ("Plan" for the calendar, "Shopping List" for the list).
func planNavSlug(tab string) string {
	if tab == "list" {
		return "list"
	}
	return "plan"
}

// buildPricer returns a plan.Pricer that runs CostPlan using all configured stores.
func buildPricer(store db.Store, chain *pricing.Chain) plan.Pricer {
	if chain == nil {
		return nil
	}
	return func(ctx context.Context, planID int64, hh *db.Household) error {
		// Link every ingredient to a catalog item first so CostPlan can
		// aggregate by item and use per-store package definitions.
		pricing.ProgressFrom(ctx).Note("Matching ingredients to catalog items")
		if err := catalog.LinkPlanIngredients(ctx, store, hh.ID, planID); err != nil {
			return err
		}
		stores, err := store.ListStores(ctx, hh.ID)
		if err != nil {
			return err
		}
		_, err = pricing.CostPlan(ctx, store, chain, planID, hh, stores)
		return err
	}
}

// buildRescalePricer is buildPricer for a quantity-only change - guests added
// to a day, or a meal skipped/marked eating-out - where what changed is how
// much of each ingredient is needed, not what the plan contains. It rescales
// already-priced lines in place instead of CostPlan's delete-and-reprice-
// everything, so an adjustment like this never re-asks a provider for a line
// that was already priced (see pricing.RescaleShoppingList).
//
// Unlike buildPricer it never returns nil: with no price sources configured
// the list still has to follow the meals (a skipped meal's ingredients come
// off it, an unskipped one's go back on), so the rescale runs chain-less and
// writes any new line as an unpriced estimate.
func buildRescalePricer(store db.Store, chain *pricing.Chain) plan.Pricer {
	return func(ctx context.Context, planID int64, hh *db.Household) error {
		if err := catalog.LinkPlanIngredients(ctx, store, hh.ID, planID); err != nil {
			return err
		}
		stores, err := store.ListStores(ctx, hh.ID)
		if err != nil {
			return err
		}
		_, err = pricing.RescaleShoppingList(ctx, store, chain, planID, hh, stores)
		return err
	}
}

// buildPriceChecker returns a plan.PriceChecker the generation tool loop can
// call mid-draft to ground an ingredient in a real price instead of an
// LLM guess - the fix for a plan whose every meal looked individually
// reasonable but whose total quietly blew past the household's budget.
// Tries every configured store, same order buildPricer's chain.Resolve loop
// uses, and returns the first hit.
func buildPriceChecker(store db.Store, chain *pricing.Chain, householdID int64) plan.PriceChecker {
	if chain == nil {
		return nil
	}
	return func(ctx context.Context, term string) (int64, string, string, bool) {
		hh, err := store.GetHousehold(ctx, householdID)
		if err != nil || hh == nil {
			return 0, "", "", false
		}
		stores, err := store.ListStores(ctx, hh.ID)
		if err != nil {
			return 0, "", "", false
		}
		for _, gs := range stores {
			r, rerr := chain.Resolve(ctx, term, gs.ID, hh.ZIPCode)
			if rerr != nil || r == nil {
				continue
			}
			return r.PriceCents, r.PurchaseUnit, gs.Name, true
		}
		return 0, "", "", false
	}
}

// reconcilePlanStatus is the single source of truth for a plan's state across
// the dashboard, the plan page, and the generation progress screen. A row left
// at "generating" by a job that is no longer running (timeout, panic, process
// restart) is repaired here: it becomes "ready" if meals were persisted, "error"
// if not. Returns the effective status and mutates p.Status to match.
func (s *Server) reconcilePlanStatus(ctx context.Context, hhID int64, p *db.Plan) string {
	if p == nil {
		return ""
	}
	if p.Status != "generating" {
		return p.Status
	}
	if s.jobs != nil && s.jobs.Get(hhID) != nil {
		return "generating" // a job really is working on it
	}
	effective := "error"
	if meals, _ := s.store.ListMealsByPlan(ctx, p.ID); len(meals) > 0 {
		effective = "ready"
	}
	_ = s.store.UpdatePlanStatus(ctx, p.ID, effective)
	p.Status = effective
	if effective == "ready" {
		// The normal success path (plan.GenerateForWeek) retires other plans for the
		// same week once it confirms "ready" - do the same here, since a job
		// that died without updating status (e.g. a server restart mid-run)
		// bypasses that path entirely and leaves stale "ready" plans stacked
		// up for the same week.
		if err := s.store.CancelOtherPlansForWeek(ctx, hhID, p.WeekStart, p.ID); err != nil {
			log.Printf("reconcile: cancel other plans for week %s failed: %v", p.WeekStart, err)
		}
	}
	return effective
}

// resolvePlanForRequest picks which plan a /plan request (the calendar tab,
// the shopping list tab, or the list's polling fragment) is about, from
// ?plan_id=/?week=/neither, so every one of them agrees on the same week.
//
// ?plan_id=123 loads one specific plan (e.g. a canceled one from
// /plan/history - its own week now resolves to whatever superseded it, so it
// can only be reached by id) and is always read-only. ?week=YYYY-MM-DD loads
// that week's plan and is read-only only for a week that has already ended:
// the live week and any later one stay editable, which is what lets next
// week be planned, by hand or by the AI, before it starts. Every edit
// handler finds its plan from the date or meal it was given (planForDate,
// loadOwnedMeal), not from "the latest plan", so an edit made on a future
// week's board lands on that week.
//
// A viewer always gets readOnly: the page's existing read-only mode is exactly
// "show everything, offer no edits", which is what the viewer role means.
func (s *Server) resolvePlanForRequest(ctx context.Context, hh *db.Household, r *http.Request) (p *db.Plan, readOnly bool) {
	p, readOnly = s.resolvePlanWeek(ctx, hh, r)
	return p, readOnly || !middleware.CanEdit(r)
}

func (s *Server) resolvePlanWeek(ctx context.Context, hh *db.Household, r *http.Request) (p *db.Plan, readOnly bool) {
	if idStr := r.URL.Query().Get("plan_id"); idStr != "" {
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
			if found, _ := s.store.GetPlanByID(ctx, id); found != nil && found.HouseholdID == hh.ID {
				p = found
			}
		}
		return p, true
	}
	liveWeekStart, _ := plan.WeekBounds(time.Now().UTC(), s.cfg.WeekStartDay)
	if week := r.URL.Query().Get("week"); week != "" {
		p, _ = s.store.GetPlanByWeekStart(ctx, hh.ID, week)
		// An unparseable ?week= finds no plan; read-only is the safe side.
		asked, err := time.Parse("2006-01-02", week)
		return p, err != nil || asked.UTC().Before(liveWeekStart)
	}
	p, _ = s.store.GetLatestPlan(ctx, hh.ID)
	// GetLatestPlan is "most recently created", not "current or later" - a
	// stale plan from a past week (nothing generated yet for this week, or
	// the newest plan got deleted) must not be shown as if it's the live
	// week's plan. Fall back to whatever plan actually belongs to the live
	// week, which may be none.
	if p != nil {
		if ws, err := time.Parse("2006-01-02", p.WeekStart); err == nil && ws.UTC().Before(liveWeekStart) {
			p, _ = s.store.GetPlanByWeekStart(ctx, hh.ID, liveWeekStart.Format("2006-01-02"))
		}
	}
	return p, false
}

// handlePlanListFragment serves just the shopping-list markup (no layout),
// so the "Shopping list" tab can poll it while pricing runs in the
// background after generation and swap in newly priced rows without a full
// page reload. See shopping_list_body.html's poll loop.
//
//	GET /plan/list/fragment
func (s *Server) handlePlanListFragment(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Error(w, "no household", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	p, past := s.resolvePlanWeek(ctx, hh, r)
	readOnly := past || !middleware.CanEdit(r)
	listView := s.buildShoppingListView(ctx, hh, p, readOnly, past)
	s.renderFragment(w, r, "shoppingListBody", "list", planPageData{
		HasPlan:  listView.HasPlan,
		Tab:      "list",
		List:     &listView,
		ReadOnly: readOnly,
	})
}

// handlePlanListStopPricing aborts whichever background pricing run
// (priceInBackground after generation, or repriceInBackground after a
// day/meal edit) is currently filling in this plan's shopping list, leaving
// every not-yet-priced line on its own tier-3/default fallback instead of
// waiting for more live or AI lookups. See the "Stop pricing" button in
// shopping_list_body.html's pending-pricing banner.
//
//	POST /plan/list/stop-pricing
func (s *Server) handlePlanListStopPricing(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Error(w, "no household", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	p, _ := s.resolvePlanForRequest(ctx, hh, r)
	if p == nil {
		http.Error(w, "no plan", http.StatusNotFound)
		return
	}
	plan.StopPricing(p.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePlanPage(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	tab := planTab(r)

	// Resolved once, up front, so the calendar tab and the shopping-list tab
	// always agree on which week they're showing - switching tabs used to
	// silently drop back to the latest week's shopping list even while
	// viewing a past plan.
	p, past := s.resolvePlanWeek(ctx, hh, r)
	readOnly := past || !middleware.CanEdit(r)

	var listView *shoppingListPageData
	if tab == "list" {
		v := s.buildShoppingListView(ctx, hh, p, readOnly, past)
		listView = &v
	}

	status := s.reconcilePlanStatus(ctx, hh.ID, p)

	// Week the toolbar is anchored to: the ?week= param when navigating, else
	// the resolved plan's week, else the live week. Computed once so the
	// empty-state and full render paths stay in sync.
	todayWeekStart, _ := plan.WeekBounds(time.Now().UTC(), s.cfg.WeekStartDay)
	todayMidWeek := !time.Now().UTC().Truncate(24 * time.Hour).Equal(todayWeekStart)
	viewedWeekStart := todayWeekStart
	if week := r.URL.Query().Get("week"); week != "" {
		if t, err := time.Parse("2006-01-02", week); err == nil {
			viewedWeekStart = t
		}
	} else if p != nil {
		if t, err := time.Parse("2006-01-02", p.WeekStart); err == nil {
			viewedWeekStart = t
		}
	}
	weekNav := buildWeekNav(viewedWeekStart, todayWeekStart, planBasePath(tab))
	viewedWeek := viewedWeekStart.Format("2006-01-02")
	canPlanWeek := !viewedWeekStart.Before(todayWeekStart)
	viewedMidWeek := todayMidWeek && viewedWeekStart.Equal(todayWeekStart)
	planTabHref := planTabURL(r, "/plan")
	listTabHref := planTabURL(r, "/plan/list")

	// Show any plan that actually has meals, whatever its status - a plan
	// still finishing (or one that erred after persisting some meals) is far
	// more useful on screen than an empty "no plan" card. A ready plan with no
	// meals is shown too: that is a plan being built by hand (plan.CreateManual),
	// or one whose meals were all removed, and its empty slots are where the
	// next meal gets added. Only fall back to the empty state when there is
	// genuinely nothing to show.
	var meals []*db.Meal
	if p != nil {
		meals, _ = s.store.ListMealsByPlan(ctx, p.ID)
	}
	if p == nil || (len(meals) == 0 && status != "ready") {
		if status == "error" {
			s.setNotify(w, NotifyDanger, "The last plan generation failed. Check Settings → AI Logs for details, then regenerate.")
		} else if status == "generating" {
			s.setNotify(w, NotifyInfo, "Your plan is still generating. This page will fill in once it's ready.")
		}
		s.renderWithPage(w, r, "plan", planNavSlug(tab), planPageData{
			HasPlan:         false,
			ReadOnly:        readOnly,
			HasLLM:          s.llmGen() != nil,
			Tab:             tab,
			List:            listView,
			PlanTabURL:      planTabHref,
			ListTabURL:      listTabHref,
			WeekNavPrevURL:  weekNav.prev,
			WeekNavNextURL:  weekNav.next,
			WeekNavTodayURL: weekNav.today,
			WeekNavTitle:    weekNav.title,
			TodayMidWeek:    todayMidWeek,
			ViewedWeek:      viewedWeek,
			CanPlanWeek:     canPlanWeek,
			ViewedMidWeek:   viewedMidWeek,
		})
		return
	}

	// Priced once per plan and split across meals below - a query per meal
	// would mean over 20 identical lookups for one calendar page.
	var shoppingLines []*db.ShoppingListItem
	if p != nil {
		shoppingLines, _ = s.store.ListShoppingListItems(ctx, p.ID)
	}

	askSave := false
	if p != nil {
		if prefs, _ := s.store.GetPreferences(ctx, p.HouseholdID); prefs != nil {
			askSave = db.NormalizeSaveAIRecipes(prefs.SaveAIRecipes) == db.SaveAIRecipesAsk
		}
	}

	// Who eats whose leftovers, for the cards' leftover notes.
	byID := make(map[int64]*db.Meal, len(meals))
	deps := map[int64][]*db.Meal{}
	for _, m := range meals {
		byID[m.ID] = m
		if m.IsLeftover && m.LeftoverSourceMealID != nil {
			deps[*m.LeftoverSourceMealID] = append(deps[*m.LeftoverSourceMealID], m)
		}
	}
	sidesOf := map[int64][]calendarSide{}
	if sides, err := s.store.ListSidesByPlan(ctx, p.ID); err != nil {
		log.Printf("plan page: list sides of plan %d: %v", p.ID, err)
	} else {
		for _, sd := range sides {
			sidesOf[*sd.SideOfMealID] = append(sidesOf[*sd.SideOfMealID], calendarSide{MealID: sd.ID, Title: sd.Title})
		}
	}
	slotLabel := func(m *db.Meal) string { return weekdayShort(m.Day) + " " + m.Slot }

	// Build a map keyed by "date|slot" for fast calendar lookup.
	mealMap := make(map[string]calendarSlot, len(meals))
	for _, m := range meals {
		key := m.Day + "|" + m.Slot
		cost := ""
		// Leftovers were paid for by their source meal - see mealCostLabel.
		if len(shoppingLines) > 0 && !m.IsLeftover {
			ings, _ := s.store.ListIngredientsByMeal(ctx, m.ID)
			if cents := mealCostCentsFromLines(shoppingLines, ings); cents > 0 {
				cost = fmt.Sprintf("$%.2f", float64(cents)/100)
			}
		}
		mealMap[key] = calendarSlot{
			MealID:     m.ID,
			Title:      m.Title,
			Effort:     m.Effort,
			Servings:   m.Servings,
			Cost:       cost,
			Locked:     m.Locked,
			IsLeftover: m.IsLeftover,
			Status:     m.Status,
			AskSave:    askSave && m.CatalogRecipeID == nil && !m.IsLeftover,
			Cooked:     m.CookedPortions,
			Sides:      sidesOf[m.ID],
			CanAddSide: len(sidesOf[m.ID]) < plan.MaxSides,
		}
		cell := mealMap[key]
		if m.IsLeftover {
			if m.LeftoverSourceMealID != nil {
				if src := byID[*m.LeftoverSourceMealID]; src != nil {
					cell.From = slotLabel(src)
				}
			}
		} else {
			cell.Spare = plan.SpareLeftovers(m, deps[m.ID])
			for _, d := range deps[m.ID] {
				cell.Feeds = append(cell.Feeds, slotLabel(d))
			}
		}
		mealMap[key] = cell
	}

	// Load per-day overrides: who is eating and whether the day is cooked.
	planDays, _ := s.store.ListPlanDays(ctx, p.ID)
	dayByDate := make(map[string]*db.PlanDay, len(planDays))
	for _, pd := range planDays {
		dayByDate[pd.Date] = pd
	}
	members, _ := s.store.ListHouseholdMembers(ctx, hh.ID)

	var leftoverOffersView []leftoverOfferView
	if r.URL.Query().Get("leftovers") == "offer" && !readOnly && tab == "plan" && status == "ready" &&
		leftoversWelcome(ctx, s.store, hh.ID) {
		leftoverOffersView = s.leftoverOffers(hh, p, meals, planDays)
	}

	// Build the 7-day column slice ordered by date.
	weekStart, _ := time.Parse("2006-01-02", p.WeekStart)
	days := make([]calendarDay, 7)
	for i := range days {
		date := weekStart.AddDate(0, 0, i)
		dateStr := date.Format("2006-01-02")
		slots := make(map[string]calendarSlot, len(db.MealSlots))
		for _, slot := range db.MealSlots {
			key := dateStr + "|" + slot
			if cs, ok := mealMap[key]; ok {
				slots[slot] = cs
			} else {
				slots[slot] = calendarSlot{IsEmpty: true}
			}
		}
		hc := hh.HouseholdSize
		guests := 0
		guestSlots := map[string]bool{}
		status := db.DayCooking
		eating := map[int64]bool{}
		if pd, ok := dayByDate[dateStr]; ok {
			if pd.Headcount > 0 {
				hc = pd.Headcount
			}
			guests = pd.Guests
			for _, sl := range pd.GuestSlots {
				guestSlots[sl] = true
			}
			if pd.Status != "" {
				status = pd.Status
			}
			for _, id := range pd.MemberIDs {
				eating[id] = true
			}
		}
		// A day with members but no recorded selection means "everyone" -
		// which is what generation seeds, and what an unticked picker would
		// otherwise misrepresent as nobody.
		if len(eating) == 0 {
			for _, m := range members {
				eating[m.ID] = true
			}
		}
		days[i] = calendarDay{
			Date:        dateStr,
			DateLabel:   date.Format("Mon Jan 2"),
			Headcount:   hc,
			Guests:      guests,
			GuestSlots:  guestSlots,
			Slots:       slots,
			Status:      status,
			StatusLabel: dayStatusLabel[status],
			EatingIDs:   eating,
		}
	}

	totalLabel := ""
	if p.TotalCents > 0 {
		totalLabel = fmt.Sprintf("$%.2f", float64(p.TotalCents)/100)
	}

	s.renderWithPage(w, r, "plan", planNavSlug(tab), planPageData{
		HasPlan:           true,
		Members:           members,
		PlanID:            p.ID,
		WeekStart:         p.WeekStart,
		WeekEnd:           p.WeekEnd,
		BudgetLabel:       fmt.Sprintf("$%.0f", float64(p.BudgetCents)/100),
		TotalLabel:        totalLabel,
		OverBudget:        p.TotalCents > p.BudgetCents && p.TotalCents > 0,
		ConfidenceSummary: p.ConfidenceSummary,
		Days:              days,
		HasLLM:            s.llmGen() != nil,
		ReadOnly:          readOnly,
		Canceled:          p.Canceled,
		Status:            status,
		Tab:               tab,
		List:              listView,
		PlanTabURL:        planTabHref,
		ListTabURL:        listTabHref,
		WeekNavPrevURL:    weekNav.prev,
		WeekNavNextURL:    weekNav.next,
		WeekNavTodayURL:   weekNav.today,
		WeekNavTitle:      weekNav.title,
		TodayMidWeek:      todayMidWeek,
		ViewedWeek:        viewedWeek,
		CanPlanWeek:       canPlanWeek,
		ViewedMidWeek:     viewedMidWeek,
		LeftoverOffers:    leftoverOffersView,
	})
}

// historyPlanRow pairs a plan with whether /plan/history (or the dashboard's
// plan-history card) should offer a Regenerate action for it - see
// canRegeneratePlan - and, when it does, whether that retry is for the live
// week on a day other than its first (TodayMidWeek) - the must-include
// modal's "whole week or just the remaining days" choice only makes sense
// then, same as everywhere else it's offered (dashPageData/
// planPageData.TodayMidWeek).
type historyPlanRow struct {
	*db.Plan
	CanRegenerate bool
	TodayMidWeek  bool
}

// canRegeneratePlan reports whether a retry from /plan/history would
// actually be accepted by handlePlanGenerate: the plan's own week is current
// or future (past weeks are refused there - see its comment), and the plan
// is the active, failed attempt for that week rather than one already
// superseded by a later regenerate (canceled) or one that finished fine
// (ready).
func canRegeneratePlan(p *db.Plan, curStart time.Time) bool {
	if p.Status != "error" || p.Canceled {
		return false
	}
	ws, err := time.Parse("2006-01-02", p.WeekStart)
	return err == nil && !ws.Before(curStart)
}

// planIsMidWeekRetry reports whether a regeneratable plan's own week is the
// live week on a day other than its first - see historyPlanRow.TodayMidWeek.
func planIsMidWeekRetry(p *db.Plan, curStart time.Time, todayMidWeek bool) bool {
	return todayMidWeek && p.WeekStart == curStart.Format("2006-01-02")
}

// handlePlanHistory lists all past plans with optional date-range filtering.
// Accepts ?from=YYYY-MM-DD&to=YYYY-MM-DD; params are URL-reflected.
func (s *Server) handlePlanHistory(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")

	var plans []*db.Plan
	if from != "" && to != "" {
		plans, _ = s.store.ListPlansInRange(ctx, hh.ID, from, to)
	} else {
		plans, _ = s.store.ListPlans(ctx, hh.ID)
	}

	now := time.Now()
	curStart, _ := plan.WeekBounds(now, s.cfg.WeekStartDay)
	todayMidWeek := !now.Truncate(24 * time.Hour).Equal(curStart)
	rows := make([]historyPlanRow, len(plans))
	for i, p := range plans {
		canRegen := canRegeneratePlan(p, curStart)
		rows[i] = historyPlanRow{
			Plan:          p,
			CanRegenerate: canRegen,
			TodayMidWeek:  canRegen && planIsMidWeekRetry(p, curStart, todayMidWeek),
		}
	}

	type historyPageData struct {
		Plans  []historyPlanRow
		From   string
		To     string
		Page   Pagination
		HasLLM bool
	}
	rows, page := paginate(r, rows)
	s.render(w, r, "history", historyPageData{Plans: rows, From: from, To: to, Page: page, HasLLM: s.llmGen() != nil})
}

// handlePlanHistoryDetail serves the JSON the history page's row-click modal
// renders - week/status/budget summary plus every meal grouped by day, so
// the household can see what a past (or failed) plan actually contained
// without leaving /plan/history to open the full calendar.
//
//	GET /plan/history/{id}/detail
func (s *Server) handlePlanHistoryDetail(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
		return
	}
	ctx := r.Context()
	p, err := s.store.GetPlanByID(ctx, id)
	if err != nil || p == nil || p.HouseholdID != hh.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "plan not found"})
		return
	}

	meals, _ := s.store.ListMealsByPlan(ctx, p.ID)
	byDay := make(map[string][]map[string]any)
	var dayOrder []string
	for _, m := range meals {
		if _, seen := byDay[m.Day]; !seen {
			dayOrder = append(dayOrder, m.Day)
		}
		byDay[m.Day] = append(byDay[m.Day], map[string]any{
			"slot":  m.Slot,
			"title": m.Title,
		})
	}
	sort.Strings(dayOrder)
	days := make([]map[string]any, 0, len(dayOrder))
	for _, d := range dayOrder {
		days = append(days, map[string]any{
			"date_label": dayLabel(d),
			"meals":      byDay[d],
		})
	}

	totalLabel, budgetLabel := "", ""
	if p.TotalCents > 0 {
		totalLabel = fmt.Sprintf("$%.2f", float64(p.TotalCents)/100)
	}
	if p.BudgetCents > 0 {
		budgetLabel = fmt.Sprintf("$%.0f", float64(p.BudgetCents)/100)
	}

	now := time.Now()
	curStart, _ := plan.WeekBounds(now, s.cfg.WeekStartDay)
	todayMidWeek := !now.Truncate(24 * time.Hour).Equal(curStart)
	canRegen := canRegeneratePlan(p, curStart)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"plan_id":        p.ID,
		"week_start":     p.WeekStart,
		"week_label":     fmtMonthDay(p.WeekStart) + " - " + fmtMonthDay(p.WeekEnd),
		"status":         p.Status,
		"canceled":       p.Canceled,
		"total_label":    totalLabel,
		"budget_label":   budgetLabel,
		"confidence":     p.ConfidenceSummary,
		"meal_count":     len(meals),
		"days":           days,
		"can_view":       p.Status == "ready",
		"can_regenerate": canRegen,
		"mid_week":       canRegen && planIsMidWeekRetry(p, curStart, todayMidWeek),
		"has_llm":        s.llmGen() != nil,
		"request":        s.planRequestViewFor(ctx, hh.ID, p),
	})
}

// handlePlanDelete removes a plan (and its meals/recipes/ingredients via
// cascade). Scoped to the caller's household.
func (s *Server) handlePlanDelete(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := s.store.DeletePlan(r.Context(), hh.ID, id); err != nil {
		s.setNotify(w, NotifyDanger, "Could not delete that plan.")
	} else {
		s.setNotify(w, NotifySuccess, "Plan deleted.")
	}

	// Land on history regardless of which page the delete came from.
	http.Redirect(w, r, "/plan/history", http.StatusSeeOther)
}

// runPlanGenerationJob wraps one call to plan.GenerateForWeek/ResumeGeneration in
// the job bookkeeping (status emission, hard timeout, success/error events)
// both entry points below share, so neither can drift from the other on how
// progress is reported.
func (s *Server) runPlanGenerationJob(hhID int64, generate func(ctx context.Context, pricer plan.Pricer, checker plan.PriceChecker, j *plan.Job) (int64, error)) (job *plan.Job, started bool) {
	pricer := buildPricer(s.store, s.priceChain())
	checker := buildPriceChecker(s.store, s.priceChain(), hhID)

	return s.jobs.Start(context.Background(), hhID, func(j *plan.Job) {
		j.EmitStatus("Resolving preferences…")

		// Hard ceiling: a stalled LLM or pricing call must not leave the job
		// (and the progress screen) spinning forever. Costing a full week can
		// mean a live scrape or AI price estimate per ingredient (30+ calls),
		// so this needs real headroom - 5 minutes was cutting pricing off
		// mid-pass, silently leaving items unpriced and the plan total at $0.
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		j.SetCancel(cancel) // the progress screen's Cancel button

		j.EmitStatus("Asking the AI to build your week… (this can take a while depending on your provider)")

		planID, err := generate(ctx, pricer, checker, j)
		if err != nil && j.Canceled() {
			// The household pulled the plug. Drop the half-built plan so it
			// doesn't linger as the "latest" plan in a generating/error state.
			if planID != 0 {
				dctx, dcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				_ = s.store.DeletePlan(dctx, hhID, planID)
				dcancel()
			}
			s.setResumableGen(hhID, nil)
			j.Status = plan.JobFailed
			j.Error = "canceled"
			j.Emit(plan.JobEvent{Type: "canceled", Message: "Generation canceled"})
			return
		}
		if err != nil {
			log.Printf("plan generation error household=%d: %v", hhID, err)
			// A cut-off reply keeps its whole generation in memory so the
			// progress screen can offer "Try again" with a bigger budget.
			// "resumable" goes out before "error": the page closes the stream
			// on "error".
			var te *plan.TruncatedError
			if errors.As(err, &te) {
				s.setResumableGen(hhID, te)
				j.Emit(plan.JobEvent{Type: "resumable", Message: strconv.Itoa(te.MaxTokens)})
			}
			j.Status = plan.JobFailed
			j.Error = err.Error()
			j.Emit(plan.JobEvent{Type: "error", Message: err.Error()})
			return
		}
		s.setResumableGen(hhID, nil)
		j.Status = plan.JobDone
		j.PlanID = planID
		j.Emit(plan.JobEvent{Type: "done", Message: "Plan ready", PlanID: planID})
	})
}

// startPlanGenerationForWeek launches a background generation job for one
// week, unless one is already running (single-flight, see plan.JobManager) -
// the generate dialog's submit, and the auto-plan scheduler
// (RunAutoPlanScheduler) with nothing asked. See resolveGenerateTarget for
// why past weeks never reach this. requested is the household's "make sure to include this
// week" list gathered on the generate form; nil when they asked for nothing
// specific. fromDate is plan.GenerateForWeek's "start here, not at weekStart"
// - pass weekStart itself for the normal full-week case. req is the form
// itself, saved on the plan so it can be reused (db.PlanRequest); nil for a
// caller with no form.
func (s *Server) startPlanGenerationForWeek(hhID int64, weekStart, fromDate time.Time, requested, onHand []string, req *db.PlanRequest) (job *plan.Job, started bool) {
	store, gen := s.store, s.llmGen()
	return s.runPlanGenerationJob(hhID, func(ctx context.Context, pricer plan.Pricer, checker plan.PriceChecker, j *plan.Job) (int64, error) {
		s.setResumableGen(hhID, nil) // a fresh generation supersedes any cut-off one
		return plan.GenerateForWeek(ctx, store, gen, hhID, weekStart, fromDate, pricer, checker, j, requested, onHand, req)
	})
}

// maxResumeTokens caps what "Try again" may ask for. Above most providers'
// real output limits; a model that rejects the number fails with its own
// error, and the cut-off generation stays resumable at a smaller value.
const maxResumeTokens = 200000

func (s *Server) setResumableGen(hhID int64, te *plan.TruncatedError) {
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	if te == nil {
		delete(s.resumableGen, hhID)
		return
	}
	s.resumableGen[hhID] = te
}

func (s *Server) resumableGenFor(hhID int64) *plan.TruncatedError {
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	return s.resumableGen[hhID]
}

// handlePlanGenerateCancel aborts the household's in-flight generation. The
// job itself reports the outcome over the progress screen's event stream.
func (s *Server) handlePlanGenerateCancel(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Error(w, "no household", http.StatusUnauthorized)
		return
	}
	if job := s.jobs.Get(hh.ID); job != nil {
		job.Cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePlanGenerateResume is the progress screen's "Try again" after a reply
// was cut off at the output-token limit: it re-sends the exact request that
// was cut off, now with max_tokens as its budget, and finishes that same
// generation - no preference resolution, new plan row, or tool lookups again.
func (s *Server) handlePlanGenerateResume(w http.ResponseWriter, r *http.Request) {
	gen := s.llmGen()
	if gen == nil {
		http.Error(w, "No LLM configured", http.StatusServiceUnavailable)
		return
	}
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	te := s.resumableGenFor(hh.ID)
	if te == nil {
		s.setNotify(w, NotifyDanger, "There's nothing to resume - that generation is gone (a newer one replaced it, or the server restarted). Generate the plan again.")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	maxTokens, err := strconv.Atoi(strings.TrimSpace(r.FormValue("max_tokens")))
	if err != nil || maxTokens <= te.MaxTokens || maxTokens > maxResumeTokens {
		s.setNotify(w, NotifyDanger, fmt.Sprintf("Pick a limit above %d and at most %d tokens.", te.MaxTokens, maxResumeTokens))
		http.Redirect(w, r, "/plan/generate", http.StatusSeeOther)
		return
	}

	s.runPlanGenerationJob(hh.ID, func(ctx context.Context, _ plan.Pricer, _ plan.PriceChecker, j *plan.Job) (int64, error) {
		j.EmitStatus(fmt.Sprintf("Asking the AI again with room for %d tokens…", maxTokens))
		return plan.ResumeGeneration(ctx, gen, te, maxTokens, j)
	})
	http.Redirect(w, r, "/plan/generate", http.StatusSeeOther)
}

// generateTarget is which days one generate request plans.
type generateTarget struct {
	WeekStart time.Time
	// FromDate is the first day planned: WeekStart, or today for "just the
	// remaining days" of a week already underway.
	FromDate time.Time
	// Rolled is true when no week was named and today is the last day of its
	// week, so the target moved on to the week after (plan.PlanningWeek).
	Rolled bool
	// MidWeek is true when the target is the live week and today is not its
	// first day - the only time "remaining days" differs from the whole week.
	MidWeek bool
}

var (
	errGenerateBadWeek  = errors.New("that isn't a valid week")
	errGeneratePastWeek = errors.New("past weeks can't be planned")
)

// resolveGenerateTarget turns the generate form's "week" and "scope" fields
// into the days that will be planned. It is the one place that decision is
// made: the dialog's date preview (handlePlanGeneratePreview) and the submit
// itself (handlePlanGenerate) both call it, so what the dialog says will
// happen is what happens.
//
// week is YYYY-MM-DD, any day within the wanted week; "" means "whichever week
// someone planning right now wants" - the week containing today, or the next
// one when today is the last day of its week. Only the current week and later
// are allowed: a plan for a week that has already ended would have every
// screen that asks for "the latest plan" showing last week's shopping list.
// On errGeneratePastWeek the returned WeekStart is still that week's start,
// for the caller's redirect.
//
// scope "remaining" skips the days of the live week that have already
// happened; it is ignored for any other week, where nothing has happened yet.
func (s *Server) resolveGenerateTarget(week, scope string, now time.Time) (generateTarget, error) {
	var t generateTarget
	curStart, _ := plan.WeekBounds(now, s.cfg.WeekStartDay)
	if week = strings.TrimSpace(week); week == "" {
		t.WeekStart, t.Rolled = plan.PlanningWeek(now, s.cfg.WeekStartDay)
	} else {
		asked, err := time.Parse("2006-01-02", week)
		if err != nil {
			return t, errGenerateBadWeek
		}
		t.WeekStart, _ = plan.WeekBounds(asked, s.cfg.WeekStartDay)
		if t.WeekStart.Before(curStart) {
			return t, errGeneratePastWeek
		}
	}
	today := now.UTC().Truncate(24 * time.Hour)
	t.MidWeek = t.WeekStart.Equal(curStart) && !today.Equal(curStart)
	t.FromDate = t.WeekStart
	if scope == "remaining" && t.MidWeek {
		t.FromDate = today
	}
	return t, nil
}

// handlePlanGenerate starts a background generation job for the days
// resolveGenerateTarget picks, then redirects to the progress screen.
//
// With no LLM configured the same dialog builds the plan from saved recipes
// instead (plan.FillFromRecipes), synchronously, and lands on the plan.
func (s *Server) handlePlanGenerate(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}

	requested, pickedRecipes, asks := s.buildRequestedMeals(r, hh.ID)
	target, err := s.resolveGenerateTarget(r.FormValue("week"), r.FormValue("scope"), time.Now())
	switch {
	case errors.Is(err, errGeneratePastWeek):
		s.setNotify(w, NotifyDanger, "Past weeks can't be regenerated - they're kept in Plan History for reference.")
		http.Redirect(w, r, "/?cal=week&calref="+target.WeekStart.Format("2006-01-02"), http.StatusSeeOther)
		return
	case err != nil:
		s.setNotify(w, NotifyDanger, "That isn't a valid week.")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	// r.Form parsed by buildRequestedMeals. The dialog's rows (name, quantity,
	// unit) are saved to the pantry first, so what the plan is told about
	// matches what the Pantry page says; on_hand_items/on_hand_text are the
	// older name-only inputs, still honoured.
	entries := parseOnHandEntries(r.Form["on_hand_name"], r.Form["on_hand_qty"], r.Form["on_hand_unit"])
	if r.FormValue("replace_pantry") == "1" {
		// "Replace my pantry with this list": last week's stock goes, so
		// the plan and the shopping list only see what was just listed.
		if err := s.store.DeleteAllPantryItemsForHousehold(r.Context(), hh.ID); err != nil {
			log.Printf("plan generate: replace pantry household=%d: %v", hh.ID, err)
		}
	}
	s.saveOnHandToPantry(r, hh.ID, entries)
	other := parseOnHand(r.Form["on_hand_items"], r.FormValue("on_hand_text"))
	onHand := parseOnHand(append(onHandLabels(entries), other...), "")

	req := &db.PlanRequest{
		Asks:        asks,
		Recipes:     pickedRecipes,
		Text:        typedAsks(r.FormValue("must_include_text")),
		OnHandOther: other,
		Scope:       "full",
		Novelty:     parseNovelty(r.FormValue("novelty")),
	}
	if v := r.FormValue("save_recipes"); v != "" {
		req.SaveRecipes = db.NormalizeSaveAIRecipes(v)
	}
	req.Slots = parsePlanSlots(r.Form["slot"], target.WeekStart)
	if len(r.Form["slot"]) > 0 && len(req.Slots) == 0 {
		s.setNotify(w, NotifyDanger, "Pick at least one meal in that week to plan.")
		http.Redirect(w, r, "/plan?week="+target.WeekStart.Format("2006-01-02"), http.StatusSeeOther)
		return
	}
	// The split the review step showed, so the plan is what it said.
	if n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("saved_meals"))); err == nil && n >= 0 {
		req.SavedMeals = &n
	}
	if !target.FromDate.Equal(target.WeekStart) {
		req.Scope = "remaining"
	}
	for _, e := range entries {
		req.OnHand = append(req.OnHand, db.PlanRequestOnHand{Name: e.Name, Quantity: e.Quantity, Unit: e.Unit})
	}

	// "Remember every week": the household's standing rules become exactly
	// the rows ticked so. Owners only - they are household preferences.
	if r.FormValue("asks_present") == "1" && middleware.CanOwn(r) {
		rows, remember := parseMealAsks(r.Form)
		var standing []db.MealAsk
		for i, a := range rows {
			if !remember[i] {
				continue
			}
			if a.RecipeID != 0 {
				rc, err := s.store.GetCatalogRecipe(r.Context(), a.RecipeID)
				if err != nil || rc == nil || rc.HouseholdID != hh.ID {
					continue
				}
				a.Title = rc.Title
			}
			standing = append(standing, a)
		}
		if err := s.store.SetStandingAsks(r.Context(), hh.ID, standing); err != nil {
			log.Printf("plan generate: save standing asks household=%d: %v", hh.ID, err)
		}
	}

	if s.llmGen() == nil {
		s.fillPlanWithoutLLM(w, r, hh, target, req)
		return
	}

	s.startPlanGenerationForWeek(hh.ID, target.WeekStart, target.FromDate, requested, onHand, req)
	http.Redirect(w, r, "/plan/generate", http.StatusSeeOther)
}

// fillPlanWithoutLLM is handlePlanGenerate with no AI provider: the ticked
// slots get saved recipes (plan.FillFromRecipes) and the shopping list is
// built and priced in the background, as after a hand-filled meal.
func (s *Server) fillPlanWithoutLLM(w http.ResponseWriter, r *http.Request, hh *db.Household, target generateTarget, req *db.PlanRequest) {
	week := target.WeekStart.Format("2006-01-02")
	res, err := plan.FillFromRecipes(r.Context(), s.store, hh.ID, target.WeekStart, target.FromDate, req, nil)
	switch {
	case errors.Is(err, plan.ErrNoRecipes):
		s.setNotify(w, NotifyWarning, "You have no saved recipes to plan with yet. Add some on the Recipes page, or start the week empty with \"Plan it myself\".")
		http.Redirect(w, r, "/recipes", http.StatusSeeOther)
		return
	case err != nil:
		log.Printf("plan fill household=%d week=%s: %v", hh.ID, week, err)
		s.setNotify(w, NotifyDanger, "Couldn't build that plan. Try again.")
		http.Redirect(w, r, "/plan?week="+week, http.StatusSeeOther)
		return
	}
	s.repriceInBackground(res.PlanID, hh, false)

	msg := fmt.Sprintf("Planned %d %s from your saved recipes.", res.Filled, pluralize(res.Filled, "meal", "meals"))
	if res.Leftovers > 0 {
		msg += fmt.Sprintf(" %d of them %s leftovers from a bigger batch cooked the day before.", res.Leftovers, pluralize(res.Leftovers, "is", "are"))
	}
	if res.Kept > 0 {
		msg += fmt.Sprintf(" Kept %d you already had.", res.Kept)
	}
	if res.Empty > 0 {
		msg += fmt.Sprintf(" %d %s left empty - you ran out of recipes; add one to any empty slot.", res.Empty, pluralize(res.Empty, "slot was", "slots were"))
	}
	if res.SidesShort > 0 {
		msg += fmt.Sprintf(" %d side %s couldn't be filled - tag more saved recipes \"side\", or add one from a meal's menu.", res.SidesShort, pluralize(res.SidesShort, "dish", "dishes"))
	}
	if len(res.Unmatched) > 0 {
		msg += fmt.Sprintf(" No saved recipe matched %s, so %s skipped.", quotedList(res.Unmatched), pluralize(len(res.Unmatched), "it was", "they were"))
	}
	if strings.TrimSpace(req.Text) != "" {
		msg += " Typed meals need an AI provider, so they were skipped - paste a recipe link instead to import it."
	}
	kind := NotifySuccess
	if res.Empty > 0 || res.SidesShort > 0 {
		kind = NotifyWarning
	}
	s.setNotify(w, kind, msg)
	// leftovers=offer: the plan page asks whether to plan next-day lunches
	// from any spare portions the week now cooks.
	http.Redirect(w, r, "/plan?week="+week+"&leftovers=offer", http.StatusSeeOther)
}

// parsePlanSlots reads the calendar step's ticked meals ("2026-12-14|dinner",
// or "2026-12-25|dinner|3" with that many side dishes) for the week starting
// weekStart. Anything malformed, outside the week, or
// repeated is dropped.
func parsePlanSlots(raw []string, weekStart time.Time) []db.PlanSlot {
	start := weekStart.Format("2006-01-02")
	end := weekStart.AddDate(0, 0, 6).Format("2006-01-02")
	seen := map[string]bool{}
	var out []db.PlanSlot
	for _, v := range raw {
		date, slot, ok := strings.Cut(strings.TrimSpace(v), "|")
		slot, sides, _ := strings.Cut(slot, "|")
		key := date + "|" + slot
		if !ok || date < start || date > end || seen[key] {
			continue
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			continue
		}
		if !db.ValidSlot(slot) {
			continue
		}
		n, _ := strconv.Atoi(sides)
		seen[key] = true
		out = append(out, db.PlanSlot{Date: date, Slot: slot, Sides: min(max(0, n), plan.MaxSides)})
	}
	return out
}

// parseNovelty reads the generate dialog's "stick to what I know" / "try
// something new" slider, posted as a whole percentage, into the 0-1 chance
// plan.GenerateForWeek rolls per meal. nil when the field is absent or
// unusable, which leaves the choice to whatever the household used last.
func parseNovelty(raw string) *float64 {
	pct, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(pct) {
		return nil
	}
	v := math.Min(100, math.Max(0, pct)) / 100
	return &v
}

// handlePlanGenerateMix rolls the generate dialog's slider for its review
// step: of the meals not asked for by name, how many will come from saved
// recipes and how many will be new dishes. The dialog posts "saved" back as
// saved_meals, so the plan uses this roll rather than making another.
//
//	GET /plan/generate/mix?week=&scope=&novelty=&asked=&meals=&desserts=1&recipe_ids=1,2
//
// asked is how many meals were picked or typed; recipe_ids are the picked
// ones, which are not offered a second time.
func (s *Server) handlePlanGenerateMix(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	q := r.URL.Query()
	target, err := s.resolveGenerateTarget(q.Get("week"), q.Get("scope"), time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	novelty := plan.DefaultNovelty
	if v := parseNovelty(q.Get("novelty")); v != nil {
		novelty = *v
	}
	asked, _ := strconv.Atoi(q.Get("asked"))
	picked := map[int64]bool{}
	for _, idStr := range strings.Split(q.Get("recipe_ids"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64); err == nil {
			picked[id] = true
		}
	}

	// meals is how many slots the calendar step ticked; without it, every
	// slot from the first planned day on.
	meals, _ := strconv.Atoi(q.Get("meals"))
	if meals <= 0 {
		days := int(target.WeekStart.AddDate(0, 0, 7).Sub(target.FromDate).Hours() / 24)
		meals = days * 3
	}
	mix, err := plan.PreviewRecipeMix(r.Context(), s.store, hh.ID, meals, max(0, asked), q.Get("desserts") == "1", picked, novelty)
	if err != nil {
		log.Printf("plan mix preview: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "couldn't work out the mix"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "free": mix.Free, "saved": mix.Saved, "new": mix.New,
		"available": mix.Available, "capped": mix.Capped,
	})
}

// handlePlanGeneratePreview tells the generate dialog exactly what a submit
// with the same week and scope would do - which days get planned, and whether
// an existing plan gets replaced - before anything is sent to the LLM.
//
//	GET /plan/generate/preview?week=&scope=
func (s *Server) handlePlanGeneratePreview(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	now := time.Now()
	target, err := s.resolveGenerateTarget(r.URL.Query().Get("week"), r.URL.Query().Get("scope"), now)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ctx := r.Context()

	weekEnd := target.WeekStart.AddDate(0, 0, 6)
	var days []string
	for d := target.FromDate; !d.After(weekEnd); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format("Mon Jan 2"))
	}

	// What is already there for that week: a plan with meals is replaced
	// (canceled, kept in history); anything else is nothing to lose.
	replaces := ""
	existingMeals := map[string]map[string]string{} // date -> slot -> title
	if existing, _ := s.store.GetPlanByWeekStart(ctx, hh.ID, target.WeekStart.Format("2006-01-02")); existing != nil {
		if meals, _ := s.store.ListMealsByPlan(ctx, existing.ID); len(meals) > 0 {
			replaces = fmt.Sprintf("%d %s", len(meals), pluralize(len(meals), "meal", "meals"))
			for _, m := range meals {
				if existingMeals[m.Day] == nil {
					existingMeals[m.Day] = map[string]string{}
				}
				existingMeals[m.Day][m.Slot] = m.Title
			}
		}
	}

	// The calendar step: every day of the week with what it already has. A
	// day before today is "past" - unticked by default, still pickable.
	today := now.UTC().Format("2006-01-02") // same "today" as resolveGenerateTarget
	type calDay struct {
		Date  string            `json:"date"`
		Day   string            `json:"day"`   // "Mon"
		Label string            `json:"label"` // "Dec 14"
		Past  bool              `json:"past"`
		Today bool              `json:"today"`
		Meals map[string]string `json:"meals"`
	}
	cal := make([]calDay, 0, 7)
	for i := 0; i < 7; i++ {
		d := target.WeekStart.AddDate(0, 0, i)
		date := d.Format("2006-01-02")
		meals := existingMeals[date]
		if meals == nil {
			meals = map[string]string{}
		}
		cal = append(cal, calDay{Date: date, Day: d.Format("Mon"), Label: d.Format("Jan 2"),
			Past: date < today, Today: date == today, Meals: meals})
	}

	saveAI := db.SaveAIRecipesAsk
	standing := []db.MealAsk{}
	if prefs, _ := s.store.GetPreferences(ctx, hh.ID); prefs != nil {
		saveAI = db.NormalizeSaveAIRecipes(prefs.SaveAIRecipes)
		for _, a := range prefs.StandingAsks {
			// A rule for a recipe deleted since loses its recipe but keeps
			// its name, so it still reads (and still asks the model).
			if a.RecipeID != 0 {
				if rc, _ := s.store.GetCatalogRecipe(ctx, a.RecipeID); rc != nil && rc.HouseholdID == hh.ID {
					a.Title = rc.Title
				} else {
					a.RecipeID = 0
				}
			}
			standing = append(standing, a)
		}
	}

	curStart, curEnd := plan.WeekBounds(now, s.cfg.WeekStartDay)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		// The household's "save new dishes to Recipes" setting, which the
		// review step shows and can override for this one plan.
		"save_ai_recipes": saveAI,
		"calendar":        cal,
		// The "every week" rules, preloaded as ask rows.
		"standing":   standing,
		"week_start": target.WeekStart.Format("2006-01-02"),
		"week_label": target.WeekStart.Format("Mon Jan 2") + " – " + weekEnd.Format("Mon Jan 2"),
		"from_label": target.FromDate.Format("Mon Jan 2"),
		"to_label":   weekEnd.Format("Mon Jan 2"),
		"days":       days,
		"partial":    !target.FromDate.Equal(target.WeekStart),
		"mid_week":   target.MidWeek,
		"rolled":     target.Rolled,
		"replaces":   replaces,
		// The live week, for the "plan this week instead" choice offered
		// when the target rolled forward.
		"current_week_start": curStart.Format("2006-01-02"),
		"current_week_label": curStart.Format("Mon Jan 2") + " – " + curEnd.Format("Mon Jan 2"),
	})
}

// planRequestView is a saved generate request as the dialog and the history
// modal read it.
type planRequestView struct {
	PlanID    int64                  `json:"plan_id"`
	WeekLabel string                 `json:"week_label"`
	Summary   string                 `json:"summary"`
	Recipes   []planRequestRecipe    `json:"recipes"`
	Text      string                 `json:"text"`
	OnHand    []db.PlanRequestOnHand `json:"on_hand"`
	Other     []string               `json:"on_hand_other"`
	Asks      []db.MealAsk           `json:"asks"`
	Scope     string                 `json:"scope"`
	// Novelty is the slider as it was set, 0-1; nil for a request saved
	// before it existed.
	Novelty *float64 `json:"novelty"`
}

type planRequestRecipe struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	// Missing is true when the recipe has since been deleted: the dialog then
	// carries its title over as a typed ask instead of a pick.
	Missing bool `json:"missing"`
}

func (s *Server) planRequestView(ctx context.Context, householdID, planID int64, weekStart, weekEnd string, req db.PlanRequest) planRequestView {
	v := planRequestView{
		PlanID:    planID,
		WeekLabel: fmtMonthDay(weekStart) + " - " + fmtMonthDay(weekEnd),
		Recipes:   []planRequestRecipe{},
		Text:      req.Text,
		OnHand:    req.OnHand,
		Other:     req.OnHandOther,
		Asks:      req.Asks,
		Scope:     req.Scope,
		Novelty:   req.Novelty,
	}
	for _, rc := range req.Recipes {
		row := planRequestRecipe{ID: rc.ID, Title: rc.Title, Missing: true}
		if cur, err := s.store.GetCatalogRecipe(ctx, rc.ID); err == nil && cur != nil && cur.HouseholdID == householdID {
			row.Title, row.Missing = cur.Title, false
		}
		v.Recipes = append(v.Recipes, row)
	}

	var bits []string
	if n := len(req.Recipes); n > 0 {
		bits = append(bits, fmt.Sprintf("%d %s", n, pluralize(n, "recipe", "recipes")))
	}
	asks := 0
	for _, line := range strings.Split(req.Text, "\n") {
		if strings.TrimSpace(line) != "" {
			asks++
		}
	}
	if asks > 0 {
		bits = append(bits, fmt.Sprintf("%d typed %s", asks, pluralize(asks, "ask", "asks")))
	}
	if n := len(req.OnHand) + len(req.OnHandOther); n > 0 {
		bits = append(bits, fmt.Sprintf("%d on hand", n))
	}
	if len(bits) == 0 {
		bits = append(bits, "nothing specific asked")
	}
	v.Summary = strings.Join(bits, ", ")
	return v
}

// planRequestViewFor is planRequestView for one plan, nil when it has no saved
// request.
func (s *Server) planRequestViewFor(ctx context.Context, householdID int64, p *db.Plan) *planRequestView {
	req, err := s.store.GetPlanRequest(ctx, p.ID)
	if err != nil || req == nil {
		return nil
	}
	v := s.planRequestView(ctx, householdID, p.ID, p.WeekStart, p.WeekEnd, *req)
	return &v
}

// maxReusableRequests is how many earlier requests the generate dialog lists.
const maxReusableRequests = 12

// handlePlanRequests lists the household's recent generate requests so the
// dialog can load one back in and send it again for another week. Requests
// that asked for nothing are left out - there is nothing in them to reuse.
// ?plan_id= returns just that plan's request, however old.
//
//	GET /plan/requests[?plan_id=]
func (s *Server) handlePlanRequests(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	ctx := r.Context()
	out := []planRequestView{}

	if idStr := r.URL.Query().Get("plan_id"); idStr != "" {
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad id"})
			return
		}
		p, err := s.store.GetPlanByID(ctx, id)
		if err != nil || p == nil || p.HouseholdID != hh.ID {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "plan not found"})
			return
		}
		if v := s.planRequestViewFor(ctx, hh.ID, p); v != nil {
			out = append(out, *v)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "requests": out})
		return
	}

	stored, err := s.store.ListPlanRequests(ctx, hh.ID, maxReusableRequests*2)
	if err != nil {
		log.Printf("plan requests: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "couldn't load earlier requests"})
		return
	}
	for _, st := range stored {
		if st.Request.Empty() {
			continue
		}
		out = append(out, s.planRequestView(ctx, hh.ID, st.PlanID, st.WeekStart, st.WeekEnd, st.Request))
		if len(out) == maxReusableRequests {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "requests": out})
}

// buildRequestedMeals reads the generate form's "meals you want to eat this
// week" inputs - the ask rows (parseMealAsks: a picked recipe or a named
// meal, with its slots, every-day flag and note), recipe_ids (older form: a
// pick with nothing else said) and must_include_text (one free-typed request
// per line) - and turns them into prompt-ready strings for
// plan.GenerateForWeek's requested param. A recipe is rendered with its full
// ingredient list so the LLM reproduces it rather than reinventing something
// similar; a bad/foreign recipe id is silently skipped rather than failing
// the whole generation. An ask plan.PinAsks places by code gets no line, and
// nor does a side dish, which is not one of the plan's meals.
// The recipes and asks that were used come back as well, for the saved copy
// of the request (db.PlanRequest).
func (s *Server) buildRequestedMeals(r *http.Request, householdID int64) ([]string, []db.PlanRequestRecipe, []db.MealAsk) {
	ctx := r.Context()
	_ = r.ParseForm()

	asks, _ := parseMealAsks(r.Form)
	var typed []string
	for _, line := range strings.Split(r.FormValue("must_include_text"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// A recipe link the dialog didn't get to import first (it does that
		// as the link is pasted): import it now and ask for it like a pick.
		if id, ok := s.importRecipeLink(r, householdID, line); ok {
			asks = append(asks, db.MealAsk{RecipeID: id})
			continue
		}
		typed = append(typed, line)
	}
	inAsks := map[int64]bool{}
	for _, a := range asks {
		if a.RecipeID != 0 {
			inAsks[a.RecipeID] = true
		}
	}
	for _, idStr := range r.Form["recipe_ids"] {
		id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
		if err != nil || inAsks[id] {
			continue
		}
		inAsks[id] = true
		asks = append(asks, db.MealAsk{RecipeID: id})
	}

	// The weekdays being planned, so an ask for a day that isn't (a remembered
	// Friday rule, in a week with no Friday ticked) is not sent to the model.
	planned := map[string]bool{}
	for _, v := range r.Form["slot"] {
		date, _, _ := strings.Cut(strings.TrimSpace(v), "|")
		if d, err := time.Parse("2006-01-02", date); err == nil {
			planned[strings.ToLower(d.Weekday().String())] = true
		}
	}
	// placement is plan.AskPlacement for the planned days; ok is false when
	// none of the ask's days are.
	placement := func(a db.MealAsk) (line string, ok bool) {
		if len(a.Days) > 0 && len(planned) > 0 {
			var days []string
			for _, d := range a.Days {
				if planned[d] {
					days = append(days, d)
				}
			}
			if a.Days = days; len(days) == 0 {
				return "", false
			}
		}
		return plan.AskPlacement(a) + plan.AskNote(a), true
	}

	var out []string
	var picked []db.PlanRequestRecipe
	kept := asks[:0]
	for _, a := range asks {
		if a.RecipeID == 0 {
			if a.Title == "" {
				continue
			}
			kept = append(kept, a)
			if a.Side {
				continue // not a meal: the prompt's side-dish section has it
			}
			if line, ok := placement(a); ok {
				out = append(out, a.Title+line)
			}
			continue
		}
		rec, err := s.store.GetCatalogRecipe(ctx, a.RecipeID)
		if err != nil || rec == nil || rec.HouseholdID != householdID {
			continue
		}
		a.Title = rec.Title
		kept = append(kept, a)
		picked = append(picked, db.PlanRequestRecipe{ID: rec.ID, Title: rec.Title})
		if plan.AskPinned(a) || a.Side {
			continue
		}
		where, ok := placement(a)
		if !ok {
			continue
		}
		desc := rec.Title
		if ings, ierr := s.store.ListCatalogRecipeIngredients(ctx, rec.ID); ierr == nil && len(ings) > 0 {
			parts := make([]string, 0, len(ings))
			for _, ing := range ings {
				parts = append(parts, strings.TrimSpace(strings.Join([]string{ing.Quantity, ing.Unit, ing.Name}, " ")))
			}
			desc += " - ingredients: " + strings.Join(parts, ", ")
		}
		out = append(out, desc+" (an existing recipe the household picked - use it as specified rather than inventing a substitute)"+where)
	}

	out = append(out, typed...)
	return out, picked, kept
}

// typedAsks is the typed box minus its recipe links (buildRequestedMeals
// imports those as picks), as the request saves it.
func typedAsks(text string) string {
	var keep []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			continue
		}
		keep = append(keep, line)
	}
	return strings.Join(keep, "\n")
}

// importRecipeLink imports line as a recipe when it is a web link (not a
// video link - those import in the background on the Recipes page), and
// returns the recipe's id. ok is false for anything that isn't a link or
// didn't import.
func (s *Server) importRecipeLink(r *http.Request, householdID int64, line string) (int64, bool) {
	u, err := url.ParseRequestURI(line)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || video.IsVideoURL(line) {
		return 0, false
	}
	ctx := r.Context()
	if cr, err := recipes.FindBySource(ctx, s.store, householdID, line); err == nil && cr != nil {
		return cr.ID, true
	}
	id, err := recipes.Import(ctx, s.store, householdID, line, s.imageDir)
	var dup *recipes.DuplicateError
	switch {
	case errors.As(err, &dup):
		return dup.ID, true
	case err != nil:
		log.Printf("plan generate: import %q: %v", line, err)
		return 0, false
	}
	return id, true
}

// maxMealAsks caps the ask rows, for the same reason as maxOnHandItems.
const maxMealAsks = 40

// parseMealAsks reads the generate dialog's ask rows. Each row posts all of
// ask_recipe_id, ask_title, ask_slots (comma-separated), ask_every (1/0),
// ask_days (comma-separated weekdays), ask_side (1/0), ask_note and
// ask_remember (1/0), so the lists line up by index. Unknown slots and days
// are dropped, a side dish cannot go with dessert, and every-day without a slot means nothing. remember is
// index-aligned with the asks returned.
func parseMealAsks(form url.Values) (asks []db.MealAsk, remember []bool) {
	ids, titles := form["ask_recipe_id"], form["ask_title"]
	slots, every, notes, rem := form["ask_slots"], form["ask_every"], form["ask_note"], form["ask_remember"]
	days, side := form["ask_days"], form["ask_side"]
	at := func(list []string, i int) string {
		if i < len(list) {
			return strings.TrimSpace(list[i])
		}
		return ""
	}
	n := max(len(ids), len(titles))
	var out []db.MealAsk
	for i := 0; i < n && len(out) < maxMealAsks; i++ {
		a := db.MealAsk{Title: truncateRunes(at(titles, i), 120), Note: truncateRunes(at(notes, i), 300)}
		a.RecipeID, _ = strconv.ParseInt(at(ids, i), 10, 64)
		a.Side = at(side, i) == "1"
		for _, sl := range strings.Split(at(slots, i), ",") {
			if sl = strings.TrimSpace(sl); db.ValidSlot(sl) && !(a.Side && sl == db.SlotDessert) {
				a.Slots = append(a.Slots, sl)
			}
		}
		a.EveryDay = at(every, i) == "1" && len(a.Slots) > 0
		if !a.EveryDay {
			for _, d := range strings.Split(at(days, i), ",") {
				d = strings.ToLower(strings.TrimSpace(d))
				if _, ok := plan.DayInWeek(time.Time{}, d); ok {
					a.Days = append(a.Days, d)
				}
			}
		}
		if a.RecipeID == 0 && a.Title == "" {
			continue
		}
		out = append(out, a)
		remember = append(remember, at(rem, i) == "1")
	}
	return out, remember
}

// truncateRunes cuts s to at most n characters, on a character boundary.
func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// maxOnHandItems caps the "already in the fridge" list. It goes into the
// prompt verbatim, so a pasted receipt or a runaway textarea shouldn't be
// able to balloon every generation's token bill.
const maxOnHandItems = 60

// parseOnHand merges the generate form's two "already have it" inputs into
// one list: picked (on_hand_items, from the pantry picker) taken whole, since
// a catalog name can itself contain a comma ("Tomatoes, canned"), then typed
// (on_hand_text) split on both newlines and commas, because people type
// "eggs, spinach, half a chicken" as often as they type a list. Blank entries
// and case-insensitive repeats are dropped.
func parseOnHand(picked []string, typed string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(it string) bool {
		it = strings.TrimSpace(it)
		key := strings.ToLower(it)
		if it != "" && !seen[key] {
			seen[key] = true
			out = append(out, it)
		}
		return len(out) < maxOnHandItems
	}
	for _, it := range picked {
		if !add(it) {
			return out
		}
	}
	for _, line := range strings.Split(typed, "\n") {
		for _, it := range strings.Split(line, ",") {
			if !add(it) {
				return out
			}
		}
	}
	return out
}

// onHandEntry is one row of the generate dialog's "already have" list: an
// ingredient with how much of it there is.
type onHandEntry struct {
	Name     string
	Quantity float64
	Unit     string
}

// label renders the entry the way the pantry picker always has ("Rice (2 kg)")
// so the plan knows how much there is to use up.
func (e onHandEntry) label() string {
	qty := pricing.FormatQty(e.Quantity)
	if e.Unit != "" {
		qty += " " + e.Unit
	}
	return e.Name + " (" + qty + ")"
}

// parseOnHandEntries zips the dialog's parallel name/qty/unit fields into
// entries. Blank names are dropped, a missing or unusable quantity means 1,
// a missing unit means "each", and a repeated name keeps its last row.
func parseOnHandEntries(names, qtys, units []string) []onHandEntry {
	var out []onHandEntry
	index := map[string]int{}
	for i, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		e := onHandEntry{Name: name, Quantity: 1, Unit: "each"}
		if i < len(qtys) {
			if q, err := strconv.ParseFloat(strings.TrimSpace(qtys[i]), 64); err == nil && q > 0 && q <= 1e6 {
				e.Quantity = pricing.Round2(q)
			}
		}
		if i < len(units) {
			if u := strings.TrimSpace(units[i]); u != "" {
				e.Unit = u
			}
		}
		key := strings.ToLower(name)
		if at, ok := index[key]; ok {
			out[at] = e
			continue
		}
		if len(out) >= maxOnHandItems {
			break
		}
		index[key] = len(out)
		out = append(out, e)
	}
	return out
}

func onHandLabels(entries []onHandEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.label())
	}
	return out
}

// saveOnHandToPantry makes the pantry say what the dialog said: an ingredient
// already tracked has its quantity and unit set to the dialog's values (set,
// not added to - the household is stating what is on hand now), and a new one
// is created and linked to the catalog. Best-effort: a failed save is logged
// and never blocks the generation.
func (s *Server) saveOnHandToPantry(r *http.Request, householdID int64, entries []onHandEntry) {
	ctx := r.Context()
	for _, e := range entries {
		term := pricing.Normalize(e.Name)
		existing, err := s.store.GetPantryItemByTerm(ctx, householdID, term)
		if err != nil {
			log.Printf("on-hand pantry save: lookup %q: %v", e.Name, err)
			continue
		}
		if existing != nil {
			if existing.QuantityOnHand == e.Quantity && existing.Unit == e.Unit {
				continue
			}
			if err := s.store.UpdatePantryItem(ctx, db.UpdatePantryItemParams{ID: existing.ID, QuantityOnHand: e.Quantity, Unit: e.Unit}); err != nil {
				log.Printf("on-hand pantry save: update %q: %v", e.Name, err)
			}
			continue
		}
		pi, err := s.store.CreatePantryItem(ctx, db.CreatePantryItemParams{
			HouseholdID:    householdID,
			Name:           e.Name,
			NormalizedTerm: term,
			QuantityOnHand: e.Quantity,
			Unit:           e.Unit,
		})
		if err != nil {
			log.Printf("on-hand pantry save: create %q: %v", e.Name, err)
			continue
		}
		linkPantryItem(r, s.store, householdID, pi)
	}
}

func (s *Server) handlePlanGeneratePage(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	s.render(w, r, "plan_generate", nil)
}

// dayPortions works out what a day should be scaled to from a submitted form.
//
// Two shapes are accepted. `member[]` ids are the real one: the portion total
// is the sum of those members' factors, so two adults and two toddlers is 3.0
// portions rather than 4. A bare `headcount` is the fallback for a household
// that has never set members up, and means that many standard portions - which
// is exactly what this endpoint did before members existed.
//
// Guests are people who are not household members - a dinner party, a friend
// staying over. Each one eats a standard portion, so they add 1.0 to the
// portion total and 1 to the headcount on top of whoever is ticked.
//
// dayPortionInput is the resolved people-picker submission for one day.
type dayPortionInput struct {
	Portions       float64  // MemberPortions + Guests: the whole-day total
	MemberPortions float64  // household members only, before guests
	Headcount      int      // people count shown to the user (members + guests)
	Guests         int      // non-household people
	GuestSlots     []string // slots the guests eat; nil means every slot
}

// Returns the resolved input, and a message to show the user when it was unusable.
func (s *Server) dayPortions(ctx context.Context, householdID int64, r *http.Request) (dayPortionInput, string) {
	guests, _ := strconv.Atoi(r.FormValue("guests"))
	if guests < 0 {
		guests = 0
	}
	if guests > 50 {
		guests = 50
	}

	var guestSlots []string
	if guests > 0 {
		for _, sl := range r.Form["guest_slot"] {
			sl = strings.ToLower(strings.TrimSpace(sl))
			if db.ValidSlot(sl) {
				guestSlots = append(guestSlots, sl)
			}
		}
	}

	raw := r.Form["member"]
	if len(raw) > 0 {
		ids := make([]int64, 0, len(raw))
		for _, v := range raw {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				continue
			}
			ids = append(ids, id)
		}
		portions, n, err := s.store.SumPortionFactors(ctx, householdID, ids)
		if err != nil {
			log.Printf("day portions: sum factors: %v", err)
			return dayPortionInput{}, "Couldn't work out portions for those people. Try again."
		}
		if n == 0 && guests == 0 {
			return dayPortionInput{}, "Pick at least one person eating that day."
		}
		return dayPortionInput{
			Portions: portions + float64(guests), MemberPortions: portions,
			Headcount: n + guests, Guests: guests, GuestSlots: guestSlots,
		}, ""
	}

	// No members ticked. A day that is only guests eating is still valid.
	if guests > 0 {
		return dayPortionInput{
			Portions: float64(guests), MemberPortions: 0,
			Headcount: guests, Guests: guests, GuestSlots: guestSlots,
		}, ""
	}

	headcount, err := strconv.Atoi(r.FormValue("headcount"))
	if err != nil || headcount < 1 {
		return dayPortionInput{}, "Headcount must be at least 1."
	}
	return dayPortionInput{
		Portions: float64(headcount), MemberPortions: float64(headcount), Headcount: headcount,
	}, ""
}

// handlePlanHeadcount saves who is eating on one day of the plan (§5.6) and
// rescales that day's meals to match: servings, cooked portions, the recipe
// yield, and every ingredient quantity are recomputed from the as-generated
// baseline (db.ScaleMealsForDay). The shopping list is then rebuilt in the
// background, since the quantities it aggregates have just changed.
func (s *Server) handlePlanHeadcount(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	date := r.PathValue("date")
	if date == "" {
		http.Error(w, "missing date", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	p := s.planForDate(ctx, hh, date)
	if p == nil {
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return
	}
	back := planURL(p)
	in, msg := s.dayPortions(ctx, hh.ID, r)
	if msg != "" {
		s.setNotify(w, NotifyDanger, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	memberIDs := make([]int64, 0, len(r.Form["member"]))
	for _, v := range r.Form["member"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			memberIDs = append(memberIDs, id)
		}
	}

	if err := s.store.UpsertPlanDay(ctx, db.UpsertPlanDayParams{
		PlanID:     p.ID,
		Date:       date,
		Headcount:  in.Headcount,
		MemberIDs:  memberIDs,
		Portions:   in.Portions,
		Guests:     in.Guests,
		GuestSlots: in.GuestSlots,
	}); err != nil {
		log.Printf("headcount: save plan day %s: %v", date, err)
		s.setNotify(w, NotifyDanger, "Couldn't save that headcount. Try again.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	scaled, err := s.scaleDayForInput(ctx, p.ID, date, in)
	if err != nil {
		// The headcount itself is saved; only the rescale failed. Say so
		// rather than implying the portions moved.
		log.Printf("headcount: scale meals for %s: %v", date, err)
		s.setNotify(w, NotifyDanger, "Saved who's eating, but the portions couldn't be rescaled. Check the logs.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	if scaled.MealsScaled == 0 {
		s.setNotify(w, NotifySuccess, fmt.Sprintf("Headcount for %s set to %d.", date, in.Headcount))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	// Quantity-only: a headcount change rescales existing meals, it never
	// adds new ones.
	s.repriceInBackground(p.ID, hh, true)
	s.setNotify(w, NotifySuccess, fmt.Sprintf(
		"%s now serves %d%s - rescaled %d meals. The shopping list is updating.",
		date, in.Headcount, guestNote(in.Guests, in.GuestSlots), scaled.MealsScaled))
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// scaleDayForInput rescales a day from a resolved people-picker submission:
// the whole day moves to the household's own portions, and any slot the guests
// were restricted to also carries the guests.
func (s *Server) scaleDayForInput(ctx context.Context, planID int64, date string, in dayPortionInput) (db.ScaleDayResult, error) {
	if in.Guests == 0 {
		return s.store.ScaleMealsForDay(ctx, planID, date, in.Portions)
	}

	slots := in.GuestSlots
	if len(slots) == 0 {
		slots = db.MealSlots
	}
	base := in.MemberPortions
	if base < 1 {
		base = 1 // a guests-only day still needs a floor for its other slots
	}
	slotPortions := make(map[string]float64, len(slots))
	for _, sl := range slots {
		slotPortions[sl] = in.MemberPortions + float64(in.Guests)
	}
	return s.store.ScaleMealsForDayBySlot(ctx, planID, date, base, slotPortions)
}

// guestNote is the " (incl. 2 guests at dinner)" clause on the save toast.
func guestNote(guests int, slots []string) string {
	if guests == 0 {
		return ""
	}
	who := "1 guest"
	if guests != 1 {
		who = fmt.Sprintf("%d guests", guests)
	}
	if len(slots) == 0 {
		return fmt.Sprintf(" (incl. %s)", who)
	}
	return fmt.Sprintf(" (incl. %s at %s)", who, strings.Join(slots, " & "))
}

// repriceInBackground rebuilds a plan's shopping list off the request path.
// Costing can make a live lookup per ingredient and run for minutes, which is
// far too long to hold a form POST open, so the user gets an immediate redirect
// and the list catches up. At most one rebuild per plan runs at a time; one
// asked for while another is running is queued behind it, not dropped.
//
// quantityOnly selects buildRescalePricer over buildPricer: true for a change
// that only alters how much of each ingredient is needed (guests added,
// meal skipped) so already-priced lines are rescaled rather than re-resolved
// from scratch. Anything that can change *what* the plan contains (a
// regenerate, a meal swap) must pass false.
func (s *Server) repriceInBackground(planID int64, hh *db.Household, quantityOnly bool) {
	// Every plan change comes through here, and the cooking behind each
	// leftover meal has to match before the list is worked out from it.
	// Synchronous: the page the change redirects to shows these numbers.
	if _, err := plan.ReconcileLeftovers(context.Background(), s.store, planID); err != nil {
		log.Printf("reconcile leftovers for plan %d: %v", planID, err)
	}
	// A full reprice needs price sources; without them the chain-less
	// rescale is the most that can be done, and it still keeps the list in
	// line with the meals.
	var pricer plan.Pricer
	if !quantityOnly {
		pricer = buildPricer(s.store, s.priceChain())
	}
	if pricer == nil {
		pricer = buildRescalePricer(s.store, s.priceChain())
	}

	s.repriceMu.Lock()
	if s.repricingPlans[planID] {
		// Not dropped: the run in flight read the plan before this change was
		// made (a recipe edited while its swap was still being priced left the
		// removed ingredient on the list for good). One follow-up run is
		// queued for when it finishes, however many changes pile up meanwhile,
		// and it is a full one if any of them needed that.
		if s.repriceQueued == nil {
			s.repriceQueued = map[int64]queuedReprice{}
		}
		q := s.repriceQueued[planID]
		s.repriceQueued[planID] = queuedReprice{hh: hh, full: q.full || !quantityOnly}
		s.repriceMu.Unlock()
		return
	}
	s.repricingPlans[planID] = true
	s.repriceMu.Unlock()

	// Detached from the request: the response is long gone by the time this
	// finishes.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)

	// Lets the shopping list's "stop pricing" button abort this run early -
	// see plan.StopPricing. Registered before the goroutine starts so a page
	// loaded straight after this call already sees the run (isRepricing) and
	// not an earlier stop.
	plan.RegisterPricingCancel(planID, cancel)

	// What the shopping list's "Pricing progress" dialog reads.
	kind := "Reprice"
	if quantityOnly {
		kind = "Quantity update"
	}
	prog := pricing.StartProgress(planID, kind)
	ctx = pricing.WithProgress(ctx, prog)

	go func() {
		// Registered first, so it runs last: the follow-up run it may start
		// must find this one's cancel func and progress already cleared.
		defer s.repriceDone(planID)
		defer cancel()
		defer plan.ClearPricingCancel(planID)
		defer func() { prog.Finish(ctx.Err()) }()

		if pricer != nil {
			if err := pricer(ctx, planID, hh); err != nil {
				log.Printf("reprice: costing plan %d: %v", planID, err)
			}
		}
		// Same guarantee as generation: the plan keeps a shopping list even
		// when pricing is unavailable or failed.
		if _, err := pricing.EnsureShoppingList(ctx, s.store, planID, hh); err != nil {
			log.Printf("reprice: shopping list fallback for plan %d: %v", planID, err)
		}
	}()
}

// queuedReprice is a rebuild asked for while another was running for the same
// plan - see repriceInBackground.
type queuedReprice struct {
	hh   *db.Household
	full bool // at least one of the queued changes needed a full reprice
}

// repriceDone marks a plan's rebuild as finished and starts the one that was
// queued behind it, if any.
func (s *Server) repriceDone(planID int64) {
	s.repriceMu.Lock()
	delete(s.repricingPlans, planID)
	q, queued := s.repriceQueued[planID]
	delete(s.repriceQueued, planID)
	s.repriceMu.Unlock()
	if queued {
		s.repriceInBackground(planID, q.hh, !q.full)
	}
}

// isRepricing reports whether a repriceInBackground run is in flight for
// planID. The shopping list view uses it to show "still pricing" from the
// moment a reprice is requested, before the run has seeded any pending rows.
func (s *Server) isRepricing(planID int64) bool {
	s.repriceMu.Lock()
	defer s.repriceMu.Unlock()
	return s.repricingPlans[planID]
}

// handlePlanListReprice prices the plan's whole shopping list again from
// scratch, the same full pass a freshly generated plan gets (buildPricer:
// every line back through the whole resolution chain), in the background.
// The page reloads into the "still pricing" state and fills in as it goes.
// Budget repair is not part of it - a reprice never changes the meals.
//
//	POST /plan/list/reprice
func (s *Server) handlePlanListReprice(w http.ResponseWriter, r *http.Request) {
	s.rebuildList(w, r, true)
}

// handlePlanListRebuild regenerates the shopping list from the meal plan as
// it stands now: every line is worked out again from the meals' ingredients,
// so one for an ingredient no meal uses any more is dropped and a missing one
// is added. Unlike a reprice it keeps the prices already found - only a line
// that is new or was never priced is looked up (pricing.RescaleShoppingList).
//
//	POST /plan/list/rebuild
func (s *Server) handlePlanListRebuild(w http.ResponseWriter, r *http.Request) {
	s.rebuildList(w, r, false)
}

// rebuildList is the two handlers above: the checks they share, then a full
// reprice or a rebuild that keeps prices.
func (s *Server) rebuildList(w http.ResponseWriter, r *http.Request, reprice bool) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	ctx := r.Context()
	p, readOnly := s.resolvePlanForRequest(ctx, hh, r)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "no plan"})
		return
	}
	if readOnly {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "this list is read only"})
		return
	}
	if reprice && s.priceChain() == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no price sources configured"})
		return
	}
	// A run that is already filling this list in (generation's own pricing,
	// or an earlier reprice) must not get a second one racing it.
	if !plan.IsPricingStopped(p.ID) {
		lines, _ := s.store.ListShoppingListItems(ctx, p.ID)
		for _, ln := range lines {
			if ln.Pending {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "this list is already being priced"})
				return
			}
		}
	}
	if reprice {
		s.repriceInBackground(p.ID, hh, false)
	} else {
		s.refreshShoppingList(ctx, p.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handlePlanListPricingProgress reports how the plan's background pricing run
// is going - phase, per-item state, and an activity log - for the shopping
// list's "Pricing progress" dialog, which polls it while open. The run is
// tracked in memory (pricing.Progress), so known is false when nothing has
// priced this plan since the server started.
//
//	GET /plan/list/pricing-progress
func (s *Server) handlePlanListPricingProgress(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no household"})
		return
	}
	p, readOnly := s.resolvePlanForRequest(r.Context(), hh, r)
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "no plan"})
		return
	}
	prog := pricing.GetProgress(p.ID)
	if prog == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "known": false})
		return
	}
	snap := prog.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"known":    true,
		"can_stop": snap.Active && !snap.Stopped && !readOnly,
		"progress": snap,
	})
}

// handlePlanGenerateStatus streams SSE events for the active generation job.
func (s *Server) handlePlanGenerateStatus(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}

	// The server sets a 30s WriteTimeout for ordinary requests, but a
	// generation stream stays open for minutes. Without clearing the write
	// deadline the response is severed mid-run, the browser reports a
	// connection error, and the progress screen shows "Generation failed"
	// even though the background job goes on to finish the plan.
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetWriteDeadline(time.Time{})
	}

	job := s.jobs.Get(hh.ID)
	if job == nil {
		// No active job: it finished (or never ran) before the browser
		// connected. Report the real outcome from the plan row so the
		// progress screen doesn't bounce the user to an empty plan page.
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		event, msg := "done", "no active job"
		if te := s.resumableGenFor(hh.ID); te != nil {
			// Reconnected after a cut-off generation: offer "Try again" again.
			fmt.Fprintf(w, "event: plan\ndata: %d\n\n", te.PlanID)
			fmt.Fprintf(w, "event: resumable\ndata: %d\n\n", te.MaxTokens)
			event, msg = "error", te.Error()
		} else if p, _ := s.store.GetLatestPlan(r.Context(), hh.ID); p != nil {
			// Same "plan" event a live job sends, so the debug panel can
			// still show the run that just ended.
			fmt.Fprintf(w, "event: plan\ndata: %d\n\n", p.ID)
			if s.reconcilePlanStatus(r.Context(), hh.ID, p) == "error" {
				event = "error"
				msg = "The last plan generation didn't finish. Check Settings → AI Logs, then regenerate."
			}
		}
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, msg)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	job.Subscribe(w)
}

// weekdayShort is "Mon" for a YYYY-MM-DD, or the input when it isn't one.
func weekdayShort(date string) string {
	if d, err := time.Parse("2006-01-02", date); err == nil {
		return d.Format("Mon")
	}
	return date
}
