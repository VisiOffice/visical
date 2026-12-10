package notify

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizePhone(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"(415) 555-1234", "+14155551234", false},
		{"1-415-555-1234", "+14155551234", false},
		{"+44 20 7946 0958", "+442079460958", false},
		{"123", "", true},
		{"", "", true},
	}
	for _, tc := range cases {
		got, err := NormalizePhone(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("NormalizePhone(%q): expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NormalizePhone(%q): unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizePhone(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSendTwilioSMS(t *testing.T) {
	var gotAuth, gotPath, gotTo, gotFrom, gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_ = r.ParseForm()
		gotTo = r.FormValue("To")
		gotFrom = r.FormValue("From")
		gotBody = r.FormValue("Body")
		if gotTo == "+14155550000" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":21211,"message":"Invalid To phone number"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"sid":"SM123456"}`))
	}))
	defer ts.Close()

	cfg := TwilioConfig{
		AccountSID: "AC_TEST_123",
		AuthToken:  "tok_secret",
		FromNumber: "+14155550100",
		BaseURL:    ts.URL,
		HTTPClient: ts.Client(),
	}

	if err := SendTwilioSMS(context.Background(), cfg, "(415) 555-1234", "Reminder: Meeting at 2pm"); err != nil {
		t.Fatalf("SendTwilioSMS failed: %v", err)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("AC_TEST_123:tok_secret"))
	if gotAuth != wantAuth {
		t.Fatalf("auth = %q, want %q", gotAuth, wantAuth)
	}
	if gotPath != "/2010-04-01/Accounts/AC_TEST_123/Messages.json" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotTo != "+14155551234" || gotFrom != "+14155550100" || gotBody != "Reminder: Meeting at 2pm" {
		t.Fatalf("unexpected form values: to=%q from=%q body=%q", gotTo, gotFrom, gotBody)
	}

	// Verify Twilio API error parsing.
	err := SendTwilioSMS(context.Background(), cfg, "+14155550000", "Hello")
	if err == nil || !strings.Contains(err.Error(), "21211") || !strings.Contains(err.Error(), "Invalid To phone number") {
		t.Fatalf("expected Twilio error with code 21211, got %v", err)
	}
}
