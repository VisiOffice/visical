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
	ReminderOffsetMin int // default: 60 minutes before start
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
	if len(b.Attendees) > 0 {
		attName = b.Attendees[0].Name
		attEmail = b.Attendees[0].Email
	}
	desc := fmt.Sprintf("%s\n\nReschedule: %s\nCancel: %s", et.Description, s.rescheduleLink(b), s.cancelLink(b))
	if b.Notes != "" {
		desc = fmt.Sprintf("Notes: %s\n\n%s", b.Notes, desc)
	}
	ics := BuildICS(ICSInput{
		UID:            b.ID + "@visical",
		Sequence:       seq,
		Method:         method,
		Summary:        fmt.Sprintf("%s — %s & %s", et.Name, hostName, attName),
		Description:    strings.TrimSpace(desc),
		Location:       et.LocationValue,
		StartUTC:       time.Unix(b.StartUTC, 0).UTC(),
		EndUTC:         time.Unix(b.EndUTC, 0).UTC(),
		OrganizerName:  hostName,
		OrganizerEmail: hostEmail,
		AttendeeName:   attName,
		AttendeeEmail:  attEmail,
		NowUTC:         s.cfg.Now(),
	})
	return Attachment{
		Filename:    "invite.ics",
		ContentType: fmt.Sprintf("text/calendar; charset=utf-8; method=%s", method),
		Content:     []byte(ics),
	}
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

	invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
	invText := fmt.Sprintf("Hi %s,\n\nConfirmed: %s with %s\nWhen: %s\nLocation: %s\n\nReschedule: %s\nCancel: %s\n",
		inv.Name, et.Name, hostName, invWhen, et.LocationValue, s.rescheduleLink(b), s.cancelLink(b))
	invHTML := fmt.Sprintf("<p>Hi %s,</p><p>Confirmed: <strong>%s</strong> with %s</p><p><strong>When:</strong> %s<br/><strong>Location:</strong> %s</p><p><a href=\"%s\">Reschedule</a> · <a href=\"%s\">Cancel</a></p>",
		html.EscapeString(inv.Name), html.EscapeString(et.Name), html.EscapeString(hostName),
		html.EscapeString(invWhen), html.EscapeString(et.LocationValue),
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

	if hostEmail != "" {
		hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
		hostText := fmt.Sprintf("New booking: %s with %s (%s)\nWhen: %s\nLocation: %s\nNotes: %s\n",
			et.Name, inv.Name, inv.Email, hostWhen, et.LocationValue, b.Notes)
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

	invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)
	if err := s.sender.Send(ctx, Message{
		From:        s.cfg.From,
		To:          inv.Email,
		ReplyTo:     hostEmail,
		Subject:     fmt.Sprintf("Rescheduled: %s with %s", et.Name, hostName),
		Text:        fmt.Sprintf("Hi %s,\n\nYour meeting (%s with %s) has been moved to:\n%s\n\nReschedule: %s\nCancel: %s\n", inv.Name, et.Name, hostName, invWhen, s.rescheduleLink(b), s.cancelLink(b)),
		Attachments: []Attachment{ics},
	}); err != nil {
		return err
	}

	if hostEmail != "" {
		hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
		_ = s.sender.Send(ctx, Message{
			From:        s.cfg.From,
			To:          hostEmail,
			ReplyTo:     inv.Email,
			Subject:     fmt.Sprintf("Rescheduled: %s — %s", et.Name, inv.Name),
			Text:        fmt.Sprintf("Meeting moved: %s with %s (%s)\nNew time: %s\n", et.Name, inv.Name, inv.Email, hostWhen),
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

// SendDueReminders scans confirmed bookings starting within the configured reminder offset
// and sends an idempotent reminder email to both invitee and host.
func (s *Service) SendDueReminders(ctx context.Context) (int, error) {
	now := s.cfg.Now().UTC()
	windowStart := now.Unix()
	windowEnd := now.Add(time.Duration(s.cfg.ReminderOffsetMin) * time.Minute).Unix()

	due, err := s.store.ListDueReminderBookings(ctx, windowStart, windowEnd)
	if err != nil {
		return 0, err
	}

	sent := 0
	for i := range due {
		b := &due[i]
		key := fmt.Sprintf("email_%dm:%d", s.cfg.ReminderOffsetMin, b.StartUTC)
		claimed, err := s.store.TryClaimReminder(ctx, b.ID, key, now.Unix())
		if err != nil || !claimed {
			continue
		}
		et, err := s.store.GetEventTypeByID(ctx, b.EventTypeID)
		if err != nil {
			continue
		}
		hostName, hostEmail := s.resolveHostInfo(ctx, b)
		if len(b.Attendees) == 0 {
			continue
		}
		inv := b.Attendees[0]
		invWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.InviteeTimezone)

		_ = s.sender.Send(ctx, Message{
			From:    s.cfg.From,
			To:      inv.Email,
			ReplyTo: hostEmail,
			Subject: fmt.Sprintf("Reminder: %s with %s", et.Name, hostName),
			Text:    fmt.Sprintf("Hi %s,\n\nReminder for your upcoming meeting:\n%s with %s\nWhen: %s\nLocation: %s\n\nReschedule: %s\nCancel: %s\n", inv.Name, et.Name, hostName, invWhen, et.LocationValue, s.rescheduleLink(b), s.cancelLink(b)),
		})
		if hostEmail != "" {
			hostWhen := formatRangeInTZ(b.StartUTC, b.EndUTC, b.HostTimezone)
			_ = s.sender.Send(ctx, Message{
				From:    s.cfg.From,
				To:      hostEmail,
				ReplyTo: inv.Email,
				Subject: fmt.Sprintf("Reminder: %s — %s", et.Name, inv.Name),
				Text:    fmt.Sprintf("Upcoming meeting: %s with %s (%s)\nWhen: %s\nLocation: %s\n", et.Name, inv.Name, inv.Email, hostWhen, et.LocationValue),
			})
		}
		sent++
	}
	return sent, nil
}
