package notify

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/store"
)

type ServiceConfig struct {
	PublicURL         string
	From              string
	ReminderOffsetMin int // legacy fallback when an event type has nil offsets (default: 60)
	Now               func() time.Time
}

type Service struct {
	store  store.Store
	sender Sender
	cfg    ServiceConfig
}

func NewService(st store.Store, sender Sender, cfg ServiceConfig) *Service {
	if sender == nil {
		sender = LogSender{}
	}
	if cfg.ReminderOffsetMin <= 0 {
		cfg.ReminderOffsetMin = 60
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	return &Service{
		store:  st,
		sender: sender,
		cfg:    cfg,
	}
}

func (s *Service) SenderName() string {
	return s.sender.Name()
}

// SendCustomEmail delivers a workflow-generated email using the configured sender (SES, Resend, or Log).
func (s *Service) SendCustomEmail(ctx context.Context, to, replyTo, subject, bodyText string) error {
	to = strings.TrimSpace(to)
	if to == "" {
		return fmt.Errorf("recipient email is empty")
	}
	subj := strings.TrimSpace(subject)
	if subj == "" {
		subj = "VisiCal notification"
	}
	escapedHTML := strings.ReplaceAll(html.EscapeString(bodyText), "\n", "<br/>")
	return s.sender.Send(ctx, Message{
		From:    s.cfg.From,
		To:      to,
		ReplyTo: strings.TrimSpace(replyTo),
		Subject: subj,
		Text:    bodyText,
		HTML:    "<div style=\"font-family:system-ui,-apple-system,sans-serif;line-height:1.5\">" + escapedHTML + "</div>",
	})
}

// SendSlotOfferBooked emails the invitee, extra attendees, and host a calendar invite (.ics)
// when an ad-hoc Slot Offer is booked.
func (s *Service) SendSlotOfferBooked(ctx context.Context, host *store.Account, ev *store.CalendarEvent, inviteeName, inviteeEmail, inviteeTZ string) error {
	if host == nil || ev == nil || strings.TrimSpace(inviteeEmail) == "" {
		return nil
	}
	hostName := strings.TrimSpace(host.Name)
	if hostName == "" {
		hostName = host.Email
	}
	hostEmail := strings.TrimSpace(host.Email)
	if inviteeTZ == "" {
		inviteeTZ = host.Timezone
	}
	if inviteeTZ == "" {
		inviteeTZ = "UTC"
	}

	loc := strings.TrimSpace(ev.MeetingURL)
	if loc == "" {
		loc = strings.TrimSpace(ev.Location)
	}
	var extras []ICSAttendee
	for _, a := range ev.Attendees {
		if strings.EqualFold(a.Email, inviteeEmail) || strings.EqualFold(a.Email, hostEmail) {
			continue
		}
		extras = append(extras, ICSAttendee{Name: a.Name, Email: a.Email})
	}

	ics := BuildICS(ICSInput{
		UID:            ev.ID + "@visical",
		Sequence:       0,
		Method:         "REQUEST",
		Summary:        ev.Title,
		Description:    ev.Description,
		Location:       loc,
		StartUTC:       time.Unix(ev.StartUTC, 0).UTC(),
		EndUTC:         time.Unix(ev.EndUTC, 0).UTC(),
		OrganizerName:  hostName,
		OrganizerEmail: hostEmail,
		AttendeeName:   inviteeName,
		AttendeeEmail:  inviteeEmail,
		ExtraAttendees: extras,
		NowUTC:         s.cfg.Now(),
	})
	att := Attachment{
		Filename:    "invite.ics",
		ContentType: "text/calendar; charset=utf-8; method=REQUEST",
		Content:     []byte(ics),
	}

	invWhen := formatRangeInTZ(ev.StartUTC, ev.EndUTC, inviteeTZ)
	locLine := ""
	locHTML := ""
	if loc != "" {
		locLine = "\nLocation: " + loc
		if strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://") {
			locHTML = fmt.Sprintf("<br/><strong>Location:</strong> <a href=\"%s\">%s</a>", html.EscapeString(loc), html.EscapeString(loc))
		} else {
			locHTML = fmt.Sprintf("<br/><strong>Location:</strong> %s", html.EscapeString(loc))
		}
	}

	_ = s.sender.Send(ctx, Message{
		From:        s.cfg.From,
		To:          inviteeEmail,
		ReplyTo:     hostEmail,
		Subject:     fmt.Sprintf("Confirmed: %s", ev.Title),
		Text:        fmt.Sprintf("Hi %s,\n\nConfirmed: %s\nWhen: %s%s\n", inviteeName, ev.Title, invWhen, locLine),
		HTML:        fmt.Sprintf("<p>Hi %s,</p><p>Confirmed: <strong>%s</strong></p><p><strong>When:</strong> %s%s</p>", html.EscapeString(inviteeName), html.EscapeString(ev.Title), html.EscapeString(invWhen), locHTML),
		Attachments: []Attachment{att},
	})
	for _, ex := range extras {
		gName := ex.Name
		if gName == "" {
			gName = ex.Email
		}
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          ex.Email,
			ReplyTo:     hostEmail,
			Subject:     fmt.Sprintf("Invitation: %s", ev.Title),
			Text:        fmt.Sprintf("Hi %s,\n\nYou're invited to: %s\nWhen: %s%s\n", gName, ev.Title, invWhen, locLine),
			HTML:        fmt.Sprintf("<p>Hi %s,</p><p>You're invited to: <strong>%s</strong></p><p><strong>When:</strong> %s%s</p>", html.EscapeString(gName), html.EscapeString(ev.Title), html.EscapeString(invWhen), locHTML),
			Attachments: []Attachment{att},
		})
	}
	if hostEmail != "" {
		hostWhen := formatRangeInTZ(ev.StartUTC, ev.EndUTC, host.Timezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          hostEmail,
			ReplyTo:     inviteeEmail,
			Subject:     fmt.Sprintf("Slot booked: %s", ev.Title),
			Text:        fmt.Sprintf("Hi %s,\n\n%s (%s) booked %s.\nWhen: %s%s\n", hostName, inviteeName, inviteeEmail, ev.Title, hostWhen, locLine),
			HTML:        fmt.Sprintf("<p>Hi %s,</p><p><strong>%s</strong> (%s) booked <strong>%s</strong>.</p><p><strong>When:</strong> %s%s</p>", html.EscapeString(hostName), html.EscapeString(inviteeName), html.EscapeString(inviteeEmail), html.EscapeString(ev.Title), html.EscapeString(hostWhen), locHTML),
			Attachments: []Attachment{att},
		})
	}
	return nil
}

func formatRangeInTZ(startUTC, endUTC int64, tz string) string {
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		loc = time.UTC
		tz = "UTC"
	}
	st := time.Unix(startUTC, 0).In(loc)
	en := time.Unix(endUTC, 0).In(loc)
	return fmt.Sprintf("%s · %s – %s (%s)", st.Format("Mon, Jan 2, 2006"), st.Format("3:04 PM"), en.Format("3:04 PM"), tz)
}

func formatOffsetHuman(min int32) string {
	if min >= 1440 && min%1440 == 0 {
		d := min / 1440
		if d == 1 {
			return "in 24 hours"
		}
		return fmt.Sprintf("in %d days", d)
	}
	if min >= 60 && min%60 == 0 {
		h := min / 60
		if h == 1 {
			return "in 1 hour"
		}
		return fmt.Sprintf("in %d hours", h)
	}
	return fmt.Sprintf("in %d minutes", min)
}

func effectiveLocation(et *store.EventType, b *store.Booking) string {
	if strings.TrimSpace(b.MeetingURL) != "" {
		return strings.TrimSpace(b.MeetingURL)
	}
	return strings.TrimSpace(et.LocationValue)
}

func formatLocationHTML(et *store.EventType, b *store.Booking) string {
	if u := strings.TrimSpace(b.MeetingURL); u != "" {
		label := strings.TrimSpace(et.LocationValue)
		if label == "" || label == u {
			label = "Join video meeting"
		}
		return fmt.Sprintf(`<a href="%s">%s</a> (%s)`, html.EscapeString(u), html.EscapeString(label), html.EscapeString(u))
	}
	return html.EscapeString(et.LocationValue)
}

func (s *Service) resolveHostInfo(ctx context.Context, b *store.Booking) (name, email string) {
	if b.OwnerType == store.OwnerAccount {
		if acc, err := s.store.GetAccountByID(ctx, b.OwnerID); err == nil {
			return acc.Name, acc.Email
		}
	}
	if b.OwnerType == store.OwnerResource {
		if res, err := s.store.GetResourceByID(ctx, b.OwnerID); err == nil {
			name = res.Name
			if res.OwnerType == store.OwnerAccount {
				if acc, err := s.store.GetAccountByID(ctx, res.OwnerID); err == nil {
					email = acc.Email
				}
			}
		}
	}
	return name, email
}

func (s *Service) cancelLink(b *store.Booking) string {
	return fmt.Sprintf("%s/bookings/cancel/%s", s.cfg.PublicURL, b.CancelToken)
}

func (s *Service) rescheduleLink(b *store.Booking) string {
	return fmt.Sprintf("%s/bookings/reschedule/%s", s.cfg.PublicURL, b.RescheduleToken)
}

func (s *Service) bookingICS(method string, seq int, hostName, hostEmail string, et *store.EventType, b *store.Booking) Attachment {
	var attName, attEmail string
	var extras []ICSAttendee
	if len(b.Attendees) > 0 {
		attName = b.Attendees[0].Name
		attEmail = b.Attendees[0].Email
		for _, g := range b.Attendees[1:] {
			extras = append(extras, ICSAttendee{Name: g.Name, Email: g.Email})
		}
	}
	loc := effectiveLocation(et, b)
	descParts := []string{}
	if strings.TrimSpace(b.MeetingURL) != "" {
		descParts = append(descParts, "Join meeting: "+strings.TrimSpace(b.MeetingURL))
	}
	if b.Notes != "" {
		descParts = append(descParts, "Notes: "+b.Notes)
	}
	if et.Description != "" {
		descParts = append(descParts, et.Description)
	}
	descParts = append(descParts, fmt.Sprintf("Reschedule: %s\nCancel: %s", s.rescheduleLink(b), s.cancelLink(b)))

	ics := BuildICS(ICSInput{
		UID:            b.ID + "@visical",
		Sequence:       seq,
		Method:         method,
		Summary:        fmt.Sprintf("%s — %s & %s", et.Name, hostName, attName),
		Description:    strings.TrimSpace(strings.Join(descParts, "\n\n")),
		Location:       loc,
		StartUTC:       time.Unix(b.StartUTC, 0).UTC(),
		EndUTC:         time.Unix(b.EndUTC, 0).UTC(),
		OrganizerName:  hostName,
		OrganizerEmail: hostEmail,
		AttendeeName:   attName,
		AttendeeEmail:  attEmail,
		ExtraAttendees: extras,
		NowUTC:         s.cfg.Now(),
	})
	return Attachment{
		Filename:    "invite.ics",
		ContentType: fmt.Sprintf("text/calendar; charset=utf-8; method=%s", method),
		Content:     []byte(ics),
	}
}

func attendeeDisplayName(a store.Attendee) string {
	if strings.TrimSpace(a.Name) != "" {
		return strings.TrimSpace(a.Name)
	}
	return a.Email
}

func (s *Service) SendBookingCreated(ctx context.Context, et *store.EventType, b *store.Booking) error {
	hostName, hostEmail := s.resolveHostInfo(ctx, b)
	if len(b.Attendees) == 0 {
		return nil
	}
	inv := b.Attendees[0]

	if b.Status == store.BookingPendingApproval {
		// Pending approval emails (no .ics yet until host confirms).
		invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
		_ = s.sender.Send(ctx, Message{
			From:    s.cfg.From,
			To:      inv.Email,
			ReplyTo: hostEmail,
			Subject: fmt.Sprintf("Booking request received: %s with %s", et.Name, hostName),
			Text:    fmt.Sprintf("Hi %s,\n\nYour request for %s with %s on %s is awaiting host approval.\n\nCancel request: %s\n", inv.Name, et.Name, hostName, invWhen, s.cancelLink(b)),
			HTML:    fmt.Sprintf("<p>Hi %s,</p><p>Your request for <strong>%s</strong> with %s on <strong>%s</strong> is awaiting host approval.</p><p><a href=\"%s\">Cancel request</a></p>", html.EscapeString(inv.Name), html.EscapeString(et.Name), html.EscapeString(hostName), html.EscapeString(invWhen), html.EscapeString(s.cancelLink(b))),
		})
		if hostEmail != "" {
			hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
			_ = s.sender.Send(ctx, Message{
				From:    s.cfg.From,
				To:      hostEmail,
				ReplyTo: inv.Email,
				Subject: fmt.Sprintf("Approval needed: %s with %s", et.Name, inv.Name),
				Text:    fmt.Sprintf("Hi %s,\n\n%s (%s) requested %s on %s.\nApprove or decline in VisiCal.\n", hostName, inv.Name, inv.Email, et.Name, hostWhen),
			})
		}
		return nil
	}

	return s.SendBookingConfirmed(ctx, et, b)
}

func (s *Service) SendBookingConfirmed(ctx context.Context, et *store.EventType, b *store.Booking) error {
	hostName, hostEmail := s.resolveHostInfo(ctx, b)
	if len(b.Attendees) == 0 {
		return nil
	}
	inv := b.Attendees[0]
	ics := s.bookingICS("REQUEST", 0, hostName, hostEmail, et, b)
	locText := effectiveLocation(et, b)
	locHTML := formatLocationHTML(et, b)

	invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
	invText := fmt.Sprintf("Hi %s,\n\nConfirmed: %s with %s\nWhen: %s\nLocation: %s\n\nReschedule: %s\nCancel: %s\n",
		inv.Name, et.Name, hostName, invWhen, locText, s.rescheduleLink(b), s.cancelLink(b))
	invHTML := fmt.Sprintf("<p>Hi %s,</p><p>Confirmed: <strong>%s</strong> with %s</p><p><strong>When:</strong> %s<br/><strong>Location:</strong> %s</p><p><a href=\"%s\">Reschedule</a> · <a href=\"%s\">Cancel</a></p>",
		html.EscapeString(inv.Name), html.EscapeString(et.Name), html.EscapeString(hostName),
		html.EscapeString(invWhen), locHTML,
		html.EscapeString(s.rescheduleLink(b)), html.EscapeString(s.cancelLink(b)))

	if err := s.sender.Send(ctx, Message{
		From:        s.cfg.From,
		To:          inv.Email,
		ReplyTo:     hostEmail,
		Subject:     fmt.Sprintf("Confirmed: %s with %s", et.Name, hostName),
		Text:        invText,
		HTML:        invHTML,
		Attachments: []Attachment{ics},
	}); err != nil {
		return err
	}

	// Send confirmation + calendar invite to any additional guests.
	for _, guest := range b.Attendees[1:] {
		gWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, guest.Timezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          guest.Email,
			ReplyTo:     hostEmail,
			Subject:     fmt.Sprintf("Invited: %s with %s", et.Name, hostName),
			Text:        fmt.Sprintf("Hi %s,\n\n%s added you to %s with %s.\nWhen: %s\nLocation: %s\n", attendeeDisplayName(guest), inv.Name, et.Name, hostName, gWhen, locText),
			HTML:        fmt.Sprintf("<p>Hi %s,</p><p>%s added you to <strong>%s</strong> with %s.</p><p><strong>When:</strong> %s<br/><strong>Location:</strong> %s</p>", html.EscapeString(attendeeDisplayName(guest)), html.EscapeString(inv.Name), html.EscapeString(et.Name), html.EscapeString(hostName), html.EscapeString(gWhen), locHTML),
			Attachments: []Attachment{ics},
		})
	}

	if hostEmail != "" {
		hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
		guestLine := ""
		if len(b.Attendees) > 1 {
			emails := make([]string, 0, len(b.Attendees)-1)
			for _, g := range b.Attendees[1:] {
				emails = append(emails, g.Email)
			}
			guestLine = "Guests: " + strings.Join(emails, ", ") + "\n"
		}
		hostText := fmt.Sprintf("New booking: %s with %s (%s)\n%sWhen: %s\nLocation: %s\nNotes: %s\n",
			et.Name, inv.Name, inv.Email, guestLine, hostWhen, locText, b.Notes)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          hostEmail,
			ReplyTo:     inv.Email,
			Subject:     fmt.Sprintf("New booking: %s — %s", et.Name, inv.Name),
			Text:        hostText,
			Attachments: []Attachment{ics},
		})
	}
	return nil
}

func (s *Service) SendBookingRescheduled(ctx context.Context, et *store.EventType, b *store.Booking) error {
	hostName, hostEmail := s.resolveHostInfo(ctx, b)
	if len(b.Attendees) == 0 {
		return nil
	}
	inv := b.Attendees[0]
	ics := s.bookingICS("REQUEST", 1, hostName, hostEmail, et, b)
	locText := effectiveLocation(et, b)

	invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
	if err := s.sender.Send(ctx, Message{
		From:        s.cfg.From,
		To:          inv.Email,
		ReplyTo:     hostEmail,
		Subject:     fmt.Sprintf("Rescheduled: %s with %s", et.Name, hostName),
		Text:        fmt.Sprintf("Hi %s,\n\nYour meeting (%s with %s) has been moved to:\n%s\nLocation: %s\n\nReschedule: %s\nCancel: %s\n", inv.Name, et.Name, hostName, invWhen, locText, s.rescheduleLink(b), s.cancelLink(b)),
		Attachments: []Attachment{ics},
	}); err != nil {
		return err
	}

	for _, guest := range b.Attendees[1:] {
		gWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, guest.Timezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          guest.Email,
			ReplyTo:     hostEmail,
			Subject:     fmt.Sprintf("Rescheduled: %s with %s", et.Name, hostName),
			Text:        fmt.Sprintf("Hi %s,\n\nThe meeting (%s with %s) has been moved to:\n%s\nLocation: %s\n", attendeeDisplayName(guest), et.Name, hostName, gWhen, locText),
			Attachments: []Attachment{ics},
		})
	}

	if hostEmail != "" {
		hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          hostEmail,
			ReplyTo:     inv.Email,
			Subject:     fmt.Sprintf("Rescheduled: %s — %s", et.Name, inv.Name),
			Text:        fmt.Sprintf("Meeting moved: %s with %s (%s)\nNew time: %s\nLocation: %s\n", et.Name, inv.Name, inv.Email, hostWhen, locText),
			Attachments: []Attachment{ics},
		})
	}
	return nil
}

func (s *Service) SendBookingCancelled(ctx context.Context, et *store.EventType, b *store.Booking) error {
	hostName, hostEmail := s.resolveHostInfo(ctx, b)
	if len(b.Attendees) == 0 {
		return nil
	}
	inv := b.Attendees[0]
	ics := s.bookingICS("CANCEL", 2, hostName, hostEmail, et, b)

	invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
	if err := s.sender.Send(ctx, Message{
		From:        s.cfg.From,
		To:          inv.Email,
		ReplyTo:     hostEmail,
		Subject:     fmt.Sprintf("Cancelled: %s with %s", et.Name, hostName),
		Text:        fmt.Sprintf("Hi %s,\n\nYour meeting (%s with %s on %s) has been cancelled.\n", inv.Name, et.Name, hostName, invWhen),
		Attachments: []Attachment{ics},
	}); err != nil {
		return err
	}

	for _, guest := range b.Attendees[1:] {
		gWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, guest.Timezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          guest.Email,
			ReplyTo:     hostEmail,
			Subject:     fmt.Sprintf("Cancelled: %s with %s", et.Name, hostName),
			Text:        fmt.Sprintf("Hi %s,\n\nThe meeting (%s with %s on %s) has been cancelled.\n", attendeeDisplayName(guest), et.Name, hostName, gWhen),
			Attachments: []Attachment{ics},
		})
	}

	if hostEmail != "" {
		hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          hostEmail,
			ReplyTo:     inv.Email,
			Subject:     fmt.Sprintf("Cancelled: %s — %s", et.Name, inv.Name),
			Text:        fmt.Sprintf("Meeting cancelled: %s with %s (%s) on %s.\n", et.Name, inv.Name, inv.Email, hostWhen),
			Attachments: []Attachment{ics},
		})
	}
	return nil
}

// SendDueReminders scans confirmed upcoming bookings (up to 7 days ahead) for per-event-type
// reminder offsets and recently ended bookings for optional post-meeting follow-ups.
// Delivery keys include the booking timestamp so reschedules automatically re-arm reminders.
func (s *Service) SendDueReminders(ctx context.Context) (int, error) {
	now := s.cfg.Now().UTC()
	nowUnix := now.Unix()
	maxHorizon := now.Add(7 * 24 * time.Hour).Unix()

	upcoming, err := s.store.ListDueReminderBookings(ctx, nowUnix, maxHorizon)
	if err != nil {
		return 0, err
	}

	sent := 0
	for i := range upcoming {
		b := &upcoming[i]
		if len(b.Attendees) == 0 {
			continue
		}
		et, err := s.store.GetEventTypeByID(ctx, b.EventTypeID)
		if err != nil {
			continue
		}
		offsets := et.ReminderOffsetsMin
		if offsets == nil {
			offsets = []int32{int32(s.cfg.ReminderOffsetMin)}
		}
		hostName, hostEmail := s.resolveHostInfo(ctx, b)
		locText := effectiveLocation(et, b)
		locHTML := formatLocationHTML(et, b)

		for _, offsetMin := range offsets {
			if offsetMin <= 0 {
				continue
			}
			triggerAt := b.StartUTC - int64(offsetMin)*60
			if nowUnix < triggerAt || nowUnix >= b.StartUTC {
				continue
			}
			key := fmt.Sprintf("email_%dm:%d", offsetMin, b.StartUTC)
			claimed, err := s.store.TryClaimReminder(ctx, b.ID, key, nowUnix)
			if err != nil || !claimed {
				continue
			}

			inv := b.Attendees[0]
			whenLabel := formatOffsetHuman(offsetMin)
			invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)

			_ = s.sender.Send(ctx, Message{
				From:    s.cfg.From,
				To:      inv.Email,
				ReplyTo: hostEmail,
				Subject: fmt.Sprintf("Reminder (%s): %s with %s", whenLabel, et.Name, hostName),
				Text:    fmt.Sprintf("Hi %s,\n\nReminder — your meeting starts %s:\n%s with %s\nWhen: %s\nLocation: %s\n\nReschedule: %s\nCancel: %s\n", inv.Name, whenLabel, et.Name, hostName, invWhen, locText, s.rescheduleLink(b), s.cancelLink(b)),
				HTML:    fmt.Sprintf("<p>Hi %s,</p><p>Reminder — your meeting starts <strong>%s</strong>:</p><p><strong>%s</strong> with %s<br/><strong>When:</strong> %s<br/><strong>Location:</strong> %s</p><p><a href=\"%s\">Reschedule</a> · <a href=\"%s\">Cancel</a></p>", html.EscapeString(inv.Name), html.EscapeString(whenLabel), html.EscapeString(et.Name), html.EscapeString(hostName), html.EscapeString(invWhen), locHTML, html.EscapeString(s.rescheduleLink(b)), html.EscapeString(s.cancelLink(b))),
			})

			for _, guest := range b.Attendees[1:] {
				gWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, guest.Timezone)
				_ = s.sender.Send(ctx, Message{
					From:    s.cfg.From,
					To:      guest.Email,
					ReplyTo: hostEmail,
					Subject: fmt.Sprintf("Reminder (%s): %s with %s", whenLabel, et.Name, hostName),
					Text:    fmt.Sprintf("Hi %s,\n\nReminder — your meeting starts %s:\n%s with %s\nWhen: %s\nLocation: %s\n", attendeeDisplayName(guest), whenLabel, et.Name, hostName, gWhen, locText),
				})
			}

			if hostEmail != "" {
				hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
				_ = s.sender.Send(ctx, Message{
					From:    s.cfg.From,
					To:      hostEmail,
					ReplyTo: inv.Email,
					Subject: fmt.Sprintf("Reminder (%s): %s — %s", whenLabel, et.Name, inv.Name),
					Text:    fmt.Sprintf("Upcoming meeting (%s): %s with %s (%s)\nWhen: %s\nLocation: %s\n", whenLabel, et.Name, inv.Name, inv.Email, hostWhen, locText),
				})
			}
			sent++
		}
	}

	// Post-meeting follow-ups for recently ended confirmed bookings.
	ended, err := s.store.ListEndedConfirmedBookings(ctx, now.Add(-7*24*time.Hour).Unix(), nowUnix)
	if err != nil {
		return sent, err
	}
	for i := range ended {
		b := &ended[i]
		if len(b.Attendees) == 0 {
			continue
		}
		et, err := s.store.GetEventTypeByID(ctx, b.EventTypeID)
		if err != nil || et.FollowupOffsetMin <= 0 {
			continue
		}
		triggerAt := b.EndUTC + int64(et.FollowupOffsetMin)*60
		if nowUnix < triggerAt {
			continue
		}
		key := fmt.Sprintf("followup_%dm:%d", et.FollowupOffsetMin, b.EndUTC)
		claimed, err := s.store.TryClaimReminder(ctx, b.ID, key, nowUnix)
		if err != nil || !claimed {
			continue
		}
		hostName, hostEmail := s.resolveHostInfo(ctx, b)
		for _, att := range b.Attendees {
			_ = s.sender.Send(ctx, Message{
				From:    s.cfg.From,
				To:      att.Email,
				ReplyTo: hostEmail,
				Subject: fmt.Sprintf("Thanks for meeting: %s with %s", et.Name, hostName),
				Text:    fmt.Sprintf("Hi %s,\n\nThanks for taking the time to meet for %s with %s. Feel free to reply directly to this email if you need anything else.\n", attendeeDisplayName(att), et.Name, hostName),
				HTML:    fmt.Sprintf("<p>Hi %s,</p><p>Thanks for taking the time to meet for <strong>%s</strong> with %s. Feel free to reply directly to this email if you need anything else.</p>", html.EscapeString(attendeeDisplayName(att)), html.EscapeString(et.Name), html.EscapeString(hostName)),
			})
		}
		sent++
	}

	return sent, nil
}
