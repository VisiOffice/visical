package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const nativeCalCols = `id, account_id, name, color, timezone, is_default, visible, check_conflicts, feed_token, created_at, updated_at`

func scanNativeCalendar(row interface{ Scan(dest ...any) error }) (*NativeCalendar, error) {
	var c NativeCalendar
	var isDef, vis, chk int
	if err := row.Scan(
		&c.ID, &c.AccountID, &c.Name, &c.Color, &c.Timezone,
		&isDef, &vis, &chk, &c.FeedToken, &c.CreatedAt, &c.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.IsDefault = isDef != 0
	c.Visible = vis != 0
	c.CheckConflicts = chk != 0
	return &c, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *SQLiteStore) EnsureDefaultNativeCalendar(ctx context.Context, accountID, timezone string) (*NativeCalendar, error) {
	existing, err := s.ListNativeCalendars(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		for i := range existing {
			if existing[i].IsDefault {
				return &existing[i], nil
			}
		}
		return &existing[0], nil
	}
	if timezone == "" {
		timezone = "UTC"
	}
	cal := &NativeCalendar{
		AccountID:      accountID,
		Name:           "Personal",
		Color:          "#14b8a6",
		Timezone:       timezone,
		IsDefault:      true,
		Visible:        true,
		CheckConflicts: true,
	}
	actor := Actor{Type: "system", ID: "calendar_init", AccountID: accountID}
	if err := s.CreateNativeCalendar(ctx, cal, actor); err != nil {
		return nil, err
	}
	return cal, nil
}

func (s *SQLiteStore) CreateNativeCalendar(ctx context.Context, cal *NativeCalendar, actor Actor) error {
	if cal.ID == "" {
		cal.ID = NewID("ncal")
	}
	if cal.Color == "" {
		cal.Color = "#14b8a6"
	}
	if cal.Timezone == "" {
		cal.Timezone = "UTC"
	}
	if cal.FeedToken == "" {
		cal.FeedToken = "ics_" + NewSecretToken()[:36]
	}
	now := NowUnix()
	cal.CreatedAt = now
	cal.UpdatedAt = now

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO native_calendars(id, account_id, name, color, timezone, is_default, visible, check_conflicts, feed_token, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cal.ID, cal.AccountID, cal.Name, cal.Color, cal.Timezone,
		boolInt(cal.IsDefault), boolInt(cal.Visible), boolInt(cal.CheckConflicts),
		cal.FeedToken, cal.CreatedAt, cal.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "native_calendar", cal.ID, "create", nil, cal); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListNativeCalendars(ctx context.Context, accountID string) ([]NativeCalendar, error) {
	rows, err := s.query(ctx, `SELECT `+nativeCalCols+` FROM native_calendars WHERE account_id = ? ORDER BY is_default DESC, created_at ASC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NativeCalendar{}
	for rows.Next() {
		c, err := scanNativeCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetNativeCalendarByID(ctx context.Context, id string) (*NativeCalendar, error) {
	return scanNativeCalendar(s.queryRow(ctx, `SELECT `+nativeCalCols+` FROM native_calendars WHERE id = ?`, id))
}

func (s *SQLiteStore) GetNativeCalendarByFeedToken(ctx context.Context, token string) (*NativeCalendar, error) {
	return scanNativeCalendar(s.queryRow(ctx, `SELECT `+nativeCalCols+` FROM native_calendars WHERE feed_token = ?`, token))
}

func (s *SQLiteStore) UpdateNativeCalendar(ctx context.Context, cal *NativeCalendar, actor Actor) error {
	before, err := s.GetNativeCalendarByID(ctx, cal.ID)
	if err != nil {
		return err
	}
	cal.UpdatedAt = NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		UPDATE native_calendars
		SET name = ?, color = ?, timezone = ?, is_default = ?, visible = ?, check_conflicts = ?, feed_token = ?, updated_at = ?
		WHERE id = ? AND account_id = ?`,
		cal.Name, cal.Color, cal.Timezone, boolInt(cal.IsDefault), boolInt(cal.Visible),
		boolInt(cal.CheckConflicts), cal.FeedToken, cal.UpdatedAt, cal.ID, cal.AccountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "native_calendar", cal.ID, "update", before, cal); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteNativeCalendar(ctx context.Context, id, accountID string, actor Actor) error {
	before, err := s.GetNativeCalendarByID(ctx, id)
	if err != nil || before.AccountID != accountID {
		return ErrNotFound
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM calendar_events WHERE calendar_source = 'native' AND calendar_id = ? AND account_id = ?`, id, accountID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM native_calendars WHERE id = ? AND account_id = ?`, id, accountID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "native_calendar", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Unified Calendar Events ---

const calEventCols = `id, account_id, calendar_source, calendar_id, external_event_id, etag, title, description, location, meeting_url, start_utc, end_utc, all_day, timezone, rrule, exdates_json, recurrence_id, status, busy, organizer_name, organizer_email, attendees_json, rsvp_status, booking_id, color, sequence, dtstamp_utc, created_at, updated_at`

func scanCalendarEvent(row interface{ Scan(dest ...any) error }) (*CalendarEvent, error) {
	var ev CalendarEvent
	var allDay int
	var exj, attj string
	if err := row.Scan(
		&ev.ID, &ev.AccountID, &ev.CalendarSource, &ev.CalendarID, &ev.ExternalEventID, &ev.ETag,
		&ev.Title, &ev.Description, &ev.Location, &ev.MeetingURL, &ev.StartUTC, &ev.EndUTC,
		&allDay, &ev.Timezone, &ev.RRule, &exj, &ev.RecurrenceID, &ev.Status, &ev.Busy,
		&ev.OrganizerName, &ev.OrganizerEmail, &attj, &ev.RSVPStatus, &ev.BookingID, &ev.Color,
		&ev.Sequence, &ev.DTStampUTC, &ev.CreatedAt, &ev.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	ev.AllDay = allDay != 0
	_ = json.Unmarshal([]byte(exj), &ev.ExDates)
	if ev.ExDates == nil {
		ev.ExDates = []int64{}
	}
	_ = json.Unmarshal([]byte(attj), &ev.Attendees)
	if ev.Attendees == nil {
		ev.Attendees = []EventAttendee{}
	}
	return &ev, nil
}

func (s *SQLiteStore) CreateCalendarEvent(ctx context.Context, ev *CalendarEvent, actor Actor) error {
	if ev.ID == "" {
		ev.ID = NewID("cev")
	}
	if ev.CalendarSource == "" {
		ev.CalendarSource = "native"
	}
	if ev.Timezone == "" {
		ev.Timezone = "UTC"
	}
	if ev.Status == "" {
		ev.Status = "confirmed"
	}
	if ev.Busy == "" {
		ev.Busy = "busy"
	}
	if ev.RSVPStatus == "" {
		ev.RSVPStatus = "accepted"
	}
	if ev.ExDates == nil {
		ev.ExDates = []int64{}
	}
	if ev.Attendees == nil {
		ev.Attendees = []EventAttendee{}
	}
	now := NowUnix()
	ev.CreatedAt = now
	ev.UpdatedAt = now
	exj, _ := json.Marshal(ev.ExDates)
	attj, _ := json.Marshal(ev.Attendees)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO calendar_events(id, account_id, calendar_source, calendar_id, external_event_id, etag, title, description, location, meeting_url, start_utc, end_utc, all_day, timezone, rrule, exdates_json, recurrence_id, status, busy, organizer_name, organizer_email, attendees_json, rsvp_status, booking_id, color, sequence, dtstamp_utc, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.AccountID, ev.CalendarSource, ev.CalendarID, ev.ExternalEventID, ev.ETag,
		ev.Title, ev.Description, ev.Location, ev.MeetingURL, ev.StartUTC, ev.EndUTC,
		boolInt(ev.AllDay), ev.Timezone, ev.RRule, string(exj), ev.RecurrenceID, ev.Status, ev.Busy,
		ev.OrganizerName, ev.OrganizerEmail, string(attj), ev.RSVPStatus, ev.BookingID, ev.Color,
		ev.Sequence, ev.DTStampUTC, ev.CreatedAt, ev.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "calendar_event", ev.ID, "create", nil, ev); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) GetCalendarEventByID(ctx context.Context, id string) (*CalendarEvent, error) {
	return scanCalendarEvent(s.queryRow(ctx, `SELECT `+calEventCols+` FROM calendar_events WHERE id = ?`, id))
}

// ListCalendarEventsInRange returns all single events overlapping [rangeStartUTC, rangeEndUTC)
// PLUS all recurring master events (rrule != '') starting before rangeEndUTC so the caller can expand RRULEs.
func (s *SQLiteStore) ListCalendarEventsInRange(ctx context.Context, accountID, calendarID string, rangeStartUTC, rangeEndUTC int64) ([]CalendarEvent, error) {
	query := `
		SELECT ` + calEventCols + ` FROM calendar_events
		WHERE account_id = ?
		  AND (
		    (rrule = '' AND start_utc < ? AND end_utc > ?)
		    OR (rrule != '' AND start_utc < ?)
		  )`
	args := []any{accountID, rangeEndUTC, rangeStartUTC, rangeEndUTC}
	if calendarID != "" {
		query += ` AND calendar_id = ?`
		args = append(args, calendarID)
	}
	query += ` ORDER BY start_utc ASC`

	rows, err := s.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CalendarEvent{}
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ListCalendarEventsByCalendar(ctx context.Context, calendarID string) ([]CalendarEvent, error) {
	rows, err := s.query(ctx, `
		SELECT `+calEventCols+` FROM calendar_events
		WHERE calendar_id = ? AND status != 'cancelled'
		ORDER BY start_utc ASC`, calendarID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CalendarEvent{}
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) UpdateCalendarEvent(ctx context.Context, ev *CalendarEvent, actor Actor) error {
	before, err := s.GetCalendarEventByID(ctx, ev.ID)
	if err != nil {
		return err
	}
	if ev.ExDates == nil {
		ev.ExDates = []int64{}
	}
	if ev.Attendees == nil {
		ev.Attendees = []EventAttendee{}
	}
	ev.UpdatedAt = NowUnix()
	exj, _ := json.Marshal(ev.ExDates)
	attj, _ := json.Marshal(ev.Attendees)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		UPDATE calendar_events
		SET calendar_id = ?, etag = ?, title = ?, description = ?, location = ?, meeting_url = ?,
		    start_utc = ?, end_utc = ?, all_day = ?, timezone = ?, rrule = ?, exdates_json = ?,
		    recurrence_id = ?, status = ?, busy = ?, organizer_name = ?, organizer_email = ?,
		    attendees_json = ?, rsvp_status = ?, color = ?, sequence = ?, dtstamp_utc = ?, updated_at = ?
		WHERE id = ? AND account_id = ?`,
		ev.CalendarID, ev.ETag, ev.Title, ev.Description, ev.Location, ev.MeetingURL,
		ev.StartUTC, ev.EndUTC, boolInt(ev.AllDay), ev.Timezone, ev.RRule, string(exj),
		ev.RecurrenceID, ev.Status, ev.Busy, ev.OrganizerName, ev.OrganizerEmail,
		string(attj), ev.RSVPStatus, ev.Color, ev.Sequence, ev.DTStampUTC, ev.UpdatedAt, ev.ID, ev.AccountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "calendar_event", ev.ID, "update", before, ev); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteCalendarEvent(ctx context.Context, id, accountID string, actor Actor) error {
	before, err := s.GetCalendarEventByID(ctx, id)
	if err != nil || before.AccountID != accountID {
		return ErrNotFound
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM calendar_events WHERE id = ? AND account_id = ?`, id, accountID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "calendar_event", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// UpsertSyncedCalendarEvent inserts or updates a provider-synced event keyed by
// (account_id, calendar_source, calendar_id, external_event_id).
func (s *SQLiteStore) UpsertSyncedCalendarEvent(ctx context.Context, ev *CalendarEvent) error {
	if ev.ExternalEventID == "" || ev.CalendarSource == "" || ev.CalendarID == "" {
		return errors.New("external_event_id, calendar_source, and calendar_id required")
	}
	if ev.Timezone == "" {
		ev.Timezone = "UTC"
	}
	if ev.Status == "" {
		ev.Status = "confirmed"
	}
	if ev.Busy == "" {
		ev.Busy = "busy"
	}
	if ev.RSVPStatus == "" {
		ev.RSVPStatus = "accepted"
	}
	if ev.ExDates == nil {
		ev.ExDates = []int64{}
	}
	if ev.Attendees == nil {
		ev.Attendees = []EventAttendee{}
	}
	now := NowUnix()
	exj, _ := json.Marshal(ev.ExDates)
	attj, _ := json.Marshal(ev.Attendees)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}

	var existingID string
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT id FROM calendar_events
		WHERE account_id = ? AND calendar_source = ? AND calendar_id = ? AND external_event_id = ?`),
		ev.AccountID, ev.CalendarSource, ev.CalendarID, ev.ExternalEventID).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.rollbackImmediate(tx)
		return err
	}

	if existingID != "" {
		ev.ID = existingID
		ev.UpdatedAt = now
		_, err = s.txExec(ctx, tx, `
			UPDATE calendar_events
			SET etag = ?, title = ?, description = ?, location = ?, meeting_url = ?,
			    start_utc = ?, end_utc = ?, all_day = ?, timezone = ?, rrule = ?, exdates_json = ?,
			    recurrence_id = ?, status = ?, busy = ?, organizer_name = ?, organizer_email = ?,
			    attendees_json = ?, rsvp_status = ?, color = CASE WHEN ? != '' THEN ? ELSE color END,
			    sequence = ?, dtstamp_utc = ?, updated_at = ?
			WHERE id = ?`,
			ev.ETag, ev.Title, ev.Description, ev.Location, ev.MeetingURL,
			ev.StartUTC, ev.EndUTC, boolInt(ev.AllDay), ev.Timezone, ev.RRule, string(exj),
			ev.RecurrenceID, ev.Status, ev.Busy, ev.OrganizerName, ev.OrganizerEmail,
			string(attj), ev.RSVPStatus, ev.Color, ev.Color, ev.Sequence, ev.DTStampUTC, ev.UpdatedAt, existingID)
	} else {
		if ev.ID == "" {
			ev.ID = NewID("cev")
		}
		ev.CreatedAt = now
		ev.UpdatedAt = now
		_, err = s.txExec(ctx, tx, `
			INSERT INTO calendar_events(id, account_id, calendar_source, calendar_id, external_event_id, etag, title, description, location, meeting_url, start_utc, end_utc, all_day, timezone, rrule, exdates_json, recurrence_id, status, busy, organizer_name, organizer_email, attendees_json, rsvp_status, booking_id, color, sequence, dtstamp_utc, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ev.ID, ev.AccountID, ev.CalendarSource, ev.CalendarID, ev.ExternalEventID, ev.ETag,
			ev.Title, ev.Description, ev.Location, ev.MeetingURL, ev.StartUTC, ev.EndUTC,
			boolInt(ev.AllDay), ev.Timezone, ev.RRule, string(exj), ev.RecurrenceID, ev.Status, ev.Busy,
			ev.OrganizerName, ev.OrganizerEmail, string(attj), ev.RSVPStatus, ev.BookingID, ev.Color,
			ev.Sequence, ev.DTStampUTC, ev.CreatedAt, ev.UpdatedAt)
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteSyncedCalendarEventByExternalID(ctx context.Context, accountID, calendarSource, calendarID, externalEventID string) error {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `
		DELETE FROM calendar_events
		WHERE account_id = ? AND calendar_source = ? AND calendar_id = ? AND external_event_id = ?`,
		accountID, calendarSource, calendarID, externalEventID)
	return err
}

func (s *SQLiteStore) DeleteSyncedEventsForCalendar(ctx context.Context, accountID, calendarSource, calendarID string) error {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `
		DELETE FROM calendar_events
		WHERE account_id = ? AND calendar_source = ? AND calendar_id = ?`,
		accountID, calendarSource, calendarID)
	return err
}

func (s *SQLiteStore) FindCalendarEventsByExternalKey(ctx context.Context, accountID, externalKey string) ([]CalendarEvent, error) {
	rows, err := s.query(ctx, `
		SELECT `+calEventCols+`
		FROM calendar_events
		WHERE account_id = ? AND external_event_id = ?
		ORDER BY updated_at DESC`, accountID, externalKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CalendarEvent{}
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}
