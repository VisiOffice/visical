package notify

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/store"
)

type ParsedInvite struct {
	Method             string                `json:"method"`
	UID                string                `json:"uid"`
	RecurrenceID       string                `json:"recurrence_id,omitempty"`
	RecurrenceStartUTC int64                 `json:"recurrence_start_utc,omitempty"`
	RecurrenceAllDay   bool                  `json:"-"`
	Sequence           int                   `json:"sequence"`
	DTStampUTC         int64                 `json:"dtstamp_utc,omitempty"`
	Title              string                `json:"title"`
	Description        string                `json:"description,omitempty"`
	Location           string                `json:"location,omitempty"`
	MeetingURL         string                `json:"meeting_url,omitempty"`
	StartUTC           int64                 `json:"start_utc"`
	EndUTC             int64                 `json:"end_utc"`
	AllDay             bool                  `json:"all_day"`
	Timezone           string                `json:"timezone"`
	RRule              string                `json:"rrule,omitempty"`
	OrganizerName      string                `json:"organizer_name,omitempty"`
	OrganizerEmail     string                `json:"organizer_email,omitempty"`
	Attendees          []store.EventAttendee `json:"attendees"`
}

// ExternalKey returns the deduplication key for persisting this invite.
// Single-occurrence overrides (RECURRENCE-ID) get a distinct key so accepting
// one occurrence never overwrites the parent recurring series.
func (p *ParsedInvite) ExternalKey() string {
	if p == nil {
		return ""
	}
	if p.RecurrenceID != "" {
		return p.UID + "#rec:" + p.RecurrenceID
	}
	return p.UID
}

// ParseRecurrenceIDTimestamp parses an RFC 5545 RECURRENCE-ID value (e.g.
// "20260713T160000Z", "20260713", or RFC3339) into UTC unix seconds and an all-day flag.
func ParseRecurrenceIDTimestamp(raw string) (int64, bool, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, false, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC().Unix(), false, nil
	}
	utc, allDay, _, err := parseICSDateTime(v, map[string]string{})
	return utc, allDay, err
}

var meetingURLPattern = regexp.MustCompile(`https://(?:meet\.google\.com/[a-zA-Z0-9-]+|teams\.microsoft\.com/l/meetup-join/[^\s<>"]+|(?:[a-z0-9-]+\.)?zoom\.us/j/[^\s<>"]+)`)

func unfoldICS(raw string) []string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	rawLines := strings.Split(norm, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && len(out) > 0 {
			out[len(out)-1] += line[1:]
		} else {
			out = append(out, line)
		}
	}
	return out
}

func unescapeICS(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
				i++
				continue
			case ',', ';', '\\':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseICSParams(head string) (name string, params map[string]string) {
	params = map[string]string{}
	parts := strings.Split(head, ";")
	name = strings.ToUpper(strings.TrimSpace(parts[0]))
	for _, p := range parts[1:] {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToUpper(strings.TrimSpace(kv[0]))
		v := strings.Trim(strings.TrimSpace(kv[1]), `"`)
		params[k] = v
	}
	return name, params
}

func parseICSDateTime(val string, params map[string]string) (utcSec int64, allDay bool, tzName string, err error) {
	v := strings.TrimSpace(val)
	tzName = params["TZID"]
	if strings.EqualFold(params["VALUE"], "DATE") || (len(v) == 8 && !strings.Contains(v, "T")) {
		t, pErr := time.Parse("20060102", v)
		if pErr != nil {
			return 0, false, "", pErr
		}
		return t.UTC().Unix(), true, "UTC", nil
	}
	if strings.HasSuffix(v, "Z") {
		t, pErr := time.Parse("20060102T150405Z", v)
		if pErr != nil {
			return 0, false, "", pErr
		}
		return t.UTC().Unix(), false, "UTC", nil
	}
	loc := time.UTC
	if tzName != "" {
		if loaded, lErr := time.LoadLocation(tzName); lErr == nil && loaded != nil {
			loc = loaded
		} else {
			tzName = "UTC"
		}
	} else {
		tzName = "UTC"
	}
	t, pErr := time.ParseInLocation("20060102T150405", v, loc)
	if pErr != nil {
		return 0, false, "", pErr
	}
	return t.UTC().Unix(), false, tzName, nil
}

func parseICSDuration(raw string) time.Duration {
	// Handles simple RFC 5545 durations like PT30M, PT1H, PT1H30M, P1D.
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "+")
	if !strings.HasPrefix(s, "P") {
		return 0
	}
	s = s[1:]
	var total time.Duration
	inTime := false
	numStart := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 'T' {
			inTime = true
			continue
		}
		if c >= '0' && c <= '9' {
			if numStart == -1 {
				numStart = i
			}
			continue
		}
		if numStart != -1 {
			n, _ := strconv.Atoi(s[numStart:i])
			numStart = -1
			switch c {
			case 'W':
				total += time.Duration(n) * 7 * 24 * time.Hour
			case 'D':
				total += time.Duration(n) * 24 * time.Hour
			case 'H':
				total += time.Duration(n) * time.Hour
			case 'M':
				if inTime {
					total += time.Duration(n) * time.Minute
				}
			case 'S':
				total += time.Duration(n) * time.Second
			}
		}
	}
	return total
}

func parseMailto(val string) string {
	v := strings.TrimSpace(val)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		return strings.ToLower(strings.TrimSpace(v[7:]))
	}
	return strings.ToLower(v)
}

func mapICSPartstat(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ACCEPTED":
		return "accepted"
	case "TENTATIVE":
		return "tentative"
	case "DECLINED":
		return "declined"
	default:
		return "needs_action"
	}
}

// ParseICSInvite parses the first VEVENT of an incoming RFC 5545 .ics calendar attachment.
func ParseICSInvite(raw string) (*ParsedInvite, error) {
	lines := unfoldICS(raw)
	inv := &ParsedInvite{
		Method:    "REQUEST",
		Timezone:  "UTC",
		Attendees: []store.EventAttendee{},
	}

	inEvent := false
	foundEvent := false
	var dur time.Duration
	var urlField string

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if upper == "BEGIN:VEVENT" {
			inEvent = true
			foundEvent = true
			continue
		}
		if upper == "END:VEVENT" {
			break
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		propName, params := parseICSParams(line[:colon])
		val := line[colon+1:]

		if !inEvent {
			if propName == "METHOD" {
				inv.Method = strings.ToUpper(strings.TrimSpace(val))
			}
			continue
		}

		switch propName {
		case "UID":
			inv.UID = strings.TrimSpace(val)
		case "RECURRENCE-ID":
			if recStart, recAllDay, _, err := parseICSDateTime(val, params); err == nil {
				inv.RecurrenceStartUTC = recStart
				inv.RecurrenceAllDay = recAllDay
				if recAllDay {
					inv.RecurrenceID = time.Unix(recStart, 0).UTC().Format("20060102")
				} else {
					inv.RecurrenceID = time.Unix(recStart, 0).UTC().Format("20060102T150405Z")
				}
			}
		case "SEQUENCE":
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil {
				inv.Sequence = n
			}
		case "DTSTAMP":
			if ts, _, _, err := parseICSDateTime(val, params); err == nil {
				inv.DTStampUTC = ts
			}
		case "SUMMARY":
			inv.Title = strings.TrimSpace(unescapeICS(val))
		case "DESCRIPTION":
			inv.Description = strings.TrimSpace(unescapeICS(val))
		case "LOCATION":
			inv.Location = strings.TrimSpace(unescapeICS(val))
		case "URL":
			urlField = strings.TrimSpace(val)
		case "RRULE":
			inv.RRule = strings.TrimSpace(val)
		case "DTSTART":
			if st, allDay, tz, err := parseICSDateTime(val, params); err == nil {
				inv.StartUTC = st
				inv.AllDay = allDay
				if tz != "" {
					inv.Timezone = tz
				}
			}
		case "DTEND":
			if en, _, _, err := parseICSDateTime(val, params); err == nil {
				inv.EndUTC = en
			}
		case "DURATION":
			dur = parseICSDuration(val)
		case "ORGANIZER":
			inv.OrganizerEmail = parseMailto(val)
			inv.OrganizerName = params["CN"]
		case "ATTENDEE":
			em := parseMailto(val)
			if em != "" {
				inv.Attendees = append(inv.Attendees, store.EventAttendee{
					Name:  params["CN"],
					Email: em,
					RSVP:  mapICSPartstat(params["PARTSTAT"]),
				})
			}
		}
	}

	if !foundEvent {
		return nil, errors.New("ics payload contains no VEVENT")
	}
	if inv.StartUTC == 0 {
		if inv.Method == "CANCEL" {
			if inv.RecurrenceStartUTC > 0 {
				inv.StartUTC = inv.RecurrenceStartUTC
				inv.AllDay = inv.RecurrenceAllDay
			}
		} else {
			return nil, errors.New("ics VEVENT missing valid DTSTART")
		}
	}
	if inv.StartUTC > 0 && inv.EndUTC <= inv.StartUTC {
		if dur > 0 {
			inv.EndUTC = inv.StartUTC + int64(dur.Seconds())
		} else if inv.AllDay {
			inv.EndUTC = inv.StartUTC + 86400
		} else {
			inv.EndUTC = inv.StartUTC + 1800
		}
	}
	if inv.Title == "" {
		inv.Title = "Calendar invite"
	}
	if inv.UID == "" {
		inv.UID = store.NewID("uid") + "@visical"
	}

	// Auto-detect video conferencing URL from URL, LOCATION, or DESCRIPTION.
	for _, candidate := range []string{urlField, inv.Location, inv.Description} {
		if m := meetingURLPattern.FindString(candidate); m != "" {
			inv.MeetingURL = m
			break
		}
	}

	return inv, nil
}

// BuildInviteReplyICS produces an RFC 5545 METHOD:REPLY .ics payload that an email client
// (such as Visi Mail) can send back to the organizer when the recipient accepts/declines.
func BuildInviteReplyICS(inv *ParsedInvite, responderName, responderEmail, rsvpStatus string, nowUTC time.Time) string {
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}
	partstat := "ACCEPTED"
	switch strings.ToLower(strings.TrimSpace(rsvpStatus)) {
	case "tentative":
		partstat = "TENTATIVE"
	case "declined":
		partstat = "DECLINED"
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
	line("METHOD:REPLY")
	line("BEGIN:VEVENT")
	line("UID:" + escapeICS(inv.UID))
	if inv.RecurrenceID != "" {
		if inv.RecurrenceAllDay {
			line("RECURRENCE-ID;VALUE=DATE:" + inv.RecurrenceID)
		} else {
			line("RECURRENCE-ID:" + inv.RecurrenceID)
		}
	}
	line(fmt.Sprintf("SEQUENCE:%d", inv.Sequence))
	line("DTSTAMP:" + nowUTC.UTC().Format("20060102T150405Z"))
	if inv.AllDay {
		line("DTSTART;VALUE=DATE:" + time.Unix(inv.StartUTC, 0).UTC().Format("20060102"))
		line("DTEND;VALUE=DATE:" + time.Unix(inv.EndUTC, 0).UTC().Format("20060102"))
	} else {
		line("DTSTART:" + time.Unix(inv.StartUTC, 0).UTC().Format("20060102T150405Z"))
		line("DTEND:" + time.Unix(inv.EndUTC, 0).UTC().Format("20060102T150405Z"))
	}
	line("SUMMARY:" + escapeICS(inv.Title))
	if inv.OrganizerEmail != "" {
		line(fmt.Sprintf(`ORGANIZER;CN="%s":mailto:%s`, sanitizeParam(inv.OrganizerName), sanitizeParam(inv.OrganizerEmail)))
	}
	cn := responderName
	if cn == "" {
		cn = responderEmail
	}
	line(fmt.Sprintf(`ATTENDEE;CN="%s";PARTSTAT=%s:mailto:%s`, sanitizeParam(cn), partstat, sanitizeParam(responderEmail)))
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}
