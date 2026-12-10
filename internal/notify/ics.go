package notify

import (
	"fmt"
	"strings"
	"time"
)

type ICSAttendee struct {
	Name  string
	Email string
}

type ICSInput struct {
	UID            string
	Sequence       int
	Method         string // "REQUEST" or "CANCEL"
	Summary        string
	Description    string
	Location       string
	StartUTC       time.Time
	EndUTC         time.Time
	OrganizerName  string
	OrganizerEmail string
	AttendeeName   string
	AttendeeEmail  string
	ExtraAttendees []ICSAttendee
	NowUTC         time.Time
}

func escapeICS(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\n`)
	s = strings.ReplaceAll(s, `;`, `\;`)
	s = strings.ReplaceAll(s, `,`, `\,`)
	return s
}

func sanitizeParam(s string) string {
	s = strings.ReplaceAll(s, `"`, "")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// BuildICS produces a standards-compliant RFC 5545 calendar invite (.ics) with CRLF endings.
func BuildICS(in ICSInput) string {
	method := in.Method
	if method == "" {
		method = "REQUEST"
	}
	status := "CONFIRMED"
	if method == "CANCEL" {
		status = "CANCELLED"
	}
	now := in.NowUTC
	if now.IsZero() {
		now = time.Now().UTC()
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
	line("METHOD:" + method)
	line("BEGIN:VEVENT")
	line("UID:" + escapeICS(in.UID))
	line(fmt.Sprintf("SEQUENCE:%d", in.Sequence))
	line("DTSTAMP:" + now.UTC().Format("20060102T150405Z"))
	line("DTSTART:" + in.StartUTC.UTC().Format("20060102T150405Z"))
	line("DTEND:" + in.EndUTC.UTC().Format("20060102T150405Z"))
	line("SUMMARY:" + escapeICS(in.Summary))
	if in.Description != "" {
		line("DESCRIPTION:" + escapeICS(in.Description))
	}
	if in.Location != "" {
		line("LOCATION:" + escapeICS(in.Location))
	}
	if in.OrganizerEmail != "" {
		line(fmt.Sprintf(`ORGANIZER;CN="%s":mailto:%s`, sanitizeParam(in.OrganizerName), sanitizeParam(in.OrganizerEmail)))
	}
	if in.AttendeeEmail != "" {
		line(fmt.Sprintf(`ATTENDEE;CN="%s";RSVP=TRUE:mailto:%s`, sanitizeParam(in.AttendeeName), sanitizeParam(in.AttendeeEmail)))
	}
	for _, extra := range in.ExtraAttendees {
		if extra.Email == "" {
			continue
		}
		cn := extra.Name
		if cn == "" {
			cn = extra.Email
		}
		line(fmt.Sprintf(`ATTENDEE;CN="%s";RSVP=TRUE:mailto:%s`, sanitizeParam(cn), sanitizeParam(extra.Email)))
	}
	line("STATUS:" + status)
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}
