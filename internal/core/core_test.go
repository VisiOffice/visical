package core

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestWASMCoreBasicAndDST(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)

	// America/Chicago spring-forward weekend: Sat 2026-03-07 (CST -6) -> Sun 2026-03-08 (CDT -5).
	start := time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)

	req := Request{
		RangeStart:   start,
		RangeEnd:     end,
		Now:          start,
		HostTimezone: "America/Chicago",
		DurationMin:  60,
		StepMin:      60,
		Weekly: []WeeklyWindow{
			{Weekday: 6, StartMin: 9 * 60, EndMin: 11 * 60}, // Sat 9-11 CST = 15:00Z, 16:00Z
			{Weekday: 0, StartMin: 9 * 60, EndMin: 11 * 60}, // Sun 9-11 CDT = 14:00Z, 15:00Z
		},
		Busy: []Interval{
			// Block Sat 10:00-11:00 CST (16:00Z-17:00Z)
			{StartUTC: time.Date(2026, 3, 7, 16, 0, 0, 0, time.UTC).Unix(), EndUTC: time.Date(2026, 3, 7, 17, 0, 0, 0, time.UTC).Unix()},
		},
	}

	slots, err := eng.ComputeSlots(ctx, req)
	if err != nil {
		t.Fatalf("ComputeSlots: %v", err)
	}
	if len(slots) != 3 {
		t.Fatalf("got %d slots, want 3: %+v", len(slots), slots)
	}

	want := []time.Time{
		time.Date(2026, 3, 7, 15, 0, 0, 0, time.UTC), // Sat 09:00 CST
		time.Date(2026, 3, 8, 14, 0, 0, 0, time.UTC), // Sun 09:00 CDT
		time.Date(2026, 3, 8, 15, 0, 0, 0, time.UTC), // Sun 10:00 CDT
	}
	for i, w := range want {
		if slots[i].StartUTC != w.Unix() {
			t.Errorf("slot[%d]: got %s, want %s", i, time.Unix(slots[i].StartUTC, 0).UTC(), w)
		}
	}

	// Verify IsSlotAvailable agrees on every shown slot and rejects the busy slot.
	for _, s := range slots {
		ok, err := eng.IsSlotAvailable(ctx, req, time.Unix(s.StartUTC, 0), time.Unix(s.EndUTC, 0))
		if err != nil || !ok {
			t.Fatalf("expected shown slot %+v to be bookable (ok=%v, err=%v)", s, ok, err)
		}
	}
	ok, err := eng.IsSlotAvailable(ctx, req, time.Date(2026, 3, 7, 16, 0, 0, 0, time.UTC), time.Date(2026, 3, 7, 17, 0, 0, 0, time.UTC))
	if err != nil || ok {
		t.Fatalf("expected busy slot to be rejected (ok=%v, err=%v)", ok, err)
	}
}

func TestWASMCoreConcurrent(t *testing.T) {
	ctx := context.Background()
	eng, err := NewEngine(ctx)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close(ctx)

	start := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	req := Request{
		RangeStart:   start,
		RangeEnd:     end,
		Now:          start,
		HostTimezone: "UTC",
		DurationMin:  30,
		Weekly:       []WeeklyWindow{{Weekday: 3, StartMin: 9 * 60, EndMin: 12 * 60}},
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots, err := eng.ComputeSlots(ctx, req)
			if err != nil {
				errs <- err
				return
			}
			if len(slots) != 6 {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent ComputeSlots failed: %v", err)
	}
}
