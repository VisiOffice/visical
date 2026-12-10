package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/store"
)

// BuildCalendarFeed generates an RFC 5545 VCALENDAR subscription feed (.ics)
// for a native VisiCal calendar so Apple Calendar, iOS, Outlook, and Thunderbird
// can subscribe via its secret URL.
func BuildCalendarFeed(cal *store.NativeCalendar, events []store.CalendarEvent, nowUTC time.Time) string {
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}
	var b strings.Builder
	line := func(s string) {
		b.WriteString(s)
		b.WriteString("\r\n")
	}

	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//VisiOffice//VisiCal//EN")
	line("CALSCALE:GREGORIAN")
	line("METHOD:PUBLISH")
	line("X-WR-CALNAME:" + escapeICS(cal.Name))
	if cal.Timezone != "" {
		line("X-WR-TIMEZONE:" + escapeICS(cal.Timezone))
	}
	line("REFRESH-INTERVAL;VALUE=DURATION:PT15M")
	line("X-PUBLISHED-TTL:PT15M")

	for _, ev := range events {
		if ev.Status == "cancelled" {
			continue
		}
		line("BEGIN:VEVENT")
		uid := ev.ExternalEventID
		if uid == "" {
			uid = ev.ID + "@visical"
		}
		line("UID:" + escapeICS(uid))
		line("DTSTAMP:" + nowUTC.UTC().Format("20060102T150405Z"))
		if ev.AllDay {
			st := time.Unix(ev.StartUTC, 0).UTC()
			en := time.Unix(ev.EndUTC, 0).UTC()
			if !en.After(st) {
				en = st.Add(24 * time.Hour)
			}
			line("DTSTART;VALUE=DATE:" + st.Format("20060102"))
			line("DTEND;VALUE=DATE:" + en.Format("20060102"))
		} else {
			line("DTSTART:" + time.Unix(ev.StartUTC, 0).UTC().Format("20060102T150405Z"))
			line("DTEND:" + time.Unix(ev.EndUTC, 0).UTC().Format("20060102T150405Z"))
		}
		line("SUMMARY:" + escapeICS(ev.Title))
		desc := ev.Description
		if ev.MeetingURL != "" && !strings.Contains(desc, ev.MeetingURL) {
			if desc != "" {
				desc = "Join meeting: " + ev.MeetingURL + "\n\n" + desc
			} else {
				desc = "Join meeting: " + ev.MeetingURL
			}
		}
		if desc != "" {
			line("DESCRIPTION:" + escapeICS(desc))
		}
		loc := ev.Location
		if loc == "" {
			loc = ev.MeetingURL
		}
		if loc != "" {
			line("LOCATION:" + escapeICS(loc))
		}
		if ev.RRule != "" {
			rule := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(ev.RRule), "RRULE:"), "rrule:")
			line("RRULE:" + rule)
		}
		for _, ex := range ev.ExDates {
			line("EXDATE:" + time.Unix(ex, 0).UTC().Format("20060102T150405Z"))
		}
		if ev.Busy == "free" {
			line("TRANSP:TRANSPARENT")
		} else {
			line("TRANSP:OPAQUE")
		}
		if ev.Status == "tentative" {
			line("STATUS:TENTATIVE")
		} else {
			line("STATUS:CONFIRMED")
		}
		if ev.OrganizerEmail != "" {
			line(fmt.Sprintf(`ORGANIZER;CN="%s":mailto:%s`, sanitizeParam(ev.OrganizerName), sanitizeParam(ev.OrganizerEmail)))
		}
		for _, att := range ev.Attendees {
			if att.Email == "" {
				continue
			}
			cn := att.Name
			if cn == "" {
				cn = att.Email
			}
			partstat := "NEEDS-ACTION"
			switch att.RSVP {
			case "accepted":
				partstat = "ACCEPTED"
			case "declined":
				partstat = "DECLINED"
			case "tentative":
				partstat = "TENTATIVE"
			}
			line(fmt.Sprintf(`ATTENDEE;CN="%s";PARTSTAT=%s:mailto:%s`, sanitizeParam(cn), partstat, sanitizeParam(att.Email)))
		}
		line("END:VEVENT")
	}

	line("END:VCALENDAR")
	return b.String()
}
