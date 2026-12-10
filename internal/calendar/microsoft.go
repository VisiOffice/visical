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
)

type MicrosoftConfig struct {
	ClientID     string
	ClientSecret string
	Tenant       string // default: "common" (work/school Microsoft 365 + personal Outlook)
	AuthBaseURL  string // default: https://login.microsoftonline.com/<tenant>/oauth2/v2.0/authorize
	TokenURL     string // default: https://login.microsoftonline.com/<tenant>/oauth2/v2.0/token
	GraphBaseURL string // default: https://graph.microsoft.com/v1.0
	HTTPClient   *http.Client
	Now          func() time.Time
}

type MicrosoftProvider struct {
	cfg MicrosoftConfig
}

func NewMicrosoftProvider(cfg MicrosoftConfig) *MicrosoftProvider {
	if cfg.Tenant == "" {
		cfg.Tenant = "common"
	}
	if cfg.AuthBaseURL == "" {
		cfg.AuthBaseURL = fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/authorize", cfg.Tenant)
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = fmt.Sprintf("https://login.microsoftonline.com/%s/oauth2/v2.0/token", cfg.Tenant)
	}
	if cfg.GraphBaseURL == "" {
		cfg.GraphBaseURL = "https://graph.microsoft.com/v1.0"
	}
	cfg.GraphBaseURL = strings.TrimRight(cfg.GraphBaseURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &MicrosoftProvider{cfg: cfg}
}

func (m *MicrosoftProvider) Name() string     { return ProviderMicrosoft }
func (m *MicrosoftProvider) Configured() bool { return m.cfg.ClientID != "" && m.cfg.ClientSecret != "" }

func (m *MicrosoftProvider) AuthURL(state, redirectURI string) string {
	v := url.Values{
		"client_id":     {m.cfg.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"response_mode": {"query"},
		"scope":         {"offline_access User.Read Calendars.ReadWrite"},
		"state":         {state},
	}
	return m.cfg.AuthBaseURL + "?" + v.Encode()
}

func (m *MicrosoftProvider) ExchangeCode(ctx context.Context, code, redirectURI string) (TokenSet, string, error) {
	if !m.Configured() {
		return TokenSet{}, "", ErrProviderNotConfigured
	}
	form := url.Values{
		"client_id":     {m.cfg.ClientID},
		"client_secret": {m.cfg.ClientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
		"scope":         {"offline_access User.Read Calendars.ReadWrite"},
	}
	tok, err := m.postTokenForm(ctx, form)
	if err != nil {
		return TokenSet{}, "", err
	}
	email, err := m.fetchUserEmail(ctx, tok.AccessToken)
	if err != nil {
		return TokenSet{}, "", err
	}
	return tok, email, nil
}

func (m *MicrosoftProvider) RefreshToken(ctx context.Context, refreshToken string) (TokenSet, error) {
	if !m.Configured() {
		return TokenSet{}, ErrProviderNotConfigured
	}
	if refreshToken == "" {
		return TokenSet{}, errors.New("missing microsoft refresh token")
	}
	form := url.Values{
		"client_id":     {m.cfg.ClientID},
		"client_secret": {m.cfg.ClientSecret},
		"refresh_token": {refreshToken},
		"grant_type":    {"refresh_token"},
		"scope":         {"offline_access User.Read Calendars.ReadWrite"},
	}
	tok, err := m.postTokenForm(ctx, form)
	if err != nil {
		return TokenSet{}, err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = refreshToken
	}
	return tok, nil
}

func (m *MicrosoftProvider) postTokenForm(ctx context.Context, form url.Values) (TokenSet, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return TokenSet{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return TokenSet{}, fmt.Errorf("microsoft token endpoint HTTP %d", resp.StatusCode)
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
		return TokenSet{}, errors.New("microsoft token response missing access_token")
	}
	return TokenSet{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		TokenType:    out.TokenType,
		ExpiryUTC:    m.cfg.Now().UTC().Unix() + out.ExpiresIn,
	}, nil
}

func (m *MicrosoftProvider) fetchUserEmail(ctx context.Context, accessToken string) (string, error) {
	var out struct {
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
	}
	if err := m.doJSON(ctx, http.MethodGet, m.cfg.GraphBaseURL+"/me?$select=mail,userPrincipalName", accessToken, nil, nil, &out); err != nil {
		return "", err
	}
	if out.Mail != "" {
		return out.Mail, nil
	}
	if out.UserPrincipalName != "" {
		return out.UserPrincipalName, nil
	}
	return "", errors.New("microsoft /me missing mail and userPrincipalName")
}

func (m *MicrosoftProvider) ListCalendars(ctx context.Context, accessToken string) ([]RemoteCalendar, error) {
	var all []RemoteCalendar
	nextURL := m.cfg.GraphBaseURL + "/me/calendars?$select=id,name,isDefaultCalendar,canEdit&$top=100"
	for nextURL != "" {
		var out struct {
			Value []struct {
				ID                string `json:"id"`
				Name              string `json:"name"`
				IsDefaultCalendar bool   `json:"isDefaultCalendar"`
				CanEdit           bool   `json:"canEdit"`
			} `json:"value"`
			NextLink string `json:"@odata.nextLink"`
		}
		if err := m.doJSON(ctx, http.MethodGet, nextURL, accessToken, nil, nil, &out); err != nil {
			return nil, err
		}
		for _, item := range out.Value {
			all = append(all, RemoteCalendar{
				ExternalID: item.ID,
				Name:       item.Name,
				Primary:    item.IsDefaultCalendar,
				Writable:   item.CanEdit,
			})
		}
		nextURL = out.NextLink
	}
	return all, nil
}

// parseGraphUTC parses Microsoft Graph's UTC timestamps, which omit the trailing 'Z'
// when Prefer: outlook.timezone="UTC" is set (e.g. "2026-12-09T15:00:00.0000000").
func parseGraphUTC(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02T15:04:05.9999999", raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02T15:04:05", raw); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unparseable graph timestamp %q", raw)
}

// FetchBusy uses /me/calendars/{id}/calendarView per checked calendar so secondary
// Outlook / Microsoft 365 calendars and recurring event occurrences are checked accurately.
func (m *MicrosoftProvider) FetchBusy(ctx context.Context, accessToken string, calendarIDs []string, startUTC, endUTC time.Time) ([]core.Interval, error) {
	if len(calendarIDs) == 0 {
		return nil, nil
	}
	headers := map[string]string{
		"Prefer": `outlook.timezone="UTC"`,
	}
	q := url.Values{
		"startDateTime": {startUTC.UTC().Format(time.RFC3339)},
		"endDateTime":   {endUTC.UTC().Format(time.RFC3339)},
		"$select":       {"id,start,end,showAs,isCancelled"},
		"$top":          {"250"},
	}.Encode()

	var busy []core.Interval
	for _, calID := range calendarIDs {
		nextURL := fmt.Sprintf("%s/me/calendars/%s/calendarView?%s", m.cfg.GraphBaseURL, url.PathEscape(calID), q)
		for nextURL != "" {
			var out struct {
				Value []struct {
					ShowAs      string `json:"showAs"`
					IsCancelled bool   `json:"isCancelled"`
					Start       struct {
						DateTime string `json:"dateTime"`
					} `json:"start"`
					End struct {
						DateTime string `json:"dateTime"`
					} `json:"end"`
				} `json:"value"`
				NextLink string `json:"@odata.nextLink"`
			}
			if err := m.doJSON(ctx, http.MethodGet, nextURL, accessToken, headers, nil, &out); err != nil {
				return nil, fmt.Errorf("microsoft calendarView %q: %w", calID, err)
			}
			for _, ev := range out.Value {
				if ev.IsCancelled || strings.EqualFold(ev.ShowAs, "free") {
					continue
				}
				st, err1 := parseGraphUTC(ev.Start.DateTime)
				en, err2 := parseGraphUTC(ev.End.DateTime)
				if err1 != nil || err2 != nil || !en.After(st) {
					continue
				}
				busy = append(busy, core.Interval{StartUTC: st.Unix(), EndUTC: en.Unix()})
			}
			nextURL = out.NextLink
		}
	}
	return busy, nil
}

func (m *MicrosoftProvider) CreateEvent(ctx context.Context, accessToken, calendarID string, ev EventInput) (CreatedEvent, error) {
	attendees := make([]map[string]any, 0, len(ev.Attendees))
	for _, a := range ev.Attendees {
		attendees = append(attendees, map[string]any{
			"emailAddress": map[string]string{
				"address": a.Email,
				"name":    a.Name,
			},
			"type": "required",
		})
	}
	payload := map[string]any{
		"subject": ev.Summary,
		"body": map[string]string{
			"contentType": "text",
			"content":     ev.Description,
		},
		"location": map[string]string{
			"displayName": ev.Location,
		},
		"start": map[string]string{
			"dateTime": ev.StartUTC.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
		"end": map[string]string{
			"dateTime": ev.EndUTC.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
		"attendees": attendees,
	}
	if ev.ExternalRef != "" {
		payload["transactionId"] = ev.ExternalRef
	}
	if ev.CreateConference == "teams" {
		payload["isOnlineMeeting"] = true
		payload["onlineMeetingProvider"] = "teamsForBusiness"
	}
	u := fmt.Sprintf("%s/me/calendars/%s/events", m.cfg.GraphBaseURL, url.PathEscape(calendarID))
	var out struct {
		ID               string `json:"id"`
		OnlineMeetingURL string `json:"onlineMeetingUrl"`
		OnlineMeeting    *struct {
			JoinURL string `json:"joinUrl"`
		} `json:"onlineMeeting"`
	}
	if err := m.doJSON(ctx, http.MethodPost, u, accessToken, nil, payload, &out); err != nil {
		return CreatedEvent{}, err
	}
	if out.ID == "" {
		return CreatedEvent{}, errors.New("microsoft create event returned empty id")
	}
	meetingURL := ""
	if out.OnlineMeeting != nil && strings.TrimSpace(out.OnlineMeeting.JoinURL) != "" {
		meetingURL = strings.TrimSpace(out.OnlineMeeting.JoinURL)
	} else if strings.TrimSpace(out.OnlineMeetingURL) != "" {
		meetingURL = strings.TrimSpace(out.OnlineMeetingURL)
	}
	return CreatedEvent{ExternalID: out.ID, MeetingURL: meetingURL}, nil
}

func (m *MicrosoftProvider) UpdateEvent(ctx context.Context, accessToken, calendarID, eventID string, startUTC, endUTC time.Time) error {
	payload := map[string]any{
		"start": map[string]string{
			"dateTime": startUTC.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
		"end": map[string]string{
			"dateTime": endUTC.UTC().Format("2006-01-02T15:04:05"),
			"timeZone": "UTC",
		},
	}
	u := fmt.Sprintf("%s/me/calendars/%s/events/%s", m.cfg.GraphBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	return m.doJSON(ctx, http.MethodPatch, u, accessToken, nil, payload, nil)
}

func (m *MicrosoftProvider) DeleteEvent(ctx context.Context, accessToken, calendarID, eventID string) error {
	u := fmt.Sprintf("%s/me/calendars/%s/events/%s", m.cfg.GraphBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("microsoft delete event HTTP %d", resp.StatusCode)
}

func (m *MicrosoftProvider) GetEvent(ctx context.Context, accessToken, calendarID, eventID string) (*RemoteEvent, error) {
	u := fmt.Sprintf("%s/me/calendars/%s/events/%s?$select=id,start,end,isCancelled", m.cfg.GraphBaseURL, url.PathEscape(calendarID), url.PathEscape(eventID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Prefer", `outlook.timezone="UTC"`)
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return &RemoteEvent{ExternalID: eventID, Cancelled: true, NotFound: true}, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("microsoft get event HTTP %d", resp.StatusCode)
	}
	var out struct {
		ID          string `json:"id"`
		IsCancelled bool   `json:"isCancelled"`
		Start       struct {
			DateTime string `json:"dateTime"`
		} `json:"start"`
		End struct {
			DateTime string `json:"dateTime"`
		} `json:"end"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.IsCancelled {
		return &RemoteEvent{ExternalID: out.ID, Cancelled: true}, nil
	}
	st, err1 := parseGraphUTC(out.Start.DateTime)
	en, err2 := parseGraphUTC(out.End.DateTime)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("microsoft event %q missing start/end", eventID)
	}
	return &RemoteEvent{
		ExternalID: out.ID,
		StartUTC:   st.Unix(),
		EndUTC:     en.Unix(),
	}, nil
}

func (m *MicrosoftProvider) WatchCalendar(ctx context.Context, accessToken, calendarID, webhookURL, channelToken string) (*WatchChannel, error) {
	// Microsoft Graph Outlook calendar subscriptions allow up to ~4230 minutes (~2.9 days).
	exp := time.Now().UTC().Add(4200 * time.Minute)
	payload := map[string]any{
		"changeType":         "updated,deleted",
		"notificationUrl":    webhookURL,
		"resource":           fmt.Sprintf("/me/calendars/%s/events", url.PathEscape(calendarID)),
		"expirationDateTime": exp.Format(time.RFC3339),
		"clientState":        channelToken,
	}
	var out struct {
		ID                 string `json:"id"`
		ExpirationDateTime string `json:"expirationDateTime"`
	}
	if err := m.doJSON(ctx, http.MethodPost, m.cfg.GraphBaseURL+"/subscriptions", accessToken, nil, payload, &out); err != nil {
		return nil, err
	}
	expSec := exp.Unix()
	if parsed, err := time.Parse(time.RFC3339, out.ExpirationDateTime); err == nil {
		expSec = parsed.UTC().Unix()
	}
	return &WatchChannel{
		ChannelID:    out.ID,
		ExpiresAtUTC: expSec,
	}, nil
}

func (m *MicrosoftProvider) doJSON(ctx context.Context, method, targetURL, accessToken string, extraHeaders map[string]string, reqBody any, respOut any) error {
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
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := m.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("microsoft graph %s HTTP %d", method, resp.StatusCode)
	}
	if respOut != nil && len(raw) > 0 {
		return json.Unmarshal(raw, respOut)
	}
	return nil
}
