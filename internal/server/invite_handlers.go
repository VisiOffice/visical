package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calrrule"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
)

const mailReplyNotToldNotice = "Saved. The organizer wasn't told; answer from the email in VisiMail."

// computeInviteConflicts returns overlapping busy calendar events and active VisiCal
// bookings for parsed's time window, excluding the invite itself (by ExternalKey) and
// the parent series's original occurrence when parsed is a RECURRENCE-ID override.
func (s *Server) computeInviteConflicts(ctx context.Context, accountID string, parsed *notify.ParsedInvite) []inviteConflictItem {
	conflicts := make([]inviteConflictItem, 0)
	if parsed == nil || parsed.StartUTC <= 0 || parsed.EndUTC <= parsed.StartUTC {
		return conflicts
	}
	extKey := parsed.ExternalKey()
	events, _ := s.store.ListCalendarEventsInRange(ctx, accountID, "", parsed.StartUTC-86400, parsed.EndUTC+86400)
	for _, ev := range events {
		if ev.ExternalEventID != "" && ev.ExternalEventID == extKey {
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

	if bks, bErr := s.store.ListActiveBookingsInRange(ctx, store.OwnerAccount, accountID, parsed.StartUTC, parsed.EndUTC, s.nowFunc().Unix()); bErr == nil {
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
	return conflicts
}

func (s *Server) findExistingInviteEvent(ctx context.Context, accountID, extKey string) (*store.CalendarEvent, error) {
	if extKey == "" {
		return nil, nil
	}
	matches, err := s.store.FindCalendarEventsByExternalKey(ctx, accountID, extKey)
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, nil
	}
	for i := range matches {
		if matches[i].CalendarSource == "native" {
			return &matches[i], nil
		}
	}
	return &matches[0], nil
}

func (s *Server) excludeParentOccurrence(ctx context.Context, accountID, parentUID string, occStartUTC int64, actor store.Actor) {
	if parentUID == "" || occStartUTC <= 0 {
		return
	}
	parent, err := s.findExistingInviteEvent(ctx, accountID, parentUID)
	if err != nil || parent == nil || parent.RRule == "" {
		return
	}
	for _, ex := range parent.ExDates {
		if ex == occStartUTC {
			return
		}
	}
	parent.ExDates = append(parent.ExDates, occStartUTC)
	_ = s.store.UpdateCalendarEvent(ctx, parent, actor)
}

func buildInviteAttendees(raw []store.EventAttendee, owner *store.Account, ownerRSVP string) []store.EventAttendee {
	atts := make([]store.EventAttendee, 0, len(raw)+1)
	foundSelf := false
	for _, a := range raw {
		if owner != nil && owner.Email != "" && strings.EqualFold(a.Email, owner.Email) {
			if ownerRSVP != "" {
				a.RSVP = ownerRSVP
			}
			foundSelf = true
		}
		atts = append(atts, a)
	}
	if !foundSelf && owner != nil && owner.Email != "" && ownerRSVP != "" {
		atts = append(atts, store.EventAttendee{
			Name:  owner.Name,
			Email: owner.Email,
			RSVP:  ownerRSVP,
		})
	}
	return atts
}

func applyRSVPToEventState(ev *store.CalendarEvent, rsvp string) {
	ev.RSVPStatus = rsvp
	if ev.Status == "cancelled" {
		ev.Busy = "free"
		return
	}
	switch rsvp {
	case "declined":
		ev.Status = "confirmed"
		ev.Busy = "free"
	case "tentative":
		ev.Status = "tentative"
		ev.Busy = "busy"
	default:
		ev.Status = "confirmed"
		ev.Busy = "busy"
	}
}

// handleSaveICSInvite handles POST /api/v1/invites (calendar:write).
// Saves a pending METHOD:REQUEST invite, applies newer updates by SEQUENCE/DTSTAMP,
// and applies METHOD:CANCEL for a series or single RECURRENCE-ID occurrence.
func (s *Server) handleSaveICSInvite(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		ICS        string `json:"ics"`
		CalendarID string `json:"calendar_id"`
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

	// Resolve target native calendar (defaults to account's default native calendar).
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

	extKey := parsed.ExternalKey()
	existing, err := s.findExistingInviteEvent(r.Context(), p.Account.ID, extKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	conflicts := s.computeInviteConflicts(r.Context(), p.Account.ID, parsed)
	respond := func(eventID, action, currentRSVP string) {
		writeJSON(w, http.StatusOK, map[string]any{
			"event_id":     eventID,
			"action":       action,
			"current_rsvp": currentRSVP,
			"conflicts":    conflicts,
		})
	}

	switch strings.ToUpper(strings.TrimSpace(parsed.Method)) {
	case "", "REQUEST":
		if existing == nil {
			if parsed.RecurrenceID != "" && parsed.RecurrenceStartUTC > 0 {
				s.excludeParentOccurrence(r.Context(), p.Account.ID, parsed.UID, parsed.RecurrenceStartUTC, p.Actor())
			}
			rrule := parsed.RRule
			if parsed.RecurrenceID != "" {
				rrule = ""
			}
			ev := &store.CalendarEvent{
				AccountID:       p.Account.ID,
				CalendarSource:  "native",
				CalendarID:      calID,
				ExternalEventID: extKey,
				RecurrenceID:    parsed.RecurrenceID,
				Title:           parsed.Title,
				Description:     parsed.Description,
				Location:        parsed.Location,
				MeetingURL:      parsed.MeetingURL,
				StartUTC:        parsed.StartUTC,
				EndUTC:          parsed.EndUTC,
				AllDay:          parsed.AllDay,
				Timezone:        parsed.Timezone,
				RRule:           rrule,
				Status:          "confirmed",
				Busy:            "busy",
				OrganizerName:   parsed.OrganizerName,
				OrganizerEmail:  parsed.OrganizerEmail,
				Attendees:       buildInviteAttendees(parsed.Attendees, p.Account, "needs_action"),
				RSVPStatus:      "needs_action",
				Sequence:        parsed.Sequence,
				DTStampUTC:      parsed.DTStampUTC,
			}
			if err := s.store.CreateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.created", ev)
			respond(ev.ID, "created", ev.RSVPStatus)
			return
		}

		// Existing event: apply only when SEQUENCE is higher, or SEQUENCE is equal and DTSTAMP is later.
		if parsed.Sequence < existing.Sequence {
			respond(existing.ID, "ignored", existing.RSVPStatus)
			return
		}
		if parsed.Sequence == existing.Sequence {
			if parsed.DTStampUTC < existing.DTStampUTC {
				respond(existing.ID, "ignored", existing.RSVPStatus)
				return
			}
			if parsed.DTStampUTC == existing.DTStampUTC {
				respond(existing.ID, "unchanged", existing.RSVPStatus)
				return
			}
		}

		timeChanged := existing.StartUTC != parsed.StartUTC ||
			existing.EndUTC != parsed.EndUTC ||
			existing.AllDay != parsed.AllDay

		existing.Title = parsed.Title
		existing.Description = parsed.Description
		existing.Location = parsed.Location
		existing.MeetingURL = parsed.MeetingURL
		existing.StartUTC = parsed.StartUTC
		existing.EndUTC = parsed.EndUTC
		existing.AllDay = parsed.AllDay
		if parsed.Timezone != "" {
			existing.Timezone = parsed.Timezone
		}
		if parsed.RecurrenceID != "" {
			existing.RRule = ""
		} else {
			existing.RRule = parsed.RRule
		}
		if parsed.OrganizerName != "" {
			existing.OrganizerName = parsed.OrganizerName
		}
		if parsed.OrganizerEmail != "" {
			existing.OrganizerEmail = parsed.OrganizerEmail
		}
		existing.Sequence = parsed.Sequence
		existing.DTStampUTC = parsed.DTStampUTC

		nextRSVP := existing.RSVPStatus
		if timeChanged || nextRSVP == "" {
			nextRSVP = "needs_action"
		}
		// A newer REQUEST un-cancels a previously cancelled event.
		if existing.Status == "cancelled" {
			existing.Status = "confirmed"
		}
		applyRSVPToEventState(existing, nextRSVP)
		existing.Attendees = buildInviteAttendees(parsed.Attendees, p.Account, nextRSVP)

		if err := s.store.UpdateCalendarEvent(r.Context(), existing, p.Actor()); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", existing)
		respond(existing.ID, "updated", existing.RSVPStatus)
		return

	case "CANCEL":
		if parsed.RecurrenceID != "" {
			// Single-occurrence cancellation: cancel existing override or create a cancelled override + exclude from parent series.
			if existing != nil {
				if parsed.Sequence < existing.Sequence {
					respond(existing.ID, "ignored", existing.RSVPStatus)
					return
				}
				if parsed.Sequence == existing.Sequence && existing.DTStampUTC > 0 && parsed.DTStampUTC > 0 && parsed.DTStampUTC < existing.DTStampUTC {
					respond(existing.ID, "ignored", existing.RSVPStatus)
					return
				}
				if existing.Status == "cancelled" {
					respond(existing.ID, "unchanged", existing.RSVPStatus)
					return
				}
				existing.Status = "cancelled"
				existing.Busy = "free"
				if parsed.Sequence > existing.Sequence {
					existing.Sequence = parsed.Sequence
				}
				if parsed.DTStampUTC > existing.DTStampUTC {
					existing.DTStampUTC = parsed.DTStampUTC
				}
				if err := s.store.UpdateCalendarEvent(r.Context(), existing, p.Actor()); err != nil {
					writeErr(w, http.StatusInternalServerError, err.Error())
					return
				}
				s.excludeParentOccurrence(r.Context(), p.Account.ID, parsed.UID, parsed.RecurrenceStartUTC, p.Actor())
				s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", existing)
				respond(existing.ID, "cancelled", existing.RSVPStatus)
				return
			}

			parent, err := s.findExistingInviteEvent(r.Context(), p.Account.ID, parsed.UID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if parent == nil {
				respond("", "ignored", "needs_action")
				return
			}
			if parsed.Sequence < parent.Sequence {
				respond(parent.ID, "ignored", parent.RSVPStatus)
				return
			}
			s.excludeParentOccurrence(r.Context(), p.Account.ID, parsed.UID, parsed.RecurrenceStartUTC, p.Actor())

			occStart := parsed.StartUTC
			if occStart <= 0 {
				occStart = parsed.RecurrenceStartUTC
			}
			occEnd := parsed.EndUTC
			if occEnd <= occStart {
				dur := parent.EndUTC - parent.StartUTC
				if dur <= 0 {
					dur = 1800
				}
				occEnd = occStart + dur
			}
			title := parsed.Title
			if title == "" || title == "Calendar invite" {
				title = parent.Title
			}
			tz := parsed.Timezone
			if tz == "" || tz == "UTC" && parent.Timezone != "" {
				tz = parent.Timezone
			}
			targetCal := parent.CalendarID
			if targetCal == "" {
				targetCal = calID
			}
			ev := &store.CalendarEvent{
				AccountID:       p.Account.ID,
				CalendarSource:  "native",
				CalendarID:      targetCal,
				ExternalEventID: extKey,
				RecurrenceID:    parsed.RecurrenceID,
				Title:           title,
				Description:     firstNonEmpty(parsed.Description, parent.Description),
				Location:        firstNonEmpty(parsed.Location, parent.Location),
				MeetingURL:      firstNonEmpty(parsed.MeetingURL, parent.MeetingURL),
				StartUTC:        occStart,
				EndUTC:          occEnd,
				AllDay:          parsed.AllDay || parsed.RecurrenceAllDay,
				Timezone:        tz,
				RRule:           "",
				Status:          "cancelled",
				Busy:            "free",
				OrganizerName:   firstNonEmpty(parsed.OrganizerName, parent.OrganizerName),
				OrganizerEmail:  firstNonEmpty(parsed.OrganizerEmail, parent.OrganizerEmail),
				Attendees:       parent.Attendees,
				RSVPStatus:      parent.RSVPStatus,
				Sequence:        parsed.Sequence,
				DTStampUTC:      parsed.DTStampUTC,
			}
			if err := s.store.CreateCalendarEvent(r.Context(), ev, p.Actor()); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", ev)
			respond(ev.ID, "cancelled", ev.RSVPStatus)
			return
		}

		// Series (or single non-recurring) cancellation.
		if existing == nil {
			respond("", "ignored", "needs_action")
			return
		}
		if parsed.Sequence < existing.Sequence {
			respond(existing.ID, "ignored", existing.RSVPStatus)
			return
		}
		if parsed.Sequence == existing.Sequence && existing.DTStampUTC > 0 && parsed.DTStampUTC > 0 && parsed.DTStampUTC < existing.DTStampUTC {
			respond(existing.ID, "ignored", existing.RSVPStatus)
			return
		}
		if existing.Status == "cancelled" {
			respond(existing.ID, "unchanged", existing.RSVPStatus)
			return
		}
		existing.Status = "cancelled"
		existing.Busy = "free"
		if parsed.Sequence > existing.Sequence {
			existing.Sequence = parsed.Sequence
		}
		if parsed.DTStampUTC > existing.DTStampUTC {
			existing.DTStampUTC = parsed.DTStampUTC
		}
		if err := s.store.UpdateCalendarEvent(r.Context(), existing, p.Actor()); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, p.Account.ID, "event.updated", existing)
		respond(existing.ID, "cancelled", existing.RSVPStatus)
		return

	default:
		if existing != nil {
			respond(existing.ID, "ignored", existing.RSVPStatus)
		} else {
			respond("", "ignored", "needs_action")
		}
	}
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// isEmailInviteEvent reports whether ev originated from an incoming email invite
// (a native event keyed by an external ICS UID with an external organizer).
func isEmailInviteEvent(ev *store.CalendarEvent, acc *store.Account) bool {
	if ev == nil || ev.CalendarSource != "native" || ev.ExternalEventID == "" {
		return false
	}
	if strings.TrimSpace(ev.OrganizerEmail) == "" {
		return false
	}
	if acc != nil && acc.Email != "" && strings.EqualFold(ev.OrganizerEmail, acc.Email) {
		return false
	}
	return true
}

// sendMailInviteReply asks VisiMail to send the iTIP REPLY email to the organizer
// when a user answers an email invite directly inside VisiCal.
func (s *Server) sendMailInviteReply(ctx context.Context, acc *store.Account, uid, recurrenceID, status string) bool {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.MailURL), "/")
	secret := strings.TrimSpace(s.cfg.MailSecret)
	// Mail trusts the person named in X-Visi-Issuer/Subject only with the
	// shared secret, so never call without it.
	if base == "" || secret == "" || uid == "" {
		return false
	}
	payload, err := json.Marshal(map[string]string{
		"uid":           uid,
		"recurrence_id": recurrenceID,
		"status":        status,
	})
	if err != nil {
		return false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/api/calendar/invite-reply", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	if acc != nil {
		if acc.Issuer != "" {
			req.Header.Set("X-Visi-Issuer", acc.Issuer)
		}
		if acc.Subject != "" {
			req.Header.Set("X-Visi-Subject", acc.Subject)
		}
		if acc.Email != "" {
			req.Header.Set("X-Visi-Email", acc.Email)
		}
	}

	hc := s.cfg.MailHTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
