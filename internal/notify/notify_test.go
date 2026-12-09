package notify_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
)

func TestBuildICSRequestAndCancel(t *testing.T) {
	start := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	reqICS := notify.BuildICS(notify.ICSInput{
		UID:            "bkg_123@visical",
		Sequence:       0,
		Method:         "REQUEST",
		Summary:        "Intro Call, Q1; Review",
		Description:    "Line 1\nLine 2",
		Location:       "Zoom",
		StartUTC:       start,
		EndUTC:         end,
		OrganizerName:  "Robert",
		OrganizerEmail: "robert@example.com",
		AttendeeName:   "Alice",
		AttendeeEmail:  "alice@example.com",
		NowUTC:         start.Add(-time.Hour),
	})

	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n",
		"METHOD:REQUEST\r\n",
		"UID:bkg_123@visical\r\n",
		"DTSTART:20261216T150000Z\r\n",
		"DTEND:20261216T153000Z\r\n",
		`SUMMARY:Intro Call\, Q1\; Review` + "\r\n",
		`DESCRIPTION:Line 1\nLine 2` + "\r\n",
		"STATUS:CONFIRMED\r\n",
	} {
		if !strings.Contains(reqICS, want) {
			t.Errorf("REQUEST ICS missing %q:\n%s", want, reqICS)
		}
	}

	cancelICS := notify.BuildICS(notify.ICSInput{
		UID:      "bkg_123@visical",
		Sequence: 2,
		Method:   "CANCEL",
		Summary:  "Intro Call",
		StartUTC: start,
		EndUTC:   end,
		NowUTC:   start,
	})
	if !strings.Contains(cancelICS, "METHOD:CANCEL\r\n") || !strings.Contains(cancelICS, "STATUS:CANCELLED\r\n") || !strings.Contains(cancelICS, "SEQUENCE:2\r\n") {
		t.Fatalf("unexpected CANCEL ICS:\n%s", cancelICS)
	}
}

func TestResendSenderPayloadAndAttachment(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emails" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"re_msg_1"}`))
	}))
	defer mock.Close()

	sender, err := notify.NewResendSender(notify.ResendConfig{
		APIKey:  "re_test_123",
		From:    "VisiCal <noreply@visical.app>",
		BaseURL: mock.URL,
	})
	if err != nil {
		t.Fatalf("NewResendSender: %v", err)
	}

	icsBytes := []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")
	err = sender.Send(context.Background(), notify.Message{
		To:      "alice@example.com",
		ReplyTo: "robert@example.com",
		Subject: "Confirmed: 30 Min",
		Text:    "See you soon",
		HTML:    "<p>See you soon</p>",
		Attachments: []notify.Attachment{{
			Filename:    "invite.ics",
			ContentType: "text/calendar; charset=utf-8; method=REQUEST",
			Content:     icsBytes,
		}},
	})
	if err != nil {
		t.Fatalf("Resend Send: %v", err)
	}
	if gotAuth != "Bearer re_test_123" {
		t.Fatalf("unexpected Authorization: %q", gotAuth)
	}
	atts := gotBody["attachments"].([]any)
	att0 := atts[0].(map[string]any)
	decoded, _ := base64.StdEncoding.DecodeString(att0["content"].(string))
	if att0["filename"] != "invite.ics" || string(decoded) != string(icsBytes) {
		t.Fatalf("unexpected attachment: %+v", att0)
	}
}

func TestSESv2SenderSigV4AndRawMIME(t *testing.T) {
	var gotAuth, gotAmzDate, gotSha string
	var gotBody map[string]any
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/email/outbound-emails" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotAmzDate = r.Header.Get("X-Amz-Date")
		gotSha = r.Header.Get("X-Amz-Content-Sha256")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"MessageId":"ses_msg_1"}`))
	}))
	defer mock.Close()

	fixedNow := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	sender, err := notify.NewSESv2Sender(notify.SESConfig{
		Region:          "us-east-1",
		AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		From:            "VisiCal <noreply@visical.app>",
		Endpoint:        mock.URL,
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewSESv2Sender: %v", err)
	}

	icsBytes := []byte("BEGIN:VCALENDAR\r\nUID:test@visical\r\nEND:VCALENDAR\r\n")
	err = sender.Send(context.Background(), notify.Message{
		To:      "alice@example.com",
		ReplyTo: "robert@example.com",
		Subject: "Confirmed: Intro Call",
		Text:    "Plain body",
		HTML:    "<p>HTML body</p>",
		Attachments: []notify.Attachment{{
			Filename:    "invite.ics",
			ContentType: "text/calendar; charset=utf-8; method=REQUEST",
			Content:     icsBytes,
		}},
	})
	if err != nil {
		t.Fatalf("SES Send: %v", err)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20261209/us-east-1/ses/aws4_request, ") {
		t.Fatalf("unexpected SigV4 Authorization: %q", gotAuth)
	}
	if gotAmzDate != "20261209T170000Z" || len(gotSha) != 64 {
		t.Fatalf("unexpected SigV4 headers: date=%q sha=%q", gotAmzDate, gotSha)
	}

	rawData := gotBody["Content"].(map[string]any)["Raw"].(map[string]any)["Data"].(string)
	mimeBytes, err := base64.StdEncoding.DecodeString(rawData)
	if err != nil {
		t.Fatalf("decode MIME: %v", err)
	}
	mimeStr := string(mimeBytes)
	for _, want := range []string{
		"Subject: Confirmed: Intro Call\r\n",
		"Reply-To: robert@example.com\r\n",
		"Plain body",
		"<p>HTML body</p>",
		`Content-Disposition: attachment; filename="invite.ics"`,
	} {
		if !strings.Contains(mimeStr, want) {
			t.Errorf("SES raw MIME missing %q:\n%s", want, mimeStr)
		}
	}
}

type memorySender struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (m *memorySender) Name() string { return "memory" }
func (m *memorySender) Send(_ context.Context, msg notify.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, msg)
	return nil
}

func TestNotificationServiceConfirmAndIdempotentReminders(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()

	acc := &store.Account{
		Issuer: "local", Subject: "owner", Slug: "robert",
		Email: "robert@example.com", Name: "Robert", Timezone: "America/Chicago", IsOwner: true,
	}
	_ = st.CreateAccount(ctx, acc)
	actor := store.Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}
	sch := &store.Schedule{
		OwnerType: store.OwnerAccount, OwnerID: acc.ID, Name: "Work", Timezone: "America/Chicago", IsDefault: true,
		Weekly: []core.WeeklyWindow{{Weekday: 3, StartMin: 540, EndMin: 1020}},
	}
	_ = st.CreateSchedule(ctx, sch, actor)
	et := &store.EventType{
		OwnerType: store.OwnerAccount, OwnerID: acc.ID, ScheduleID: sch.ID,
		Slug: "30min", Name: "30 Min Chat", DurationMin: 30, LocationValue: "Google Meet", Active: true,
	}
	_ = st.CreateEventType(ctx, et, actor)

	now := time.Date(2026, 12, 16, 14, 15, 0, 0, time.UTC) // 45m before 15:00 UTC meeting
	startUTC := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	b := &store.Booking{
		EventTypeID: et.ID, OwnerType: store.OwnerAccount, OwnerID: acc.ID,
		StartUTC: startUTC.Unix(), EndUTC: startUTC.Add(30 * time.Minute).Unix(),
		HostTimezone: "America/Chicago", InviteeTimezone: "America/New_York", Status: store.BookingConfirmed,
	}
	_ = st.CreateBookingAtomic(ctx, b, []store.Attendee{{Name: "Alice", Email: "alice@example.com", Timezone: "America/New_York"}}, 0, 0, now.Unix(), nil, actor)

	mem := &memorySender{}
	svc := notify.NewService(st, mem, notify.ServiceConfig{
		PublicURL:         "https://visical.app",
		From:              "VisiCal <noreply@visical.app>",
		ReminderOffsetMin: 60,
		Now:               func() time.Time { return now },
	})

	// 1. Confirmation sends to BOTH invitee (EST) and host (CST) with invite.ics + cancel/reschedule links.
	if err := svc.SendBookingConfirmed(ctx, et, b); err != nil {
		t.Fatalf("SendBookingConfirmed: %v", err)
	}
	if len(mem.msgs) != 2 {
		t.Fatalf("expected 2 confirmation emails (invitee + host), got %d", len(mem.msgs))
	}
	if !strings.Contains(mem.msgs[0].Text, "America/New_York") || !strings.Contains(mem.msgs[0].Text, "/bookings/cancel/") || len(mem.msgs[0].Attachments) != 1 {
		t.Fatalf("unexpected invitee confirmation: %+v", mem.msgs[0])
	}
	if !strings.Contains(mem.msgs[1].Text, "America/Chicago") || len(mem.msgs[1].Attachments) != 1 {
		t.Fatalf("unexpected host confirmation: %+v", mem.msgs[1])
	}

	// 2. First reminder tick sends reminder to both sides; second tick is idempotent (0 sent)!
	sent1, err := svc.SendDueReminders(ctx)
	if err != nil || sent1 != 1 {
		t.Fatalf("expected 1 due reminder, got %d (err=%v)", sent1, err)
	}
	if len(mem.msgs) != 4 {
		t.Fatalf("expected 4 total emails after reminder, got %d", len(mem.msgs))
	}
	sent2, err := svc.SendDueReminders(ctx)
	if err != nil || sent2 != 0 {
		t.Fatalf("expected 0 reminders on second tick (idempotent), got %d (err=%v)", sent2, err)
	}
}
