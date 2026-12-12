package server

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/VisiOffice/visical/internal/auth"
)

func (s *Server) finishTrustedIdentity(w http.ResponseWriter, r *http.Request, reply auth.TrustedReply, email, timezone, next string) {
	switch {
	case reply.Status == http.StatusOK && reply.Identity != nil:
		acc, err := s.auth.FindOrProvisionAccountWithTZ(
			r.Context(),
			s.auth.Issuer(),
			reply.Identity.Sub,
			reply.Identity.Email,
			reply.Identity.Name,
			timezone,
		)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "could not load account")
			return
		}
		s.auth.ClearMFACookie(w)
		s.auth.ClearSSOCheckedCookie(w)
		if err := s.auth.IssueLocalSession(r.Context(), w, acc.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, "could not start session")
			return
		}
		resp := map[string]any{"account": acc}
		if handoffURL := s.suiteHandoffStartURL(next); handoffURL != "" {
			resp["handoff_url"] = handoffURL
		}
		writeJSON(w, http.StatusOK, resp)
	case reply.Status == http.StatusAccepted && reply.ChallengeID != "":
		s.auth.SetMFACookie(w, reply.ChallengeID)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"mfa_required": true,
			"message":      "Enter the code from your authenticator app or a recovery code.",
		})
	case reply.Status == http.StatusForbidden && reply.Code == "email_unverified":
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":            "Confirm your email address before signing in.",
			"code":             "email_unverified",
			"email":            email,
			"email_unverified": true,
		})
	default:
		if code, msg, ok := reply.Problem(); ok {
			writeErr(w, code, msg)
			return
		}
		writeErr(w, http.StatusUnauthorized, "That email and password don't match.")
	}
}

func (s *Server) handleTrustedLogin(w http.ResponseWriter, r *http.Request, email, password, turnstile, timezone, next string) {
	tc := s.auth.Trusted()
	if tc == nil {
		writeErr(w, http.StatusServiceUnavailable, "headless sign-in is not configured")
		return
	}
	email = strings.TrimSpace(email)
	reply := tc.Call(r.Context(), "login", map[string]string{
		"email":    email,
		"password": password,
	}, turnstile)
	s.finishTrustedIdentity(w, r, reply, email, timezone, next)
}

func (s *Server) handleAuthMFA(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "trusted" {
		writeErr(w, http.StatusBadRequest, "MFA verification is only used in trusted headless sign-in mode")
		return
	}
	challenge := s.auth.MFAChallenge(r)
	if challenge == "" {
		writeErr(w, http.StatusUnauthorized, "That took too long. Sign in again.")
		return
	}
	var in struct {
		Code     string `json:"code"`
		Timezone string `json:"timezone"`
		Next     string `json:"next"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	reply := s.auth.Trusted().Call(r.Context(), "mfa", map[string]string{
		"challenge_id": challenge,
		"code":         strings.TrimSpace(in.Code),
	}, "")
	if reply.Status == http.StatusOK && reply.Identity != nil {
		s.finishTrustedIdentity(w, r, reply, "", in.Timezone, in.Next)
		return
	}
	if code, msg, ok := reply.Problem(); ok {
		writeErr(w, code, msg)
		return
	}
	writeErr(w, http.StatusUnauthorized, "That code didn't work. Check it and try again.")
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "trusted" {
		writeErr(w, http.StatusBadRequest, "registration is only available in trusted headless sign-in mode")
		return
	}
	var in struct {
		Name           string `json:"name"`
		Email          string `json:"email"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if utf8.RuneCountInString(in.Password) < 8 {
		writeErr(w, http.StatusBadRequest, "Use a password of 8 characters or more.")
		return
	}
	email := strings.TrimSpace(in.Email)
	reply := s.auth.Trusted().Call(r.Context(), "register", map[string]string{
		"name":     strings.TrimSpace(in.Name),
		"email":    email,
		"password": in.Password,
	}, in.TurnstileToken)
	if code, msg, ok := reply.Problem(); ok {
		writeErr(w, code, msg)
		return
	}
	if reply.Status == http.StatusBadRequest {
		writeErr(w, http.StatusBadRequest, reply.ValidationMessage())
		return
	}
	if reply.Status != http.StatusOK && reply.Status != http.StatusCreated {
		writeErr(w, http.StatusBadRequest, "That didn't go through. Try again.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"email":   email,
		"message": "Check your email for a confirmation link to finish creating your account.",
	})
}

func (s *Server) handleAuthResend(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "trusted" {
		writeErr(w, http.StatusBadRequest, "resend is only available in trusted headless sign-in mode")
		return
	}
	var in struct {
		Email          string `json:"email"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	reply := s.auth.Trusted().Call(r.Context(), "resend", map[string]string{
		"email": strings.TrimSpace(in.Email),
	}, in.TurnstileToken)
	if code, msg, ok := reply.Problem(); ok {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "If that email still needs confirming, a new link is on its way.",
	})
}

func (s *Server) handleAuthForgot(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "trusted" {
		writeErr(w, http.StatusBadRequest, "password reset is only available in trusted headless sign-in mode")
		return
	}
	var in struct {
		Email          string `json:"email"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	reply := s.auth.Trusted().Call(r.Context(), "forgot", map[string]string{
		"email": strings.TrimSpace(in.Email),
	}, in.TurnstileToken)
	if code, msg, ok := reply.Problem(); ok {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "If there is an account for that email, we sent a password reset link.",
	})
}

func (s *Server) handleAuthReset(w http.ResponseWriter, r *http.Request) {
	if s.auth.Mode() != "trusted" {
		writeErr(w, http.StatusBadRequest, "password reset is only available in trusted headless sign-in mode")
		return
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if utf8.RuneCountInString(in.Password) < 8 {
		writeErr(w, http.StatusBadRequest, "Use a password of 8 characters or more.")
		return
	}
	reply := s.auth.Trusted().Call(r.Context(), "reset", map[string]string{
		"token":    strings.TrimSpace(in.Token),
		"password": in.Password,
	}, "")
	if code, msg, ok := reply.Problem(); ok {
		writeErr(w, code, msg)
		return
	}
	if reply.Status != http.StatusOK {
		writeErr(w, http.StatusBadRequest, "That reset link has expired or is invalid. Ask for a new one.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Password changed. Sign in with your new password.",
	})
}
