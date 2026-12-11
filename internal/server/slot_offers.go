package server

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calrrule"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/store"
)

func (s *Server) slotOfferURL(ownerSlug, token string) string {
	return fmt.Sprintf("%s/t/%s/%s", strings.TrimRight(s.cfg.PublicURL, "/"), ownerSlug, token)
}

func formatCompactTime12h(t time.Time) string {
	h := t.Hour()
	m := t.Minute()
	ampm := "am"
	if h >= 12 {
		ampm = "pm"
	}
	h12 := h % 12
	if h12 == 0 {
		h12 = 12
	}
	if m == 0 {
		return fmt.Sprintf("%d%s", h12, ampm)
	}
	return fmt.Sprintf("%d:%02d%s", h12, m, ampm)
}

func formatSlotWindowRange(st, en time.Time, dateFormat string) string {
	if dateFormat == "24h" {
		return fmt.Sprintf("%s - %s", st.Format("15:04"), en.Format("15:04"))
	}
	return fmt.Sprintf("%s - %s", formatCompactTime12h(st), formatCompactTime12h(en))
}

func formatSlotDayHeader(st time.Time, dateFormat string) string {
	switch dateFormat {
	case "short":
		return fmt.Sprintf("%s (%s):", st.Format("Jan 2"), st.Format("Mon"))
	default:
		return fmt.Sprintf("%s (%s):", st.Format("January 2"), st.Format("Monday"))
	}
}

// formatGroupedSlotOffer produces Vimcal-style grouped availability text, Markdown, and HTML.
//
// Example (linkStyle="plaintext_url", dateFormat="default"):
//
//	Do any of these times (CST) work for you?
//
//	December 11 (Friday):
//	   • 2pm - 4:15pm
//	December 14 (Monday):
//	   • 1:15pm - 3:45pm
//
//	If it's easier, you can click on a slot below to book:
//	https://visical.app/t/robert/30-min-a7f2c9
func formatGroupedSlotOffer(windows []core.Interval, loc *time.Location, linkStyle, dateFormat, bookingURL string) (plain, markdown, htmlOut string) {
	if len(windows) == 0 {
		return "", "", ""
	}
	sorted := make([]core.Interval, len(windows))
	copy(sorted, windows)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].StartUTC != sorted[j].StartUTC {
			return sorted[i].StartUTC < sorted[j].StartUTC
		}
		return sorted[i].EndUTC < sorted[j].EndUTC
	})

	if linkStyle == "" {
		linkStyle = "plaintext_url"
	}
	if dateFormat == "" {
		dateFormat = "default"
	}

	tzAbbr := time.Unix(sorted[0].StartUTC, 0).In(loc).Format("MST")
	intro := fmt.Sprintf("Do any of these times (%s) work for you?", tzAbbr)

	type dayGroup struct {
		key    string
		header string
		ranges []string
	}
	groups := []dayGroup{}
	idxByDay := map[string]int{}
	for _, w := range sorted {
		st := time.Unix(w.StartUTC, 0).In(loc)
		en := time.Unix(w.EndUTC, 0).In(loc)
		key := st.Format("2006-01-02")
		idx, ok := idxByDay[key]
		if !ok {
			idx = len(groups)
			idxByDay[key] = idx
			groups = append(groups, dayGroup{
				key:    key,
				header: formatSlotDayHeader(st, dateFormat),
			})
		}
		groups[idx].ranges = append(groups[idx].ranges, formatSlotWindowRange(st, en, dateFormat))
	}

	var plainB, mdB, htmlB strings.Builder
	plainB.WriteString(intro)
	plainB.WriteString("\n\n")
	mdB.WriteString(intro)
	mdB.WriteString("\n\n")
	htmlB.WriteString("<p>")
	htmlB.WriteString(html.EscapeString(intro))
	htmlB.WriteString("</p>")

	for i, g := range groups {
		if i > 0 {
			plainB.WriteString("\n")
			mdB.WriteString("\n")
		}
		plainB.WriteString(g.header)
		mdB.WriteString("**" + g.header + "**")
		htmlB.WriteString("<p style=\"margin:8px 0 2px\"><strong>")
		htmlB.WriteString(html.EscapeString(g.header))
		htmlB.WriteString("</strong><br/>")
		for j, r := range g.ranges {
			plainB.WriteString("\n   • ")
			plainB.WriteString(r)
			if linkStyle == "hyperlinked" && bookingURL != "" {
				mdB.WriteString(fmt.Sprintf("\n   • [%s](%s)", r, bookingURL))
				if j > 0 {
					htmlB.WriteString("<br/>")
				}
				htmlB.WriteString(fmt.Sprintf("&nbsp;&nbsp;&nbsp;• <a href=\"%s\">%s</a>", html.EscapeString(bookingURL), html.EscapeString(r)))
			} else {
				mdB.WriteString("\n   • ")
				mdB.WriteString(r)
				if j > 0 {
					htmlB.WriteString("<br/>")
				}
				htmlB.WriteString("&nbsp;&nbsp;&nbsp;• ")
				htmlB.WriteString(html.EscapeString(r))
			}
		}
		htmlB.WriteString("</p>")
	}

	if bookingURL != "" && linkStyle != "plaintext_only" {
		plainB.WriteString("\n\nIf it's easier, you can click on a time below to book:\n")
		plainB.WriteString(bookingURL)

		if linkStyle == "hyperlinked" {
			mdB.WriteString(fmt.Sprintf("\n\nIf it's easier, you can [click here to book a time](%s).", bookingURL))
			htmlB.WriteString(fmt.Sprintf("<p style=\"margin-top:12px\">If it's easier, you can <a href=\"%s\">click here to book a time</a>.</p>", html.EscapeString(bookingURL)))
		} else {
			mdB.WriteString("\n\nIf it's easier, you can click on a time below to book:\n")
			mdB.WriteString(bookingURL)
			htmlB.WriteString(fmt.Sprintf("<p style=\"margin-top:12px\">If it's easier, you can click on a time below to book:<br/><a href=\"%s\">%s</a></p>", html.EscapeString(bookingURL), html.EscapeString(bookingURL)))
		}
	}

	return plainB.String(), mdB.String(), htmlB.String()
}

func normalizeWindows(raw []core.Interval) ([]core.Interval, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("at least one time window is required")
	}
	if len(raw) > 40 {
		return nil, fmt.Errorf("at most 40 time windows allowed")
	}
	clean := make([]core.Interval, 0, len(raw))
	for _, w := range raw {
		if w.StartUTC <= 0 || w.EndUTC <= w.StartUTC {
			return nil, fmt.Errorf("each window must have end_utc > start_utc")
		}
		if w.EndUTC-w.StartUTC > 24*3600 {
			return nil, fmt.Errorf("each window must be at most 24 hours")
		}
		clean = append(clean, w)
	}
	sort.Slice(clean, func(i, j int) bool {
		if clean[i].StartUTC != clean[j].StartUTC {
			return clean[i].StartUTC < clean[j].StartUTC
		}
		return clean[i].EndUTC < clean[j].EndUTC
	})
	return clean, nil
}

func resolveSlotOfferTitle(tmpl, inviteeName, hostName string) string {
	t := strings.TrimSpace(tmpl)
	if t == "" {
		if hostName != "" {
			t = hostName + " <> {{invitee_name}}"
		} else {
			t = "Meeting with {{invitee_name}}"
		}
	}
	name := strings.TrimSpace(inviteeName)
	if name == "" {
		name = "Guest"
	}
	t = strings.ReplaceAll(t, "{{invitee_name}}", name)
	t = strings.ReplaceAll(t, "[Invitee_name]", name)
	t = strings.ReplaceAll(t, "[invitee_name]", name)
	return t
}

func emailDomain(email string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(email)), "@")
	if len(parts) != 2 {
		return ""
	}
	return parts[1]
}

// isInternalEvent returns true when every non-empty participant matches either the host's
// email domain or any domain/email configured in account.CalendarPrefs.InternalDomains.
func isInternalEvent(ev store.CalendarEvent, host *store.Account) bool {
	if host == nil {
		return false
	}
	allowedDomains := map[string]bool{}
	allowedEmails := map[string]bool{}
	if d := emailDomain(host.Email); d != "" {
		allowedDomains[d] = true
	}
	for _, entry := range host.CalendarPrefs.InternalDomains {
		e := strings.ToLower(strings.TrimSpace(entry))
		e = strings.TrimPrefix(e, "@")
		if e == "" {
			continue
		}
		if strings.Contains(e, "@") {
			allowedEmails[e] = true
		} else {
			allowedDomains[e] = true
		}
	}
	if len(allowedDomains) == 0 && len(allowedEmails) == 0 {
		return false
	}
	if len(ev.Attendees) == 0 {
		return true
	}
	isAllowed := func(rawEmail string) bool {
		em := strings.ToLower(strings.TrimSpace(rawEmail))
		if em == "" {
			return true
		}
		if allowedEmails[em] {
			return true
		}
		return allowedDomains[emailDomain(em)]
	}
	for _, a := range ev.Attendees {
		if !isAllowed(a.Email) {
			return false
		}
	}
	if !isAllowed(ev.OrganizerEmail) {
		return false
	}
	return true
}

// resolveCalendarTarget validates targetCalID for accountID and determines whether it is native or external.
func (s *Server) resolveCalendarTarget(ctx context.Context, account *store.Account, targetCalID string) (calID string, external bool, err error) {
	calID = strings.TrimSpace(targetCalID)
	if calID == "" {
		defCal, err := s.store.EnsureDefaultNativeCalendar(ctx, account.ID, account.Timezone)
		if err != nil {
			return "", false, err
		}
		return defCal.ID, false, nil
	}
	if cal, err := s.store.GetNativeCalendarByID(ctx, calID); err == nil && cal.AccountID == account.ID {
		return cal.ID, false, nil
	}
	if extCal, err := s.store.GetCalendarByID(ctx, calID); err == nil {
		conn, cErr := s.store.GetConnectionByID(ctx, extCal.ConnectionID)
		if cErr == nil && conn.AccountID == account.ID {
			return extCal.ID, true, nil
		}
	}
	return "", false, store.ErrNotFound
}

func (s *Server) createCalendarEventForAccount(ctx context.Context, account *store.Account, targetCalID string, ev *store.CalendarEvent, createConference string, actor store.Actor) error {
	calID, external, err := s.resolveCalendarTarget(ctx, account, targetCalID)
	if err != nil {
		// Fall back to default native calendar if a previously-selected calendar was removed.
		defCal, dErr := s.store.EnsureDefaultNativeCalendar(ctx, account.ID, account.Timezone)
		if dErr != nil {
			return dErr
		}
		calID = defCal.ID
		external = false
	}
	ev.CalendarID = calID
	if external && s.cal != nil {
		if err := s.cal.CreateExternalEventWithConference(ctx, account.ID, calID, ev, createConference); err == nil {
			return nil
		}
		// Graceful fallback to default native calendar so bookings/holds still succeed if external provider fails.
		defCal, dErr := s.store.EnsureDefaultNativeCalendar(ctx, account.ID, account.Timezone)
		if dErr != nil {
			return dErr
		}
		ev.CalendarSource = "native"
		ev.CalendarID = defCal.ID
		ev.ExternalEventID = ""
	}
	return s.store.CreateCalendarEvent(ctx, ev, actor)
}

func (s *Server) releaseSlotOfferHolds(ctx context.Context, accountID string, holdEventIDs []string, actor store.Actor) int {
	released := 0
	for _, evID := range holdEventIDs {
		evID = strings.TrimSpace(evID)
		if evID == "" {
			continue
		}
		ev, err := s.store.GetCalendarEventByID(ctx, evID)
		if err != nil || ev.AccountID != accountID {
			continue
		}
		if ev.CalendarSource != "native" && s.cal != nil {
			_ = s.cal.DeleteExternalEvent(ctx, accountID, ev)
		}
		if err := s.store.DeleteCalendarEvent(ctx, ev.ID, accountID, actor); err == nil {
			released++
		}
	}
	return released
}

func (s *Server) computeSlotOfferAvailability(ctx context.Context, acc *store.Account, offer *store.SlotOffer, now time.Time) []core.Interval {
	if len(offer.Windows) == 0 {
		return []core.Interval{}
	}
	durSec := int64(offer.DurationMin) * 60
	if durSec <= 0 {
		durSec = 1800
	}
	stepSec := int64(15 * 60)
	if durSec < stepSec {
		stepSec = durSec
	}

	minStart := offer.Windows[0].StartUTC
	maxEnd := offer.Windows[0].EndUTC
	for _, w := range offer.Windows {
		if w.StartUTC < minStart {
			minStart = w.StartUTC
		}
		if w.EndUTC > maxEnd {
			maxEnd = w.EndUTC
		}
	}

	var busy []core.Interval
	if !offer.IgnoreAllConflicts {
		ownHolds := map[string]bool{}
		for _, id := range offer.HoldEventIDs {
			ownHolds[id] = true
		}

		// Determine which calendars block conflicts.
		allowedCals := map[string]bool{}
		if len(offer.CheckConflictCalendarIDs) > 0 {
			for _, id := range offer.CheckConflictCalendarIDs {
				allowedCals[id] = true
			}
		} else {
			if nCals, err := s.store.ListNativeCalendars(ctx, acc.ID); err == nil {
				for _, c := range nCals {
					if c.CheckConflicts {
						allowedCals[c.ID] = true
					}
				}
			}
			if extCals, err := s.store.ListCalendarsByAccount(ctx, acc.ID); err == nil {
				for _, c := range extCals {
					if c.CheckConflicts {
						allowedCals[c.ID] = true
					}
				}
			}
		}

		if evs, err := s.store.ListCalendarEventsInRange(ctx, acc.ID, "", minStart-3600, maxEnd+3600); err == nil {
			for _, ev := range evs {
				if ownHolds[ev.ID] {
					continue
				}
				if len(allowedCals) > 0 && !allowedCals[ev.CalendarID] {
					continue
				}
				if ev.Status == "cancelled" || ev.RSVPStatus == "declined" {
					continue
				}
				if ev.Busy == "free" {
					continue
				}
				if offer.IgnoreFlexibleMeetings && (ev.Status == "tentative" || ev.RSVPStatus == "tentative") {
					continue
				}
				if offer.IgnoreInternalConflicts && isInternalEvent(ev, acc) {
					continue
				}
				insts, expErr := calrrule.Expand(ev.StartUTC, ev.EndUTC, ev.Timezone, ev.RRule, ev.ExDates, minStart-3600, maxEnd+3600)
				if expErr != nil {
					continue
				}
				for _, inst := range insts {
					busy = append(busy, core.Interval{StartUTC: inst.StartUTC, EndUTC: inst.EndUTC})
				}
			}
		}

		if bookings, err := s.store.ListBookings(ctx, store.OwnerAccount, acc.ID, ""); err == nil {
			for _, b := range bookings {
				if b.Status == store.BookingConfirmed || (b.Status == store.BookingPendingApproval && b.HoldExpiresAt > now.Unix()) {
					busy = append(busy, core.Interval{StartUTC: b.StartUTC, EndUTC: b.EndUTC})
				}
			}
		}
	}

	nowSec := now.Unix()
	seen := map[int64]bool{}
	slots := []core.Interval{}
	for _, w := range offer.Windows {
		for t := w.StartUTC; t+durSec <= w.EndUTC; t += stepSec {
			if t < nowSec || seen[t] {
				continue
			}
			endT := t + durSec
			conflict := false
			for _, b := range busy {
				if t < b.EndUTC && endT > b.StartUTC {
					conflict = true
					break
				}
			}
			if !conflict {
				seen[t] = true
				slots = append(slots, core.Interval{StartUTC: t, EndUTC: endT})
			}
		}
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].StartUTC < slots[j].StartUTC })
	return slots
}

func (s *Server) handleCreateSlotOffer(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		EventTypeID              string                `json:"event_type_id"`
		Title                    string                `json:"title"`
		Description              string                `json:"description"`
		DurationMin              int                   `json:"duration_min"`
		Timezone                 string                `json:"timezone"`
		Windows                  []core.Interval       `json:"windows"`
		Conferencing             string                `json:"conferencing"`
		Location                 string                `json:"location"`
		CalendarID               string                `json:"calendar_id"`
		Attendees                []store.EventAttendee `json:"attendees"`
		InviteeName              string                `json:"invitee_name"`
		InviteeEmail             string                `json:"invitee_email"`
		Questions                []store.Question      `json:"questions"`
		LinkStyle                string                `json:"link_style"`
		DateFormat               string                `json:"date_format"`
		IgnoreAllConflicts       bool                  `json:"ignore_all_conflicts"`
		IgnoreInternalConflicts  bool                  `json:"ignore_internal_conflicts"`
		IgnoreFlexibleMeetings   *bool                 `json:"ignore_flexible_meetings"`
		CheckConflictCalendarIDs []string              `json:"check_conflict_calendar_ids"`
		CreateHolds              bool                  `json:"create_holds"`
		HoldTitle                string                `json:"hold_title"`
		HoldColor                string                `json:"hold_color"`
		HoldBusy                 string                `json:"hold_busy"`
		HoldAttendees            []store.EventAttendee `json:"hold_attendees"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	windows, err := normalizeWindows(in.Windows)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	nowUnix := s.nowFunc().Unix()
	for _, win := range windows {
		if win.EndUTC <= nowUnix || win.StartUTC < nowUnix-60 {
			writeErr(w, http.StatusBadRequest, "cannot offer times in the past")
			return
		}
	}
	dur := in.DurationMin
	if dur == 0 {
		dur = 30
	}
	if dur < 5 || dur > 480 {
		writeErr(w, http.StatusBadRequest, "duration_min must be between 5 and 480")
		return
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = p.Account.Timezone
	}
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid timezone")
		return
	}

	atts, err := validateEventAttendees(in.Attendees)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	holdAtts, err := validateEventAttendees(in.HoldAttendees)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if strings.TrimSpace(in.InviteeEmail) != "" {
		addr, err := mail.ParseAddress(strings.TrimSpace(in.InviteeEmail))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid invitee_email")
			return
		}
		in.InviteeEmail = strings.ToLower(strings.TrimSpace(addr.Address))
	}

	linkStyle := strings.ToLower(strings.TrimSpace(in.LinkStyle))
	switch linkStyle {
	case "", "plaintext_url", "plaintext_only", "hyperlinked":
		if linkStyle == "" {
			linkStyle = "plaintext_url"
		}
	default:
		writeErr(w, http.StatusBadRequest, "link_style must be plaintext_url, plaintext_only, or hyperlinked")
		return
	}

	dateFormat := strings.ToLower(strings.TrimSpace(in.DateFormat))
	switch dateFormat {
	case "", "default", "short", "24h":
		if dateFormat == "" {
			dateFormat = "default"
		}
	default:
		writeErr(w, http.StatusBadRequest, "date_format must be default, short, or 24h")
		return
	}

	holdBusy := strings.ToLower(strings.TrimSpace(in.HoldBusy))
	if holdBusy == "" {
		holdBusy = "free"
	}
	if holdBusy != "free" && holdBusy != "busy" {
		writeErr(w, http.StatusBadRequest, "hold_busy must be free or busy")
		return
	}

	conferencing := strings.ToLower(strings.TrimSpace(in.Conferencing))
	switch conferencing {
	case "", "none", "google_meet", "teams", "custom":
		if conferencing == "none" {
			conferencing = ""
		}
	default:
		writeErr(w, http.StatusBadRequest, "conferencing must be none, google_meet, teams, or custom")
		return
	}

	if strings.TrimSpace(in.CalendarID) != "" {
		if _, _, err := s.resolveCalendarTarget(r.Context(), p.Account, in.CalendarID); err != nil {
			writeErr(w, http.StatusNotFound, "calendar not found")
			return
		}
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		hostName := strings.TrimSpace(p.Account.Name)
		if hostName == "" {
			hostName = p.Account.Slug
		}
		title = hostName + " <> {{invitee_name}}"
	}

	questions := in.Questions
	if len(questions) == 0 && strings.TrimSpace(in.EventTypeID) != "" {
		if et, err := s.store.GetEventTypeByID(r.Context(), in.EventTypeID); err == nil && s.checkEventTypeOwnership(r.Context(), p, et) {
			questions = et.Questions
		}
	}

	ignFlex := true
	if in.IgnoreFlexibleMeetings != nil {
		ignFlex = *in.IgnoreFlexibleMeetings
	}

	var maxEnd int64
	for _, win := range windows {
		if win.EndUTC > maxEnd {
			maxEnd = win.EndUTC
		}
	}
	expiresAt := maxEnd + 24*3600

	offer := &store.SlotOffer{
		AccountID:                p.Account.ID,
		EventTypeID:              strings.TrimSpace(in.EventTypeID),
		Title:                    title,
		Description:              strings.TrimSpace(in.Description),
		DurationMin:              dur,
		Timezone:                 tz,
		Windows:                  windows,
		Conferencing:             conferencing,
		Location:                 strings.TrimSpace(in.Location),
		CalendarID:               strings.TrimSpace(in.CalendarID),
		Attendees:                atts,
		InviteeName:              strings.TrimSpace(in.InviteeName),
		InviteeEmail:             strings.TrimSpace(in.InviteeEmail),
		Questions:                questions,
		LinkStyle:                linkStyle,
		DateFormat:               dateFormat,
		IgnoreAllConflicts:       in.IgnoreAllConflicts,
		IgnoreInternalConflicts:  in.IgnoreInternalConflicts,
		IgnoreFlexibleMeetings:   ignFlex,
		CheckConflictCalendarIDs: in.CheckConflictCalendarIDs,
		CreateHolds:              in.CreateHolds,
		HoldTitle:                strings.TrimSpace(in.HoldTitle),
		HoldColor:                strings.TrimSpace(in.HoldColor),
		HoldBusy:                 holdBusy,
		HoldAttendees:            holdAtts,
		Status:                   store.SlotOfferOpen,
		ExpiresAt:                expiresAt,
	}

	if err := s.store.CreateSlotOffer(r.Context(), offer, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	bookingURL := s.slotOfferURL(p.Account.Slug, offer.Token)

	if offer.CreateHolds {
		holdTitle := offer.HoldTitle
		if holdTitle == "" {
			holdTitle = "Hold"
		}
		holdColor := offer.HoldColor
		if holdColor == "" {
			holdColor = "#0ea5e9"
		}
		holdIDs := make([]string, 0, len(offer.Windows))
		for _, win := range offer.Windows {
			ev := &store.CalendarEvent{
				AccountID:      p.Account.ID,
				CalendarSource: "native",
				CalendarID:     offer.CalendarID,
				Title:          holdTitle,
				Description:    fmt.Sprintf("Temporary hold for VisiCal Openings (%s)\n%s", resolveSlotOfferTitle(offer.Title, offer.InviteeName, p.Account.Name), bookingURL),
				StartUTC:       win.StartUTC,
				EndUTC:         win.EndUTC,
				Timezone:       offer.Timezone,
				Status:         "tentative",
				Busy:           offer.HoldBusy,
				OrganizerName:  p.Account.Name,
				OrganizerEmail: p.Account.Email,
				Attendees:      offer.HoldAttendees,
				RSVPStatus:     "accepted",
				Color:          holdColor,
			}
			if err := s.createCalendarEventForAccount(r.Context(), p.Account, offer.CalendarID, ev, "", p.Actor()); err == nil {
				holdIDs = append(holdIDs, ev.ID)
			}
		}
		offer.HoldEventIDs = holdIDs
		_ = s.store.UpdateSlotOfferHoldIDs(r.Context(), offer.ID, holdIDs)
	}

	plain, md, htmlOut := formatGroupedSlotOffer(offer.Windows, loc, offer.LinkStyle, offer.DateFormat, bookingURL)

	writeJSON(w, http.StatusCreated, map[string]any{
		"slot_offer":    offer,
		"url":           bookingURL,
		"text":          plain,
		"markdown":      md,
		"html":          htmlOut,
		"holds_created": len(offer.HoldEventIDs),
	})
}

func (s *Server) handleListSlotOffers(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	offers, err := s.store.ListSlotOffers(r.Context(), p.Account.ID, status, 50)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	type offerItem struct {
		store.SlotOffer
		URL string `json:"url"`
	}
	out := make([]offerItem, 0, len(offers))
	for _, o := range offers {
		out = append(out, offerItem{
			SlotOffer: o,
			URL:       s.slotOfferURL(p.Account.Slug, o.Token),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"slot_offers": out,
	})
}

func (s *Server) handleDeleteSlotOffer(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	before, err := s.store.ReleaseSlotOffer(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor())
	if err != nil {
		writeErr(w, http.StatusNotFound, "slot offer not found")
		return
	}
	released := s.releaseSlotOfferHolds(r.Context(), p.Account.ID, before.HoldEventIDs, p.Actor())
	writeJSON(w, http.StatusOK, map[string]any{
		"released":       true,
		"holds_released": released,
	})
}

func (s *Server) handleGetPublicSlotOffer(w http.ResponseWriter, r *http.Request) {
	ownerSlug := strings.TrimSpace(r.PathValue("owner_slug"))
	token := strings.TrimSpace(r.PathValue("token"))

	acc, err := s.store.GetAccountBySlug(r.Context(), ownerSlug)
	if err != nil {
		writeErr(w, http.StatusNotFound, "scheduling link not found")
		return
	}
	offer, err := s.store.GetSlotOfferByToken(r.Context(), token)
	if err != nil || offer.AccountID != acc.ID {
		writeErr(w, http.StatusNotFound, "scheduling link not found")
		return
	}

	now := s.nowFunc()
	status := offer.Status
	if status == store.SlotOfferOpen && offer.ExpiresAt > 0 && offer.ExpiresAt <= now.Unix() {
		status = store.SlotOfferExpired
	}

	var slots []core.Interval
	if status == store.SlotOfferOpen {
		slots = s.computeSlotOfferAvailability(r.Context(), acc, offer, now)
	} else {
		slots = []core.Interval{}
	}

	displayTitle := offer.Title
	if offer.InviteeName != "" {
		displayTitle = resolveSlotOfferTitle(offer.Title, offer.InviteeName, acc.Name)
	} else {
		displayTitle = strings.ReplaceAll(displayTitle, "{{invitee_name}}", "You")
		displayTitle = strings.ReplaceAll(displayTitle, "[Invitee_name]", "You")
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"owner_slug":     acc.Slug,
		"owner_name":     acc.Name,
		"owner_timezone": acc.Timezone,
		"branding": map[string]any{
			"brand_color":     acc.BrandColor,
			"booking_theme":   acc.BookingTheme,
			"hide_branding":   acc.HideBranding,
			"logo_url":        acc.LogoURL,
			"welcome_message": acc.WelcomeMessage,
		},
		"offer": map[string]any{
			"id":               offer.ID,
			"token":            offer.Token,
			"title":            displayTitle,
			"title_template":   offer.Title,
			"description":      offer.Description,
			"duration_min":     offer.DurationMin,
			"timezone":         offer.Timezone,
			"conferencing":     offer.Conferencing,
			"location":         offer.Location,
			"invitee_name":     offer.InviteeName,
			"invitee_email":    offer.InviteeEmail,
			"questions":        offer.Questions,
			"status":           status,
			"booked_start_utc": offer.BookedStartUTC,
			"booked_end_utc":   offer.BookedEndUTC,
			"expires_at":       offer.ExpiresAt,
		},
		"slots": slots,
	})
}

func (s *Server) handleBookPublicSlotOffer(w http.ResponseWriter, r *http.Request) {
	ownerSlug := strings.TrimSpace(r.PathValue("owner_slug"))
	token := strings.TrimSpace(r.PathValue("token"))

	acc, err := s.store.GetAccountBySlug(r.Context(), ownerSlug)
	if err != nil {
		writeErr(w, http.StatusNotFound, "scheduling link not found")
		return
	}
	offer, err := s.store.GetSlotOfferByToken(r.Context(), token)
	if err != nil || offer.AccountID != acc.ID {
		writeErr(w, http.StatusNotFound, "scheduling link not found")
		return
	}

	var in struct {
		StartUTC        int64             `json:"start_utc"`
		InviteeName     string            `json:"invitee_name"`
		InviteeEmail    string            `json:"invitee_email"`
		InviteeTimezone string            `json:"invitee_timezone"`
		Guests          []string          `json:"guests"`
		Notes           string            `json:"notes"`
		Answers         map[string]string `json:"answers"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	invName := strings.TrimSpace(in.InviteeName)
	if invName == "" {
		invName = offer.InviteeName
	}
	if invName == "" {
		writeErr(w, http.StatusBadRequest, "invitee_name required")
		return
	}
	invEmailRaw := strings.TrimSpace(in.InviteeEmail)
	if invEmailRaw == "" {
		invEmailRaw = offer.InviteeEmail
	}
	addr, err := mail.ParseAddress(invEmailRaw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "valid invitee_email required")
		return
	}
	invEmail := strings.ToLower(strings.TrimSpace(addr.Address))

	invTZ := strings.TrimSpace(in.InviteeTimezone)
	if invTZ == "" {
		invTZ = offer.Timezone
	}
	if invTZ == "" {
		invTZ = "UTC"
	}
	if _, err := time.LoadLocation(invTZ); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid invitee_timezone")
		return
	}

	now := s.nowFunc()
	if offer.Status != store.SlotOfferOpen || (offer.ExpiresAt > 0 && offer.ExpiresAt <= now.Unix()) {
		writeErr(w, http.StatusGone, "this scheduling link has already been booked or expired")
		return
	}

	durSec := int64(offer.DurationMin) * 60
	if durSec <= 0 {
		durSec = 1800
	}
	endUTC := in.StartUTC + durSec

	// Verify the chosen start time is still available inside the offer's windows.
	available := s.computeSlotOfferAvailability(r.Context(), acc, offer, now)
	slotOK := false
	for _, sl := range available {
		if sl.StartUTC == in.StartUTC && sl.EndUTC == endUTC {
			slotOK = true
			break
		}
	}
	if !slotOK {
		writeErr(w, http.StatusConflict, "selected time slot is no longer available")
		return
	}

	// Atomically claim the offer so concurrent bookings cannot both succeed.
	won, err := s.store.BookSlotOfferAtomic(r.Context(), offer.ID, "", in.StartUTC, endUTC, invName, invEmail, now.Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !won {
		writeErr(w, http.StatusGone, "this scheduling link has already been booked")
		return
	}

	// Build full attendee list: invitee + host-configured attendees + invitee-added guests.
	attendees := make([]store.EventAttendee, 0, 1+len(offer.Attendees)+len(in.Guests))
	seenEmails := map[string]bool{invEmail: true}
	attendees = append(attendees, store.EventAttendee{Name: invName, Email: invEmail, RSVP: "accepted"})
	for _, a := range offer.Attendees {
		em := strings.ToLower(strings.TrimSpace(a.Email))
		if em == "" || seenEmails[em] {
			continue
		}
		seenEmails[em] = true
		attendees = append(attendees, store.EventAttendee{Name: a.Name, Email: em, RSVP: "needs_action"})
	}
	for _, g := range in.Guests {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if ga, gErr := mail.ParseAddress(g); gErr == nil {
			em := strings.ToLower(strings.TrimSpace(ga.Address))
			if !seenEmails[em] {
				seenEmails[em] = true
				attendees = append(attendees, store.EventAttendee{Name: strings.TrimSpace(ga.Name), Email: em, RSVP: "needs_action"})
			}
		}
	}

	descParts := []string{}
	if offer.Description != "" {
		descParts = append(descParts, offer.Description)
	}
	if strings.TrimSpace(in.Notes) != "" {
		descParts = append(descParts, "Notes: "+strings.TrimSpace(in.Notes))
	}
	for _, q := range offer.Questions {
		if ans := strings.TrimSpace(in.Answers[q.ID]); ans != "" {
			descParts = append(descParts, fmt.Sprintf("%s: %s", q.Label, ans))
		}
	}

	resolvedTitle := resolveSlotOfferTitle(offer.Title, invName, acc.Name)
	ev := &store.CalendarEvent{
		AccountID:      acc.ID,
		CalendarSource: "native",
		CalendarID:     offer.CalendarID,
		Title:          resolvedTitle,
		Description:    strings.Join(descParts, "\n\n"),
		Location:       offer.Location,
		StartUTC:       in.StartUTC,
		EndUTC:         endUTC,
		Timezone:       offer.Timezone,
		Status:         "confirmed",
		Busy:           "busy",
		OrganizerName:  acc.Name,
		OrganizerEmail: acc.Email,
		Attendees:      attendees,
		RSVPStatus:     "accepted",
	}
	if offer.Conferencing == "custom" && (strings.HasPrefix(offer.Location, "http://") || strings.HasPrefix(offer.Location, "https://")) {
		ev.MeetingURL = offer.Location
	}

	createConf := ""
	if offer.Conferencing == "google_meet" || offer.Conferencing == "teams" {
		createConf = offer.Conferencing
	}

	actor := store.Actor{Type: "invitee", ID: invEmail, AccountID: acc.ID}
	if err := s.createCalendarEventForAccount(r.Context(), acc, offer.CalendarID, ev, createConf, actor); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not create calendar event: "+err.Error())
		return
	}
	_ = s.store.SetSlotOfferBookedEventID(r.Context(), offer.ID, ev.ID)

	// Auto-release all temporary Hold events linked to this Slot Offer!
	holdsReleased := s.releaseSlotOfferHolds(r.Context(), acc.ID, offer.HoldEventIDs, actor)
	if len(offer.HoldEventIDs) > 0 {
		_ = s.store.UpdateSlotOfferHoldIDs(r.Context(), offer.ID, []string{})
	}

	if s.notify != nil {
		_ = s.notify.SendSlotOfferBooked(r.Context(), acc, ev, invName, invEmail, invTZ)
	}
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, acc.ID, "event.created", ev)

	writeJSON(w, http.StatusCreated, map[string]any{
		"booked":         true,
		"event":          ev,
		"title":          ev.Title,
		"start_utc":      ev.StartUTC,
		"end_utc":        ev.EndUTC,
		"location":       ev.Location,
		"meeting_url":    ev.MeetingURL,
		"invitee_name":   invName,
		"invitee_email":  invEmail,
		"holds_released": holdsReleased,
	})
}
