package web

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"goeat/db"
	"goeat/middleware"
	"goeat/plan"
)

// leftoverOffers turns plan.LeftoverOffers into what the plan page's
// "Leftovers detected" dialog shows: whose spare portions, which lunch, and
// whether the dinner has to cook more to feed it.
func (s *Server) leftoverOffers(hh *db.Household, p *db.Plan, meals []*db.Meal, days []*db.PlanDay) []leftoverOfferView {
	today := time.Now().UTC().Format("2006-01-02")
	offers := plan.LeftoverOffers(meals, days, p.WeekEnd, today)
	if len(offers) == 0 {
		return nil
	}
	out := make([]leftoverOfferView, 0, len(offers))
	for _, o := range offers {
		needs := lunchPortions(hh, days, o.Date)
		out = append(out, leftoverOfferView{
			SourceID:    o.Source.ID,
			SourceTitle: o.Source.Title,
			SourceDay:   weekdayShort(o.Source.Day),
			Date:        o.Date,
			DateLabel:   weekdayShort(o.Date),
			Spare:       o.Spare,
			Needs:       needs,
			Extra:       max(0, needs-o.Spare),
		})
	}
	return out
}

// lunchPortions is how many portions a day's meal feeds: the day's own
// portions, else the household's size - as handleMealFill scales a meal.
func lunchPortions(hh *db.Household, days []*db.PlanDay, date string) int {
	portions := float64(hh.HouseholdSize)
	for _, d := range days {
		if d.Date == date && d.Portions > 0 {
			portions = d.Portions
		}
	}
	return max(1, int(portions+0.5))
}

// handlePlanLeftoversAdd plans the leftovers the household said yes to in
// the plan page's "Leftovers detected" dialog: each ticked offer (source
// meal id|lunch date) becomes that lunch, eating the dinner's spare
// portions, and the dinner cooks more if the spare isn't enough.
//
// Offers are worked out again here rather than trusted from the form: only
// one still on offer is added, so a lunch filled since the dialog opened is
// never replaced and a meal from another plan can't be named.
//
//	POST /plan/leftovers/add  {plan_id, offer=<meal id>|<YYYY-MM-DD>...}
func (s *Server) handlePlanLeftoversAdd(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	planID, err := strconv.ParseInt(r.FormValue("plan_id"), 10, 64)
	if err != nil {
		http.Error(w, "bad plan id", http.StatusBadRequest)
		return
	}
	if !s.owns(w, r, db.ResPlan, planID) {
		return
	}
	ctx := r.Context()
	p, err := s.store.GetPlanByID(ctx, planID)
	if err != nil || p == nil {
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return
	}
	back := planURL(p)

	meals, err := s.store.ListMealsByPlan(ctx, p.ID)
	if err != nil {
		log.Printf("leftovers add plan=%d: list meals: %v", p.ID, err)
		s.setNotify(w, NotifyDanger, "Couldn't add those leftovers. Try again.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	days, _ := s.store.ListPlanDays(ctx, p.ID)
	open := map[string]plan.LeftoverOffer{}
	for _, o := range plan.LeftoverOffers(meals, days, p.WeekEnd, time.Now().UTC().Format("2006-01-02")) {
		open[strconv.FormatInt(o.Source.ID, 10)+"|"+o.Date] = o
	}

	var added []string
	extra := 0
	for _, key := range r.Form["offer"] {
		o, ok := open[strings.TrimSpace(key)]
		if !ok {
			continue
		}
		delete(open, key) // one lunch per offer, even if posted twice
		res, err := plan.AddLeftoverMeal(ctx, s.store, plan.LeftoverParams{
			PlanID:       p.ID,
			SourceMealID: o.Source.ID,
			Date:         o.Date,
			Slot:         "lunch",
			Portions:     float64(lunchPortions(hh, days, o.Date)),
		})
		if err != nil {
			log.Printf("leftovers add plan=%d meal=%d %s: %v", p.ID, o.Source.ID, o.Date, err)
			continue
		}
		added = append(added, weekdayShort(o.Date)+" lunch")
		extra += res.ExtraCooked
	}

	if len(added) == 0 {
		s.setNotify(w, NotifyWarning, "No leftovers were added - those lunches may have been filled already.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	// The dinners may cook more now, so the shopping list follows.
	s.repriceInBackground(p.ID, hh, false)
	msg := fmt.Sprintf("Added leftovers for %s.", strings.Join(added, ", "))
	if extra > 0 {
		msg += fmt.Sprintf(" The dinners cook %d more %s to cover them.", extra, pluralize(extra, "portion", "portions"))
	}
	s.setNotify(w, NotifySuccess, msg)
	http.Redirect(w, r, back, http.StatusSeeOther)
}
