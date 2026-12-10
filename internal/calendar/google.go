package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/store"
)

type GoogleConfig struct {
	ClientID     string
	ClientSecret string
	AuthBaseURL  string // default: https://accounts.google.com/o/oauth2/v2/auth
	TokenURL     string // default: https://oauth2.googleapis.com/token
	APIBaseURL   string // default: https://www.googleapis.com
	HTTPClient   *http.Client
	Now          func() time.Time
}

type GoogleProvider struct {
	cfg GoogleConfig
}

func NewGoogleProvider(cfg GoogleConfig) *GoogleProvider {
	if cfg.AuthBaseURL == "" {
		cfg.AuthBaseURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = "https://oauth2.googleapis.com/token"
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = "https://www.googleapis.com"
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &GoogleProvider{cfg: cfg}
}

func (g *GoogleProvider) Name() string     { return ProviderGoogle }
func (g *GoogleProvider) Configured() bool { return g.cfg.ClientID != "" && g.cfg.ClientSecret != "" }

func (g *GoogleProvider) AuthURL(state, redirectURI string) string {
	v := url.Values{
		"client_id":     {g.cfg.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {"https://www.googleapis.com/auth/calendar.readonly https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/userinfo.email"},
		"access_type":   {"offline"},
		"prompt":        {"consent"},
		"state":         {state},
	}
	return g.cfg.AuthBaseURL + "?" + v.Encode()
}

func (g *GoogleProvider) ExchangeCode(ctx context.Context, code, redirectURI string) (TokenSet, string, error) {
	if !g.Configured() {
		return TokenSet{}, "", ErrProviderNotConfigured
	}
	form := url.Values{
		"client_id":     {g.cfg.ClientID},
		"client_secret": {g.cfg.ClientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
	}
	tok, err := g.postTokenForm(ctx, form)
	if err != nil {
		return TokenSet{}, "", err
	}
	email, err := g.fetchUserEmail(ctx, tok.AccessToken)
	if err != nil {
		return TokenSet{}, "", err
	}
	return tok, email, nil
}

func (g *GoogleProvider) RefreshToken(ctx context.Context, refreshToken string) (TokenSet, error) {
	if !g.Configured() {
		return TokenSet{}, ErrProviderNotConfigured
	}
	if refreshToken == "" {
		return TokenSet{}, errors.New("missing google refresh token")
	}
	form := url.Values{
		"client_id":     {g.cfg.ClientID},
		"client_secret": {g.cfg.ClientSecret},
		"refresh_token": {refreshToken},
		"grant_type":    {"refresh_token"},
	}
	tok, err := g.postTokenForm(ctx, form)
	if err != nil {
		return TokenSet{}, err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = refreshToken
	}
	return tok, nil
}

func (g *GoogleProvider) postTokenForm(ctx context.Context, form url.Values) (TokenSet, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g.cfg.HTTPClient.Do(req)
	if err != nil {
		return TokenSet{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var ge struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(raw, &ge) == nil && ge.Error != "" {
			return TokenSet{}, fmt.Errorf("google token endpoint HTTP %d (%s: %s)", resp.StatusCode, ge.Error, ge.Description)
		}
		return TokenSet{}, fmt.Errorf("google token endpoint HTTP %d", resp.StatusCode)
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return TokenSet{}, err
	}
	if out.AccessToken == "" {
		return TokenSet{}, errors.New("google token response missing access_token")
	}
	return TokenSet{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		TokenType:    out.TokenType,
		ExpiryUTC:    g.cfg.Now().UTC().Unix() + out.ExpiresIn,
	}, nil
}

func (g *GoogleProvider) fetchUserEmail(ctx context.Context, accessToken string) (string, error) {
	var out struct {
		Email string `json:"email"`
	}
	if err := g.doJSON(ctx, http.MethodGet, g.cfg.APIBaseURL+"/oauth2/v2/userinfo", accessToken, nil, &out); err != nil {
		return "", err
	}
	if out.Email == "" {
		return "", errors.New("google userinfo missing email")
	}
	return out.Email, nil
}

func (g *GoogleProvider) ListCalendars(ctx context.Context, accessToken string) ([]RemoteCalendar, error) {
	var all []RemoteCalendar
	pageToken := ""
	for {
		u := g.cfg.APIBaseURL + "/calendar/v3/users/me/calendarList?minAccessRole=freeBusyReader"
		if pageToken != "" {
			u += "&pageToken=" + url.QueryEscape(pageToken)
		}
		var out struct {
			Items []struct {
				ID         string `json:"id"`
				Summary    string `json:"summary"`
				Primary    bool   `json:"primary"`
				AccessRole string `json:"accessRole"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := g.doJSON(ctx, http.MethodGet, u, accessToken, nil, &out); err != nil {
			return nil, err
		}
		for _, item := range out.Items {
			all = append(all, RemoteCalendar{
				ExternalID: item.ID,
				Name:       item.Summary,
				Primary:    item.Primary,
				Writable:   item.AccessRole == "owner" || item.AccessRole == "writer",
			})
		}
		if out.NextPageToken == "" {
			break
		}
		pageToken = out.NextPageToken
	}
	return all, nil
}

func (g *GoogleProvider) FetchBusy(ctx context.Context, accessToken string, calendarIDs []string, startUTC, endUTC time.Time) ([]core.Interval, error) {
	if len(calendarIDs) == 0 {
		return nil, nil
	}
	items := make([]map[string]string, 0, len(calendarIDs))
	for _, id := range calendarIDs {
		items = append(items, map[string]string{"id": id})
	}
	payload := map[string]any{
		"timeMin": startUTC.UTC().Format(time.RFC3339),
		"timeMax": endUTC.UTC().Format(time.RFC3339),
		"items":   items,
	}
	var out struct {
		Calendars map[string]struct {
			Errors []struct {
				Domain string `json:"domain"`
				Reason string `json:"reason"`
			} `json:"errors"`
			Busy []struct {
				Start string `json:"start"`
				End   string `json:"end"`
			} `json:"busy"`
		} `json:"calendars"`
	}
	if err := g.doJSON(ctx, http.MethodPost, g.cfg.APIBaseURL+"/calendar/v3/freeBusy", accessToken, payload, &out); err != nil {
		return nil, err
	}

	var busy []core.Interval
	for _, calID := range calendarIDs {
		entry, ok := out.Calendars[calID]
		if !ok {
			return nil, fmt.Errorf("google freeBusy omitted calendar %q", calID)
		}
		if len(entry.Errors) > 0 {
			return nil, fmt.Errorf("google freeBusy error on calendar %q: %s", calID, entry.Errors[0].Reason)
		}
		for _, b := range entry.Busy {
			st, err1 := time.Parse(time.RFC3339, b.Start)
			en, err2 := time.Parse(time.RFC3339, b.End)
			if err1 != nil || err2 != nil || !en.After(st) {
				continue
			}
			busy = append(busy, core.Interval{StartUTC: st.Unix(), EndUTC: en.Unix()})
		}
	}
	return busy, nil
}

func (g *GoogleProvider) CreateEvent(ctx context.Context, accessToken, calendarID string, ev EventInput) (CreatedEvent, error) {
	attendees := make([]map[string]string, 0, len(ev.Attendees))
	for _, a := range ev.Attendees {
		attendees = append(attendees, map[string]string{
			"email":       a.Email,
			"displayName": a.Name,
		})
	}
	payload := map[string]any{
		"summary":     ev.Summary,
		"description": ev.Description,
		"location":    ev.Location,
		"start":       map[string]string{"dateTime": ev.StartUTC.UTC().Format(time.RFC3339)},
		"end":         map[string]string{"dateTime": ev.EndUTC.UTC().Format(time.RFC3339)},
		"attendees":   attendees,
	}
	if ev.ExternalRef != "" {
		payload["extendedProperties"] = map[string]any{
			"private": map[string]string{"visical_booking_id": ev.ExternalRef},
		}
	}
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events?sendUpdates=all", g.cfg.APIBaseURL, url.PathEscape(calendarID))
	if ev.CreateConference == "google_meet" {
		reqID := ev.ExternalRef
		if reqID == "" {
			reqID = store.NewID("meet")
		}
		payload["conferenceData"] = map[string]any{
			"createRequest": map[string]any{
				"requestId":             reqID,
				"conferenceSolutionKey": map[string]string{"type": "hangoutsMeet"},
			},
		}
		u += "&conferenceDataVersion=1"
	}
	var out struct {
		ID             string `json:"id"`
		HangoutLink    string `json:"hangoutLink"`
		ConferenceData *struct {
			EntryPoints []struct {
				EntryPointType string `json:"entryPointType"`
				URI            string `json:"uri"`
			} `json:"entryPoints"`
		} `json:"conferenceData"`
	}
	if err := g.doJSON(ctx, http.MethodPost, u, accessToken, payload, &out); err != nil {
		return CreatedEvent{}, err
	}
	if out.ID == "" {
		return CreatedEvent{}, errors.New("google create event returned empty id")
	}
	meetingURL := strings.TrimSpace(out.HangoutLink)
	if meetingURL == "" && out.ConferenceData != nil {
		for _, ep := range out.ConferenceData.EntryPoints {
			if ep.EntryPointType == "video" && strings.TrimSpace(ep.URI) != "" {
				meetingURL = strings.TrimSpace(ep.URI)
				break
			}
		}
	}
	return CreatedEvent{ExternalID: out.ID, MeetingURL: meetingURL}, nil
}

func (g *GoogleProvider) UpdateEvent(ctx context.Context, accessToken, calendarID, eventID string, startUTC, endUTC time.Time) error {
	payload := map[string]any{
		"start": map[string]string{"dateTime": startUTC.UTC().Format(time.RFC3339)},
		"end":   map[string]string{"dateTime": endUTC.UTC().Format(time.RFC3339)},
	}
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events/%s?sendUpdates=all", g.cfg.APIBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	return g.doJSON(ctx, http.MethodPatch, u, accessToken, payload, nil)
}

func (g *GoogleProvider) DeleteEvent(ctx context.Context, accessToken, calendarID, eventID string) error {
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events/%s?sendUpdates=all", g.cfg.APIBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := g.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("google delete event HTTP %d", resp.StatusCode)
}

func (g *GoogleProvider) GetEvent(ctx context.Context, accessToken, calendarID, eventID string) (*RemoteEvent, error) {
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events/%s", g.cfg.APIBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := g.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return &RemoteEvent{ExternalID: eventID, Cancelled: true, NotFound: true}, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("google get event HTTP %d", resp.StatusCode)
	}
	var out struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Start  struct {
			DateTime string `json:"dateTime"`
		} `json:"start"`
		End struct {
			DateTime string `json:"dateTime"`
		} `json:"end"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.Status == "cancelled" {
		return &RemoteEvent{ExternalID: out.ID, Cancelled: true}, nil
	}
	st, err1 := time.Parse(time.RFC3339, out.Start.DateTime)
	en, err2 := time.Parse(time.RFC3339, out.End.DateTime)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("google event %q missing RFC3339 start/end", eventID)
	}
	return &RemoteEvent{
		ExternalID: out.ID,
		StartUTC:   st.UTC().Unix(),
		EndUTC:     en.UTC().Unix(),
	}, nil
}

func (g *GoogleProvider) WatchCalendar(ctx context.Context, accessToken, calendarID, webhookURL, channelToken string) (*WatchChannel, error) {
	channelID := store.NewID("gch")
	payload := map[string]any{
		"id":      channelID,
		"type":    "web_hook",
		"address": webhookURL,
		"token":   channelToken,
	}
	u := fmt.Sprintf("%s/calendar/v3/calendars/%s/events/watch", g.cfg.APIBaseURL, url.PathEscape(calendarID))
	var out struct {
		ID         string `json:"id"`
		ResourceID string `json:"resourceId"`
		Expiration string `json:"expiration"` // unix milliseconds as string
	}
	if err := g.doJSON(ctx, http.MethodPost, u, accessToken, payload, &out); err != nil {
		return nil, err
	}
	var expSec int64
	if out.Expiration != "" {
		var expMs int64
		_, _ = fmt.Sscanf(out.Expiration, "%d", &expMs)
		expSec = expMs / 1000
	}
	if expSec == 0 {
		expSec = time.Now().UTC().Add(6 * 24 * time.Hour).Unix()
	}
	return &WatchChannel{
		ChannelID:    out.ID,
		ResourceID:   out.ResourceID,
		ExpiresAtUTC: expSec,
	}, nil
}

func (g *GoogleProvider) doJSON(ctx context.Context, method, targetURL, accessToken string, reqBody any, respOut any) error {
	var body io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("google api %s HTTP %d", method, resp.StatusCode)
	}
	if respOut != nil && len(raw) > 0 {
		return json.Unmarshal(raw, respOut)
	}
	return nil
}
