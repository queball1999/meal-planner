package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"goeat/homeassistant"
	"goeat/middleware"
	"goeat/settings"
)

// haConfigForm is the payload from the setup dialog and Settings page.
type haConfigForm struct {
	BaseURL    string `json:"base_url"`
	Token      string `json:"token"`
	TodoEntity string `json:"todo_entity"`
	ItemFormat string `json:"item_format"`
}

func decodeHAForm(r *http.Request) haConfigForm {
	var f haConfigForm
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		_ = json.NewDecoder(r.Body).Decode(&f)
	} else {
		_ = r.ParseForm()
		f.BaseURL = r.FormValue("base_url")
		f.Token = r.FormValue("token")
		f.TodoEntity = r.FormValue("todo_entity")
		f.ItemFormat = r.FormValue("item_format")
	}
	f.BaseURL = strings.TrimRight(strings.TrimSpace(f.BaseURL), "/")
	f.Token = strings.TrimSpace(f.Token)
	f.TodoEntity = strings.TrimSpace(f.TodoEntity)
	f.ItemFormat = strings.TrimSpace(f.ItemFormat)
	return f
}

// haTestStep is one line of the Test connection report.
type haTestStep struct {
	OK   bool   `json:"ok"`
	Text string `json:"text"`
}

// handleHATest checks the supplied (or stored) Home Assistant settings step by
// step: the API answers and accepts the token, the to-do entity exists and is
// available, and todo.get_items can read it (what every sync does first).
//
//	POST /settings/ha/test  {base_url, token, todo_entity?}
func (s *Server) handleHATest(w http.ResponseWriter, r *http.Request) {
	f := decodeHAForm(r)

	hc := settings.LiveHAConfig(r.Context(), s.store, s.cfg, s.box)
	baseURL, token, entity := f.BaseURL, f.Token, f.TodoEntity
	if baseURL == "" {
		baseURL = hc.BaseURL
	}
	if token == "" {
		token = hc.Token
	}
	if entity == "" {
		entity = hc.TodoEntity
	}
	client := homeassistant.NewClient(baseURL, token)
	if client == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Enter a base URL and token."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	var steps []haTestStep
	fail := func(text string) {
		steps = append(steps, haTestStep{Text: text})
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": text, "steps": steps})
	}
	if err := client.Ping(ctx); err != nil {
		fail(err.Error())
		return
	}
	steps = append(steps, haTestStep{OK: true, Text: "Reached " + baseURL + ", token accepted"})
	if entity == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steps": steps})
		return
	}
	if err := client.CheckEntity(ctx, entity); err != nil {
		fail(err.Error())
		return
	}
	steps = append(steps, haTestStep{OK: true, Text: entity + " exists and is available"})
	items, err := client.GetItems(ctx, entity)
	if err != nil {
		fail(err.Error())
		return
	}
	steps = append(steps, haTestStep{OK: true, Text: "Read " + strconv.Itoa(len(items)) + " item(s) from " + entity})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "steps": steps})
}

// handleHAEntities lists the todo.* entities on the configured Home Assistant
// instance, for the setup dialog's "find lists" button.
//
//	POST /settings/ha/entities  {base_url, token}
func (s *Server) handleHAEntities(w http.ResponseWriter, r *http.Request) {
	f := decodeHAForm(r)

	baseURL, token := f.BaseURL, f.Token
	if baseURL == "" || token == "" {
		hc := settings.LiveHAConfig(r.Context(), s.store, s.cfg, s.box)
		if baseURL == "" {
			baseURL = hc.BaseURL
		}
		if token == "" {
			token = hc.Token
		}
	}
	client := homeassistant.NewClient(baseURL, token)
	if client == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Enter a base URL and token."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	entities, err := client.ListTodoEntities(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entities": entities})
}

// handleHASave persists the HA settings (token encrypted) then runs one sync.
//
//	POST /settings/ha/save  {base_url, token, todo_entity, item_format}
func (s *Server) handleHASave(w http.ResponseWriter, r *http.Request) {
	if s.box == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "encryption unavailable"})
		return
	}
	f := decodeHAForm(r)
	if f.BaseURL == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Base URL is required."})
		return
	}
	ctx := r.Context()
	_ = s.store.SetSetting(ctx, "HA_BASE_URL", f.BaseURL)
	// One HA to-do list, one household: bind it to whichever household the
	// admin is in while saving (see settings.HAConfig.HouseholdID).
	if hh := middleware.HouseholdFromCtx(r); hh != nil {
		_ = s.store.SetSetting(ctx, settings.HAHouseholdKey, strconv.FormatInt(hh.ID, 10))
	}
	if f.TodoEntity != "" {
		_ = s.store.SetSetting(ctx, "HA_TODO_ENTITY", f.TodoEntity)
	}
	if f.ItemFormat == "name" || f.ItemFormat == "name_qty" {
		_ = s.store.SetSetting(ctx, "HA_ITEM_FORMAT", f.ItemFormat)
	}
	if f.Token != "" {
		sealed, err := s.box.Seal(f.Token)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "encrypt failed"})
			return
		}
		if err := s.store.SetSecret(ctx, "HA_TOKEN", sealed); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "save failed"})
			return
		}
	}

	var actorID *int64
	if u := middleware.UserFromCtx(r); u != nil {
		id := u.ID
		actorID = &id
	}
	s.logEvent(r, actorID, "ha.saved", "setting", "HA_BASE_URL", f.BaseURL)

	res, err := homeassistant.SyncOnce(ctx, s.store, s.cfg, s.box)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "saved": true, "synced": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "saved": true, "synced": true,
		"pushed": res.Pushed, "removed": res.Removed, "checked": res.Checked,
		"checked_ids": res.CheckedIDs, "unchecked_ids": res.UncheckedIDs,
	})
}

// handleListSync runs an on-demand push+pull for the current shopping list.
//
//	POST /list/sync
func (s *Server) handleListSync(w http.ResponseWriter, r *http.Request) {
	hh := middleware.HouseholdFromCtx(r)
	if hh == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "no household"})
		return
	}
	hc := settings.LiveHAConfig(r.Context(), s.store, s.cfg, s.box)
	if bound, _ := hc.HouseholdFor(r.Context(), s.store); hc.Configured() && bound != hh.ID {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "Home Assistant syncs with a different household's list."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	res, err := homeassistant.SyncOnce(ctx, s.store, s.cfg, s.box)
	if err == homeassistant.ErrNotConfigured {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "needs_setup": true})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "pushed": res.Pushed, "removed": res.Removed,
		"checked": res.Checked, "unchecked": res.Unchecked,
		"checked_ids": res.CheckedIDs, "unchecked_ids": res.UncheckedIDs,
	})
}

// handleListSyncStatus reports whether HA sync is configured, for the UI to
// decide between opening the setup dialog and syncing directly.
//
//	GET /list/sync/status
func (s *Server) handleListSyncStatus(w http.ResponseWriter, r *http.Request) {
	hc := settings.LiveHAConfig(r.Context(), s.store, s.cfg, s.box)
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":   hc.Configured(),
		"pull_enabled": hc.PullEnabled(),
		"interval":     hc.IntervalMinutes,
		"entity":       hc.TodoEntity,
	})
}
