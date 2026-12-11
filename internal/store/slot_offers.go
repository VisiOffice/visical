package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/VisiOffice/visical/internal/core"
)

const slotOfferCols = `
	id, account_id, token, event_type_id, title, description, duration_min, timezone,
	windows_json, conferencing, location, calendar_id, attendees_json, invitee_name, invitee_email,
	questions_json, link_style, date_format, ignore_all_conflicts, ignore_internal_conflicts,
	ignore_flexible_meetings, check_conflict_calendar_ids_json, create_holds, hold_title,
	hold_color, hold_busy, hold_attendees_json, hold_event_ids_json, status,
	booked_event_id, booked_start_utc, booked_end_utc, booked_by_name, booked_by_email,
	booked_at, expires_at, created_at, updated_at`

func scanSlotOffer(row interface{ Scan(dest ...any) error }) (*SlotOffer, error) {
	var o SlotOffer
	var winJ, attJ, qJ, chkCalJ, holdAttJ, holdIDsJ string
	var ignAll, ignInt, ignFlex, crHolds int
	if err := row.Scan(
		&o.ID, &o.AccountID, &o.Token, &o.EventTypeID, &o.Title, &o.Description, &o.DurationMin, &o.Timezone,
		&winJ, &o.Conferencing, &o.Location, &o.CalendarID, &attJ, &o.InviteeName, &o.InviteeEmail,
		&qJ, &o.LinkStyle, &o.DateFormat, &ignAll, &ignInt,
		&ignFlex, &chkCalJ, &crHolds, &o.HoldTitle,
		&o.HoldColor, &o.HoldBusy, &holdAttJ, &holdIDsJ, &o.Status,
		&o.BookedEventID, &o.BookedStartUTC, &o.BookedEndUTC, &o.BookedByName, &o.BookedByEmail,
		&o.BookedAt, &o.ExpiresAt, &o.CreatedAt, &o.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	o.IgnoreAllConflicts = ignAll != 0
	o.IgnoreInternalConflicts = ignInt != 0
	o.IgnoreFlexibleMeetings = ignFlex != 0
	o.CreateHolds = crHolds != 0

	_ = json.Unmarshal([]byte(winJ), &o.Windows)
	if o.Windows == nil {
		o.Windows = []core.Interval{}
	}
	_ = json.Unmarshal([]byte(attJ), &o.Attendees)
	if o.Attendees == nil {
		o.Attendees = []EventAttendee{}
	}
	_ = json.Unmarshal([]byte(qJ), &o.Questions)
	if o.Questions == nil {
		o.Questions = []Question{}
	}
	_ = json.Unmarshal([]byte(chkCalJ), &o.CheckConflictCalendarIDs)
	if o.CheckConflictCalendarIDs == nil {
		o.CheckConflictCalendarIDs = []string{}
	}
	_ = json.Unmarshal([]byte(holdAttJ), &o.HoldAttendees)
	if o.HoldAttendees == nil {
		o.HoldAttendees = []EventAttendee{}
	}
	_ = json.Unmarshal([]byte(holdIDsJ), &o.HoldEventIDs)
	if o.HoldEventIDs == nil {
		o.HoldEventIDs = []string{}
	}
	return &o, nil
}

func newSlotOfferToken(durationMin int) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	if durationMin <= 0 {
		durationMin = 30
	}
	return fmt.Sprintf("%d-min-%s", durationMin, hex.EncodeToString(b[:])[:6])
}

func (s *SQLiteStore) CreateSlotOffer(ctx context.Context, o *SlotOffer, actor Actor) error {
	if o.ID == "" {
		o.ID = NewID("so")
	}
	if o.DurationMin <= 0 {
		o.DurationMin = 30
	}
	if o.Token == "" {
		o.Token = newSlotOfferToken(o.DurationMin)
	}
	if o.Timezone == "" {
		o.Timezone = "UTC"
	}
	if o.LinkStyle == "" {
		o.LinkStyle = "plaintext_url"
	}
	if o.DateFormat == "" {
		o.DateFormat = "default"
	}
	if o.HoldTitle == "" {
		o.HoldTitle = "Hold"
	}
	if o.HoldColor == "" {
		o.HoldColor = "#0ea5e9"
	}
	if o.HoldBusy == "" {
		o.HoldBusy = "free"
	}
	if o.Status == "" {
		o.Status = SlotOfferOpen
	}
	if o.Windows == nil {
		o.Windows = []core.Interval{}
	}
	if o.Attendees == nil {
		o.Attendees = []EventAttendee{}
	}
	if o.Questions == nil {
		o.Questions = []Question{}
	}
	if o.CheckConflictCalendarIDs == nil {
		o.CheckConflictCalendarIDs = []string{}
	}
	if o.HoldAttendees == nil {
		o.HoldAttendees = []EventAttendee{}
	}
	if o.HoldEventIDs == nil {
		o.HoldEventIDs = []string{}
	}

	now := NowUnix()
	o.CreatedAt = now
	o.UpdatedAt = now

	winJ, _ := json.Marshal(o.Windows)
	attJ, _ := json.Marshal(o.Attendees)
	qJ, _ := json.Marshal(o.Questions)
	chkCalJ, _ := json.Marshal(o.CheckConflictCalendarIDs)
	holdAttJ, _ := json.Marshal(o.HoldAttendees)
	holdIDsJ, _ := json.Marshal(o.HoldEventIDs)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO slot_offers(
			id, account_id, token, event_type_id, title, description, duration_min, timezone,
			windows_json, conferencing, location, calendar_id, attendees_json, invitee_name, invitee_email,
			questions_json, link_style, date_format, ignore_all_conflicts, ignore_internal_conflicts,
			ignore_flexible_meetings, check_conflict_calendar_ids_json, create_holds, hold_title,
			hold_color, hold_busy, hold_attendees_json, hold_event_ids_json, status,
			booked_event_id, booked_start_utc, booked_end_utc, booked_by_name, booked_by_email,
			booked_at, expires_at, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?
		)`,
		o.ID, o.AccountID, o.Token, o.EventTypeID, o.Title, o.Description, o.DurationMin, o.Timezone,
		string(winJ), o.Conferencing, o.Location, o.CalendarID, string(attJ), o.InviteeName, o.InviteeEmail,
		string(qJ), o.LinkStyle, o.DateFormat, boolInt(o.IgnoreAllConflicts), boolInt(o.IgnoreInternalConflicts),
		boolInt(o.IgnoreFlexibleMeetings), string(chkCalJ), boolInt(o.CreateHolds), o.HoldTitle,
		o.HoldColor, o.HoldBusy, string(holdAttJ), string(holdIDsJ), o.Status,
		o.BookedEventID, o.BookedStartUTC, o.BookedEndUTC, o.BookedByName, o.BookedByEmail,
		o.BookedAt, o.ExpiresAt, o.CreatedAt, o.UpdatedAt,
	)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "slot_offer", o.ID, "create", nil, o); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListSlotOffers(ctx context.Context, accountID, status string, limit int) ([]SlotOffer, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `SELECT ` + slotOfferCols + ` FROM slot_offers WHERE account_id = ?`
	args := []any{accountID}
	if status != "" && status != "all" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SlotOffer{}
	for rows.Next() {
		o, err := scanSlotOffer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetSlotOfferByID(ctx context.Context, id string) (*SlotOffer, error) {
	return scanSlotOffer(s.queryRow(ctx, `SELECT `+slotOfferCols+` FROM slot_offers WHERE id = ?`, id))
}

func (s *SQLiteStore) GetSlotOfferByToken(ctx context.Context, token string) (*SlotOffer, error) {
	return scanSlotOffer(s.queryRow(ctx, `SELECT `+slotOfferCols+` FROM slot_offers WHERE token = ?`, token))
}

func (s *SQLiteStore) UpdateSlotOfferHoldIDs(ctx context.Context, id string, holdIDs []string) error {
	if holdIDs == nil {
		holdIDs = []string{}
	}
	b, _ := json.Marshal(holdIDs)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `UPDATE slot_offers SET hold_event_ids_json = ?, updated_at = ? WHERE id = ?`, string(b), NowUnix(), id)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// BookSlotOfferAtomic transitions an open, non-expired slot offer to booked atomically.
// Returns true iff this caller won the booking race.
func (s *SQLiteStore) BookSlotOfferAtomic(ctx context.Context, id, bookedEventID string, startUTC, endUTC int64, inviteeName, inviteeEmail string, nowUTC int64) (bool, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return false, err
	}
	res, err := s.txExec(ctx, tx, `
		UPDATE slot_offers
		SET status = ?, booked_event_id = ?, booked_start_utc = ?, booked_end_utc = ?,
		    booked_by_name = ?, booked_by_email = ?, booked_at = ?, updated_at = ?
		WHERE id = ? AND status = ? AND (expires_at = 0 OR expires_at > ?)`,
		SlotOfferBooked, bookedEventID, startUTC, endUTC,
		inviteeName, inviteeEmail, nowUTC, nowUTC,
		id, SlotOfferOpen, nowUTC)
	if err != nil {
		s.rollbackImmediate(tx)
		return false, err
	}
	n, _ := res.RowsAffected()
	if err := s.commitImmediate(tx); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *SQLiteStore) SetSlotOfferBookedEventID(ctx context.Context, id, bookedEventID string) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `UPDATE slot_offers SET booked_event_id = ?, updated_at = ? WHERE id = ?`, bookedEventID, NowUnix(), id)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ReleaseSlotOffer(ctx context.Context, id, accountID string, actor Actor) (*SlotOffer, error) {
	before, err := s.GetSlotOfferByID(ctx, id)
	if err != nil || before.AccountID != accountID {
		return nil, ErrNotFound
	}
	now := NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	_, err = s.txExec(ctx, tx, `
		UPDATE slot_offers
		SET status = CASE WHEN status = ? THEN ? ELSE status END,
		    hold_event_ids_json = '[]',
		    updated_at = ?
		WHERE id = ? AND account_id = ?`,
		SlotOfferOpen, SlotOfferReleased, now, id, accountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "slot_offer", id, "release", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return before, nil
}
