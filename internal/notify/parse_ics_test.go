package notify_test

import (
	"strings"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/notify"
)

func TestParseICSInviteAndBuildReply(t *testing.T) {
	sample := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"METHOD:REQUEST\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:inv-12345@example.com\r\n" +
		"SEQUENCE:2\r\n" +
		"DTSTART;TZID=America/Chicago:20261217T100000\r\n" +
		"DTEND;TZID=America/Chicago:20261217T104500\r\n" +
		"SUMMARY:Q1 Planning\\, Part 1\r\n" +
		"DESCRIPTION:Join via https://meet.google.com/abc-defg-hij\r\n" +
		"  and bring roadmap notes.\r\n" +
		"LOCATION:Google Meet\r\n" +
		"ORGANIZER;CN=\"Sarah Chen\":mailto:sarah@example.com\r\n" +
		"ATTENDEE;CN=\"Robert\":mailto:robert@example.com\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	parsed, err := notify.ParseICSInvite(sample)
	if err != nil {
		t.Fatalf("ParseICSInvite: %v", err)
	}
	if parsed.UID != "inv-12345@example.com" || parsed.Title != "Q1 Planning, Part 1" {
		t.Fatalf("unexpected parsed invite: %+v", parsed)
	}
	if parsed.MeetingURL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("expected auto-detected Meet URL, got %q", parsed.MeetingURL)
	}
	if parsed.EndUTC-parsed.StartUTC != 45*60 {
		t.Fatalf("expected 45m duration, got %ds", parsed.EndUTC-parsed.StartUTC)
	}
	if parsed.OrganizerEmail != "sarah@example.com" || len(parsed.Attendees) != 1 {
		t.Fatalf("unexpected organizer/attendees: %+v", parsed)
	}

	reply := notify.BuildInviteReplyICS(parsed, "Robert", "robert@example.com", "accepted", time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if !strings.Contains(reply, "METHOD:REPLY") || !strings.Contains(reply, "PARTSTAT=ACCEPTED") || !strings.Contains(reply, "UID:inv-12345@example.com") {
		t.Fatalf("unexpected reply ICS:\n%s", reply)
	}
}
