package calendar

import (
	"context"
	"errors"
	"time"

	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/store"
)

const (
	ProviderGoogle    = "google"
	ProviderMicrosoft = "microsoft"
)

var (
	ErrProviderNotConfigured = errors.New("calendar provider not configured")
	ErrUnsupportedProvider   = errors.New("unsupported calendar provider")
)

type TokenSet struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type,omitempty"`
	ExpiryUTC    int64  `json:"expiry_utc"`
}

func (t TokenSet) NeedsRefresh(now time.Time) bool {
	if t.AccessToken == "" {
		return true
	}
	if t.ExpiryUTC == 0 {
		return false
	}
	return now.UTC().Unix() >= t.ExpiryUTC-300 // refresh 5 minutes before expiry
}

type RemoteCalendar struct {
	ExternalID string
	Name       string
	Primary    bool
	Writable   bool
}

type EventAttendee struct {
	Name  string
	Email string
}

type EventInput struct {
	Summary          string
	Description      string
	Location         string
	StartUTC         time.Time
	EndUTC           time.Time
	AllDay           bool
	Timezone         string
	RRule            string
	Busy             string // "busy" | "free"
	Attendees        []EventAttendee
	ExternalRef      string
	CreateConference string // "", "google_meet", or "teams"
}

type FullEventPatch struct {
	Title       *string
	Description *string
	Location    *string
	StartUTC    *time.Time
	EndUTC      *time.Time
	AllDay      *bool
	Timezone    *string
	RRule       *string
	Busy        *string
	Attendees   *[]EventAttendee
}

type SyncedEvent struct {
	ExternalID     string
	ETag           string
	Title          string
	Description    string
	Location       string
	MeetingURL     string
	StartUTC       int64
	EndUTC         int64
	AllDay         bool
	Timezone       string
	RRule          string
	ExDates        []int64
	RecurrenceID   string // "<masterExternalID>@<origStartUTC>" for single-occurrence exceptions
	Status         string // confirmed | tentative | cancelled
	Busy           string // busy | free
	OrganizerName  string
	OrganizerEmail string
	Attendees      []store.EventAttendee
	RSVPStatus     string // accepted | tentative | declined | needs_action
	Deleted        bool
}

type SyncEventsResult struct {
	Events        []SyncedEvent
	NextSyncToken string
	ResetRequired bool // provider returned 410 Gone (expired syncToken/deltaLink)
}

type CreatedEvent struct {
	ExternalID string
	MeetingURL string
}

type RemoteEvent struct {
	ExternalID string
	StartUTC   int64
	EndUTC     int64
	Cancelled  bool
	NotFound   bool
}

type WatchChannel struct {
	ChannelID    string
	ResourceID   string
	ExpiresAtUTC int64
}

// Provider abstracts a calendar backend (Google Calendar, Microsoft Graph, and later CalDAV).
type Provider interface {
	Name() string
	Configured() bool
	AuthURL(state, redirectURI string) string
	ExchangeCode(ctx context.Context, code, redirectURI string) (TokenSet, string, error)
	RefreshToken(ctx context.Context, refreshToken string) (TokenSet, error)
	ListCalendars(ctx context.Context, accessToken string) ([]RemoteCalendar, error)
	FetchBusy(ctx context.Context, accessToken string, calendarIDs []string, startUTC, endUTC time.Time) ([]core.Interval, error)
	CreateEvent(ctx context.Context, accessToken, calendarID string, ev EventInput) (CreatedEvent, error)
	UpdateEvent(ctx context.Context, accessToken, calendarID, eventID string, startUTC, endUTC time.Time) error
	PatchEvent(ctx context.Context, accessToken, calendarID, eventID string, patch FullEventPatch) error
	RespondToEvent(ctx context.Context, accessToken, calendarID, eventID, selfEmail, rsvpStatus string) error
	DeleteEvent(ctx context.Context, accessToken, calendarID, eventID string) error
	GetEvent(ctx context.Context, accessToken, calendarID, eventID string) (*RemoteEvent, error)
	SyncEvents(ctx context.Context, accessToken, calendarID, syncToken, selfEmail string, windowStart, windowEnd time.Time) (SyncEventsResult, error)
	WatchCalendar(ctx context.Context, accessToken, calendarID, webhookURL, channelToken string) (*WatchChannel, error)
}
