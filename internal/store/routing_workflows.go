package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

func (s *SQLiteStore) CreateRoutingForm(ctx context.Context, form *RoutingForm, actor Actor) error {
	now := NowUnix()
	if form.ID == "" {
		form.ID = NewID("rf")
	}
	if form.Fields == nil {
		form.Fields = []RoutingField{}
	}
	if form.Rules == nil {
		form.Rules = []RoutingRule{}
	}
	form.CreatedAt = now
	form.UpdatedAt = now
	fieldsJSON, err := json.Marshal(form.Fields)
	if err != nil {
		return err
	}
	rulesJSON, err := json.Marshal(form.Rules)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO routing_forms (
			id, account_id, slug, name, description, fields_json, rules_json,
			fallback_action_type, fallback_action_target, active, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), form.ID, form.AccountID, form.Slug, form.Name, form.Description,
		string(fieldsJSON), string(rulesJSON), form.FallbackActionType, form.FallbackActionTarget,
		boolInt(form.Active), form.CreatedAt, form.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "routing_form", form.ID, "create", nil, form); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanRoutingForm(row interface{ Scan(dest ...any) error }) (*RoutingForm, error) {
	var f RoutingForm
	var fieldsJSON, rulesJSON string
	var active int
	if err := row.Scan(
		&f.ID, &f.AccountID, &f.Slug, &f.Name, &f.Description,
		&fieldsJSON, &rulesJSON, &f.FallbackActionType, &f.FallbackActionTarget,
		&active, &f.CreatedAt, &f.UpdatedAt,
	); err != nil {
		return nil, err
	}
	f.Active = active != 0
	_ = json.Unmarshal([]byte(fieldsJSON), &f.Fields)
	_ = json.Unmarshal([]byte(rulesJSON), &f.Rules)
	if f.Fields == nil {
		f.Fields = []RoutingField{}
	}
	if f.Rules == nil {
		f.Rules = []RoutingRule{}
	}
	return &f, nil
}

func (s *SQLiteStore) ListRoutingForms(ctx context.Context, accountID string) ([]RoutingForm, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, account_id, slug, name, description, fields_json, rules_json,
		       fallback_action_type, fallback_action_target, active, created_at, updated_at
		FROM routing_forms WHERE account_id = ? ORDER BY created_at DESC
	`), accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RoutingForm, 0)
	for rows.Next() {
		f, err := scanRoutingForm(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetRoutingFormByID(ctx context.Context, id string) (*RoutingForm, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, account_id, slug, name, description, fields_json, rules_json,
		       fallback_action_type, fallback_action_target, active, created_at, updated_at
		FROM routing_forms WHERE id = ?
	`), id)
	f, err := scanRoutingForm(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *SQLiteStore) GetRoutingFormByAccountSlug(ctx context.Context, accountID, slug string) (*RoutingForm, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, account_id, slug, name, description, fields_json, rules_json,
		       fallback_action_type, fallback_action_target, active, created_at, updated_at
		FROM routing_forms WHERE account_id = ? AND slug = ?
	`), accountID, slug)
	f, err := scanRoutingForm(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *SQLiteStore) UpdateRoutingForm(ctx context.Context, form *RoutingForm, actor Actor) error {
	before, err := s.GetRoutingFormByID(ctx, form.ID)
	if err != nil {
		return err
	}
	form.UpdatedAt = NowUnix()
	if form.Fields == nil {
		form.Fields = []RoutingField{}
	}
	if form.Rules == nil {
		form.Rules = []RoutingRule{}
	}
	fieldsJSON, _ := json.Marshal(form.Fields)
	rulesJSON, _ := json.Marshal(form.Rules)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		UPDATE routing_forms
		SET slug = ?, name = ?, description = ?, fields_json = ?, rules_json = ?,
		    fallback_action_type = ?, fallback_action_target = ?, active = ?, updated_at = ?
		WHERE id = ? AND account_id = ?
	`), form.Slug, form.Name, form.Description, string(fieldsJSON), string(rulesJSON),
		form.FallbackActionType, form.FallbackActionTarget, boolInt(form.Active), form.UpdatedAt,
		form.ID, form.AccountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "routing_form", form.ID, "update", before, form); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteRoutingForm(ctx context.Context, id, accountID string, actor Actor) error {
	before, err := s.GetRoutingFormByID(ctx, id)
	if err != nil || before.AccountID != accountID {
		return ErrNotFound
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM routing_forms WHERE id = ? AND account_id = ?`), id, accountID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "routing_form", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) CreateRoutingSubmission(ctx context.Context, sub *RoutingSubmission) error {
	if sub.ID == "" {
		sub.ID = NewID("rsub")
	}
	if sub.Answers == nil {
		sub.Answers = map[string]string{}
	}
	if sub.CreatedAt == 0 {
		sub.CreatedAt = NowUnix()
	}
	ansJSON, _ := json.Marshal(sub.Answers)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO routing_submissions (id, form_id, account_id, answers_json, matched_rule_id, action_type, action_target, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`), sub.ID, sub.FormID, sub.AccountID, string(ansJSON), sub.MatchedRuleID, sub.ActionType, sub.ActionTarget, sub.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListRoutingSubmissions(ctx context.Context, formID, accountID string, limit int) ([]RoutingSubmission, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, form_id, account_id, answers_json, matched_rule_id, action_type, action_target, created_at
		FROM routing_submissions
		WHERE form_id = ? AND account_id = ?
		ORDER BY created_at DESC LIMIT ?
	`), formID, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RoutingSubmission, 0)
	for rows.Next() {
		var sub RoutingSubmission
		var ansJSON string
		if err := rows.Scan(&sub.ID, &sub.FormID, &sub.AccountID, &ansJSON, &sub.MatchedRuleID, &sub.ActionType, &sub.ActionTarget, &sub.CreatedAt); err != nil {
			return nil, err
		}
		sub.Answers = map[string]string{}
		_ = json.Unmarshal([]byte(ansJSON), &sub.Answers)
		out = append(out, sub)
	}
	return out, rows.Err()
}

// --- Workflows ---

func scanWorkflow(row interface{ Scan(dest ...any) error }) (*Workflow, error) {
	var wf Workflow
	var active int
	var etJSON string
	if err := row.Scan(
		&wf.ID, &wf.AccountID, &wf.Name, &active, &wf.TriggerType, &wf.OffsetMin,
		&etJSON, &wf.ActionType, &wf.Subject, &wf.Body, &wf.WebhookURL, &wf.WebhookSecret,
		&wf.CreatedAt, &wf.UpdatedAt,
	); err != nil {
		return nil, err
	}
	wf.Active = active != 0
	_ = json.Unmarshal([]byte(etJSON), &wf.EventTypeIDs)
	if wf.EventTypeIDs == nil {
		wf.EventTypeIDs = []string{}
	}
	return &wf, nil
}

func (s *SQLiteStore) CreateWorkflow(ctx context.Context, wf *Workflow, actor Actor) error {
	now := NowUnix()
	if wf.ID == "" {
		wf.ID = NewID("wf")
	}
	if wf.EventTypeIDs == nil {
		wf.EventTypeIDs = []string{}
	}
	wf.CreatedAt = now
	wf.UpdatedAt = now
	etJSON, _ := json.Marshal(wf.EventTypeIDs)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO workflows (
			id, account_id, name, active, trigger_type, offset_min, event_type_ids_json,
			action_type, subject, body, webhook_url, webhook_secret, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), wf.ID, wf.AccountID, wf.Name, boolInt(wf.Active), wf.TriggerType, wf.OffsetMin,
		string(etJSON), wf.ActionType, wf.Subject, wf.Body, wf.WebhookURL, wf.WebhookSecret,
		wf.CreatedAt, wf.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "workflow", wf.ID, "create", nil, wf); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListWorkflows(ctx context.Context, accountID string) ([]Workflow, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, account_id, name, active, trigger_type, offset_min, event_type_ids_json,
		       action_type, subject, body, webhook_url, webhook_secret, created_at, updated_at
		FROM workflows WHERE account_id = ? ORDER BY created_at DESC
	`), accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Workflow, 0)
	for rows.Next() {
		wf, err := scanWorkflow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *wf)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetWorkflowByID(ctx context.Context, id string) (*Workflow, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, account_id, name, active, trigger_type, offset_min, event_type_ids_json,
		       action_type, subject, body, webhook_url, webhook_secret, created_at, updated_at
		FROM workflows WHERE id = ?
	`), id)
	wf, err := scanWorkflow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return wf, err
}

func (s *SQLiteStore) UpdateWorkflow(ctx context.Context, wf *Workflow, actor Actor) error {
	before, err := s.GetWorkflowByID(ctx, wf.ID)
	if err != nil {
		return err
	}
	wf.UpdatedAt = NowUnix()
	if wf.EventTypeIDs == nil {
		wf.EventTypeIDs = []string{}
	}
	etJSON, _ := json.Marshal(wf.EventTypeIDs)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		UPDATE workflows
		SET name = ?, active = ?, trigger_type = ?, offset_min = ?, event_type_ids_json = ?,
		    action_type = ?, subject = ?, body = ?, webhook_url = ?, webhook_secret = ?, updated_at = ?
		WHERE id = ? AND account_id = ?
	`), wf.Name, boolInt(wf.Active), wf.TriggerType, wf.OffsetMin, string(etJSON),
		wf.ActionType, wf.Subject, wf.Body, wf.WebhookURL, wf.WebhookSecret, wf.UpdatedAt,
		wf.ID, wf.AccountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "workflow", wf.ID, "update", before, wf); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteWorkflow(ctx context.Context, id, accountID string, actor Actor) error {
	before, err := s.GetWorkflowByID(ctx, id)
	if err != nil || before.AccountID != accountID {
		return ErrNotFound
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM workflows WHERE id = ? AND account_id = ?`), id, accountID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "workflow", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) CreateWorkflowRun(ctx context.Context, run *WorkflowRun) error {
	if run.ID == "" {
		run.ID = NewID("wfr")
	}
	if run.Status == "" {
		run.Status = "pending"
	}
	if run.CreatedAt == 0 {
		run.CreatedAt = NowUnix()
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO workflow_runs (
			id, workflow_id, account_id, booking_id, trigger_type, action_type,
			scheduled_for, status, attempts, last_error, executed_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), run.ID, run.WorkflowID, run.AccountID, run.BookingID, run.TriggerType, run.ActionType,
		run.ScheduledFor, run.Status, run.Attempts, run.LastError, run.ExecutedAt, run.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanWorkflowRun(row interface{ Scan(dest ...any) error }) (*WorkflowRun, error) {
	var r WorkflowRun
	if err := row.Scan(
		&r.ID, &r.WorkflowID, &r.AccountID, &r.BookingID, &r.TriggerType, &r.ActionType,
		&r.ScheduledFor, &r.Status, &r.Attempts, &r.LastError, &r.ExecutedAt, &r.CreatedAt,
	); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *SQLiteStore) ListDueWorkflowRuns(ctx context.Context, nowUTC int64, limit int) ([]WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, workflow_id, account_id, booking_id, trigger_type, action_type,
		       scheduled_for, status, attempts, last_error, executed_at, created_at
		FROM workflow_runs
		WHERE status = 'pending' AND scheduled_for <= ?
		ORDER BY scheduled_for ASC LIMIT ?
	`), nowUTC, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WorkflowRun, 0)
	for rows.Next() {
		r, err := scanWorkflowRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ListWorkflowRunsByAccount(ctx context.Context, accountID string, limit int) ([]WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, workflow_id, account_id, booking_id, trigger_type, action_type,
		       scheduled_for, status, attempts, last_error, executed_at, created_at
		FROM workflow_runs
		WHERE account_id = ?
		ORDER BY created_at DESC LIMIT ?
	`), accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WorkflowRun, 0)
	for rows.Next() {
		r, err := scanWorkflowRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) UpdateWorkflowRunStatus(ctx context.Context, id, status, lastError string, executedAt int64) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		UPDATE workflow_runs
		SET status = ?, attempts = attempts + 1, last_error = ?, executed_at = ?
		WHERE id = ?
	`), status, lastError, executedAt, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) CancelPendingWorkflowRunsForBooking(ctx context.Context, bookingID string, triggerTypes []string) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if len(triggerTypes) == 0 {
		_, err = tx.ExecContext(ctx, s.rebind(`
			UPDATE workflow_runs SET status = 'cancelled' WHERE booking_id = ? AND status = 'pending'
		`), bookingID)
	} else {
		ph := make([]string, len(triggerTypes))
		args := make([]any, 0, len(triggerTypes)+1)
		args = append(args, bookingID)
		for i, tt := range triggerTypes {
			ph[i] = "?"
			args = append(args, tt)
		}
		q := `UPDATE workflow_runs SET status = 'cancelled' WHERE booking_id = ? AND status = 'pending' AND trigger_type IN (` + strings.Join(ph, ",") + `)`
		_, err = tx.ExecContext(ctx, s.rebind(q), args...)
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Twilio SMS Settings ---

func (s *SQLiteStore) GetSMSSettings(ctx context.Context, accountID string) (*SMSSettings, error) {
	var cfg SMSSettings
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT account_id, twilio_account_sid, twilio_auth_token_enc, twilio_from_number,
		       host_phone, sms_month_ym, sms_sent_this_month, sms_monthly_limit, updated_at
		FROM sms_settings WHERE account_id = ?
	`), accountID).Scan(
		&cfg.AccountID, &cfg.TwilioAccountSID, &cfg.TwilioAuthTokenEnc, &cfg.TwilioFromNumber,
		&cfg.HostPhone, &cfg.SMSMonthYM, &cfg.SMSSentThisMonth, &cfg.SMSMonthlyLimit, &cfg.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return &SMSSettings{
			AccountID:       accountID,
			SMSMonthlyLimit: 25,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.HasTwilioAuthToken = cfg.TwilioAuthTokenEnc != ""
	return &cfg, nil
}

func (s *SQLiteStore) UpsertSMSSettings(ctx context.Context, cfg *SMSSettings, actor Actor) error {
	cfg.UpdatedAt = NowUnix()
	if cfg.SMSMonthlyLimit <= 0 {
		cfg.SMSMonthlyLimit = 25
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO sms_settings (
			account_id, twilio_account_sid, twilio_auth_token_enc, twilio_from_number,
			host_phone, sms_month_ym, sms_sent_this_month, sms_monthly_limit, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id) DO UPDATE SET
			twilio_account_sid = excluded.twilio_account_sid,
			twilio_auth_token_enc = excluded.twilio_auth_token_enc,
			twilio_from_number = excluded.twilio_from_number,
			host_phone = excluded.host_phone,
			sms_monthly_limit = excluded.sms_monthly_limit,
			updated_at = excluded.updated_at
	`), cfg.AccountID, cfg.TwilioAccountSID, cfg.TwilioAuthTokenEnc, cfg.TwilioFromNumber,
		cfg.HostPhone, cfg.SMSMonthYM, cfg.SMSSentThisMonth, cfg.SMSMonthlyLimit, cfg.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	cfg.HasTwilioAuthToken = cfg.TwilioAuthTokenEnc != ""
	if err := s.insertAuditTx(ctx, tx, actor, "sms_settings", cfg.AccountID, "update", nil, map[string]any{
		"twilio_account_sid": cfg.TwilioAccountSID,
		"twilio_from_number": cfg.TwilioFromNumber,
		"host_phone":         cfg.HostPhone,
		"has_auth_token":     cfg.HasTwilioAuthToken,
	}); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) IncrementMonthlySMSCount(ctx context.Context, accountID, monthYM string) (int, error) {
	now := NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return 0, err
	}
	var curYM string
	var curCount int
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT sms_month_ym, sms_sent_this_month FROM sms_settings WHERE account_id = ?`), accountID).Scan(&curYM, &curCount)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, s.rebind(`
			INSERT INTO sms_settings (account_id, sms_month_ym, sms_sent_this_month, sms_monthly_limit, updated_at)
			VALUES (?, ?, 1, 25, ?)
		`), accountID, monthYM, now)
		if err != nil {
			s.rollbackImmediate(tx)
			return 0, err
		}
		if err := s.commitImmediate(tx); err != nil {
			return 0, err
		}
		return 1, nil
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return 0, err
	}
	nextCount := 1
	if curYM == monthYM {
		nextCount = curCount + 1
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE sms_settings SET sms_month_ym = ?, sms_sent_this_month = ?, updated_at = ? WHERE account_id = ?
	`), monthYM, nextCount, now, accountID); err != nil {
		s.rollbackImmediate(tx)
		return 0, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return 0, err
	}
	return nextCount, nil
}
