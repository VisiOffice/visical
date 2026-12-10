package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calendar"
)

func (s *Server) handleListConnections(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.store.ListConnections(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": list})
}

func (s *Server) handleStartCalendarConnect(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if s.cal == nil {
		writeErr(w, http.StatusServiceUnavailable, "calendar providers not configured")
		return
	}
	provider := r.PathValue("provider")
	authURL, state, err := s.cal.StartConnect(p.Account.ID, provider)
	if err != nil {
		if errors.Is(err, calendar.ErrUnsupportedProvider) {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, calendar.ErrProviderNotConfigured) {
			writeErr(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":      provider,
		"authorize_url": authURL,
		"state":         state,
	})
}

func (s *Server) handleFinishCalendarConnect(w http.ResponseWriter, r *http.Request) {
	if s.cal == nil {
		writeErr(w, http.StatusServiceUnavailable, "calendar providers not configured")
		return
	}
	wantsHTML := strings.Contains(r.Header.Get("Accept"), "text/html")
	provider := r.PathValue("provider")
	if oauthErr := r.URL.Query().Get("error"); oauthErr != "" {
		desc := r.URL.Query().Get("error_description")
		if desc == "" {
			desc = oauthErr
		}
		if wantsHTML {
			http.Redirect(w, r, s.cfg.AppURL+"/?tab=calendars&connect_error="+url.QueryEscape(desc), http.StatusSeeOther)
			return
		}
		writeErr(w, http.StatusBadRequest, desc)
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		if wantsHTML {
			http.Redirect(w, r, s.cfg.AppURL+"/?tab=calendars&connect_error="+url.QueryEscape("missing code or state"), http.StatusSeeOther)
			return
		}
		writeErr(w, http.StatusBadRequest, "missing code or state")
		return
	}
	conn, err := s.cal.FinishConnect(r.Context(), provider, code, state)
	if err != nil {
		if wantsHTML {
			http.Redirect(w, r, s.cfg.AppURL+"/?tab=calendars&connect_error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if wantsHTML {
		http.Redirect(w, r, s.cfg.AppURL+"/?tab=calendars&connected="+url.QueryEscape(conn.Provider), http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func (s *Server) handleDeleteConnection(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	connID := r.PathValue("id")
	if conn, err := s.store.GetConnectionByID(r.Context(), connID); err == nil && conn.AccountID == p.Account.ID {
		for _, cal := range conn.Calendars {
			_ = s.store.DeleteSyncedEventsForCalendar(r.Context(), p.Account.ID, conn.Provider, cal.ID)
		}
	}
	if err := s.store.DeleteConnection(r.Context(), connID, p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "connection not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleSyncConnection(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if s.cal == nil {
		writeErr(w, http.StatusServiceUnavailable, "calendar providers not configured")
		return
	}
	conn, err := s.store.GetConnectionByID(r.Context(), r.PathValue("id"))
	if err != nil || conn.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "connection not found")
		return
	}
	res, err := s.cal.ReconcileConnection(r.Context(), conn.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cal, err := s.store.GetCalendarByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "calendar not found")
		return
	}
	var in struct {
		CheckConflicts *bool `json:"check_conflicts"`
		WriteBookings  *bool `json:"write_bookings"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	chk := cal.CheckConflicts
	wrt := cal.WriteBookings
	if in.CheckConflicts != nil {
		chk = *in.CheckConflicts
	}
	if in.WriteBookings != nil {
		wrt = *in.WriteBookings
	}
	updated, err := s.store.UpdateCalendarSettings(r.Context(), cal.ID, p.Account.ID, chk, wrt, p.Actor())
	if err != nil {
		writeErr(w, http.StatusNotFound, "calendar not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleGoogleWebhook(w http.ResponseWriter, r *http.Request) {
	if s.cal == nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	channelID := r.Header.Get("X-Goog-Channel-ID")
	channelToken := r.Header.Get("X-Goog-Channel-Token")
	if channelID == "" || channelToken == "" {
		writeErr(w, http.StatusBadRequest, "missing google channel headers")
		return
	}
	res, err := s.cal.HandleWebhookChannel(r.Context(), channelID, channelToken)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "invalid channel")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMicrosoftWebhook(w http.ResponseWriter, r *http.Request) {
	// Microsoft Graph subscription validation handshake echoes validationToken as text/plain.
	if vt := r.URL.Query().Get("validationToken"); vt != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, vt)
		return
	}
	if s.cal == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var payload struct {
		Value []struct {
			SubscriptionID string `json:"subscriptionId"`
			ClientState    string `json:"clientState"`
		} `json:"value"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var total calendar.ReconcileResult
	for _, item := range payload.Value {
		if item.SubscriptionID == "" || item.ClientState == "" {
			continue
		}
		res, err := s.cal.HandleWebhookChannel(r.Context(), item.SubscriptionID, item.ClientState)
		if err != nil {
			continue
		}
		total.Checked += res.Checked
		total.Moved += res.Moved
		total.Cancelled += res.Cancelled
	}
	writeJSON(w, http.StatusAccepted, total)
}
