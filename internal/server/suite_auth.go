package server

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/webauth"
)

// safeSuiteReturn sanitizes a post-auth return path so it is strictly app-relative,
// carries no fragment (required by Grid's return_to validation), and cannot loop
// back into /auth/* routes.
func safeSuiteReturn(raw string) string {
	if idx := strings.IndexByte(raw, '#'); idx >= 0 {
		raw = raw[:idx]
	}
	p := webauth.SafeReturn(raw)
	if p == "/auth" || strings.HasPrefix(p, "/auth/") {
		return "/"
	}
	return p
}

func (s *Server) registerSuiteAuthRoutes() {
	if s.auth.Mode() == "trusted" || s.auth.Mode() == "oidc" {
		s.mux.HandleFunc("POST "+auth.BackchannelLogoutPath, s.handleBackchannelLogout)
	}
	if s.auth.Mode() != "trusted" {
		return
	}
	s.mux.HandleFunc("GET /auth/sso", s.handleSuiteSSOCheck)
	s.mux.HandleFunc("GET "+webauth.CallbackPath, s.handleSuiteSSOCallback)
	s.mux.HandleFunc("GET /auth/handoff", s.handleSuiteHandoff)
}

func (s *Server) suiteHandoffStartURL(next string) string {
	if s.auth.Mode() != "trusted" {
		return ""
	}
	issuer := s.auth.SuiteIssuer()
	clientID := s.auth.ClientID()
	if issuer == "" || clientID == "" {
		return ""
	}
	safeNext := safeSuiteReturn(next)
	returnTo := s.cfg.AppURL + "/auth/handoff?next=" + url.QueryEscape(safeNext)
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("return_to", returnTo)
	return issuer + "/oidc/handoff?" + q.Encode()
}

func (s *Server) suiteSignoutURL() string {
	if s.auth.Mode() != "trusted" && s.auth.Mode() != "oidc" {
		return ""
	}
	issuer := s.auth.SuiteIssuer()
	clientID := s.auth.ClientID()
	if issuer == "" || clientID == "" {
		return ""
	}
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("return_to", s.cfg.AppURL+"/")
	return issuer + "/oidc/signout?" + q.Encode()
}

// handleSuiteSSOCheck initiates a silent OIDC prompt=none authorization request
// to check whether the browser already holds a suite session on the issuer.
func (s *Server) handleSuiteSSOCheck(w http.ResponseWriter, r *http.Request) {
	webauth.NoStore(w)
	rawReturn := r.URL.Query().Get("return")
	if rawReturn == "" {
		rawReturn = r.URL.Query().Get("next")
	}
	returnPath := safeSuiteReturn(rawReturn)

	if _, err := s.auth.AuthenticateBrowser(r); err == nil {
		http.Redirect(w, r, returnPath, http.StatusSeeOther)
		return
	}

	authURL, err := s.auth.BeginSuiteCheck(r.Context(), w, r, returnPath)
	if err != nil {
		log.Printf("visical: suite sso check skipped: %v", err)
		http.Redirect(w, r, returnPath, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

// handleSuiteSSOCallback completes a prompt=none OIDC callback in trusted mode.
// A valid code starts a local VisiCal session for that (issuer, sub); login_required
// (or any failure) returns cleanly to VisiCal's own sign-in page without looping.
func (s *Server) handleSuiteSSOCallback(w http.ResponseWriter, r *http.Request) {
	webauth.NoStore(w)
	res, err := s.auth.FinishSuiteCheck(r.Context(), w, r)
	if err != nil {
		log.Printf("visical: suite sso callback failed: %v", err)
		s.auth.SetSSOCheckedCookie(w)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	returnPath := safeSuiteReturn(res.ReturnPath)
	if res.Error != "" || res.Identity == nil {
		s.auth.SetSSOCheckedCookie(w)
		http.Redirect(w, r, returnPath, http.StatusSeeOther)
		return
	}

	acc, err := s.auth.FindOrProvisionAccount(
		r.Context(),
		res.Issuer,
		res.Identity.Sub,
		res.Identity.Email,
		res.Identity.Name,
	)
	if err != nil {
		log.Printf("visical: suite sso account lookup failed: %v", err)
		s.auth.SetSSOCheckedCookie(w)
		http.Redirect(w, r, returnPath, http.StatusSeeOther)
		return
	}
	s.auth.ClearMFACookie(w)
	s.auth.ClearSSOCheckedCookie(w)
	if err := s.auth.IssueLocalSessionWithSID(r.Context(), w, acc.ID, res.SID); err != nil {
		log.Printf("visical: suite sso session issue failed: %v", err)
		s.auth.SetSSOCheckedCookie(w)
		http.Redirect(w, r, returnPath, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, returnPath, http.StatusSeeOther)
}

// handleSuiteHandoff receives the issuer's handoff_challenge after a trusted
// sign-in on VisiCal's page, mints a single-use finish URL via POST /api/apps/auth/handoff,
// and redirects the browser there. Any failure fails open into VisiCal because
// the user is already signed in locally.
func (s *Server) handleSuiteHandoff(w http.ResponseWriter, r *http.Request) {
	webauth.NoStore(w)
	nextPath := safeSuiteReturn(r.URL.Query().Get("next"))
	challenge := strings.TrimSpace(r.URL.Query().Get("handoff_challenge"))
	if challenge == "" || len(challenge) > 1024 {
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	p, err := s.auth.AuthenticateBrowser(r)
	if err != nil || p == nil || p.Account == nil || p.Account.Subject == "" {
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	finalReturnTo := s.cfg.AppURL + nextPath
	finishURL, sid, err := s.auth.Trusted().Handoff(r.Context(), p.Account.Subject, challenge, finalReturnTo)
	if err != nil {
		log.Printf("visical: suite handoff mint failed (continuing into app): %v", err)
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	if sid != "" {
		_ = s.auth.AttachSessionSID(r.Context(), r, sid)
	}
	http.Redirect(w, r, finishURL, http.StatusSeeOther)
}

// handleBackchannelLogout implements OpenID Connect Back-Channel Logout 1.0
// (POST /auth/backchannel-logout). Requires no cookie and no CSRF token; the
// signed logout_token JWT is the credential.
func (s *Server) handleBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	webauth.NoStore(w)
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid form body")
		return
	}
	rawToken := strings.TrimSpace(r.PostFormValue("logout_token"))
	if rawToken == "" {
		writeErr(w, http.StatusBadRequest, "missing logout_token")
		return
	}
	claims, err := s.auth.VerifyLogoutToken(r.Context(), rawToken)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidLogoutToken) {
			log.Printf("visical: backchannel logout rejected: %v", err)
			writeErr(w, http.StatusBadRequest, "invalid logout_token")
			return
		}
		log.Printf("visical: backchannel logout verification unavailable: %v", err)
		writeErr(w, http.StatusServiceUnavailable, "backchannel logout temporarily unavailable")
		return
	}
	if err := s.auth.RevokeBackchannelLogout(r.Context(), claims); err != nil {
		log.Printf("visical: backchannel logout revoke failed: %v", err)
		writeErr(w, http.StatusInternalServerError, "could not end session")
		return
	}
	w.WriteHeader(http.StatusOK)
}
