package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VisiOffice/visical/internal/core"
)

func TestSQLiteAtomicNoDoubleBookingAndUndo(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer st.Close()

	acc := &Account{
		Issuer:   "local",
		Subject:  "owner",
		Slug:     "robert",
		Email:    "robert@example.com",
		Name:     "Robert",
		Timezone: "America/Chicago",
		IsOwner:  true,
	}
	if err := st.CreateAccount(ctx, acc); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	actor := Actor{Type: "host", ID: acc.ID, AccountID: acc.ID}

	sch := &Schedule{
		OwnerType: OwnerAccount,
		OwnerID:   acc.ID,
		Name:      "Work",
		Timezone:  "America/Chicago",
		IsDefault: true,
		Weekly:    []core.WeeklyWindow{{Weekday: 3, StartMin: 9 * 60, EndMin: 17 * 60}},
	}
	if err := st.CreateSchedule(ctx, sch, actor); err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}

	et := &EventType{
		OwnerType:   OwnerAccount,
		OwnerID:     acc.ID,
		ScheduleID:  sch.ID,
		Slug:        "30min",
		Name:        "30 Min Chat",
		DurationMin: 30,
		Active:      true,
	}
	if err := st.CreateEventType(ctx, et, actor); err != nil {
		t.Fatalf("CreateEventType: %v", err)
	}

	// Race 10 concurrent goroutines to book the exact same slot.
	slotStart := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC).Unix()
	slotEnd := slotStart + 1800
	nowUTC := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC).Unix()

	var succeeded int32
	var conflicts int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := &Booking{
				EventTypeID:     et.ID,
				OwnerType:       OwnerAccount,
				OwnerID:         acc.ID,
				StartUTC:        slotStart,
				EndUTC:          slotEnd,
				HostTimezone:    "America/Chicago",
				InviteeTimezone: "UTC",
				Status:          BookingConfirmed,
			}
			err := st.CreateBookingAtomic(ctx, b, []Attendee{{Name: "Alice", Email: "alice@example.com"}}, 0, 0, nowUTC, nil, actor)
			if err == nil {
				atomic.AddInt32(&succeeded, 1)
			} else if errors.Is(err, ErrSlotConflict) {
				atomic.AddInt32(&conflicts, 1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if succeeded != 1 || conflicts != 9 {
		t.Fatalf("race result: succeeded=%d conflicts=%d, want 1 and 9", succeeded, conflicts)
	}

	// Verify config update + audit undo restores previous EventType name.
	et.Name = "Renamed By Agent"
	if err := st.UpdateEventType(ctx, et, Actor{Type: "token", ID: "tok_1", AccountID: acc.ID}); err != nil {
		t.Fatalf("UpdateEventType: %v", err)
	}
	audits, err := st.ListAudit(ctx, acc.ID, 10)
	if err != nil || len(audits) == 0 {
		t.Fatalf("ListAudit: %v (len=%d)", err, len(audits))
	}
	var updateAuditID string
	for _, a := range audits {
		if a.EntityType == "event_type" && a.Action == "update" {
			updateAuditID = a.ID
			break
		}
	}
	if updateAuditID == "" {
		t.Fatalf("expected event_type update audit entry")
	}
	if _, err := st.UndoAudit(ctx, updateAuditID, acc.ID, actor); err != nil {
		t.Fatalf("UndoAudit: %v", err)
	}
	restored, err := st.GetEventTypeByID(ctx, et.ID)
	if err != nil {
		t.Fatalf("GetEventTypeByID: %v", err)
	}
	if restored.Name != "30 Min Chat" {
		t.Fatalf("expected restored name '30 Min Chat', got %q", restored.Name)
	}
}

func TestPostgresRebind(t *testing.T) {
	pg := &SQLiteStore{dialect: dialectPostgres}
	got := pg.rebind(`SELECT * FROM bookings WHERE owner_type = ? AND notes != '?' AND start_utc < ?`)
	want := `SELECT * FROM bookings WHERE owner_type = $1 AND notes != '?' AND start_utc < $2`
	if got != want {
		t.Fatalf("rebind:\ngot:  %s\nwant: %s", got, want)
	}
}
