package calrrule_test

import (
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/calrrule"
)

func TestWeeklyByDayAndExDates(t *testing.T) {
	// Monday Dec 7, 2026 09:00 America/Chicago (UTC-6 -> 15:00 UTC)
	loc, _ := time.LoadLocation("America/Chicago")
	start := time.Date(2026, 12, 7, 9, 0, 0, 0, loc)
	end := start.Add(30 * time.Minute)
	winStart := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	winEnd := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

	// Exclude Wednesday Dec 9 occurrence
	wedEx := time.Date(2026, 12, 9, 9, 0, 0, 0, loc).UTC().Unix()

	insts, err := calrrule.Expand(start.UTC().Unix(), end.UTC().Unix(), "America/Chicago", "FREQ=WEEKLY;BYDAY=MO,WE,FR", []int64{wedEx}, winStart.Unix(), winEnd.Unix())
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(insts) != 2 {
		t.Fatalf("expected 2 instances (Mon & Fri after excluding Wed), got %d: %+v", len(insts), insts)
	}
	if time.Unix(insts[0].StartUTC, 0).In(loc).Weekday() != time.Monday || time.Unix(insts[1].StartUTC, 0).In(loc).Weekday() != time.Friday {
		t.Fatalf("unexpected weekdays: %+v", insts)
	}
}

func TestDSTPreservesWallClockTime(t *testing.T) {
	// Weekly Monday 9:00 AM America/Chicago spanning Spring Forward (March 8, 2026: CST UTC-6 -> CDT UTC-5)
	loc, _ := time.LoadLocation("America/Chicago")
	start := time.Date(2026, 3, 2, 9, 0, 0, 0, loc) // CST (15:00 UTC)
	end := start.Add(time.Hour)
	winStart := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	winEnd := time.Date(2026, 3, 17, 0, 0, 0, 0, time.UTC)

	insts, err := calrrule.Expand(start.UTC().Unix(), end.UTC().Unix(), "America/Chicago", "FREQ=WEEKLY;COUNT=3", nil, winStart.Unix(), winEnd.Unix())
	if err != nil {
		t.Fatalf("Expand DST: %v", err)
	}
	if len(insts) != 3 {
		t.Fatalf("expected 3 instances, got %d", len(insts))
	}
	// Mar 2 -> 09:00 CST (15:00 UTC); Mar 9 & Mar 16 -> 09:00 CDT (14:00 UTC)
	for i, inst := range insts {
		local := time.Unix(inst.StartUTC, 0).In(loc)
		if local.Hour() != 9 || local.Minute() != 0 {
			t.Fatalf("instance %d drifted from 09:00 local: %s", i, local)
		}
	}
	if time.Unix(insts[0].StartUTC, 0).UTC().Hour() != 15 || time.Unix(insts[1].StartUTC, 0).UTC().Hour() != 14 {
		t.Fatalf("expected UTC hour shift 15 -> 14 across DST, got %d -> %d",
			time.Unix(insts[0].StartUTC, 0).UTC().Hour(), time.Unix(insts[1].StartUTC, 0).UTC().Hour())
	}
}

func TestMonthlyOrdinalByDayAndLastDay(t *testing.T) {
	// Last Friday of each month in 2026
	start := time.Date(2026, 1, 30, 16, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	insts, err := calrrule.Expand(start.Unix(), end.Unix(), "UTC", "FREQ=MONTHLY;BYDAY=-1FR;COUNT=3", nil,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix(),
		time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC).Unix())
	if err != nil {
		t.Fatalf("Expand monthly: %v", err)
	}
	if len(insts) != 3 {
		t.Fatalf("expected 3 monthly last-Friday occurrences, got %d", len(insts))
	}
	// Jan 30, Feb 27, Mar 27 2026
	wantDays := []string{"2026-01-30", "2026-02-27", "2026-03-27"}
	for i, want := range wantDays {
		got := time.Unix(insts[i].StartUTC, 0).UTC().Format("2006-01-02")
		if got != want {
			t.Fatalf("occurrence %d: want %s, got %s", i, want, got)
		}
	}
}

func TestValidateRejectsInvalidRRule(t *testing.T) {
	if err := calrrule.Validate("FREQ=HOURLY"); err == nil {
		t.Fatalf("expected unsupported FREQ error")
	}
	if err := calrrule.Validate("INTERVAL=2"); err == nil {
		t.Fatalf("expected missing FREQ error")
	}
	if err := calrrule.Validate("FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20270101T000000Z"); err != nil {
		t.Fatalf("expected valid RRULE, got %v", err)
	}
}
