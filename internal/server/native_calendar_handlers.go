package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calendar"
	"github.com/VisiOffice/visical/internal/calrrule"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
)

var hexColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) formatNativeCalendarResp(cal store.NativeCalendar) map[string]any {
	return map[string]any{
		"id":              cal.ID,
		"account_id":      cal.AccountID,
		"name":            cal.Name,
		"color":           cal.Color,
		"timezone":        cal.Timezone,
		"is_default":      cal.IsDefault,
		"visible":         cal.Visible,
		"check_conflicts": cal.CheckConflicts,
		"feed_token":      cal.FeedToken,
		"feed_url":        fmt.Sprintf("%s/api/v1/public/feeds/%s.ics", s.cfg.PublicURL, cal.FeedToken),
		"created_at":      cal.CreatedAt,
		"updated_at":      cal.UpdatedAt,
	}
}

func (s *Server) nativeBusyIntervals(ctx context.Context, accountID string, startUTC, endUTC time.Time) ([]core.Interval, error) {
	cals, err := s.store.ListNativeCalendars(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if len(cals) == 0 {
		return nil, nil
	}
	checked := make(map[string]bool, len(cals))
	for _, c := range cals {
		if c.CheckConflicts {
			checked[c.ID] = true
		}
	}
	if len(checked) == 0 {
		return nil, nil
	}

	events, err := s.store.ListCalendarEventsInRange(ctx, accountID, "", startUTC.Unix(), endUTC.Unix())
	if err != nil {
		return nil, err
	}
	var busy []core.Interval
	for _, ev := range events {
		if ev.CalendarSource != "native" || !checked[ev.CalendarID] {
			continue
		}
		if ev.Status == "cancelled" || ev.Busy == "free" || ev.RSVPStatus == "declined" {
			continue
		}
		insts, err := calrrule.Expand(ev.StartUTC, ev.EndUTC, ev.Timezone, ev.RRule, ev.ExDates, startUTC.Unix(), endUTC.Unix())
		if err != nil {
			continue
		}
		for _, inst := range insts {
			busy = append(busy, core.Interval{StartUTC: inst.StartUTC, EndUTC: inst.EndUTC})
		}
	}
	return busy, nil
}

func (s *Server) allBusyIntervals(ctx context.Context, ownerType, ownerID string, startUTC, endUTC time.Time) ([]core.Interval, error) {
	if ownerType != store.OwnerAccount {
		return nil, nil
	}
	var out []core.Interval
	if s.cal != nil {
		ext, err := s.cal.FetchBusy(ctx, ownerID, startUTC, endUTC)
		if err != nil {
			return nil, err
		}
		out = append(out, ext...)
	}
	nativeBusy, err := s.nativeBusyIntervals(ctx, ownerID, startUTC, endUTC)
	if err != nil {
		return nil, err
	}
	out = append(out, nativeBusy...)
	return out, nil
}

func (s *Server) handleListCalendars(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if _, err := s.store.EnsureDefaultNativeCalendar(r.Context(), p.Account.ID, p.Account.Timezone); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nativeCals, err := s.store.ListNativeCalendars(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	conns, err := s.store.ListConnections(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	items := make([]map[string]any, 0, len(nativeCals)+len(conns)*2)
	for _, c := range nativeCals {
		items = append(items, map[string]any{
			"id":              c.ID,
			"source":          "native",
			"provider":        "native",
			"account_email":   p.Account.Email,
			"name":            c.Name,
			"color":           c.Color,
			"timezone":        c.Timezone,
			"is_default":      c.IsDefault,
			"visible":         c.Visible,
			"check_conflicts": c.CheckConflicts,
			"write_bookings":  false,
			"feed_url":        fmt.Sprintf("%s/api/v1/public/feeds/%s.ics", s.cfg.PublicURL, c.FeedToken),
			"created_at":      c.CreatedAt,
			"updated_at":      c.UpdatedAt,
		})
	}
	for _, conn := range conns {
		for _, c := range conn.Calendars {
			items = append(items, map[string]any{
				"id":              c.ID,
				"source":          conn.Provider,
				"provider":        conn.Provider,
				"connection_id":   conn.ID,
				"external_id":     c.ExternalID,
				"account_email":   conn.ProviderEmail,
				"name":            c.Name,
				"visible":         true,
				"check_conflicts": c.CheckConflicts,
				"write_bookings":  c.WriteBookings,
				"created_at":      c.CreatedAt,
				"updated_at":      c.UpdatedAt,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"calendars": items})
}

func (s *Server) handleListNativeCalendars(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if _, err := s.store.EnsureDefaultNativeCalendar(r.Context(), p.Account.ID, p.Account.Timezone); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cals, err := s.store.ListNativeCalendars(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(cals))
	for _, c := range cals {
		items = append(items, s.formatNativeCalendarResp(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"native_calendars": items})
}

func (s *Server) handleCreateNativeCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Name           string `json:"name"`
		Color          string `json:"color"`
		Timezone       string `json:"timezone"`
		Visible        *bool  `json:"visible"`
		CheckConflicts *bool  `json:"check_conflicts"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = p.Account.Timezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	color := strings.TrimSpace(in.Color)
	if color == "" {
		color = "#14b8a6"
	} else if !hexColorPattern.MatchString(color) {
		writeErr(w, http.StatusBadRequest, "color must be a 6-digit hex value")
		return
	}
	vis := true
	if in.Visible != nil {
		vis = *in.Visible
	}
	chk := true
	if in.CheckConflicts != nil {
		chk = *in.CheckConflicts
	}

	existing, _ := s.store.ListNativeCalendars(r.Context(), p.Account.ID)
	cal := &store.NativeCalendar{
		AccountID:      p.Account.ID,
		Name:           name,
		Color:          color,
		Timezone:       tz,
		IsDefault:      len(existing) == 0,
		Visible:        vis,
		CheckConflicts: chk,
	}
	if err := s.store.CreateNativeCalendar(r.Context(), cal, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.formatNativeCalendarResp(*cal))
}

func (s *Server) handleUpdateNativeCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cal, err := s.store.GetNativeCalendarByID(r.Context(), r.PathValue("id"))
	if err != nil || cal.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "native calendar not found")
		return
	}
	var in struct {
		Name            *string `json:"name"`
		Color           *string `json:"color"`
		Timezone        *string `json:"timezone"`
		Visible         *bool   `json:"visible"`
		CheckConflicts  *bool   `json:"check_conflicts"`
		RotateFeedToken bool    `json:"rotate_feed_token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			writeErr(w, http.StatusBadRequest, "name cannot be empty")
			return
		}
		cal.Name = n
	}
	if in.Color != nil {
		c := strings.TrimSpace(*in.Color)
		if !hexColorPattern.MatchString(c) {
			writeErr(w, http.StatusBadRequest, "color must be a 6-digit hex value")
			return
		}
		cal.Color = c
	}
	if in.Timezone != nil {
		tz := strings.TrimSpace(*in.Timezone)
		if _, err := time.LoadLocation(tz); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid timezone")
			return
		}
		cal.Timezone = tz
	}
	if in.Visible != nil {
		cal.Visible = *in.Visible
	}
	if in.CheckConflicts != nil {
		cal.CheckConflicts = *in.CheckConflicts
	}
	if in.RotateFeedToken {
		cal.FeedToken = "ics_" + store.NewSecretToken()[:36]
	}
	if err := s.store.UpdateNativeCalendar(r.Context(), cal, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.formatNativeCalendarResp(*cal))
}

func (s *Server) handleDeleteNativeCalendar(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cal, err := s.store.GetNativeCalendarByID(r.Context(), r.PathValue("id"))
	if err != nil || cal.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "native calendar not found")
		return
	}
	if err := s.store.DeleteNativeCalendar(r.Context(), cal.ID, p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

type expandedEventResp struct {
	ID              string                `json:"id"`
	EventID         string                `json:"event_id"`
	UID             string                `json:"uid,omitempty"`
	RecurrenceID    string                `json:"recurrence_id,omitempty"`
	CalendarSource  string                `json:"calendar_source"`
	CalendarID      string                `json:"calendar_id"`
	CalendarName    string                `json:"calendar_name,omitempty"`
	CalendarColor   string                `json:"calendar_color,omitempty"`
	Title           string                `json:"title"`
	Description     string                `json:"description,omitempty"`
	Location        string                `json:"location,omitempty"`
	MeetingURL      string                `json:"meeting_url,omitempty"`
	StartUTC        int64                 `json:"start_utc"`
	EndUTC          int64                 `json:"end_utc"`
	AllDay          bool                  `json:"all_day"`
	Timezone        string                `json:"timezone"`
	RRule           string                `json:"rrule,omitempty"`
	Recurring       bool                  `json:"recurring"`
	Status          string                `json:"status"`
	Busy            string                `json:"busy"`
	OrganizerName   string                `json:"organizer_name,omitempty"`
	OrganizerEmail  string                `json:"organizer_email,omitempty"`
	Attendees       []store.EventAttendee `json:"attendees"`
	RSVPStatus      string                `json:"rsvp_status"`
	BookingID       string                `json:"booking_id,omitempty"`
}

type calendarDisplayMeta struct {
	Name  string
	Color string
}

func (s *Server) calendarMetaMap(ctx context.Context, accountID string) map[string]calendarDisplayMeta {
	meta := map[string]calendarDisplayMeta{}
	if nativeCals, err := s.store.ListNativeCalendars(ctx, accountID); err == nil {
		for _, c := range nativeCals {
			color := c.Color
			if color == "" {
				color = "#14b8a6"
			}
			meta[c.ID] = calendarDisplayMeta{Name: c.Name, Color: color}
		}
	}
	if conns, err := s.store.ListConnections(ctx, accountID); err == nil {
		connProvider := map[string]string{}
		for _, conn := range conns {
			connProvider[conn.ID] = conn.Provider
		}
		if extCals, err := s.store.ListCalendarsByAccount(ctx, accountID); err == nil {
			for _, c := range extCals {
				color := "#6366f1"
				switch connProvider[c.ConnectionID] {
				case "google":
					color = "#4285f4"
				case "microsoft":
					color = "#0ea5e9"
				}
				meta[c.ID] = calendarDisplayMeta{Name: c.Name, Color: color}
			}
		}
	}
	return meta
}

func extractEventUIDAndRecurrenceID(ev store.CalendarEvent) (uid, recurrenceID string) {
	ext := strings.TrimSpace(ev.ExternalEventID)
	if idx := strings.Index(ext, "#rec:"); idx > 0 {
		uid = ext[:idx]
		recurrenceID = ext[idx+len("#rec:"):]
		if ev.RecurrenceID != "" && !strings.Contains(ev.RecurrenceID, "@") {
			recurrenceID = ev.RecurrenceID
		}
		return uid, recurrenceID
	}
	if ext != "" {
		uid = ext
	} else {
		uid = ev.ID + "@visical"
	}
	if ev.RecurrenceID != "" {
		if at := strings.LastIndexByte(ev.RecurrenceID, '@'); at > 0 {
			if origStart, err := strconv.ParseInt(ev.RecurrenceID[at+1:], 10, 64); err == nil && origStart > 0 {
				recurrenceID = time.Unix(origStart, 0).UTC().Format("20060102T150405Z")
			} else {
				recurrenceID = ev.RecurrenceID
			}
		} else {
			recurrenceID = ev.RecurrenceID
		}
	}
	return uid, recurrenceID
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	now := s.nowFunc()
	rangeStart, err := parseTimeParam(r.URL.Query().Get("start"), now.Truncate(24*time.Hour))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid start parameter (RFC3339 or unix seconds)")
		return
	}
	rangeEnd, err := parseTimeParam(r.URL.Query().Get("end"), rangeStart.Add(31*24*time.Hour))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid end parameter (RFC3339 or unix seconds)")
		return
	}
	if !rangeEnd.After(rangeStart) || rangeEnd.Sub(rangeStart) > 366*24*time.Hour {
		writeErr(w, http.StatusBadRequest, "range must be positive and at most 366 days")
		return
	}

	calID := strings.TrimSpace(r.URL.Query().Get("calendar_id"))
	rawEvents, err := s.store.ListCalendarEventsInRange(r.Context(), p.Account.ID, calID, rangeStart.Unix(), rangeEnd.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Collect recurring-series occurrence exceptions ("<masterExternalID>@<origStartUTC>") so
	// modified single instances don't duplicate the master series' original slot.
	overridden := map[string]map[int64]bool{}
	for _, ev := range rawEvents {
		if ev.RecurrenceID == "" {
			continue
		}
		if at := strings.LastIndexByte(ev.RecurrenceID, '@'); at > 0 {
			masterExtID := ev.RecurrenceID[:at]
			if origStart, parseErr := strconv.ParseInt(ev.RecurrenceID[at+1:], 10, 64); parseErr == nil && origStart > 0 {
				if overridden[masterExtID] == nil {
					overridden[masterExtID] = map[int64]bool{}
				}
				overridden[masterExtID][origStart] = true
			}
		}
	}

	calMeta := s.calendarMetaMap(r.Context(), p.Account.ID)

	expanded := make([]expandedEventResp, 0, len(rawEvents))
	for _, ev := range rawEvents {
		exdates := ev.ExDates
		if ev.RRule != "" && ev.ExternalEventID != "" && len(overridden[ev.ExternalEventID]) > 0 {
			merged := make([]int64, 0, len(ev.ExDates)+len(overridden[ev.ExternalEventID]))
			merged = append(merged, ev.ExDates...)
			for origStart := range overridden[ev.ExternalEventID] {
				merged = append(merged, origStart)
			}
			exdates = merged
		}
		insts, err := calrrule.Expand(ev.StartUTC, ev.EndUTC, ev.Timezone, ev.RRule, exdates, rangeStart.Unix(), rangeEnd.Unix())
		if err != nil {
			continue
		}
		evUID, evRecID := extractEventUIDAndRecurrenceID(ev)
		cm := calMeta[ev.CalendarID]
		evColor := cm.Color
		if ev.Color != "" {
			evColor = ev.Color
		}
		for _, inst := range insts {
			occID := ev.ID
			if ev.RRule != "" {
				occID = fmt.Sprintf("%s_%d", ev.ID, inst.StartUTC)
			}
			expanded = append(expanded, expandedEventResp{
				ID:             occID,
				EventID:        ev.ID,
				UID:            evUID,
				RecurrenceID:   evRecID,
				CalendarSource: ev.CalendarSource,
				CalendarID:     ev.CalendarID,
				CalendarName:   cm.Name,
				CalendarColor:  evColor,
				Title:          ev.Title,
				Description:    ev.Description,
				Location:       ev.Location,
				MeetingURL:     ev.MeetingURL,
				StartUTC:       inst.StartUTC,
				EndUTC:         inst.EndUTC,
				AllDay:         ev.AllDay,
				Timezone:       ev.Timezone,
				RRule:          ev.RRule,
				Recurring:      ev.RRule != "",
				Status:         ev.Status,
				Busy:           ev.Busy,
				OrganizerName:  ev.OrganizerName,
				OrganizerEmail: ev.OrganizerEmail,
				Attendees:      ev.Attendees,
				RSVPStatus:     ev.RSVPStatus,
				BookingID:      ev.BookingID,
			})
		}
	}
	sort.Slice(expanded, func(i, j int) bool {
		if expanded[i].StartUTC != expanded[j].StartUTC {
			return expanded[i].StartUTC < expanded[j].StartUTC
		}
		return expanded[i].EndUTC < expanded[j].EndUTC
	})

	limit, offset, paginated, perr := parsePagination(r, 100, 500)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	page, nextCursor, hasMore := paginateSlice(expanded, limit, offset, paginated)
	resp := map[string]any{
		"start_utc": rangeStart.Unix(),
		"end_utc":   rangeEnd.Unix(),
		"events":    page,
		"has_more":  hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func validateEventAttendees(raw []store.EventAttendee) ([]store.EventAttendee, error) {
	if len(raw) > 50 {
		return nil, errors.New("at most 50 attendees allowed")
	}
	out := make([]store.EventAttendee, 0, len(raw))
	seen := map[string]bool{}
	for _, a := range raw {
		addr, err := mail.ParseAddress(strings.TrimSpace(a.Email))
		if err != nil {
			return nil, fmt.Errorf("invalid attendee email %q", a.Email)
		}
		em := strings.ToLower(strings.TrimSpace(addr.Address))
		if seen[em] {
			continue
		}
		seen[em] = true
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = strings.TrimSpace(addr.Name)
		}
		rsvp := strings.ToLower(strings.TrimSpace(a.RSVP))
		switch rsvp {
		case "", "needs_action", "accepted", "tentative", "declined":
			if rsvp == "" {
				rsvp = "needs_action"
			}
		default:
			return nil, fmt.Errorf("invalid attendee rsvp %q", a.RSVP)
		}
		out = append(out, store.EventAttendee{Name: name, Email: em, RSVP: rsvp})
	}
	return out, nil
}

func (s *Server) handleCreateEvent(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		CalendarID  string                `json:"calendar_id"`
		Title       string                `json:"title"`
		Description string                `json:"description"`
		Location    string                `json:"location"`
		MeetingURL  string                `json:"meeting_url"`
		StartUTC    int64                 `json:"start_utc"`
		EndUTC      int64                 `json:"end_utc"`
		AllDay      bool                  `json:"all_day"`
		Timezone    string                `json:"timezone"`
		RRule       string                `json:"rrule"`
		Busy        string                `json:"busy"`
		Status      string                `json:"status"`
		Attendees   []store.EventAttendee `json:"attendees"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		writeErr(w, http.StatusBadRequest, "title required")
		return
	}
	if in.StartUTC <= 0 || in.EndUTC <= in.StartUTC {
		writeErr(w, http.StatusBadRequest, "end_utc must be after start_utc")
		return
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = p.Account.Timezone
	}
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}
	if err := calrrule.Validate(in.RRule); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	busy := strings.ToLower(strings.TrimSpace(in.Busy))
	if busy == "" {
		busy = "busy"
	}
	if busy != "busy" && busy != "free" {
		writeErr(w, http.StatusBadRequest, "busy must be 'busy' or 'free'")
		return
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "confirmed"
	}
	if status != "confirmed" && status != "tentative" {
		writeErr(w, http.StatusBadRequest, "status must be 'confirmed' or 'tentative'")
		return
	}
	atts, err := validateEventAttendees(in.Attendees)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	calID := strings.TrimSpace(in.CalendarID)
	externalTarget := false
	if calID == "" {
		defCal, err := s.store.EnsureDefaultNativeCalendar(r.Context(), p.Account.ID, p.Account.Timezone)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		calID = defCal.ID
	} else {
		if cal, err := s.store.GetNativeCalendarByID(r.Context(), calID); err == nil && cal.AccountID == p.Account.ID {
			calID = cal.ID
		} else if extCal, extErr := s.store.GetCalendarByID(r.Context(), calID); extErr == nil {
			conn, cErr := s.store.GetConnectionByID(r.Context(), extCal.ConnectionID)
			if cErr != nil || conn.AccountID != p.Account.ID {
				writeErr(w, http.StatusNotFound, "calendar not found")
				return
			}
			externalTarget = true
		} else {
			writeErr(w, http.StatusNotFound, "calendar not found")
			return
		}
	}

	ev := &store.CalendarEvent{
		AccountID:      p.Account.ID,
		CalendarSource: "native",
		CalendarID:     calID,
		Title:          title,
		Description:    strings.TrimSpace(in.Description),
		Location:       strings.TrimSpace(in.Location),
		MeetingURL:     strings.TrimSpace(in.MeetingURL),
		StartUTC:       in.StartUTC,
		EndUTC:         in.EndUTC,
		AllDay:         in.AllDay,
		Timezone:       tz,
		RRule:          strings.TrimSpace(in.RRule),
		Status:         status,
		Busy:           busy,
		OrganizerName:  p.Account.Name,
		OrganizerEmail: p.Account.Email,
		Attendees:      atts,
		RSVPStatus:     "accepted",
	}
	if externalTarget {
		if s.cal == nil {
			writeErr(w, http.StatusServiceUnavailable, "calendar providers not configured")
			return
		}
		if err := s.cal.CreateExternalEvent(r.Context(), p.Account.ID, calID, ev); err != nil {
			writeErr(w, http.StatusBadGateway, "failed to create event on connected calendar: "+err.Error())
			return
		}
		s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.created", ev)
		writeJSON(w, http.StatusCreated, ev)
		return
	}
	if err := s.store.CreateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.created", ev)
	writeJSON(w, http.StatusCreated, ev)
}

func (s *Server) handleGetEvent(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ev, err := s.store.GetCalendarEventByID(r.Context(), r.PathValue("id"))
	if err != nil || ev.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleUpdateEvent(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ev, err := s.store.GetCalendarEventByID(r.Context(), r.PathValue("id"))
	if err != nil || ev.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	var in struct {
		CalendarID  *string                `json:"calendar_id"`
		Title       *string                `json:"title"`
		Description *string                `json:"description"`
		Location    *string                `json:"location"`
		MeetingURL  *string                `json:"meeting_url"`
		StartUTC    *int64                 `json:"start_utc"`
		EndUTC      *int64                 `json:"end_utc"`
		AllDay      *bool                  `json:"all_day"`
		Timezone    *string                `json:"timezone"`
		RRule       *string                `json:"rrule"`
		ExDates     *[]int64               `json:"exdates"`
		Busy        *string                `json:"busy"`
		Status      *string                `json:"status"`
		Attendees   *[]store.EventAttendee `json:"attendees"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.CalendarID != nil {
		cal, err := s.store.GetNativeCalendarByID(r.Context(), strings.TrimSpace(*in.CalendarID))
		if err != nil || cal.AccountID != p.Account.ID {
			writeErr(w, http.StatusNotFound, "native calendar not found")
			return
		}
		ev.CalendarID = cal.ID
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			writeErr(w, http.StatusBadRequest, "title cannot be empty")
			return
		}
		ev.Title = t
	}
	if in.Description != nil {
		ev.Description = strings.TrimSpace(*in.Description)
	}
	if in.Location != nil {
		ev.Location = strings.TrimSpace(*in.Location)
	}
	if in.MeetingURL != nil {
		ev.MeetingURL = strings.TrimSpace(*in.MeetingURL)
	}
	if in.StartUTC != nil {
		ev.StartUTC = *in.StartUTC
	}
	if in.EndUTC != nil {
		ev.EndUTC = *in.EndUTC
	}
	if ev.EndUTC <= ev.StartUTC {
		writeErr(w, http.StatusBadRequest, "end_utc must be after start_utc")
		return
	}
	if in.AllDay != nil {
		ev.AllDay = *in.AllDay
	}
	if in.Timezone != nil {
		tz := strings.TrimSpace(*in.Timezone)
		if _, err := time.LoadLocation(tz); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid timezone")
			return
		}
		ev.Timezone = tz
	}
	if in.RRule != nil {
		if err := calrrule.Validate(*in.RRule); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		ev.RRule = strings.TrimSpace(*in.RRule)
	}
	if in.ExDates != nil {
		ev.ExDates = *in.ExDates
	}
	if in.Busy != nil {
		b := strings.ToLower(strings.TrimSpace(*in.Busy))
		if b != "busy" && b != "free" {
			writeErr(w, http.StatusBadRequest, "busy must be 'busy' or 'free'")
			return
		}
		ev.Busy = b
	}
	if in.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*in.Status))
		if st != "confirmed" && st != "tentative" && st != "cancelled" {
			writeErr(w, http.StatusBadRequest, "invalid status")
			return
		}
		ev.Status = st
	}
	if in.Attendees != nil {
		atts, err := validateEventAttendees(*in.Attendees)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		ev.Attendees = atts
	}
	if ev.CalendarSource != "native" && s.cal != nil {
		patch := calendar.FullEventPatch{
			Title:       in.Title,
			Description: in.Description,
			Location:    in.Location,
			AllDay:      &ev.AllDay,
			Timezone:    &ev.Timezone,
			RRule:       in.RRule,
			Busy:        in.Busy,
		}
		if in.StartUTC != nil {
			st := time.Unix(ev.StartUTC, 0).UTC()
			patch.StartUTC = &st
		}
		if in.EndUTC != nil {
			en := time.Unix(ev.EndUTC, 0).UTC()
			patch.EndUTC = &en
		}
		if in.Attendees != nil {
			calAtts := make([]calendar.EventAttendee, 0, len(ev.Attendees))
			for _, a := range ev.Attendees {
				calAtts = append(calAtts, calendar.EventAttendee{Name: a.Name, Email: a.Email})
			}
			patch.Attendees = &calAtts
		}
		if err := s.cal.UpdateExternalEvent(r.Context(), p.Account.ID, ev, patch); err != nil {
			writeErr(w, http.StatusBadGateway, "failed to update event on connected calendar: "+err.Error())
			return
		}
	}
	if err := s.store.UpdateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", ev)
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ev, err := s.store.GetCalendarEventByID(r.Context(), r.PathValue("id"))
	if err != nil || ev.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	// Optional single-occurrence deletion for recurring events: ?occurrence_start=<unix>
	if occRaw := strings.TrimSpace(r.URL.Query().Get("occurrence_start")); occRaw != "" && ev.RRule != "" {
		occStart, err := strconv.ParseInt(occRaw, 10, 64)
		if err != nil || occStart <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid occurrence_start")
			return
		}
		already := false
		for _, ex := range ev.ExDates {
			if ex == occStart {
				already = true
				break
			}
		}
		if !already {
			ev.ExDates = append(ev.ExDates, occStart)
		}
		if err := s.store.UpdateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "excluded_occurrence": occStart})
		return
	}
	if ev.CalendarSource != "native" && s.cal != nil {
		if err := s.cal.DeleteExternalEvent(r.Context(), p.Account.ID, ev); err != nil {
			writeErr(w, http.StatusBadGateway, "failed to delete event on connected calendar: "+err.Error())
			return
		}
	}
	if err := s.store.DeleteCalendarEvent(r.Context(), ev.ID, p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.deleted", ev)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleRSVPEvent(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	ev, err := s.store.GetCalendarEventByID(r.Context(), r.PathValue("id"))
	if err != nil || ev.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	var in struct {
		Status string `json:"status"` // accepted | tentative | declined
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	st := strings.ToLower(strings.TrimSpace(in.Status))
	if st != "accepted" && st != "tentative" && st != "declined" {
		writeErr(w, http.StatusBadRequest, "status must be 'accepted', 'tentative', or 'declined'")
		return
	}
	if ev.CalendarSource != "native" && s.cal != nil {
		if err := s.cal.RSVPExternalEvent(r.Context(), p.Account.ID, ev, st); err != nil {
			writeErr(w, http.StatusBadGateway, "failed to update RSVP on connected calendar: "+err.Error())
			return
		}
	}
	ev.RSVPStatus = st
	for i := range ev.Attendees {
		if strings.EqualFold(ev.Attendees[i].Email, p.Account.Email) {
			ev.Attendees[i].RSVP = st
		}
	}
	if err := s.store.UpdateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", ev)
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleGetPublicCalendarFeed(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSuffix(strings.TrimSpace(r.PathValue("token")), ".ics")
	if token == "" {
		http.NotFound(w, r)
		return
	}
	cal, err := s.store.GetNativeCalendarByFeedToken(r.Context(), token)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	events, err := s.store.ListCalendarEventsByCalendar(r.Context(), cal.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ics := notify.BuildCalendarFeed(cal, events, s.nowFunc())
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s.ics"`, cal.ID))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(ics))
}

type inviteConflictItem struct {
	Title    string `json:"title"`
	StartUTC int64  `json:"start_utc"`
	EndUTC   int64  `json:"end_utc"`
	Source   string `json:"source"`
}

func (s *Server) handleIngestICSInvite(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ICS string `json:"ics"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	parsed, err := notify.ParseICSInvite(in.ICS)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid ics invite: "+err.Error())
		return
	}

	// Check existing event by UID (or UID#rec:<RECURRENCE-ID> for single-occurrence overrides)
	// and find conflicting calendar events in the invite's time window.
	extKey := parsed.ExternalKey()
	events, _ := s.store.ListCalendarEventsInRange(r.Context(), p.Account.ID, "", parsed.StartUTC-86400, parsed.EndUTC+86400)
	existingEventID := ""
	currentRSVP := "needs_action"
	conflicts := make([]inviteConflictItem, 0)

	for _, ev := range events {
		if ev.ExternalEventID != "" && ev.ExternalEventID == extKey {
			existingEventID = ev.ID
			currentRSVP = ev.RSVPStatus
			continue
		}
		if ev.Status == "cancelled" || ev.Busy == "free" || ev.RSVPStatus == "declined" {
			continue
		}
		insts, err := calrrule.Expand(ev.StartUTC, ev.EndUTC, ev.Timezone, ev.RRule, ev.ExDates, parsed.StartUTC, parsed.EndUTC)
		if err != nil {
			continue
		}
		for _, inst := range insts {
			// Skip the parent series's own original occurrence when ingesting a RECURRENCE-ID override.
			if parsed.RecurrenceID != "" && ev.ExternalEventID == parsed.UID && inst.StartUTC == parsed.RecurrenceStartUTC {
				continue
			}
			if inst.StartUTC < parsed.EndUTC && inst.EndUTC > parsed.StartUTC {
				conflicts = append(conflicts, inviteConflictItem{
					Title:    ev.Title,
					StartUTC: inst.StartUTC,
					EndUTC:   inst.EndUTC,
					Source:   ev.CalendarSource,
				})
			}
		}
	}

	// Also include active VisiCal bookings overlapping this invite.
	if bks, bErr := s.store.ListActiveBookingsInRange(r.Context(), store.OwnerAccount, p.Account.ID, parsed.StartUTC, parsed.EndUTC, s.nowFunc().Unix()); bErr == nil {
		for _, b := range bks {
			if b.StartUTC < parsed.EndUTC && b.EndUTC > parsed.StartUTC {
				title := "VisiCal booking"
				if len(b.Attendees) > 0 && b.Attendees[0].Name != "" {
					title = "Booking with " + b.Attendees[0].Name
				}
				conflicts = append(conflicts, inviteConflictItem{
					Title:    title,
					StartUTC: b.StartUTC,
					EndUTC:   b.EndUTC,
					Source:   "booking",
				})
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"invite":            parsed,
		"existing_event_id": existingEventID,
		"current_rsvp":      currentRSVP,
		"has_conflict":      len(conflicts) > 0,
		"conflicts":         conflicts,
	})
}

func (s *Server) handleLookupInvite(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	uid := strings.TrimSpace(r.URL.Query().Get("uid"))
	if uid == "" {
		writeErr(w, http.StatusBadRequest, "uid query parameter is required")
		return
	}
	recurrenceID := strings.TrimSpace(r.URL.Query().Get("recurrence_id"))
	extKey := uid
	if recurrenceID != "" {
		extKey = uid + "#rec:" + recurrenceID
	}

	calMeta := s.calendarMetaMap(r.Context(), p.Account.ID)

	matches, err := s.store.FindCalendarEventsByExternalKey(r.Context(), p.Account.ID, extKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(matches) > 0 {
		ev := matches[0]
		cm := calMeta[ev.CalendarID]
		evUID, evRecID := extractEventUIDAndRecurrenceID(ev)
		writeJSON(w, http.StatusOK, map[string]any{
			"found":          true,
			"uid":            evUID,
			"recurrence_id":  evRecID,
			"event_id":       ev.ID,
			"rsvp_status":    ev.RSVPStatus,
			"calendar_id":    ev.CalendarID,
			"calendar_name":  cm.Name,
			"calendar_color": cm.Color,
			"event":          ev,
		})
		return
	}

	resp := map[string]any{
		"found":         false,
		"uid":           uid,
		"recurrence_id": recurrenceID,
		"rsvp_status":   "needs_action",
	}
	// If looking up a specific occurrence that has no override row yet, also report
	// whether the parent recurring series is already on the calendar.
	if recurrenceID != "" {
		if parentMatches, pErr := s.store.FindCalendarEventsByExternalKey(r.Context(), p.Account.ID, uid); pErr == nil && len(parentMatches) > 0 {
			resp["series_found"] = true
			resp["series_event_id"] = parentMatches[0].ID
			resp["series_rsvp_status"] = parentMatches[0].RSVPStatus
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRSVPICSInvite(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ICS            string                `json:"ics"`
		UID            string                `json:"uid"`
		RecurrenceID   string                `json:"recurrence_id"`
		Status         string                `json:"status"` // accepted | tentative | declined
		CalendarID     string                `json:"calendar_id"`
		Title          string                `json:"title"`
		Description    string                `json:"description"`
		Location       string                `json:"location"`
		MeetingURL     string                `json:"meeting_url"`
		StartUTC       int64                 `json:"start_utc"`
		EndUTC         int64                 `json:"end_utc"`
		AllDay         bool                  `json:"all_day"`
		Timezone       string                `json:"timezone"`
		RRule          string                `json:"rrule"`
		OrganizerName  string                `json:"organizer_name"`
		OrganizerEmail string                `json:"organizer_email"`
		Attendees      []store.EventAttendee `json:"attendees"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	st := strings.ToLower(strings.TrimSpace(in.Status))
	if st != "accepted" && st != "tentative" && st != "declined" {
		writeErr(w, http.StatusBadRequest, "status must be 'accepted', 'tentative', or 'declined'")
		return
	}

	var parsed *notify.ParsedInvite
	if strings.TrimSpace(in.ICS) != "" {
		var err error
		parsed, err = notify.ParseICSInvite(in.ICS)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid ics invite: "+err.Error())
			return
		}
	} else {
		uid := strings.TrimSpace(in.UID)
		if uid == "" {
			writeErr(w, http.StatusBadRequest, "either ics or uid is required")
			return
		}
		recID := strings.TrimSpace(in.RecurrenceID)
		var recStart int64
		var recAllDay bool
		if recID != "" {
			var err error
			recStart, recAllDay, err = notify.ParseRecurrenceIDTimestamp(recID)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "invalid recurrence_id: "+err.Error())
				return
			}
		}
		extKey := uid
		if recID != "" {
			extKey = uid + "#rec:" + recID
		}
		var existing *store.CalendarEvent
		if matches, mErr := s.store.FindCalendarEventsByExternalKey(r.Context(), p.Account.ID, extKey); mErr == nil && len(matches) > 0 {
			existing = &matches[0]
		} else if recID != "" {
			if pMatches, pErr := s.store.FindCalendarEventsByExternalKey(r.Context(), p.Account.ID, uid); pErr == nil && len(pMatches) > 0 {
				existing = &pMatches[0]
			}
		}

		parsed = &notify.ParsedInvite{
			Method:             "REQUEST",
			UID:                uid,
			RecurrenceID:       recID,
			RecurrenceStartUTC: recStart,
			RecurrenceAllDay:   recAllDay,
			Title:              strings.TrimSpace(in.Title),
			Description:        strings.TrimSpace(in.Description),
			Location:           strings.TrimSpace(in.Location),
			MeetingURL:         strings.TrimSpace(in.MeetingURL),
			StartUTC:           in.StartUTC,
			EndUTC:             in.EndUTC,
			AllDay:             in.AllDay,
			Timezone:           strings.TrimSpace(in.Timezone),
			RRule:              strings.TrimSpace(in.RRule),
			OrganizerName:      strings.TrimSpace(in.OrganizerName),
			OrganizerEmail:     strings.TrimSpace(in.OrganizerEmail),
			Attendees:          in.Attendees,
		}
		if existing != nil {
			if parsed.Title == "" {
				parsed.Title = existing.Title
			}
			if parsed.Description == "" {
				parsed.Description = existing.Description
			}
			if parsed.Location == "" {
				parsed.Location = existing.Location
			}
			if parsed.MeetingURL == "" {
				parsed.MeetingURL = existing.MeetingURL
			}
			if parsed.StartUTC <= 0 {
				if recStart > 0 && existing.EndUTC > existing.StartUTC {
					parsed.StartUTC = recStart
					parsed.EndUTC = recStart + (existing.EndUTC - existing.StartUTC)
				} else {
					parsed.StartUTC = existing.StartUTC
					parsed.EndUTC = existing.EndUTC
				}
			} else if parsed.EndUTC <= parsed.StartUTC && existing.EndUTC > existing.StartUTC {
				parsed.EndUTC = parsed.StartUTC + (existing.EndUTC - existing.StartUTC)
			}
			if parsed.Timezone == "" {
				parsed.Timezone = existing.Timezone
			}
			if parsed.OrganizerName == "" {
				parsed.OrganizerName = existing.OrganizerName
			}
			if parsed.OrganizerEmail == "" {
				parsed.OrganizerEmail = existing.OrganizerEmail
			}
			if len(parsed.Attendees) == 0 {
				parsed.Attendees = existing.Attendees
			}
			if in.CalendarID == "" && existing.CalendarSource == "native" {
				in.CalendarID = existing.CalendarID
			}
		}
		if parsed.StartUTC <= 0 || parsed.EndUTC <= parsed.StartUTC {
			writeErr(w, http.StatusBadRequest, "start_utc and end_utc are required when event is not yet on the calendar")
			return
		}
		if parsed.Title == "" {
			parsed.Title = "Untitled event"
		}
		if parsed.Timezone == "" {
			parsed.Timezone = p.Account.Timezone
		}
		if parsed.Timezone == "" {
			parsed.Timezone = "UTC"
		}
	}

	// Update owner's attendee entry inside the event's attendee list.
	atts := make([]store.EventAttendee, 0, len(parsed.Attendees)+1)
	foundSelf := false
	for _, a := range parsed.Attendees {
		if strings.EqualFold(a.Email, p.Account.Email) {
			a.RSVP = st
			foundSelf = true
		}
		atts = append(atts, a)
	}
	if !foundSelf && p.Account.Email != "" {
		atts = append(atts, store.EventAttendee{
			Name:  p.Account.Name,
			Email: p.Account.Email,
			RSVP:  st,
		})
	}

	// Determine target calendar (defaults to account's default native calendar).
	calID := strings.TrimSpace(in.CalendarID)
	if calID == "" {
		defCal, err := s.store.EnsureDefaultNativeCalendar(r.Context(), p.Account.ID, p.Account.Timezone)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		calID = defCal.ID
	} else {
		if cal, err := s.store.GetNativeCalendarByID(r.Context(), calID); err != nil || cal.AccountID != p.Account.ID {
			writeErr(w, http.StatusNotFound, "native calendar not found")
			return
		}
	}

	// If this invite is a RECURRENCE-ID single-occurrence override, exclude the original
	// occurrence from the parent recurring series (if present) so it isn't duplicated or overwritten.
	if parsed.RecurrenceID != "" && parsed.RecurrenceStartUTC > 0 {
		if existing, listErr := s.store.ListCalendarEventsByCalendar(r.Context(), calID); listErr == nil {
			for _, parent := range existing {
				if parent.ExternalEventID == parsed.UID && parent.RRule != "" {
					already := false
					for _, ex := range parent.ExDates {
						if ex == parsed.RecurrenceStartUTC {
							already = true
							break
						}
					}
					if !already {
						parent.ExDates = append(parent.ExDates, parsed.RecurrenceStartUTC)
						_ = s.store.UpdateCalendarEvent(r.Context(), &parent, p.Actor())
					}
					break
				}
			}
		}
	}

	ev := &store.CalendarEvent{
		AccountID:       p.Account.ID,
		CalendarSource:  "native",
		CalendarID:      calID,
		ExternalEventID: parsed.ExternalKey(),
		RecurrenceID:    parsed.RecurrenceID,
		Title:           parsed.Title,
		Description:     parsed.Description,
		Location:        parsed.Location,
		MeetingURL:      parsed.MeetingURL,
		StartUTC:        parsed.StartUTC,
		EndUTC:          parsed.EndUTC,
		AllDay:          parsed.AllDay,
		Timezone:        parsed.Timezone,
		RRule:           parsed.RRule,
		Status:          "confirmed",
		Busy:            "busy",
		OrganizerName:   parsed.OrganizerName,
		OrganizerEmail:  parsed.OrganizerEmail,
		Attendees:       atts,
		RSVPStatus:      st,
	}
	if parsed.RecurrenceID != "" {
		// Single-occurrence override must never inherit a recurrence rule.
		ev.RRule = ""
	}
	if st == "declined" {
		ev.Busy = "free"
	} else if st == "tentative" {
		ev.Status = "tentative"
	}
	if err := s.store.UpsertSyncedCalendarEvent(r.Context(), ev); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	replyPrefix := "Accepted"
	if st == "tentative" {
		replyPrefix = "Tentative"
	} else if st == "declined" {
		replyPrefix = "Declined"
	}
	replyICS := notify.BuildInviteReplyICS(parsed, p.Account.Name, p.Account.Email, st, s.nowFunc())

	writeJSON(w, http.StatusOK, map[string]any{
		"event":           ev,
		"rsvp_status":     st,
		"organizer_email": parsed.OrganizerEmail,
		"reply_subject":   fmt.Sprintf("%s: %s", replyPrefix, parsed.Title),
		"reply_ics":       replyICS,
	})
}
