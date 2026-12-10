export interface WorkspaceAccount {
  id: string;
  slug: string;
  email: string;
  name: string;
  timezone: string;
  time_format?: "12h" | "24h";
}

export interface WorkspaceEventType {
  id: string;
  slug: string;
  name: string;
  description: string;
  duration_min: number;
  location_type: string;
  location_value: string;
}

export interface WorkspaceNativeCalendar {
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

export interface WorkspaceAttendee {
  name: string;
  email: string;
  rsvp?: string;
}

export interface WorkspaceCalendarEvent {
  id: string;
  event_id: string;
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
  attendees: WorkspaceAttendee[];
  rsvp_status: "accepted" | "tentative" | "declined" | "needs_action" | string;
  booking_id?: string;
}

export interface WorkspaceConnectedCalendar {
  id: string;
  connection_id: string;
  external_id: string;
  name: string;
  check_conflicts: boolean;
  write_bookings: boolean;
}

export interface WorkspaceConnection {
  id: string;
  provider: string;
  provider_email: string;
  status: string;
  calendars?: WorkspaceConnectedCalendar[];
}
