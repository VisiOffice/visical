package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/VisiOffice/visical/internal/core"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrSlotConflict  = errors.New("slot is no longer available")
	ErrAlreadyUndone = errors.New("audit entry already undone")
)

const (
	OwnerAccount  = "account"
	OwnerResource = "resource"
	OwnerClient   = "client"

	BookingPendingApproval   = "pending_approval"
	BookingAwaitingPayment   = "awaiting_payment"
	BookingAwaitingSignature = "awaiting_signature"
	BookingConfirmed         = "confirmed"
	BookingCancelled         = "cancelled"
	BookingDeclined          = "declined"
	BookingNoShow            = "no_show"

	ScopeRead    = "read"
	ScopePropose = "propose"
	ScopeAct     = "act"
)

type Actor struct {
	Type      string // 'host' | 'token' | 'client' | 'invitee' | 'system'
	ID        string
	AccountID string
}

type Connection struct {
	ID              string     `json:"id"`
	AccountID       string     `json:"account_id"`
	Provider        string     `json:"provider"` // 'google' | 'microsoft' | 'caldav'
	ProviderEmail   string     `json:"provider_email"`
	EncryptedTokens string     `json:"-"` // NEVER serialized to API responses
	Status          string     `json:"status"`
	Calendars       []Calendar `json:"calendars,omitempty"`
	CreatedAt       int64      `json:"created_at"`
	UpdatedAt       int64      `json:"updated_at"`
}

type Calendar struct {
	ID               string `json:"id"`
	ConnectionID     string `json:"connection_id"`
	ExternalID       string `json:"external_id"`
	Name             string `json:"name"`
	CheckConflicts   bool   `json:"check_conflicts"`
	WriteBookings    bool   `json:"write_bookings"`
	SyncToken        string `json:"-"`
	WebhookChannelID string `json:"-"`
	WebhookExpiresAt int64  `json:"webhook_expires_at,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type CalendarPrefs struct {
	EventLayout        string   `json:"event_layout"` // "side_by_side" | "overlap"
	Zoom               int      `json:"zoom"`         // 25 | 50 | 75 | 100
	ShowWeekNumbers    bool     `json:"show_week_numbers"`
	DimPastEvents      bool     `json:"dim_past_events"`
	MergeDuplicates    bool     `json:"merge_duplicates"`
	HideWeekends       bool     `json:"hide_weekends"`
	ShowDeclinedEvents bool     `json:"show_declined_events"`
	DefaultMeetingMin  int      `json:"default_meeting_min"`
	SpeedyMeetings     bool     `json:"speedy_meetings"`
	InternalDomains    []string `json:"internal_domains"`
}

func DefaultCalendarPrefs() CalendarPrefs {
	return CalendarPrefs{
		EventLayout:        "side_by_side",
		Zoom:               50,
		ShowWeekNumbers:    false,
		DimPastEvents:      true,
		MergeDuplicates:    true,
		HideWeekends:       false,
		ShowDeclinedEvents: false,
		DefaultMeetingMin:  30,
		SpeedyMeetings:     false,
		InternalDomains:    []string{},
	}
}

func NormalizeCalendarPrefs(p CalendarPrefs) CalendarPrefs {
	if p.EventLayout != "overlap" && p.EventLayout != "side_by_side" {
		p.EventLayout = "side_by_side"
	}
	switch p.Zoom {
	case 25, 50, 75, 100:
	default:
		p.Zoom = 50
	}
	if p.DefaultMeetingMin < 5 || p.DefaultMeetingMin > 240 {
		p.DefaultMeetingMin = 30
	}
	if p.InternalDomains == nil {
		p.InternalDomains = []string{}
	}
	return p
}

type Account struct {
	ID             string        `json:"id"`
	Issuer         string        `json:"issuer"`
	Subject        string        `json:"subject"`
	Slug           string        `json:"slug"`
	Email          string        `json:"email"`
	Name           string        `json:"name"`
	Timezone       string        `json:"timezone"`
	WelcomeMessage string        `json:"welcome_message"`
	BrandColor     string        `json:"brand_color"`
	BookingTheme   string        `json:"booking_theme"` // "auto" | "light" | "dark"
	HideBranding   bool          `json:"hide_branding"`
	LogoURL        string        `json:"logo_url"`
	TimeFormat     string        `json:"time_format"` // "12h" | "24h"
	CalendarPrefs  CalendarPrefs `json:"calendar_prefs"`
	PasswordHash   string        `json:"-"`
	IsOwner        bool          `json:"is_owner"`
	CreatedAt      int64         `json:"created_at"`
	UpdatedAt      int64         `json:"updated_at"`
}

type Resource struct {
	ID        string         `json:"id"`
	OwnerType string         `json:"owner_type"`
	OwnerID   string         `json:"owner_id"`
	Slug      string         `json:"slug"`
	Name      string         `json:"name"`
	Timezone  string         `json:"timezone"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt int64          `json:"created_at"`
	UpdatedAt int64          `json:"updated_at"`
}

type Schedule struct {
	ID        string              `json:"id"`
	OwnerType string              `json:"owner_type"`
	OwnerID   string              `json:"owner_id"`
	Name      string              `json:"name"`
	Timezone  string              `json:"timezone"`
	IsDefault bool                `json:"is_default"`
	Weekly    []core.WeeklyWindow `json:"weekly"`
	Overrides []core.DateOverride `json:"overrides"`
	CreatedAt int64               `json:"created_at"`
	UpdatedAt int64               `json:"updated_at"`
}

type Question struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // 'text' | 'textarea' | 'select' | 'checkbox'
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
}

type EventType struct {
	ID                 string     `json:"id"`
	OwnerType          string     `json:"owner_type"`
	OwnerID            string     `json:"owner_id"`
	ScheduleID         string     `json:"schedule_id"`
	Slug               string     `json:"slug"`
	Name               string     `json:"name"`
	Description        string     `json:"description"`
	DurationMin        int32      `json:"duration_min"`
	StepMin            int32      `json:"step_min"`
	BufferBeforeMin    int32      `json:"buffer_before_min"`
	BufferAfterMin     int32      `json:"buffer_after_min"`
	MinNoticeMin       int32      `json:"min_notice_min"`
	MaxAdvanceDays     int32      `json:"max_advance_days"`
	MaxBookingsPerDay  int32      `json:"max_bookings_per_day"`
	LocationType       string     `json:"location_type"`
	LocationValue      string     `json:"location_value"`
	Questions          []Question `json:"questions"`
	RequiresApproval   bool       `json:"requires_approval"`
	HoldExpiryMin      int32      `json:"hold_expiry_min"`
	ReminderOffsetsMin []int32    `json:"reminder_offsets_min"`
	FollowupOffsetMin  int32      `json:"followup_offset_min"`
	RedirectURL        string     `json:"redirect_url"`
	Active             bool       `json:"active"`
	CreatedAt          int64      `json:"created_at"`
	UpdatedAt          int64      `json:"updated_at"`
}

type Attendee struct {
	ID        string `json:"id"`
	BookingID string `json:"booking_id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Timezone  string `json:"timezone"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

type Booking struct {
	ID                 string            `json:"id"`
	EventTypeID        string            `json:"event_type_id"`
	OwnerType          string            `json:"owner_type"`
	OwnerID            string            `json:"owner_id"`
	StartUTC           int64             `json:"start_utc"`
	EndUTC             int64             `json:"end_utc"`
	HostTimezone       string            `json:"host_timezone"`
	InviteeTimezone    string            `json:"invitee_timezone"`
	Status             string            `json:"status"`
	HoldExpiresAt      int64             `json:"hold_expires_at,omitempty"`
	CancelToken        string            `json:"cancel_token,omitempty"`
	RescheduleToken    string            `json:"reschedule_token,omitempty"`
	ExternalEventID    string            `json:"external_event_id,omitempty"`
	ExternalCalendarID string            `json:"external_calendar_id,omitempty"`
	MeetingURL         string            `json:"meeting_url,omitempty"`
	ClientID           string            `json:"client_id,omitempty"`
	ExternalRef        string            `json:"external_ref,omitempty"`
	Answers            map[string]string `json:"answers,omitempty"`
	Notes              string            `json:"notes,omitempty"`
	Attendees          []Attendee        `json:"attendees"`
	CreatedAt          int64             `json:"created_at"`
	UpdatedAt          int64             `json:"updated_at"`
}

type AgentToken struct {
	ID           string   `json:"id"`
	AccountID    string   `json:"account_id"`
	Name         string   `json:"name"`
	TokenHash    string   `json:"-"`
	Scope        string   `json:"scope"`
	EventTypeIDs []string `json:"event_type_ids"`
	LastUsedAt   int64    `json:"last_used_at,omitempty"`
	CreatedAt    int64    `json:"created_at"`
	RevokedAt    int64    `json:"revoked_at,omitempty"`
}

type EmbedClient struct {
	ID               string `json:"id"`
	OwnerAccountID   string `json:"owner_account_id"`
	Name             string `json:"name"`
	ClientID         string `json:"client_id"`
	ClientSecretHash string `json:"-"`
	CreatedAt        int64  `json:"created_at"`
	RevokedAt        int64  `json:"revoked_at,omitempty"`
}

type Webhook struct {
	ID        string   `json:"id"`
	OwnerType string   `json:"owner_type"`
	OwnerID   string   `json:"owner_id"`
	URL       string   `json:"url"`
	Secret    string   `json:"secret,omitempty"`
	Events    []string `json:"events"`
	Active    bool     `json:"active"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
}

type WebhookDelivery struct {
	ID             string `json:"id"`
	WebhookID      string `json:"webhook_id"`
	EventType      string `json:"event_type"`
	PayloadJSON    string `json:"payload_json"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	LastStatusCode int    `json:"last_status_code"`
	LastError      string `json:"last_error,omitempty"`
	NextRetryAt    int64  `json:"next_retry_at,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	DeliveredAt    int64  `json:"delivered_at,omitempty"`
}

type CustomDomain struct {
	ID           string `json:"id"`
	OwnerType    string `json:"owner_type"`
	OwnerID      string `json:"owner_id"`
	Domain       string `json:"domain"`
	Verified     bool   `json:"verified"`
	HideBranding bool   `json:"hide_branding"`
	CreatedAt    int64  `json:"created_at"`
}

type AuditEntry struct {
	ID         string `json:"id"`
	ActorType  string `json:"actor_type"`
	ActorID    string `json:"actor_id"`
	AccountID  string `json:"account_id"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	Action     string `json:"action"`
	BeforeJSON string `json:"before_json,omitempty"`
	AfterJSON  string `json:"after_json,omitempty"`
	UndoneAt   int64  `json:"undone_at,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

type NativeCalendar struct {
	ID             string `json:"id"`
	AccountID      string `json:"account_id"`
	Name           string `json:"name"`
	Color          string `json:"color"`
	Timezone       string `json:"timezone"`
	IsDefault      bool   `json:"is_default"`
	Visible        bool   `json:"visible"`
	CheckConflicts bool   `json:"check_conflicts"`
	FeedToken      string `json:"feed_token,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type EventAttendee struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	RSVP  string `json:"rsvp,omitempty"` // accepted | tentative | declined | needs_action
}

type CalendarEvent struct {
	ID              string          `json:"id"`
	AccountID       string          `json:"account_id"`
	CalendarSource  string          `json:"calendar_source"` // native | google | microsoft
	CalendarID      string          `json:"calendar_id"`
	ExternalEventID string          `json:"external_event_id,omitempty"`
	ETag            string          `json:"etag,omitempty"`
	Title           string          `json:"title"`
	Description     string          `json:"description,omitempty"`
	Location        string          `json:"location,omitempty"`
	MeetingURL      string          `json:"meeting_url,omitempty"`
	StartUTC        int64           `json:"start_utc"`
	EndUTC          int64           `json:"end_utc"`
	AllDay          bool            `json:"all_day"`
	Timezone        string          `json:"timezone"`
	RRule           string          `json:"rrule,omitempty"`
	ExDates         []int64         `json:"exdates,omitempty"`
	RecurrenceID    string          `json:"recurrence_id,omitempty"`
	Status          string          `json:"status"` // confirmed | tentative | cancelled
	Busy            string          `json:"busy"`   // busy | free
	OrganizerName   string          `json:"organizer_name,omitempty"`
	OrganizerEmail  string          `json:"organizer_email,omitempty"`
	Attendees       []EventAttendee `json:"attendees"`
	RSVPStatus      string          `json:"rsvp_status"` // accepted | tentative | declined | needs_action
	BookingID       string          `json:"booking_id,omitempty"`
	Color           string          `json:"color,omitempty"`
	Sequence        int             `json:"sequence,omitempty"`
	DTStampUTC      int64           `json:"dtstamp_utc,omitempty"`
	CreatedAt       int64           `json:"created_at"`
	UpdatedAt       int64           `json:"updated_at"`
}

const (
	SlotOfferOpen     = "open"
	SlotOfferBooked   = "booked"
	SlotOfferReleased = "released"
	SlotOfferExpired  = "expired"
)

type SlotOffer struct {
	ID                       string          `json:"id"`
	AccountID                string          `json:"account_id"`
	Token                    string          `json:"token"`
	EventTypeID              string          `json:"event_type_id,omitempty"`
	Title                    string          `json:"title"`
	Description              string          `json:"description,omitempty"`
	DurationMin              int             `json:"duration_min"`
	Timezone                 string          `json:"timezone"`
	Windows                  []core.Interval `json:"windows"`
	Conferencing             string          `json:"conferencing,omitempty"` // "" | google_meet | teams | custom
	Location                 string          `json:"location,omitempty"`
	CalendarID               string          `json:"calendar_id,omitempty"`
	Attendees                []EventAttendee `json:"attendees"`
	InviteeName              string          `json:"invitee_name,omitempty"`
	InviteeEmail             string          `json:"invitee_email,omitempty"`
	Questions                []Question      `json:"questions"`
	LinkStyle                string          `json:"link_style"`  // plaintext_url | plaintext_only | hyperlinked
	DateFormat               string          `json:"date_format"` // default | short | 24h
	IgnoreAllConflicts       bool            `json:"ignore_all_conflicts"`
	IgnoreInternalConflicts  bool            `json:"ignore_internal_conflicts"`
	IgnoreFlexibleMeetings   bool            `json:"ignore_flexible_meetings"`
	CheckConflictCalendarIDs []string        `json:"check_conflict_calendar_ids"`
	CreateHolds              bool            `json:"create_holds"`
	HoldTitle                string          `json:"hold_title,omitempty"`
	HoldColor                string          `json:"hold_color,omitempty"`
	HoldBusy                 string          `json:"hold_busy,omitempty"` // free | busy
	HoldAttendees            []EventAttendee `json:"hold_attendees"`
	HoldEventIDs             []string        `json:"hold_event_ids"`
	Status                   string          `json:"status"` // open | booked | released | expired
	BookedEventID            string          `json:"booked_event_id,omitempty"`
	BookedStartUTC           int64           `json:"booked_start_utc,omitempty"`
	BookedEndUTC             int64           `json:"booked_end_utc,omitempty"`
	BookedByName             string          `json:"booked_by_name,omitempty"`
	BookedByEmail            string          `json:"booked_by_email,omitempty"`
	BookedAt                 int64           `json:"booked_at,omitempty"`
	ExpiresAt                int64           `json:"expires_at,omitempty"`
	CreatedAt                int64           `json:"created_at"`
	UpdatedAt                int64           `json:"updated_at"`
}

type SingleUseLink struct {
	ID            string `json:"id"`
	EventTypeID   string `json:"event_type_id"`
	OwnerType     string `json:"owner_type"`
	OwnerID       string `json:"owner_id"`
	Token         string `json:"token"`
	ExpiresAt     int64  `json:"expires_at,omitempty"`
	UsedBookingID string `json:"used_booking_id,omitempty"`
	UsedAt        int64  `json:"used_at,omitempty"`
	CreatedAt     int64  `json:"created_at"`
}

type Session struct {
	ID        string
	AccountID string
	TokenHash string
	SID       string
	ExpiresAt int64
	CreatedAt int64
}

type RoutingField struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text | email | phone | select | textarea
	Required bool     `json:"required"`
	Options  []string `json:"options,omitempty"`
}

type RoutingRule struct {
	ID           string `json:"id"`
	FieldID      string `json:"field_id"`
	Operator     string `json:"operator"` // equals | not_equals | contains | starts_with | not_empty
	Value        string `json:"value"`
	ActionType   string `json:"action_type"`   // event_type | url | message
	ActionTarget string `json:"action_target"` // event_type_id, https://..., or message text
}

type RoutingForm struct {
	ID                   string         `json:"id"`
	AccountID            string         `json:"account_id"`
	Slug                 string         `json:"slug"`
	Name                 string         `json:"name"`
	Description          string         `json:"description,omitempty"`
	Fields               []RoutingField `json:"fields"`
	Rules                []RoutingRule  `json:"rules"`
	FallbackActionType   string         `json:"fallback_action_type"`
	FallbackActionTarget string         `json:"fallback_action_target"`
	Active               bool           `json:"active"`
	CreatedAt            int64          `json:"created_at"`
	UpdatedAt            int64          `json:"updated_at"`
}

type RoutingSubmission struct {
	ID            string            `json:"id"`
	FormID        string            `json:"form_id"`
	AccountID     string            `json:"account_id"`
	Answers       map[string]string `json:"answers"`
	MatchedRuleID string            `json:"matched_rule_id,omitempty"`
	ActionType    string            `json:"action_type"`
	ActionTarget  string            `json:"action_target"`
	CreatedAt     int64             `json:"created_at"`
}

type Workflow struct {
	ID            string   `json:"id"`
	AccountID     string   `json:"account_id"`
	Name          string   `json:"name"`
	Active        bool     `json:"active"`
	TriggerType   string   `json:"trigger_type"` // booking_created | before_start | after_end | booking_cancelled | booking_no_show
	OffsetMin     int32    `json:"offset_min"`
	EventTypeIDs  []string `json:"event_type_ids"`
	ActionType    string   `json:"action_type"` // email_invitee | email_host | sms_invitee | sms_host | webhook
	Subject       string   `json:"subject,omitempty"`
	Body          string   `json:"body,omitempty"`
	WebhookURL    string   `json:"webhook_url,omitempty"`
	WebhookSecret string   `json:"webhook_secret,omitempty"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedAt     int64    `json:"updated_at"`
}

type WorkflowRun struct {
	ID           string `json:"id"`
	WorkflowID   string `json:"workflow_id"`
	AccountID    string `json:"account_id"`
	BookingID    string `json:"booking_id"`
	TriggerType  string `json:"trigger_type"`
	ActionType   string `json:"action_type"`
	ScheduledFor int64  `json:"scheduled_for"`
	Status       string `json:"status"` // pending | sent | failed | cancelled
	Attempts     int    `json:"attempts"`
	LastError    string `json:"last_error,omitempty"`
	ExecutedAt   int64  `json:"executed_at,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}

type SMSSettings struct {
	AccountID          string `json:"account_id"`
	TwilioAccountSID   string `json:"twilio_account_sid,omitempty"`
	TwilioAuthTokenEnc string `json:"-"`
	HasTwilioAuthToken bool   `json:"has_twilio_auth_token"`
	TwilioFromNumber   string `json:"twilio_from_number,omitempty"`
	HostPhone          string `json:"host_phone,omitempty"`
	SMSMonthYM         string `json:"sms_month_ym,omitempty"`
	SMSSentThisMonth   int    `json:"sms_sent_this_month"`
	SMSMonthlyLimit    int    `json:"sms_monthly_limit"`
	UpdatedAt          int64  `json:"updated_at"`
}

// Store is the persistence contract implemented by SQLite (self-host default)
// and Postgres (hosted). Both must satisfy identical transactional semantics.
type Store interface {
	Close() error

	// Accounts & sessions
	CountAccounts(ctx context.Context) (int, error)
	CreateAccount(ctx context.Context, a *Account) error
	GetAccountByID(ctx context.Context, id string) (*Account, error)
	GetAccountBySlug(ctx context.Context, slug string) (*Account, error)
	GetAccountByEmail(ctx context.Context, email string) (*Account, error)
	GetAccountByIssuerSubject(ctx context.Context, issuer, subject string) (*Account, error)
	UpdateAccount(ctx context.Context, a *Account, actor Actor) error

	CreateSession(ctx context.Context, s *Session) error
	GetSessionByTokenHash(ctx context.Context, hash string) (*Session, error)
	UpdateSessionSIDByTokenHash(ctx context.Context, hash, sid string) error
	DeleteSessionByTokenHash(ctx context.Context, hash string) error
	DeleteSessionsByAccount(ctx context.Context, accountID string) (int64, error)
	DeleteSessionsBySID(ctx context.Context, issuer, subject, sid string) (int64, error)
	DeleteSessionsByIssuerSubject(ctx context.Context, issuer, subject string) (int64, error)
	WebSessions() WebSessionStore

	// Resources
	CreateResource(ctx context.Context, r *Resource, actor Actor) error
	ListResources(ctx context.Context, ownerType, ownerID string) ([]Resource, error)
	GetResourceByID(ctx context.Context, id string) (*Resource, error)
	GetResourceBySlug(ctx context.Context, slug string) (*Resource, error)
	UpdateResource(ctx context.Context, r *Resource, actor Actor) error
	DeleteResource(ctx context.Context, id string, actor Actor) error

	// Schedules
	CreateSchedule(ctx context.Context, s *Schedule, actor Actor) error
	ListSchedules(ctx context.Context, ownerType, ownerID string) ([]Schedule, error)
	GetScheduleByID(ctx context.Context, id string) (*Schedule, error)
	UpdateSchedule(ctx context.Context, s *Schedule, actor Actor) error
	DeleteSchedule(ctx context.Context, id string, actor Actor) error

	// Event types
	CreateEventType(ctx context.Context, et *EventType, actor Actor) error
	ListEventTypes(ctx context.Context, ownerType, ownerID string) ([]EventType, error)
	GetEventTypeByID(ctx context.Context, id string) (*EventType, error)
	GetEventTypeByOwnerSlug(ctx context.Context, ownerType, ownerID, slug string) (*EventType, error)
	UpdateEventType(ctx context.Context, et *EventType, actor Actor) error
	DeleteEventType(ctx context.Context, id string, actor Actor) error

	// Bookings (atomic no-double-booking transaction)
	CreateBookingAtomic(
		ctx context.Context,
		b *Booking,
		attendees []Attendee,
		bufferBeforeSec int64,
		bufferAfterSec int64,
		nowUTC int64,
		recheck func(ctx context.Context, existingActive []Booking) error,
		actor Actor,
	) error
	ListActiveBookingsInRange(ctx context.Context, ownerType, ownerID string, startUTC, endUTC, nowUTC int64) ([]Booking, error)
	ListBookings(ctx context.Context, ownerType, ownerID string, status string) ([]Booking, error)
	GetBookingByID(ctx context.Context, id string) (*Booking, error)
	GetBookingByCancelToken(ctx context.Context, token string) (*Booking, error)
	GetBookingByRescheduleToken(ctx context.Context, token string) (*Booking, error)
	UpdateBookingStatus(ctx context.Context, id, status string, actor Actor) (*Booking, error)
	RescheduleBookingAtomic(
		ctx context.Context,
		id string,
		newStartUTC, newEndUTC int64,
		bufferBeforeSec, bufferAfterSec, nowUTC int64,
		recheck func(ctx context.Context, existingActive []Booking) error,
		actor Actor,
	) (*Booking, error)

	// Tokens & embedding clients
	CreateAgentToken(ctx context.Context, tok *AgentToken, actor Actor) error
	ListAgentTokens(ctx context.Context, accountID string) ([]AgentToken, error)
	GetAgentTokenByHash(ctx context.Context, hash string) (*AgentToken, error)
	TouchAgentToken(ctx context.Context, id string, nowUTC int64) error
	RevokeAgentToken(ctx context.Context, id, accountID string, actor Actor) error

	CreateEmbedClient(ctx context.Context, c *EmbedClient, actor Actor) error
	ListEmbedClients(ctx context.Context, ownerAccountID string) ([]EmbedClient, error)
	GetEmbedClientByClientID(ctx context.Context, clientID string) (*EmbedClient, error)
	RevokeEmbedClient(ctx context.Context, id, ownerAccountID string, actor Actor) error

	// Webhooks & custom domains
	CreateWebhook(ctx context.Context, wh *Webhook, actor Actor) error
	GetWebhookByID(ctx context.Context, id string) (*Webhook, error)
	ListWebhooks(ctx context.Context, ownerType, ownerID string) ([]Webhook, error)
	DeleteWebhook(ctx context.Context, id string, actor Actor) error
	RecordWebhookDelivery(ctx context.Context, d *WebhookDelivery) error
	ListWebhookDeliveries(ctx context.Context, webhookID string) ([]WebhookDelivery, error)
	ListDueWebhookDeliveries(ctx context.Context, nowUTC int64, limit int) ([]WebhookDelivery, error)
	GetWebhookDeliveryByID(ctx context.Context, id string) (*WebhookDelivery, error)

	CreateCustomDomain(ctx context.Context, cd *CustomDomain, actor Actor) error
	ListCustomDomains(ctx context.Context, ownerType, ownerID string) ([]CustomDomain, error)
	GetCustomDomain(ctx context.Context, domain string) (*CustomDomain, error)
	DeleteCustomDomain(ctx context.Context, id string, actor Actor) error

	// Calendar connections & calendars
	CreateConnection(ctx context.Context, c *Connection, actor Actor) error
	ListConnections(ctx context.Context, accountID string) ([]Connection, error)
	ListAllActiveConnections(ctx context.Context) ([]Connection, error)
	GetConnectionByID(ctx context.Context, id string) (*Connection, error)
	UpdateConnectionTokens(ctx context.Context, id, encryptedTokens, status string) error
	DeleteConnection(ctx context.Context, id, accountID string, actor Actor) error

	UpsertCalendar(ctx context.Context, cal *Calendar) error
	ListCalendarsByConnection(ctx context.Context, connectionID string) ([]Calendar, error)
	ListCalendarsByAccount(ctx context.Context, accountID string) ([]Calendar, error)
	GetCalendarByID(ctx context.Context, id string) (*Calendar, error)
	GetCalendarByWebhookChannel(ctx context.Context, channelID string) (*Calendar, error)
	UpdateCalendarSettings(ctx context.Context, id, accountID string, checkConflicts, writeBookings bool, actor Actor) (*Calendar, error)
	UpdateCalendarSyncState(ctx context.Context, id, syncToken, channelID string, expiresAt int64) error

	SetBookingExternalEvent(ctx context.Context, bookingID, externalEventID, externalCalendarID, meetingURL string) error
	ListFutureExternalBookings(ctx context.Context, accountID, externalCalendarID string, nowUTC int64) ([]Booking, error)
	SyncBookingTimesFromCalendar(ctx context.Context, bookingID string, newStartUTC, newEndUTC int64, actor Actor) (*Booking, error)

	// Reminders & follow-ups
	ListDueReminderBookings(ctx context.Context, windowStartUTC, windowEndUTC int64) ([]Booking, error)
	ListEndedConfirmedBookings(ctx context.Context, windowStartUTC, windowEndUTC int64) ([]Booking, error)
	TryClaimReminder(ctx context.Context, bookingID, reminderKey string, sentAt int64) (bool, error)

	// Single-use booking links
	CreateSingleUseLink(ctx context.Context, link *SingleUseLink, actor Actor) error
	ListSingleUseLinks(ctx context.Context, eventTypeID string) ([]SingleUseLink, error)
	GetSingleUseLinkByID(ctx context.Context, id string) (*SingleUseLink, error)
	GetSingleUseLinkByToken(ctx context.Context, token string) (*SingleUseLink, error)
	ConsumeSingleUseLink(ctx context.Context, token, eventTypeID, bookingID string, nowUTC int64) (bool, error)
	DeleteSingleUseLink(ctx context.Context, id string, actor Actor) error

	// Slot Offers (Vimcal-style ad-hoc time offers + auto-releasing holds)
	CreateSlotOffer(ctx context.Context, offer *SlotOffer, actor Actor) error
	ListSlotOffers(ctx context.Context, accountID, status string, limit int) ([]SlotOffer, error)
	GetSlotOfferByID(ctx context.Context, id string) (*SlotOffer, error)
	GetSlotOfferByToken(ctx context.Context, token string) (*SlotOffer, error)
	UpdateSlotOfferHoldIDs(ctx context.Context, id string, holdIDs []string) error
	BookSlotOfferAtomic(ctx context.Context, id, bookedEventID string, startUTC, endUTC int64, inviteeName, inviteeEmail string, nowUTC int64) (bool, error)
	SetSlotOfferBookedEventID(ctx context.Context, id, bookedEventID string) error
	ReleaseSlotOffer(ctx context.Context, id, accountID string, actor Actor) (*SlotOffer, error)

	// Native calendars & unified calendar events
	EnsureDefaultNativeCalendar(ctx context.Context, accountID, timezone string) (*NativeCalendar, error)
	CreateNativeCalendar(ctx context.Context, cal *NativeCalendar, actor Actor) error
	ListNativeCalendars(ctx context.Context, accountID string) ([]NativeCalendar, error)
	GetNativeCalendarByID(ctx context.Context, id string) (*NativeCalendar, error)
	GetNativeCalendarByFeedToken(ctx context.Context, token string) (*NativeCalendar, error)
	UpdateNativeCalendar(ctx context.Context, cal *NativeCalendar, actor Actor) error
	DeleteNativeCalendar(ctx context.Context, id, accountID string, actor Actor) error

	CreateCalendarEvent(ctx context.Context, ev *CalendarEvent, actor Actor) error
	UpsertSyncedCalendarEvent(ctx context.Context, ev *CalendarEvent) error
	DeleteSyncedCalendarEventByExternalID(ctx context.Context, accountID, calendarSource, calendarID, externalEventID string) error
	DeleteSyncedEventsForCalendar(ctx context.Context, accountID, calendarSource, calendarID string) error
	GetCalendarEventByID(ctx context.Context, id string) (*CalendarEvent, error)
	FindCalendarEventsByExternalKey(ctx context.Context, accountID, externalKey string) ([]CalendarEvent, error)
	ListCalendarEventsInRange(ctx context.Context, accountID, calendarID string, rangeStartUTC, rangeEndUTC int64) ([]CalendarEvent, error)
	ListCalendarEventsByCalendar(ctx context.Context, calendarID string) ([]CalendarEvent, error)
	UpdateCalendarEvent(ctx context.Context, ev *CalendarEvent, actor Actor) error
	DeleteCalendarEvent(ctx context.Context, id, accountID string, actor Actor) error

	// Routing forms & submissions
	CreateRoutingForm(ctx context.Context, form *RoutingForm, actor Actor) error
	ListRoutingForms(ctx context.Context, accountID string) ([]RoutingForm, error)
	GetRoutingFormByID(ctx context.Context, id string) (*RoutingForm, error)
	GetRoutingFormByAccountSlug(ctx context.Context, accountID, slug string) (*RoutingForm, error)
	UpdateRoutingForm(ctx context.Context, form *RoutingForm, actor Actor) error
	DeleteRoutingForm(ctx context.Context, id, accountID string, actor Actor) error
	CreateRoutingSubmission(ctx context.Context, sub *RoutingSubmission) error
	ListRoutingSubmissions(ctx context.Context, formID, accountID string, limit int) ([]RoutingSubmission, error)

	// Workflows, runs & Twilio SMS settings
	CreateWorkflow(ctx context.Context, wf *Workflow, actor Actor) error
	ListWorkflows(ctx context.Context, accountID string) ([]Workflow, error)
	GetWorkflowByID(ctx context.Context, id string) (*Workflow, error)
	UpdateWorkflow(ctx context.Context, wf *Workflow, actor Actor) error
	DeleteWorkflow(ctx context.Context, id, accountID string, actor Actor) error

	CreateWorkflowRun(ctx context.Context, run *WorkflowRun) error
	ListDueWorkflowRuns(ctx context.Context, nowUTC int64, limit int) ([]WorkflowRun, error)
	ListWorkflowRunsByAccount(ctx context.Context, accountID string, limit int) ([]WorkflowRun, error)
	UpdateWorkflowRunStatus(ctx context.Context, id, status, lastError string, executedAt int64) error
	CancelPendingWorkflowRunsForBooking(ctx context.Context, bookingID string, triggerTypes []string) error

	GetSMSSettings(ctx context.Context, accountID string) (*SMSSettings, error)
	UpsertSMSSettings(ctx context.Context, cfg *SMSSettings, actor Actor) error
	IncrementMonthlySMSCount(ctx context.Context, accountID, monthYM string) (int, error)

	// Audit & undo
	ListAudit(ctx context.Context, accountID string, limit int) ([]AuditEntry, error)
	UndoAudit(ctx context.Context, auditID, accountID string, actor Actor) (*AuditEntry, error)

	// OAuth 2.0 Authorization Server
	CreateOAuthClient(ctx context.Context, c *OAuthClient) error
	GetOAuthClientByClientID(ctx context.Context, clientID string) (*OAuthClient, error)
	ListOAuthClients(ctx context.Context) ([]OAuthClient, error)
	RevokeOAuthClient(ctx context.Context, clientID string, nowUTC int64) error

	GetActiveOAuthGrant(ctx context.Context, accountID, clientID string) (*OAuthGrant, error)
	CreateOAuthGrant(ctx context.Context, g *OAuthGrant) error
	UpdateOAuthGrantScopes(ctx context.Context, grantID, scopes string, nowUTC int64) error
	ListOAuthGrantsByAccount(ctx context.Context, accountID string) ([]OAuthGrant, error)
	TouchOAuthGrant(ctx context.Context, grantID string, nowUTC int64) error
	RevokeOAuthGrant(ctx context.Context, grantID, accountID string, nowUTC int64) error

	CreateOAuthAuthCode(ctx context.Context, c *OAuthAuthCode) error
	ExchangeOAuthAuthCodeAtomic(
		ctx context.Context,
		codeHash string,
		nowUTC int64,
		verify func(c *OAuthAuthCode) error,
		buildTokens func(c *OAuthAuthCode) (*OAuthAccessToken, *OAuthRefreshToken, error),
	) (*OAuthAuthCode, error)

	GetOAuthAccessTokenByHash(ctx context.Context, hash string, nowUTC int64) (*OAuthAccessToken, error)
	RotateOAuthRefreshTokenAtomic(
		ctx context.Context,
		tokenHash string,
		clientID string,
		nowUTC int64,
		graceWindowSec int64,
		buildNext func(rt *OAuthRefreshToken) (*OAuthAccessToken, *OAuthRefreshToken, string, error),
	) (*OAuthRotateResult, error)
	RevokeOAuthTokenByHash(ctx context.Context, clientID, tokenHash string, nowUTC int64) error
}

func NewID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func NewSecretToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func NowUnix() int64 {
	return time.Now().UTC().Unix()
}
