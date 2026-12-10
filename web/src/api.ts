export interface Account {
  id: string;
  slug: string;
  email: string;
  name: string;
  timezone: string;
  welcome_message?: string;
  brand_color?: string;
  booking_theme?: "auto" | "light" | "dark";
  hide_branding?: boolean;
  logo_url?: string;
  time_format?: "12h" | "24h";
}

export interface WeeklyWindow {
  weekday: number; // 0=Sun..6=Sat
  start_min: number;
  end_min: number;
}

export interface MinuteRange {
  start_min: number;
  end_min: number;
}

export interface DateOverride {
  date_ymd: number; // YYYYMMDD
  unavailable: boolean;
  windows?: MinuteRange[];
}

export interface ScheduleItem {
  id: string;
  name: string;
  timezone: string;
  is_default: boolean;
  weekly: WeeklyWindow[];
  overrides: DateOverride[];
}

export interface EventQuestion {
  id: string;
  label: string;
  type: "text" | "textarea" | "select";
  required: boolean;
  options?: string[];
}

export interface EventType {
  id: string;
  schedule_id: string;
  slug: string;
  name: string;
  description: string;
  duration_min: number;
  step_min: number;
  buffer_before_min: number;
  buffer_after_min: number;
  min_notice_min: number;
  max_advance_days: number;
  max_bookings_per_day: number;
  location_type: string;
  location_value: string;
  questions: EventQuestion[];
  requires_approval: boolean;
  hold_expiry_min: number;
  reminder_offsets_min?: number[];
  followup_offset_min?: number;
  redirect_url?: string;
  active: boolean;
}

export interface BookingItem {
  id: string;
  event_type_id: string;
  start_utc: number;
  end_utc: number;
  host_timezone: string;
  invitee_timezone: string;
  status: string;
  notes?: string;
  answers?: Record<string, string>;
  meeting_url?: string;
  external_event_id?: string;
  attendees: Array<{ name: string; email: string }>;
}

export interface ResourceItem {
  id: string;
  slug: string;
  name: string;
  timezone: string;
}

export interface NativeCalendarItem {
  id: string;
  account_id: string;
  name: string;
  color: string;
  timezone: string;
  is_default: boolean;
  visible: boolean;
  check_conflicts: boolean;
  feed_token: string;
  feed_url: string;
}

export interface CalendarEventAttendee {
  name: string;
  email: string;
  rsvp?: string;
}

export interface CalendarEventItem {
  id: string; // occurrence ID (may be "<event_id>_<start_utc>" for recurring)
  event_id: string; // master event ID in DB
  calendar_source: "native" | "google" | "microsoft" | string;
  calendar_id: string;
  title: string;
  description?: string;
  location?: string;
  meeting_url?: string;
  start_utc: number;
  end_utc: number;
  all_day: boolean;
  timezone: string;
  rrule?: string;
  recurring?: boolean;
  status: string;
  busy: "busy" | "free" | string;
  organizer_name?: string;
  organizer_email?: string;
  attendees: CalendarEventAttendee[];
  rsvp_status: "accepted" | "tentative" | "declined" | "needs_action" | string;
  booking_id?: string;
}

export interface CalendarItem {
  id: string;
  connection_id: string;
  external_id: string;
  name: string;
  check_conflicts: boolean;
  write_bookings: boolean;
  webhook_expires_at?: number;
}

export interface ConnectionItem {
  id: string;
  provider: string;
  provider_email: string;
  status: string;
  calendars?: CalendarItem[];
}

export interface AgentToken {
  id: string;
  name: string;
  scope: string;
  created_at: number;
  revoked_at?: number;
}

export interface CustomDomainItem {
  id: string;
  domain: string;
  verified: boolean;
  hide_branding: boolean;
}

export interface WebhookItem {
  id: string;
  url: string;
  events: string[];
  active: boolean;
}

export interface AuditItem {
  id: string;
  actor_type: string;
  entity_type: string;
  entity_id: string;
  action: string;
  undone_at?: number;
  created_at: number;
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: "include",
    ...init,
    headers: {
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...(init?.headers || {}),
    },
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data as T;
}
