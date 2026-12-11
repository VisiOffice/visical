package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/store"
)

var (
	validRoutingFieldTypes = map[string]bool{
		"text": true, "email": true, "phone": true, "select": true, "textarea": true,
	}
	validRoutingOperators = map[string]bool{
		"equals": true, "not_equals": true, "contains": true, "starts_with": true, "not_empty": true,
	}
	validRoutingActions = map[string]bool{
		"event_type": true, "url": true, "message": true,
	}
	validWorkflowTriggers = map[string]bool{
		"booking_created":   true,
		"before_start":      true,
		"after_end":         true,
		"booking_cancelled": true,
		"booking_no_show":   true,
	}
	validWorkflowActions = map[string]bool{
		"email_invitee": true,
		"email_host":    true,
		"sms_invitee":   true,
		"sms_host":      true,
		"webhook":       true,
	}
)

func validateRoutingFields(fields []store.RoutingField) ([]store.RoutingField, error) {
	if len(fields) > 25 {
		return nil, errors.New("at most 25 routing fields allowed")
	}
	out := make([]store.RoutingField, 0, len(fields))
	seen := make(map[string]bool)
	for i, f := range fields {
		id := strings.TrimSpace(f.ID)
		if id == "" {
			id = fmt.Sprintf("f%d", i+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate routing field id %q", id)
		}
		seen[id] = true
		label := strings.TrimSpace(f.Label)
		if label == "" {
			return nil, errors.New("routing field label is required")
		}
		ft := strings.ToLower(strings.TrimSpace(f.Type))
		if ft == "" {
			ft = "text"
		}
		if !validRoutingFieldTypes[ft] {
			return nil, fmt.Errorf("invalid routing field type %q", f.Type)
		}
		opts := make([]string, 0, len(f.Options))
		for _, o := range f.Options {
			if t := strings.TrimSpace(o); t != "" {
				opts = append(opts, t)
			}
		}
		out = append(out, store.RoutingField{
			ID:       id,
			Label:    label,
			Type:     ft,
			Required: f.Required,
			Options:  opts,
		})
	}
	return out, nil
}

func validateRoutingAction(actionType, target string) (string, string, error) {
	at := strings.ToLower(strings.TrimSpace(actionType))
	if !validRoutingActions[at] {
		return "", "", fmt.Errorf("invalid routing action_type %q (expected event_type, url, or message)", actionType)
	}
	tgt := strings.TrimSpace(target)
	if tgt == "" {
		return "", "", errors.New("routing action_target is required")
	}
	if at == "url" {
		u, err := url.Parse(tgt)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return "", "", errors.New("routing url target must be a valid https:// or http:// URL")
		}
	}
	return at, tgt, nil
}

func validateRoutingRules(rules []store.RoutingRule) ([]store.RoutingRule, error) {
	if len(rules) > 50 {
		return nil, errors.New("at most 50 routing rules allowed")
	}
	out := make([]store.RoutingRule, 0, len(rules))
	for i, r := range rules {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = fmt.Sprintf("r%d", i+1)
		}
		fid := strings.TrimSpace(r.FieldID)
		if fid == "" {
			return nil, errors.New("routing rule field_id is required")
		}
		op := strings.ToLower(strings.TrimSpace(r.Operator))
		if !validRoutingOperators[op] {
			return nil, fmt.Errorf("invalid routing operator %q", r.Operator)
		}
		at, tgt, err := validateRoutingAction(r.ActionType, r.ActionTarget)
		if err != nil {
			return nil, err
		}
		out = append(out, store.RoutingRule{
			ID:           id,
			FieldID:      fid,
			Operator:     op,
			Value:        strings.TrimSpace(r.Value),
			ActionType:   at,
			ActionTarget: tgt,
		})
	}
	return out, nil
}

func evaluateRoutingRule(rule store.RoutingRule, answers map[string]string) bool {
	actual := strings.ToLower(strings.TrimSpace(answers[rule.FieldID]))
	expected := strings.ToLower(strings.TrimSpace(rule.Value))
	switch rule.Operator {
	case "equals":
		return actual == expected
	case "not_equals":
		return actual != expected
	case "contains":
		return expected != "" && strings.Contains(actual, expected)
	case "starts_with":
		return expected != "" && strings.HasPrefix(actual, expected)
	case "not_empty":
		return actual != ""
	default:
		return false
	}
}

func (s *Server) handleListRoutingForms(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	forms, err := s.store.ListRoutingForms(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routing_forms": forms})
}

func (s *Server) handleCreateRoutingForm(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Slug                 string               `json:"slug"`
		Name                 string               `json:"name"`
		Description          string               `json:"description"`
		Fields               []store.RoutingField `json:"fields"`
		Rules                []store.RoutingRule  `json:"rules"`
		FallbackActionType   string               `json:"fallback_action_type"`
		FallbackActionTarget string               `json:"fallback_action_target"`
		Active               *bool                `json:"active"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	slug := normalizeSlug(in.Slug)
	if slug == "" {
		slug = normalizeSlug(name)
	}
	if slug == "" {
		writeErr(w, http.StatusBadRequest, "valid slug is required")
		return
	}
	fields, err := validateRoutingFields(in.Fields)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rules, err := validateRoutingRules(in.Rules)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	fbType := in.FallbackActionType
	fbTarget := in.FallbackActionTarget
	if strings.TrimSpace(fbType) == "" {
		fbType = "message"
	}
	if strings.TrimSpace(fbTarget) == "" && fbType == "message" {
		fbTarget = "Thanks for reaching out — we will follow up shortly."
	}
	fbType, fbTarget, err = validateRoutingAction(fbType, fbTarget)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "fallback: "+err.Error())
		return
	}
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	form := &store.RoutingForm{
		AccountID:            p.Account.ID,
		Slug:                 slug,
		Name:                 name,
		Description:          strings.TrimSpace(in.Description),
		Fields:               fields,
		Rules:                rules,
		FallbackActionType:   fbType,
		FallbackActionTarget: fbTarget,
		Active:               active,
	}
	if err := s.store.CreateRoutingForm(r.Context(), form, p.Actor()); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(w, http.StatusConflict, "routing form slug already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, form)
}

func (s *Server) handleGetRoutingForm(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	form, err := s.store.GetRoutingFormByID(r.Context(), r.PathValue("id"))
	if err != nil || form.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	writeJSON(w, http.StatusOK, form)
}

func (s *Server) handleUpdateRoutingForm(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	form, err := s.store.GetRoutingFormByID(r.Context(), r.PathValue("id"))
	if err != nil || form.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	var in struct {
		Slug                 *string               `json:"slug"`
		Name                 *string               `json:"name"`
		Description          *string               `json:"description"`
		Fields               *[]store.RoutingField `json:"fields"`
		Rules                *[]store.RoutingRule  `json:"rules"`
		FallbackActionType   *string               `json:"fallback_action_type"`
		FallbackActionTarget *string               `json:"fallback_action_target"`
		Active               *bool                 `json:"active"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Name != nil {
		t := strings.TrimSpace(*in.Name)
		if t == "" {
			writeErr(w, http.StatusBadRequest, "name cannot be empty")
			return
		}
		form.Name = t
	}
	if in.Slug != nil {
		sl := normalizeSlug(*in.Slug)
		if sl == "" {
			writeErr(w, http.StatusBadRequest, "invalid slug")
			return
		}
		form.Slug = sl
	}
	if in.Description != nil {
		form.Description = strings.TrimSpace(*in.Description)
	}
	if in.Fields != nil {
		fields, err := validateRoutingFields(*in.Fields)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		form.Fields = fields
	}
	if in.Rules != nil {
		rules, err := validateRoutingRules(*in.Rules)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		form.Rules = rules
	}
	if in.FallbackActionType != nil || in.FallbackActionTarget != nil {
		ft := form.FallbackActionType
		fg := form.FallbackActionTarget
		if in.FallbackActionType != nil {
			ft = *in.FallbackActionType
		}
		if in.FallbackActionTarget != nil {
			fg = *in.FallbackActionTarget
		}
		ft, fg, err = validateRoutingAction(ft, fg)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "fallback: "+err.Error())
			return
		}
		form.FallbackActionType = ft
		form.FallbackActionTarget = fg
	}
	if in.Active != nil {
		form.Active = *in.Active
	}
	if err := s.store.UpdateRoutingForm(r.Context(), form, p.Actor()); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(w, http.StatusConflict, "routing form slug already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, form)
}

func (s *Server) handleDeleteRoutingForm(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.DeleteRoutingForm(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListRoutingSubmissions(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	form, err := s.store.GetRoutingFormByID(r.Context(), r.PathValue("id"))
	if err != nil || form.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	limit, offset, paginated, perr := parsePagination(r, 50, 200)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	fetchLimit := limit + offset + 1
	if !paginated {
		fetchLimit = 50
	}
	subs, err := s.store.ListRoutingSubmissions(r.Context(), form.ID, p.Account.ID, fetchLimit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	page, nextCursor, hasMore := paginateSlice(subs, limit, offset, paginated)
	resp := map[string]any{
		"submissions": page,
		"has_more":    hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetPublicRoutingForm(w http.ResponseWriter, r *http.Request) {
	acc, err := s.store.GetAccountBySlug(r.Context(), r.PathValue("owner_slug"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "host not found")
		return
	}
	form, err := s.store.GetRoutingFormByAccountSlug(r.Context(), acc.ID, r.PathValue("form_slug"))
	if err != nil || !form.Active {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"owner_name": acc.Name,
		"owner_slug": acc.Slug,
		"branding": map[string]any{
			"welcome_message": acc.WelcomeMessage,
			"brand_color":     acc.BrandColor,
			"booking_theme":   acc.BookingTheme,
			"hide_branding":   acc.HideBranding,
			"logo_url":        acc.LogoURL,
		},
		"form": map[string]any{
			"id":          form.ID,
			"slug":        form.Slug,
			"name":        form.Name,
			"description": form.Description,
			"fields":      form.Fields,
		},
	})
}

func (s *Server) handleSubmitPublicRoutingForm(w http.ResponseWriter, r *http.Request) {
	acc, err := s.store.GetAccountBySlug(r.Context(), r.PathValue("owner_slug"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "host not found")
		return
	}
	form, err := s.store.GetRoutingFormByAccountSlug(r.Context(), acc.ID, r.PathValue("form_slug"))
	if err != nil || !form.Active {
		writeErr(w, http.StatusNotFound, "routing form not found")
		return
	}
	var in struct {
		Answers map[string]string `json:"answers"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Answers == nil {
		in.Answers = map[string]string{}
	}
	for _, f := range form.Fields {
		if f.Required && strings.TrimSpace(in.Answers[f.ID]) == "" {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("%s is required", f.Label))
			return
		}
	}

	matchedRuleID := ""
	actionType := form.FallbackActionType
	actionTarget := form.FallbackActionTarget
	for _, rule := range form.Rules {
		if evaluateRoutingRule(rule, in.Answers) {
			matchedRuleID = rule.ID
			actionType = rule.ActionType
			actionTarget = rule.ActionTarget
			break
		}
	}

	sub := &store.RoutingSubmission{
		FormID:        form.ID,
		AccountID:     acc.ID,
		Answers:       in.Answers,
		MatchedRuleID: matchedRuleID,
		ActionType:    actionType,
		ActionTarget:  actionTarget,
	}
	_ = s.store.CreateRoutingSubmission(r.Context(), sub)
	s.dispatchWebhookEvent(r.Context(), store.OwnerAccount, acc.ID, "routing_form.submitted", sub)

	out := map[string]any{
		"submission_id":   sub.ID,
		"matched_rule_id": matchedRuleID,
		"action_type":     actionType,
		"action_target":   actionTarget,
	}

	switch actionType {
	case "event_type":
		var et *store.EventType
		if found, eErr := s.store.GetEventTypeByID(r.Context(), actionTarget); eErr == nil && found.OwnerID == acc.ID {
			et = found
		} else if found, eErr := s.store.GetEventTypeByOwnerSlug(r.Context(), store.OwnerAccount, acc.ID, actionTarget); eErr == nil {
			et = found
		}
		if et != nil {
			q := url.Values{}
			for _, f := range form.Fields {
				val := strings.TrimSpace(in.Answers[f.ID])
				if val == "" {
					continue
				}
				lbl := strings.ToLower(f.Label)
				if f.Type == "email" || strings.Contains(lbl, "email") {
					if q.Get("email") == "" {
						q.Set("email", val)
					}
				} else if strings.Contains(lbl, "name") {
					if q.Get("name") == "" {
						q.Set("name", val)
					}
				}
			}
			targetURL := fmt.Sprintf("%s/%s/%s", s.cfg.PublicURL, url.PathEscape(acc.Slug), url.PathEscape(et.Slug))
			if encoded := q.Encode(); encoded != "" {
				targetURL += "?" + encoded
			}
			out["event_type_id"] = et.ID
			out["event_type_slug"] = et.Slug
			out["redirect_url"] = targetURL
		} else {
			out["action_type"] = "message"
			out["message"] = "This routing destination is no longer available."
		}
	case "url":
		out["redirect_url"] = actionTarget
	case "message":
		out["message"] = actionTarget
	}

	writeJSON(w, http.StatusOK, out)
}

// --- Workflows & Runs ---

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.store.ListWorkflows(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": list})
}

func validateWorkflowInput(name, triggerType string, offsetMin int32, actionType, subject, body, webhookURL string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("name is required")
	}
	if !validWorkflowTriggers[triggerType] {
		return fmt.Errorf("invalid trigger_type %q", triggerType)
	}
	if (triggerType == "before_start" || triggerType == "after_end") && (offsetMin < 1 || offsetMin > 43200) {
		return errors.New("offset_min must be between 1 and 43200 minutes for before_start/after_end triggers")
	}
	if !validWorkflowActions[actionType] {
		return fmt.Errorf("invalid action_type %q", actionType)
	}
	switch actionType {
	case "email_invitee", "email_host":
		if strings.TrimSpace(subject) == "" || strings.TrimSpace(body) == "" {
			return errors.New("subject and body are required for email workflows")
		}
	case "sms_invitee", "sms_host":
		if strings.TrimSpace(body) == "" {
			return errors.New("body is required for SMS workflows")
		}
	case "webhook":
		u, err := url.Parse(strings.TrimSpace(webhookURL))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("valid webhook_url (https:// or http://) is required for webhook workflows")
		}
	}
	return nil
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		Name          string   `json:"name"`
		Active        *bool    `json:"active"`
		TriggerType   string   `json:"trigger_type"`
		OffsetMin     int32    `json:"offset_min"`
		EventTypeIDs  []string `json:"event_type_ids"`
		ActionType    string   `json:"action_type"`
		Subject       string   `json:"subject"`
		Body          string   `json:"body"`
		WebhookURL    string   `json:"webhook_url"`
		WebhookSecret string   `json:"webhook_secret"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	trig := strings.ToLower(strings.TrimSpace(in.TriggerType))
	act := strings.ToLower(strings.TrimSpace(in.ActionType))
	if err := validateWorkflowInput(in.Name, trig, in.OffsetMin, act, in.Subject, in.Body, in.WebhookURL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	active := true
	if in.Active != nil {
		active = *in.Active
	}
	wf := &store.Workflow{
		AccountID:     p.Account.ID,
		Name:          strings.TrimSpace(in.Name),
		Active:        active,
		TriggerType:   trig,
		OffsetMin:     in.OffsetMin,
		EventTypeIDs:  in.EventTypeIDs,
		ActionType:    act,
		Subject:       strings.TrimSpace(in.Subject),
		Body:          strings.TrimSpace(in.Body),
		WebhookURL:    strings.TrimSpace(in.WebhookURL),
		WebhookSecret: strings.TrimSpace(in.WebhookSecret),
	}
	if err := s.store.CreateWorkflow(r.Context(), wf, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, wf)
}

func (s *Server) handleUpdateWorkflow(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	wf, err := s.store.GetWorkflowByID(r.Context(), r.PathValue("id"))
	if err != nil || wf.AccountID != p.Account.ID {
		writeErr(w, http.StatusNotFound, "workflow not found")
		return
	}
	var in struct {
		Name          *string   `json:"name"`
		Active        *bool     `json:"active"`
		TriggerType   *string   `json:"trigger_type"`
		OffsetMin     *int32    `json:"offset_min"`
		EventTypeIDs  *[]string `json:"event_type_ids"`
		ActionType    *string   `json:"action_type"`
		Subject       *string   `json:"subject"`
		Body          *string   `json:"body"`
		WebhookURL    *string   `json:"webhook_url"`
		WebhookSecret *string   `json:"webhook_secret"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Name != nil {
		wf.Name = strings.TrimSpace(*in.Name)
	}
	if in.Active != nil {
		wf.Active = *in.Active
	}
	if in.TriggerType != nil {
		wf.TriggerType = strings.ToLower(strings.TrimSpace(*in.TriggerType))
	}
	if in.OffsetMin != nil {
		wf.OffsetMin = *in.OffsetMin
	}
	if in.EventTypeIDs != nil {
		wf.EventTypeIDs = *in.EventTypeIDs
	}
	if in.ActionType != nil {
		wf.ActionType = strings.ToLower(strings.TrimSpace(*in.ActionType))
	}
	if in.Subject != nil {
		wf.Subject = strings.TrimSpace(*in.Subject)
	}
	if in.Body != nil {
		wf.Body = strings.TrimSpace(*in.Body)
	}
	if in.WebhookURL != nil {
		wf.WebhookURL = strings.TrimSpace(*in.WebhookURL)
	}
	if in.WebhookSecret != nil {
		wf.WebhookSecret = strings.TrimSpace(*in.WebhookSecret)
	}
	if err := validateWorkflowInput(wf.Name, wf.TriggerType, wf.OffsetMin, wf.ActionType, wf.Subject, wf.Body, wf.WebhookURL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateWorkflow(r.Context(), wf, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.store.DeleteWorkflow(r.Context(), r.PathValue("id"), p.Account.ID, p.Actor()); err != nil {
		writeErr(w, http.StatusNotFound, "workflow not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	limit, offset, paginated, perr := parsePagination(r, 50, 200)
	if perr != "" {
		writeErr(w, http.StatusBadRequest, perr)
		return
	}
	fetchLimit := limit + offset + 1
	if !paginated {
		fetchLimit = 50
	}
	runs, err := s.store.ListWorkflowRunsByAccount(r.Context(), p.Account.ID, fetchLimit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	page, nextCursor, hasMore := paginateSlice(runs, limit, offset, paginated)
	resp := map[string]any{
		"workflow_runs": page,
		"has_more":      hasMore,
	}
	if nextCursor != "" {
		resp["next_cursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- Twilio SMS Settings ---

func (s *Server) handleGetSMSSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cfg, err := s.store.GetSMSSettings(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	curYM := s.nowFunc().UTC().Format("2006-01")
	sentThisMonth := 0
	if cfg.SMSMonthYM == curYM {
		sentThisMonth = cfg.SMSSentThisMonth
	}
	usingBYO := cfg.TwilioAccountSID != "" && cfg.TwilioAuthTokenEnc != "" && cfg.TwilioFromNumber != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"sms_settings": map[string]any{
			"twilio_account_sid":     cfg.TwilioAccountSID,
			"has_twilio_auth_token":  cfg.TwilioAuthTokenEnc != "",
			"twilio_from_number":     cfg.TwilioFromNumber,
			"host_phone":             cfg.HostPhone,
			"using_byo_twilio":       usingBYO,
			"hosted_sms_available":   s.cfg.DefaultTwilio.Configured(),
			"sms_month_ym":           curYM,
			"sms_sent_this_month":    sentThisMonth,
			"sms_monthly_limit":      cfg.SMSMonthlyLimit,
		},
	})
}

func (s *Server) handleUpdateSMSSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cur, err := s.store.GetSMSSettings(r.Context(), p.Account.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		TwilioAccountSID *string `json:"twilio_account_sid"`
		TwilioAuthToken  *string `json:"twilio_auth_token"` // empty string clears; nil keeps existing
		TwilioFromNumber *string `json:"twilio_from_number"`
		HostPhone        *string `json:"host_phone"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.TwilioAccountSID != nil {
		cur.TwilioAccountSID = strings.TrimSpace(*in.TwilioAccountSID)
	}
	if in.TwilioFromNumber != nil {
		raw := strings.TrimSpace(*in.TwilioFromNumber)
		if raw != "" {
			norm, err := notify.NormalizePhone(raw)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "twilio_from_number: "+err.Error())
				return
			}
			cur.TwilioFromNumber = norm
		} else {
			cur.TwilioFromNumber = ""
		}
	}
	if in.HostPhone != nil {
		raw := strings.TrimSpace(*in.HostPhone)
		if raw != "" {
			norm, err := notify.NormalizePhone(raw)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "host_phone: "+err.Error())
				return
			}
			cur.HostPhone = norm
		} else {
			cur.HostPhone = ""
		}
	}
	if in.TwilioAuthToken != nil {
		tok := strings.TrimSpace(*in.TwilioAuthToken)
		if tok == "" {
			cur.TwilioAuthTokenEnc = ""
		} else {
			if s.box == nil {
				writeErr(w, http.StatusInternalServerError, "encryption box not configured")
				return
			}
			enc, err := s.box.Encrypt([]byte(tok))
			if err != nil {
				writeErr(w, http.StatusInternalServerError, "failed to encrypt twilio auth token")
				return
			}
			cur.TwilioAuthTokenEnc = enc
		}
	}
	if err := s.store.UpsertSMSSettings(r.Context(), cur, p.Actor()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleGetSMSSettings(w, r, p)
}

func (s *Server) handleTestSMS(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var in struct {
		To   string `json:"to"`
		Body string `json:"body"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		body = "Test SMS from VisiCal workflows."
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		if cfg, err := s.store.GetSMSSettings(r.Context(), p.Account.ID); err == nil {
			to = cfg.HostPhone
		}
	}
	if to == "" {
		writeErr(w, http.StatusBadRequest, "destination phone number (to) or host_phone is required")
		return
	}
	if err := s.sendAccountSMS(r.Context(), p.Account.ID, to, body); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "to": to})
}

func (s *Server) sendAccountSMS(ctx context.Context, accountID, to, body string) error {
	cfg, err := s.store.GetSMSSettings(ctx, accountID)
	if err != nil {
		return err
	}
	// 1. Prefer host's BYO Twilio credentials (unlimited, billed to host's own Twilio account).
	if cfg.TwilioAccountSID != "" && cfg.TwilioAuthTokenEnc != "" && cfg.TwilioFromNumber != "" {
		if s.box == nil {
			return errors.New("encryption box unavailable")
		}
		tokBytes, err := s.box.Decrypt(cfg.TwilioAuthTokenEnc)
		if err != nil {
			return fmt.Errorf("decrypt twilio token: %w", err)
		}
		twCfg := notify.TwilioConfig{
			AccountSID: cfg.TwilioAccountSID,
			AuthToken:  string(tokBytes),
			FromNumber: cfg.TwilioFromNumber,
			BaseURL:    s.cfg.DefaultTwilio.BaseURL,
			HTTPClient: s.cfg.DefaultTwilio.HTTPClient,
		}
		return notify.SendTwilioSMS(ctx, twCfg, to, body)
	}

	// 2. Fall back to hosted Visi Office Twilio pool with monthly allowance cap.
	if !s.cfg.DefaultTwilio.Configured() {
		return errors.New("SMS not configured: add your own Twilio credentials in Workflows → SMS Settings")
	}
	curYM := s.nowFunc().UTC().Format("2006-01")
	sentCount := 0
	if cfg.SMSMonthYM == curYM {
		sentCount = cfg.SMSSentThisMonth
	}
	limit := cfg.SMSMonthlyLimit
	if limit <= 0 {
		limit = 25
	}
	if sentCount >= limit {
		return fmt.Errorf("monthly included SMS allowance (%d/%d) reached; connect your own Twilio account for unlimited SMS", sentCount, limit)
	}
	if err := notify.SendTwilioSMS(ctx, s.cfg.DefaultTwilio, to, body); err != nil {
		return err
	}
	_, _ = s.store.IncrementMonthlySMSCount(ctx, accountID, curYM)
	return nil
}

// --- Workflow Scheduling & Execution Engine ---

func workflowMatchesEventType(wf store.Workflow, eventTypeID string) bool {
	if len(wf.EventTypeIDs) == 0 {
		return true
	}
	for _, id := range wf.EventTypeIDs {
		if id == eventTypeID {
			return true
		}
	}
	return false
}

// onBookingLifecycleForWorkflows schedules or executes matching workflows when a booking changes state.
func (s *Server) onBookingLifecycleForWorkflows(ctx context.Context, lifecycleEvent string, b *store.Booking) {
	if b == nil || b.OwnerType != store.OwnerAccount {
		return
	}
	wfs, err := s.store.ListWorkflows(ctx, b.OwnerID)
	if err != nil || len(wfs) == 0 {
		return
	}
	nowUnix := s.nowFunc().UTC().Unix()

	switch lifecycleEvent {
	case "booking.confirmed":
		for _, wf := range wfs {
			if !wf.Active || !workflowMatchesEventType(wf, b.EventTypeID) {
				continue
			}
			var sched int64
			switch wf.TriggerType {
			case "booking_created":
				sched = nowUnix
			case "before_start":
				sched = b.StartUTC - int64(wf.OffsetMin)*60
				if sched < nowUnix {
					continue // already past trigger window
				}
			case "after_end":
				sched = b.EndUTC + int64(wf.OffsetMin)*60
			default:
				continue
			}
			run := &store.WorkflowRun{
				WorkflowID:   wf.ID,
				AccountID:    b.OwnerID,
				BookingID:    b.ID,
				TriggerType:  wf.TriggerType,
				ActionType:   wf.ActionType,
				ScheduledFor: sched,
				Status:       "pending",
			}
			if err := s.store.CreateWorkflowRun(ctx, run); err == nil && wf.TriggerType == "booking_created" {
				s.executeWorkflowRun(ctx, run, &wf, b)
			}
		}

	case "booking.rescheduled":
		_ = s.store.CancelPendingWorkflowRunsForBooking(ctx, b.ID, []string{"before_start", "after_end"})
		for _, wf := range wfs {
			if !wf.Active || !workflowMatchesEventType(wf, b.EventTypeID) {
				continue
			}
			var sched int64
			switch wf.TriggerType {
			case "before_start":
				sched = b.StartUTC - int64(wf.OffsetMin)*60
				if sched < nowUnix {
					continue
				}
			case "after_end":
				sched = b.EndUTC + int64(wf.OffsetMin)*60
			default:
				continue
			}
			_ = s.store.CreateWorkflowRun(ctx, &store.WorkflowRun{
				WorkflowID:   wf.ID,
				AccountID:    b.OwnerID,
				BookingID:    b.ID,
				TriggerType:  wf.TriggerType,
				ActionType:   wf.ActionType,
				ScheduledFor: sched,
				Status:       "pending",
			})
		}

	case "booking.cancelled":
		_ = s.store.CancelPendingWorkflowRunsForBooking(ctx, b.ID, []string{"before_start", "after_end"})
		for _, wf := range wfs {
			if !wf.Active || wf.TriggerType != "booking_cancelled" || !workflowMatchesEventType(wf, b.EventTypeID) {
				continue
			}
			run := &store.WorkflowRun{
				WorkflowID:   wf.ID,
				AccountID:    b.OwnerID,
				BookingID:    b.ID,
				TriggerType:  wf.TriggerType,
				ActionType:   wf.ActionType,
				ScheduledFor: nowUnix,
				Status:       "pending",
			}
			if err := s.store.CreateWorkflowRun(ctx, run); err == nil {
				s.executeWorkflowRun(ctx, run, &wf, b)
			}
		}

	case "booking.no_show":
		_ = s.store.CancelPendingWorkflowRunsForBooking(ctx, b.ID, []string{"after_end"})
		for _, wf := range wfs {
			if !wf.Active || wf.TriggerType != "booking_no_show" || !workflowMatchesEventType(wf, b.EventTypeID) {
				continue
			}
			run := &store.WorkflowRun{
				WorkflowID:   wf.ID,
				AccountID:    b.OwnerID,
				BookingID:    b.ID,
				TriggerType:  wf.TriggerType,
				ActionType:   wf.ActionType,
				ScheduledFor: nowUnix,
				Status:       "pending",
			}
			if err := s.store.CreateWorkflowRun(ctx, run); err == nil {
				s.executeWorkflowRun(ctx, run, &wf, b)
			}
		}
	}
}

// ProcessDueWorkflowRuns executes any pending scheduled workflow runs (before_start / after_end) whose ScheduledFor <= now.
func (s *Server) ProcessDueWorkflowRuns(ctx context.Context) (int, error) {
	nowUnix := s.nowFunc().UTC().Unix()
	due, err := s.store.ListDueWorkflowRuns(ctx, nowUnix, 50)
	if err != nil {
		return 0, err
	}
	processed := 0
	for i := range due {
		run := &due[i]
		wf, wErr := s.store.GetWorkflowByID(ctx, run.WorkflowID)
		if wErr != nil || !wf.Active {
			_ = s.store.UpdateWorkflowRunStatus(ctx, run.ID, "cancelled", "workflow inactive or deleted", nowUnix)
			continue
		}
		b, bErr := s.store.GetBookingByID(ctx, run.BookingID)
		if bErr != nil || (b.Status != store.BookingConfirmed && (run.TriggerType == "before_start" || run.TriggerType == "after_end")) {
			_ = s.store.UpdateWorkflowRunStatus(ctx, run.ID, "cancelled", "booking no longer confirmed", nowUnix)
			continue
		}
		s.executeWorkflowRun(ctx, run, wf, b)
		processed++
	}
	return processed, nil
}

func renderWorkflowTemplate(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

func extractInviteePhone(b *store.Booking, et *store.EventType) string {
	// 1. Check answers matching a question whose label mentions phone/sms/mobile/cell.
	if et != nil {
		for _, q := range et.Questions {
			lbl := strings.ToLower(q.Label)
			if strings.Contains(lbl, "phone") || strings.Contains(lbl, "sms") || strings.Contains(lbl, "mobile") || strings.Contains(lbl, "cell") {
				if v := strings.TrimSpace(b.Answers[q.ID]); v != "" {
					return v
				}
			}
		}
	}
	// 2. Fallback: check raw answer keys ("phone", "invitee_phone", "sms") or values starting with "+".
	for k, v := range b.Answers {
		lk := strings.ToLower(k)
		val := strings.TrimSpace(v)
		if val == "" {
			continue
		}
		if strings.Contains(lk, "phone") || strings.Contains(lk, "sms") || strings.Contains(lk, "mobile") {
			return val
		}
	}
	return ""
}

func (s *Server) executeWorkflowRun(ctx context.Context, run *store.WorkflowRun, wf *store.Workflow, b *store.Booking) {
	nowUnix := s.nowFunc().UTC().Unix()
	et, _ := s.store.GetEventTypeByID(ctx, b.EventTypeID)
	acc, _ := s.store.GetAccountByID(ctx, b.OwnerID)

	invName := ""
	invEmail := ""
	invTZ := "UTC"
	if len(b.Attendees) > 0 {
		invName = b.Attendees[0].Name
		invEmail = b.Attendees[0].Email
		if b.Attendees[0].Timezone != "" {
			invTZ = b.Attendees[0].Timezone
		}
	}
	hostName := ""
	hostEmail := ""
	if acc != nil {
		hostName = acc.Name
		hostEmail = acc.Email
	}
	evName := "Meeting"
	if et != nil {
		evName = et.Name
	}
	loc, lErr := time.LoadLocation(invTZ)
	if lErr != nil || loc == nil {
		loc = time.UTC
	}
	startHuman := time.Unix(b.StartUTC, 0).In(loc).Format("Mon, Jan 2, 2006 3:04 PM MST")
	meetingURL := b.MeetingURL
	if meetingURL == "" && et != nil {
		meetingURL = et.LocationValue
	}
	vars := map[string]string{
		"invitee_name":   invName,
		"invitee_email":  invEmail,
		"host_name":      hostName,
		"host_email":     hostEmail,
		"event_name":     evName,
		"start_time":     startHuman,
		"meeting_url":    meetingURL,
		"cancel_url":     fmt.Sprintf("%s/bookings/cancel/%s", s.cfg.PublicURL, b.CancelToken),
		"reschedule_url": fmt.Sprintf("%s/bookings/reschedule/%s", s.cfg.PublicURL, b.RescheduleToken),
	}

	var execErr error
	switch wf.ActionType {
	case "email_invitee":
		if s.notify == nil {
			execErr = errors.New("email service unavailable")
		} else {
			execErr = s.notify.SendCustomEmail(ctx, invEmail, hostEmail, renderWorkflowTemplate(wf.Subject, vars), renderWorkflowTemplate(wf.Body, vars))
		}
	case "email_host":
		if s.notify == nil {
			execErr = errors.New("email service unavailable")
		} else {
			execErr = s.notify.SendCustomEmail(ctx, hostEmail, invEmail, renderWorkflowTemplate(wf.Subject, vars), renderWorkflowTemplate(wf.Body, vars))
		}
	case "sms_invitee":
		phone := extractInviteePhone(b, et)
		if phone == "" {
			execErr = errors.New("no invitee phone number provided on booking")
		} else {
			execErr = s.sendAccountSMS(ctx, b.OwnerID, phone, renderWorkflowTemplate(wf.Body, vars))
		}
	case "sms_host":
		smsCfg, _ := s.store.GetSMSSettings(ctx, b.OwnerID)
		if smsCfg == nil || smsCfg.HostPhone == "" {
			execErr = errors.New("host_phone not configured in SMS settings")
		} else {
			execErr = s.sendAccountSMS(ctx, b.OwnerID, smsCfg.HostPhone, renderWorkflowTemplate(wf.Body, vars))
		}
	case "webhook":
		payload, _ := json.Marshal(map[string]any{
			"workflow_id":   wf.ID,
			"workflow_name": wf.Name,
			"trigger":       wf.TriggerType,
			"booking":       b,
			"variables":     vars,
			"sent_at":       nowUnix,
		})
		execErr = s.postWorkflowWebhook(ctx, wf.WebhookURL, wf.WebhookSecret, payload)
	default:
		execErr = fmt.Errorf("unsupported action %q", wf.ActionType)
	}

	if execErr != nil {
		_ = s.store.UpdateWorkflowRunStatus(ctx, run.ID, "failed", execErr.Error(), nowUnix)
		return
	}
	_ = s.store.UpdateWorkflowRunStatus(ctx, run.ID, "sent", "", nowUnix)
}

func (s *Server) postWorkflowWebhook(ctx context.Context, targetURL, secret string, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "VisiCal-Workflows/1.0")
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		req.Header.Set("X-VisiCal-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := s.webhookHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
