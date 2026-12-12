import React, { useEffect, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Booking } from "@visioffice/booking";
import {
  apiFetch,
  type Account,
  type AgentToken,
  type AuditItem,
  type BookingItem,
  type ConnectionItem,
  type CustomDomainItem,
  type EventType,
  type ResourceItem,
  type ScheduleItem,
  type WebhookItem,
} from "./api";
import { AuthScreen } from "./components/AuthScreen";
import { CalendarsTab } from "./components/CalendarsTab";
import { CalendarTab } from "./components/CalendarTab";
import { EventTypeEditor } from "./components/EventTypeEditor";
import { PublicBookingStandalone, PublicHostPage } from "./components/PublicHostPage";
import { PublicManageBooking } from "./components/PublicManageBooking";
import { PublicRoutingPage } from "./components/PublicRoutingPage";
import { PublicSlotOfferPage } from "./components/PublicSlotOfferPage";
import { SchedulesTab } from "./components/SchedulesTab";
import { SettingsTab } from "./components/SettingsTab";
import { SlotsTab } from "./components/SlotsTab";
import { WorkflowsTab } from "./components/WorkflowsTab";

type SidebarMode = "expanded" | "compact" | "hidden";

function readInitialSidebarMode(): SidebarMode {
  try {
    const v = localStorage.getItem("visical-sidebar-mode");
    if (v === "expanded" || v === "compact" || v === "hidden") return v;
  } catch {}
  return "expanded";
}

function readLastVisibleSidebarMode(): "expanded" | "compact" {
  try {
    const v = localStorage.getItem("visical-sidebar-last-visible");
    if (v === "compact") return "compact";
  } catch {}
  return "expanded";
}

type TabKey = "calendar" | "event-types" | "slots" | "bookings" | "workflows" | "calendars" | "schedules" | "resources" | "agents" | "settings";

const TAB_ORDER: TabKey[] = [
  "calendar",
  "event-types",
  "slots",
  "bookings",
  "workflows",
  "calendars",
  "schedules",
  "resources",
  "agents",
  "settings",
];

const TAB_PATHS: Record<TabKey, string> = {
  calendar: "/calendar",
  "event-types": "/event-types",
  slots: "/openings",
  bookings: "/bookings",
  workflows: "/workflows",
  calendars: "/calendars",
  schedules: "/schedules",
  resources: "/resources",
  agents: "/developers",
  settings: "/settings",
};

const PATH_TO_TAB: Record<string, TabKey> = {
  "/": "calendar",
  "/calendar": "calendar",
  "/event-types": "event-types",
  "/openings": "slots",
  "/slots": "slots",
  "/bookings": "bookings",
  "/workflows": "workflows",
  "/calendars": "calendars",
  "/schedules": "schedules",
  "/resources": "resources",
  "/developers": "agents",
  "/agents": "agents",
  "/settings": "settings",
};

function parseWorkspaceTab(pathname: string, search: string): TabKey {
  const clean = pathname.replace(/\/+$/, "") || "/";
  if (PATH_TO_TAB[clean]) return PATH_TO_TAB[clean];
  const q = new URLSearchParams(search).get("tab");
  if (q && TAB_ORDER.includes(q as TabKey)) return q as TabKey;
  return "calendar";
}

const RESERVED_PUBLIC_FIRST_SEGMENTS = new Set([
  "admin",
  "agents",
  "api",
  "app",
  "assets",
  "auth",
  "bookings",
  "calendar",
  "calendars",
  "dashboard",
  "developers",
  "embed",
  "event-types",
  "login",
  "logout",
  "oauth",
  "openings",
  "resources",
  "route",
  "schedules",
  "settings",
  "setup",
  "signin",
  "signup",
  "slots",
  "t",
  "workflows",
]);

function parsePublicRoute(pathname: string) {
  const parts = pathname.split("/").filter(Boolean);
  if (parts.length === 3 && parts[0] === "t") {
    return { kind: "slot-offer" as const, ownerSlug: parts[1], token: parts[2] };
  }
  if (parts.length === 3 && parts[0] === "route") {
    return { kind: "routing" as const, ownerSlug: parts[1], formSlug: parts[2] };
  }
  if (parts.length === 3 && parts[0] === "bookings" && (parts[1] === "cancel" || parts[1] === "reschedule")) {
    return { kind: "manage" as const, mode: parts[1] as "cancel" | "reschedule", token: parts[2] };
  }
  if (parts.length === 3 && parts[0] === "embed") {
    return { kind: "booking" as const, ownerSlug: parts[1], eventSlug: parts[2], embed: true };
  }
  if (parts.length === 2 && !RESERVED_PUBLIC_FIRST_SEGMENTS.has(parts[0].toLowerCase())) {
    return { kind: "booking" as const, ownerSlug: parts[0], eventSlug: parts[1], embed: false };
  }
  if (
    parts.length === 1 &&
    !parts[0].includes(".") &&
    !RESERVED_PUBLIC_FIRST_SEGMENTS.has(parts[0].toLowerCase())
  ) {
    return { kind: "host" as const, ownerSlug: parts[0] };
  }
  return null;
}

function NavIcon({ name }: { name: TabKey }) {
  const props = {
    className: "nav-icon",
    viewBox: "0 0 16 16",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.5,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
  };
  switch (name) {
    case "calendar":
      return (
        <svg {...props}>
          <rect x="2" y="3" width="12" height="11" rx="2" />
          <path d="M5 1.8v2.4M11 1.8v2.4M2 6.8h12M5.5 10h2v2h-2z" />
        </svg>
      );
    case "event-types":
      return (
        <svg {...props}>
          <path d="M6.5 9.5l3-3M5 7.5L3.8 8.7a2.5 2.5 0 003.5 3.5L8.5 11M11 8.5l1.2-1.2a2.5 2.5 0 00-3.5-3.5L7.5 5" />
        </svg>
      );
    case "slots":
      return (
        <svg {...props}>
          <rect x="2" y="2.5" width="12" height="11" rx="2" />
          <path d="M6 2.5v11M10 2.5v11M2 6.5h12" />
        </svg>
      );
    case "bookings":
      return (
        <svg {...props}>
          <rect x="2.5" y="2.5" width="11" height="11" rx="2" />
          <path d="M5.5 8l1.7 1.7L10.8 6" />
        </svg>
      );
    case "workflows":
      return (
        <svg {...props}>
          <path d="M8.8 2L3.5 9h4.2l-.7 5L12.5 7H8.3l.5-5z" />
        </svg>
      );
    case "calendars":
      return (
        <svg {...props}>
          <rect x="2" y="3.5" width="12" height="10" rx="2" />
          <path d="M5 2v2.5M11 2v2.5M2 7h12" />
        </svg>
      );
    case "schedules":
      return (
        <svg {...props}>
          <circle cx="8" cy="8" r="5.5" />
          <path d="M8 5v3.2l2.2 1.3" />
        </svg>
      );
    case "resources":
      return (
        <svg {...props}>
          <path d="M8 2L2.5 5v6L8 14l5.5-3V5L8 2z" />
          <path d="M2.5 5L8 8l5.5-3M8 8v6" />
        </svg>
      );
    case "agents":
      return (
        <svg {...props}>
          <path d="M5.5 4.5L2 8l3.5 3.5M10.5 4.5L14 8l-3.5 3.5M9 3.5l-2 9" />
        </svg>
      );
    case "settings":
      return (
        <svg {...props}>
          <circle cx="8" cy="8" r="2.2" />
          <path d="M8 2v1.6M8 12.4V14M2 8h1.6M12.4 8H14M3.7 3.7l1.1 1.1M11.2 11.2l1.1 1.1M12.3 3.7l-1.1 1.1M4.8 11.2l-1.1 1.1" />
        </svg>
      );
  }
}

export function App() {
  const [pathname, setPathname] = useState(() => window.location.pathname);

  useEffect(() => {
    const onPopState = () => setPathname(window.location.pathname);
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  function navigatePublic(nextPath: string) {
    window.history.pushState(null, "", nextPath);
    setPathname(nextPath);
    window.scrollTo({ top: 0 });
  }

  const route = parsePublicRoute(pathname);
  const searchParams = new URLSearchParams(window.location.search);
  const urlSlot = searchParams.get("slot");
  const initialSlotUTC = urlSlot ? Number(urlSlot) : undefined;
  const singleUseToken = searchParams.get("token") || undefined;

  if (route?.kind === "slot-offer") {
    return <PublicSlotOfferPage ownerSlug={route.ownerSlug} token={route.token} />;
  }

  if (route?.kind === "routing") {
    return <PublicRoutingPage ownerSlug={route.ownerSlug} formSlug={route.formSlug} />;
  }

  if (route?.kind === "manage") {
    return <PublicManageBooking mode={route.mode} token={route.token} />;
  }

  if (route?.kind === "host") {
    return <PublicHostPage ownerSlug={route.ownerSlug} onNavigate={navigatePublic} />;
  }

  if (route?.kind === "booking") {
    if (route.embed) {
      return (
        <div style={{ padding: 8 }}>
          <Booking
            ownerSlug={route.ownerSlug}
            eventSlug={route.eventSlug}
            initialSlotUTC={initialSlotUTC}
            singleUseToken={singleUseToken}
            hideBranding={true}
            updateDocumentTitle={false}
          />
        </div>
      );
    }
    return (
      <PublicBookingStandalone
        ownerSlug={route.ownerSlug}
        eventSlug={route.eventSlug}
        initialSlotUTC={initialSlotUTC}
        singleUseToken={singleUseToken}
        onNavigate={navigatePublic}
      />
    );
  }

  return <HostApp />;
}

function isTopLevelWindow(): boolean {
  try {
    return window.self === window.top;
  } catch {
    return false;
  }
}

function HostApp() {
  const [authStatus, setAuthStatus] = useState<{
    mode: string;
    needs_setup: boolean;
    signed_in: boolean;
    turnstile_site_key?: string;
    sso_check_url?: string;
    account?: Account;
  } | null>(null);

  const [theme, setTheme] = useState<"dark" | "light">(() => {
    return document.documentElement.getAttribute("data-theme") === "light" ? "light" : "dark";
  });

  const [tab, setTab] = useState<TabKey>(() =>
    parseWorkspaceTab(window.location.pathname, window.location.search),
  );

  function navigateTab(next: TabKey, replace = false) {
    setTab(next);
    const targetPath = TAB_PATHS[next];
    if (window.location.pathname !== targetPath || window.location.search !== "") {
      if (replace) {
        window.history.replaceState(null, "", targetPath);
      } else {
        window.history.pushState(null, "", targetPath);
      }
    }
  }

  useEffect(() => {
    const onPopState = () => {
      setTab(parseWorkspaceTab(window.location.pathname, window.location.search));
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const [eventTypes, setEventTypes] = useState<EventType[]>([]);
  const [schedules, setSchedules] = useState<ScheduleItem[]>([]);
  const [connections, setConnections] = useState<ConnectionItem[]>([]);
  const [bookings, setBookings] = useState<BookingItem[]>([]);
  const [bookingFilter, setBookingFilter] = useState<string>("all");
  const [resources, setResources] = useState<ResourceItem[]>([]);
  const [tokens, setTokens] = useState<AgentToken[]>([]);
  const [domains, setDomains] = useState<CustomDomainItem[]>([]);
  const [webhooks, setWebhooks] = useState<WebhookItem[]>([]);
  const [audit, setAudit] = useState<AuditItem[]>([]);

  const [showNewET, setShowNewET] = useState(false);
  const [editingET, setEditingET] = useState<EventType | null>(null);
  const [showNewRes, setShowNewRes] = useState(false);
  const [accountMenuOpen, setAccountMenuOpen] = useState(false);
  const [sidebarMode, setSidebarModeState] = useState<SidebarMode>(readInitialSidebarMode);
  const lastVisibleSidebarRef = useRef<"expanded" | "compact">(readLastVisibleSidebarMode());
  const accountMenuRef = useRef<HTMLDivElement | null>(null);

  function setSidebarMode(next: SidebarMode) {
    setSidebarModeState(next);
    try {
      localStorage.setItem("visical-sidebar-mode", next);
      if (next === "expanded" || next === "compact") {
        lastVisibleSidebarRef.current = next;
        localStorage.setItem("visical-sidebar-last-visible", next);
      }
    } catch {}
  }

  function setSidebarHidden(hidden: boolean) {
    if (hidden) {
      setSidebarMode("hidden");
    } else {
      setSidebarMode(lastVisibleSidebarRef.current);
    }
  }
  const [previewET, setPreviewET] = useState<EventType | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  // Event type form state
  const [newETName, setNewETName] = useState("");
  const [newETSlug, setNewETSlug] = useState("");
  const [newETDuration, setNewETDuration] = useState(30);
  const [newETBufferBefore, setNewETBufferBefore] = useState(0);
  const [newETBufferAfter, setNewETBufferAfter] = useState(0);
  const [newETNotice, setNewETNotice] = useState(0);
  const [newETLocation, setNewETLocation] = useState("Video call");
  const [newETApproval, setNewETApproval] = useState(false);

  // Resource / token / webhook forms
  const [newResName, setNewResName] = useState("");
  const [newResSlug, setNewResSlug] = useState("");
  const [newTokenName, setNewTokenName] = useState("");
  const [newTokenScope, setNewTokenScope] = useState<"read" | "propose" | "act">("propose");
  const [createdRawToken, setCreatedRawToken] = useState<string | null>(null);
  const [newWebhookURL, setNewWebhookURL] = useState("");
  const [testingWebhookId, setTestingWebhookId] = useState<string | null>(null);
  const [openDeliveriesWebhookId, setOpenDeliveriesWebhookId] = useState<string | null>(null);
  const [webhookDeliveries, setWebhookDeliveries] = useState<
    Array<{
      id: string;
      event_type: string;
      status: string;
      attempts: number;
      last_status_code: number;
      last_error?: string;
      created_at: number;
    }>
  >([]);

  function setAppTheme(next: "dark" | "light") {
    setTheme(next);
    document.documentElement.setAttribute("data-theme", next);
    localStorage.setItem("visical-theme", next);
  }

  async function copyText(key: string, text: string) {
    await navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(null), 1500);
  }

  async function refreshAll() {
    try {
      const status = await apiFetch<NonNullable<typeof authStatus>>("/api/v1/auth/status");
      if (
        !status.signed_in &&
        status.sso_check_url &&
        isTopLevelWindow() &&
        window.location.pathname !== "/auth/reset"
      ) {
        const ret = window.location.pathname + window.location.search;
        const sep = status.sso_check_url.includes("?") ? "&" : "?";
        window.location.replace(`${status.sso_check_url}${sep}return=${encodeURIComponent(ret)}`);
        return;
      }
      setAuthStatus(status);
      if (!status.signed_in) return;
      const nextParam = new URLSearchParams(window.location.search).get("next");
      if (nextParam && nextParam.startsWith("/") && !nextParam.startsWith("//") && !nextParam.includes("\\")) {
        window.location.assign(nextParam);
        return;
      }
      // Auto-detect browser timezone once if the account is still on the default UTC.
      if (status.account && status.account.timezone === "UTC") {
        const syncKey = `visical-tz-synced:${status.account.id}`;
        try {
          const detected = Intl.DateTimeFormat().resolvedOptions().timeZone;
          if (detected && detected !== "UTC" && !localStorage.getItem(syncKey)) {
            localStorage.setItem(syncKey, "1");
            const updated = await apiFetch<Account>("/api/v1/me", {
              method: "PATCH",
              body: JSON.stringify({ timezone: detected }),
            });
            status.account = updated;
            setAuthStatus({ ...status, account: updated });
          }
        } catch {
          // keep current timezone if detection or update fails
        }
      }
      const [ets, schs, conns, bks, rss, toks, doms, whs, aud] = await Promise.all([
        apiFetch<{ event_types: EventType[] }>("/api/v1/event-types"),
        apiFetch<{ schedules: ScheduleItem[] }>("/api/v1/schedules"),
        apiFetch<{ connections: ConnectionItem[] }>("/api/v1/connections"),
        apiFetch<{ bookings: BookingItem[] }>("/api/v1/bookings"),
        apiFetch<{ resources: ResourceItem[] }>("/api/v1/resources"),
        apiFetch<{ tokens: AgentToken[] }>("/api/v1/tokens"),
        apiFetch<{ custom_domains: CustomDomainItem[] }>("/api/v1/custom-domains"),
        apiFetch<{ webhooks: WebhookItem[] }>("/api/v1/webhooks"),
        apiFetch<{ audit: AuditItem[] }>("/api/v1/audit?limit=25"),
      ]);
      setEventTypes(ets.event_types || []);
      setSchedules(schs.schedules || []);
      setConnections(conns.connections || []);
      setBookings(bks.bookings || []);
      setResources(rss.resources || []);
      setTokens(toks.tokens || []);
      setDomains(doms.custom_domains || []);
      setWebhooks(whs.webhooks || []);
      setAudit(aud.audit || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    }
  }

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const connected = params.get("connected");
    const connectError = params.get("connect_error");
    if (connected) {
      setNotice(`Connected ${connected === "microsoft" ? "Microsoft 365 / Outlook" : "Google Calendar"}.`);
      navigateTab("calendars", true);
    } else if (connectError) {
      setError(`Calendar connection failed: ${connectError}`);
      navigateTab("calendars", true);
    } else if (params.has("tab")) {
      navigateTab(parseWorkspaceTab(window.location.pathname, window.location.search), true);
    }
    refreshAll();
  }, []);

  useEffect(() => {
    if (!accountMenuOpen) return;
    function onDocClick(e: MouseEvent) {
      if (accountMenuRef.current && !accountMenuRef.current.contains(e.target as Node)) {
        setAccountMenuOpen(false);
      }
    }
    function onEsc(e: KeyboardEvent) {
      if (e.key === "Escape") setAccountMenuOpen(false);
    }
    document.addEventListener("mousedown", onDocClick);
    window.addEventListener("keydown", onEsc);
    return () => {
      document.removeEventListener("mousedown", onDocClick);
      window.removeEventListener("keydown", onEsc);
    };
  }, [accountMenuOpen]);

  // Keep browser tab title synced to active workspace view.
  useEffect(() => {
    const titles: Record<TabKey, string> = {
      calendar: "Calendar",
      "event-types": "Event Types",
      slots: "Openings",
      bookings: "Bookings",
      workflows: "Workflows",
      calendars: "Calendars",
      schedules: "Schedules",
      resources: "Resources",
      agents: "Developers",
      settings: "Settings",
    };
    document.title = authStatus?.signed_in ? `${titles[tab]} — VisiCal` : "Sign in — VisiCal";
  }, [tab, authStatus?.signed_in]);

  // Linear-style numeric keyboard shortcuts (1–8), global Cmd+, (Settings), and [ (left sidebar).
  // On the Calendar tab, 4 and 7 are reserved for Vimcal's 4-day and 7-day views.
  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key === ",") {
        e.preventDefault();
        navigateTab("settings");
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
      if (e.key === "[") {
        e.preventDefault();
        setSidebarHidden(sidebarMode !== "hidden");
        return;
      }
      if (tab === "calendar" && (e.key === "4" || e.key === "7")) return;
      const idx = Number(e.key) - 1;
      if (idx >= 0 && idx < TAB_ORDER.length) {
        navigateTab(TAB_ORDER[idx]);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [tab, sidebarMode]);

  async function handleCreateEventType(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/event-types", {
        method: "POST",
        body: JSON.stringify({
          name: newETName,
          slug: newETSlug,
          duration_min: newETDuration,
          buffer_before_min: newETBufferBefore,
          buffer_after_min: newETBufferAfter,
          min_notice_min: newETNotice,
          location_value: newETLocation,
          requires_approval: newETApproval,
        }),
      });
      setNewETName("");
      setNewETSlug("");
      setShowNewET(false);
      setNotice("Event type created.");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create event type");
    }
  }

  async function handleCreateResource(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/resources", {
        method: "POST",
        body: JSON.stringify({
          name: newResName,
          slug: newResSlug,
          timezone: authStatus?.account?.timezone || "UTC",
        }),
      });
      setNewResName("");
      setNewResSlug("");
      setShowNewRes(false);
      setNotice("Resource created.");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create resource");
    }
  }

  async function handleCreateToken(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      const res = await apiFetch<{ raw_token: string }>("/api/v1/tokens", {
        method: "POST",
        body: JSON.stringify({ name: newTokenName, scope: newTokenScope }),
      });
      setCreatedRawToken(res.raw_token);
      setNewTokenName("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create token");
    }
  }

  async function handleCreateWebhook(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/webhooks", {
        method: "POST",
        body: JSON.stringify({ url: newWebhookURL }),
      });
      setNewWebhookURL("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not add webhook");
    }
  }

  if (!authStatus) {
    return (
      <div className="auth-page">
        <div className="muted mono">Loading VisiCal…</div>
      </div>
    );
  }

  if (!authStatus.signed_in) {
    return (
      <AuthScreen
        mode={authStatus.mode}
        needsSetup={authStatus.needs_setup}
        turnstileSiteKey={authStatus.turnstile_site_key}
        initialError={error}
        onAuthenticated={refreshAll}
      />
    );
  }

  const acc = authStatus.account!;
  const bookingOrigin =
    window.location.hostname === "cal.visioffice.app" || window.location.hostname === "app.visical.app"
      ? "https://visical.app"
      : window.location.origin;
  const pendingCount = bookings.filter((b) => b.status === "pending_approval").length;
  const filteredBookings = bookings.filter((b) => (bookingFilter === "all" ? true : b.status === bookingFilter));
  const initials = (acc.name || acc.slug || "V")
    .split(/\s+/)
    .map((p) => p[0])
    .join("")
    .slice(0, 2)
    .toUpperCase();

  const viewMeta: Record<TabKey, { title: string; sub: string }> = {
    calendar: { title: "Calendar", sub: "Native, Google & Outlook events in one keyboard-first grid" },
    "event-types": { title: "Event Types", sub: `${eventTypes.length} active booking links` },
    slots: { title: "Openings", sub: "Drag across open times to copy one-click email links" },
    bookings: {
      title: "Bookings",
      sub: pendingCount > 0 ? `${pendingCount} pending approval · ${bookings.length} total` : `${bookings.length} total`,
    },
    workflows: { title: "Workflows", sub: "Automations, routing intake forms & Twilio SMS reminders" },
    calendars: { title: "Calendars", sub: `${connections.length} connected account${connections.length === 1 ? "" : "s"}` },
    schedules: { title: "Schedules", sub: `${schedules.length} availability rule set${schedules.length === 1 ? "" : "s"}` },
    resources: { title: "Resources", sub: "Calendar-free bookable units, rooms, and windows" },
    agents: { title: "Developers", sub: "API tokens, CLI, MCP, embeds & signed webhooks" },
    settings: { title: "Settings", sub: "Profile, booking page branding, custom domains & preferences" },
  };

  const sidebarCollapsed = sidebarMode === "hidden";
  const sidebarCompact = sidebarMode === "compact";

  return (
    <div className={`workspace ${sidebarCollapsed ? "sidebar-collapsed" : ""} ${sidebarCompact ? "sidebar-compact" : ""}`}>
      {/* Linear-inspired collapsible left sidebar */}
      <aside className="sidebar" aria-label="Workspace navigation">
        <div className="sidebar-head">
          <div className="brand-mark" title="VisiCal">
            <span className="brand-glyph">V</span>
            {!sidebarCompact && <span>VisiCal</span>}
          </div>
          {!sidebarCompact && (
            <button
              type="button"
              className="handle-pill"
              title={`Copy your booking profile link (${bookingOrigin}/${acc.slug})`}
              onClick={() => copyText("handle", `${bookingOrigin}/${acc.slug}`)}
            >
              {copiedKey === "handle" ? "copied" : `/${acc.slug}`}
            </button>
          )}
          <div className="sidebar-head-controls">
            <button
              type="button"
              className="sidebar-icon-btn"
              onClick={() => setSidebarMode(sidebarCompact ? "expanded" : "compact")}
              title={sidebarCompact ? "Expand sidebar" : "Minimize sidebar to icon rail"}
              aria-label={sidebarCompact ? "Expand sidebar" : "Minimize sidebar"}
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                <rect x="2" y="2.5" width="12" height="11" rx="2" />
                <path d="M6 2.5v11" />
                {sidebarCompact ? <path d="M9 6.5L10.8 8 9 9.5" /> : <path d="M10.5 6.5L8.7 8l1.8 1.5" />}
              </svg>
            </button>
            {!sidebarCompact && (
              <button
                type="button"
                className="sidebar-icon-btn"
                onClick={() => setSidebarMode("hidden")}
                title="Hide sidebar ([)"
                aria-label="Hide sidebar"
              >
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M9.5 4.5L6 8l3.5 3.5" />
                  <path d="M4 3.5v9" />
                </svg>
              </button>
            )}
          </div>
        </div>

        <nav className="sidebar-nav">
          <div>
            {!sidebarCompact && <div className="nav-group-label">Scheduling</div>}
            <div className="nav-list">
              {(
                [
                  ["calendar", "Calendar", null, false, "1"],
                  ["event-types", "Event Types", null, false, "2"],
                  ["slots", "Openings", null, false, "3"],
                  ["bookings", "Bookings", pendingCount > 0 ? pendingCount : null, pendingCount > 0, "4"],
                  ["workflows", "Workflows", null, false, "5"],
                ] as Array<[TabKey, string, number | null, boolean, string]>
              ).map(([key, label, count, warn, shortcut]) => (
                <a
                  key={key}
                  href={TAB_PATHS[key]}
                  className={`nav-item ${tab === key ? "active" : ""}`}
                  title={sidebarCompact ? `${label} (${shortcut})` : undefined}
                  aria-label={label}
                  onClick={(e) => {
                    if (!e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && e.button === 0) {
                      e.preventDefault();
                      navigateTab(key);
                    }
                  }}
                >
                  <span className="nav-item-left">
                    <NavIcon name={key} />
                    {!sidebarCompact && <span>{label}</span>}
                  </span>
                  {sidebarCompact ? (
                    count !== null && count > 0 ? <span className="nav-dot-warn" aria-hidden="true" /> : null
                  ) : (
                    <span className="nav-item-right">
                      {count !== null && count > 0 ? (
                        <span className={`nav-count ${warn ? "warn" : ""}`}>{count}</span>
                      ) : (
                        <kbd className="kbd">{shortcut}</kbd>
                      )}
                    </span>
                  )}
                </a>
              ))}
            </div>
          </div>

          <div>
            {!sidebarCompact && <div className="nav-group-label">Workspace</div>}
            <div className="nav-list">
              {(
                [
                  ["calendars", "Calendars", "6"],
                  ["schedules", "Schedules", "7"],
                  ["resources", "Resources", "8"],
                  ["agents", "Developers", "9"],
                ] as Array<[TabKey, string, string]>
              ).map(([key, label, shortcut]) => (
                <a
                  key={key}
                  href={TAB_PATHS[key]}
                  className={`nav-item ${tab === key ? "active" : ""}`}
                  title={sidebarCompact ? `${label} (${shortcut})` : undefined}
                  aria-label={label}
                  onClick={(e) => {
                    if (!e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && e.button === 0) {
                      e.preventDefault();
                      navigateTab(key);
                    }
                  }}
                >
                  <span className="nav-item-left">
                    <NavIcon name={key} />
                    {!sidebarCompact && <span>{label}</span>}
                  </span>
                  {!sidebarCompact && (
                    <span className="nav-item-right">
                      <kbd className="kbd">{shortcut}</kbd>
                    </span>
                  )}
                </a>
              ))}
            </div>
          </div>
        </nav>

        <div className="sidebar-foot" ref={accountMenuRef}>
          {sidebarCompact && (
            <button
              type="button"
              className="sidebar-icon-btn sidebar-hide-compact"
              onClick={() => setSidebarMode("hidden")}
              title="Hide sidebar ([)"
              aria-label="Hide sidebar"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                <path d="M9.5 4.5L6 8l3.5 3.5" />
                <path d="M4 3.5v9" />
              </svg>
            </button>
          )}
          <button
            type="button"
            className="account-trigger"
            aria-haspopup="menu"
            aria-expanded={accountMenuOpen}
            title={sidebarCompact ? `${acc.name} (${acc.email})` : undefined}
            onClick={() => setAccountMenuOpen((o) => !o)}
          >
            <div className="user-meta">
              <span className="avatar">{initials}</span>
              {!sidebarCompact && (
                <div style={{ minWidth: 0 }}>
                  <div className="user-name">{acc.name}</div>
                  <div className="user-email">{acc.email}</div>
                </div>
              )}
            </div>
            {!sidebarCompact && (
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" style={{ color: "var(--text-secondary)", flexShrink: 0 }}>
                <path d="M5.5 6L8 3.5L10.5 6M5.5 10L8 12.5L10.5 10" />
              </svg>
            )}
          </button>

          {accountMenuOpen && (
            <div className="account-popover" role="menu">
              <div className="account-popover-head">
                <span className="avatar">{initials}</span>
                <div style={{ minWidth: 0 }}>
                  <div className="user-name">{acc.name}</div>
                  <div className="user-email">{acc.email}</div>
                </div>
              </div>

              <div className="account-popover-group">
                <button
                  type="button"
                  className="account-menu-item"
                  role="menuitem"
                  onClick={() => {
                    navigateTab("settings");
                    setAccountMenuOpen(false);
                  }}
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                    <circle cx="8" cy="8" r="2.2" />
                    <path d="M8 2v1.6M8 12.4V14M2 8h1.6M12.4 8H14M3.7 3.7l1.1 1.1M11.2 11.2l1.1 1.1M12.3 3.7l-1.1 1.1M4.8 11.2l-1.1 1.1" />
                  </svg>
                  <span>Settings &amp; Branding</span>
                </button>
                <button
                  type="button"
                  className="account-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setAppTheme(theme === "dark" ? "light" : "dark");
                    setAccountMenuOpen(false);
                  }}
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                    {theme === "dark" ? (
                      <>
                        <circle cx="8" cy="8" r="2.8" />
                        <path d="M8 1.8v1.4M8 12.8v1.4M1.8 8h1.4M12.8 8h1.4M3.6 3.6l1 1M11.4 11.4l1 1M12.4 3.6l-1 1M4.6 11.4l-1 1" />
                      </>
                    ) : (
                      <path d="M13 9.7A5.5 5.5 0 016.3 3a5.5 5.5 0 106.7 6.7z" />
                    )}
                  </svg>
                  <span>Switch to {theme === "dark" ? "Light" : "Dark"} mode</span>
                </button>
                <a
                  href="/openapi.yaml"
                  target="_blank"
                  rel="noreferrer"
                  className="account-menu-item"
                  role="menuitem"
                  onClick={() => setAccountMenuOpen(false)}
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M5.5 4.5L2 8l3.5 3.5M10.5 4.5L14 8l-3.5 3.5M9 3.5l-2 9" />
                  </svg>
                  <span>OpenAPI Spec</span>
                </a>
              </div>

              <div className="account-popover-group">
                <button
                  type="button"
                  className="account-menu-item"
                  role="menuitem"
                  onClick={async () => {
                    setAccountMenuOpen(false);
                    if (authStatus.mode === "oidc") {
                      await fetch("/api/auth/logout", { method: "POST", credentials: "include" });
                      await refreshAll();
                    } else {
                      const res = await apiFetch<{ ok: boolean; signout_url?: string }>("/api/v1/auth/logout", {
                        method: "POST",
                      });
                      if (res.signout_url && isTopLevelWindow()) {
                        window.location.assign(res.signout_url);
                        return;
                      }
                      await refreshAll();
                    }
                  }}
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M6 14H3.5A1.5 1.5 0 012 12.5v-9A1.5 1.5 0 013.5 2H6M10.5 11.5L14 8l-3.5-3.5M14 8H6" />
                  </svg>
                  <span>Log out</span>
                </button>
              </div>
            </div>
          )}
        </div>
      </aside>

      {/* Main view canvas */}
      <main className="main-pane">
        {tab !== "calendar" && (
          <header className="view-header">
            <div className="view-title-group" style={{ display: "flex", alignItems: "center", gap: 10 }}>
              {sidebarCollapsed && (
                <button
                  type="button"
                  className="sidebar-icon-btn"
                  onClick={() => setSidebarHidden(false)}
                  title="Show sidebar ([)"
                  aria-label="Show sidebar"
                >
                  <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="2" y="2.5" width="12" height="11" rx="2" />
                    <path d="M6 2.5v11" />
                  </svg>
                </button>
              )}
              <div>
                <h1 className="view-title">{viewMeta[tab].title}</h1>
                <span className="view-sub">{viewMeta[tab].sub}</span>
              </div>
            </div>
            <div className="view-actions">
              {tab === "event-types" && !editingET && (
                <Button className="btn btn-primary" onClick={() => setShowNewET((v) => !v)}>
                  {showNewET ? "Cancel" : "+ New event type"}
                </Button>
              )}
              {tab === "resources" && (
                <Button className="btn btn-primary" onClick={() => setShowNewRes((v) => !v)}>
                  {showNewRes ? "Cancel" : "+ New resource"}
                </Button>
              )}
              {tab === "bookings" && (
                <div className="segmented">
                  {["all", "pending_approval", "confirmed", "cancelled", "no_show"].map((st) => (
                    <button
                      key={st}
                      type="button"
                      className={`seg-btn ${bookingFilter === st ? "active" : ""}`}
                      onClick={() => setBookingFilter(st)}
                    >
                      {st === "pending_approval" ? "Pending" : st === "no_show" ? "No-show" : st.charAt(0).toUpperCase() + st.slice(1)}
                    </button>
                  ))}
                </div>
              )}
            </div>
          </header>
        )}

        {notice && (
          <div className="alert alert-ok">
            <span>{notice}</span>
            <button type="button" className="alert-dismiss" onClick={() => setNotice(null)} aria-label="Dismiss">×</button>
          </div>
        )}
        {error && (
          <div className="alert alert-error">
            <span>{error}</span>
            <button type="button" className="alert-dismiss" onClick={() => setError(null)} aria-label="Dismiss">×</button>
          </div>
        )}

        {/* Calendar & Slots get full-bleed Linear/Vimcal canvases with zero nested card bloat */}
        {tab === "calendar" ? (
          <div className="view-scroll flush">
            <CalendarTab
              account={acc}
              connections={connections}
              eventTypes={eventTypes}
              sidebarCollapsed={sidebarCollapsed}
              onSetSidebarCollapsed={setSidebarHidden}
              onSwitchTab={(next) => {
                if (TAB_ORDER.includes(next as TabKey)) navigateTab(next as TabKey);
              }}
              onRefreshWorkspace={refreshAll}
              onError={setError}
            />
          </div>
        ) : tab === "slots" ? (
          <div className="view-scroll flush">
            <SlotsTab account={acc} eventTypes={eventTypes} onError={setError} />
          </div>
        ) : (
          <div className="view-scroll">
            <div className="content-narrow stack">
              {tab === "event-types" && editingET && (
                <EventTypeEditor
                  key={editingET.id}
                  eventType={editingET}
                  ownerSlug={acc.slug}
                  bookingOrigin={bookingOrigin}
                  schedules={schedules}
                  onSaved={async (updated) => {
                    await refreshAll();
                    setEditingET(null);
                    setNotice(`Saved "${updated.name}".`);
                  }}
                  onDeleted={async () => {
                    const name = editingET.name;
                    setEditingET(null);
                    if (previewET?.id === editingET.id) setPreviewET(null);
                    await refreshAll();
                    setNotice(`Deleted "${name}".`);
                  }}
                  onCancel={() => setEditingET(null)}
                  onError={setError}
                />
              )}

              {tab === "event-types" && !editingET && (
                <>
                  {showNewET && (
                    <div className="panel">
                      <div className="panel-head">
                        <h2 className="panel-title">New event type</h2>
                      </div>
                      <form onSubmit={handleCreateEventType} className="panel-pad stack" style={{ gap: 12 }}>
                        <div className="grid-2" style={{ gap: 12 }}>
                          <div>
                            <label className="field-label">Name</label>
                            <input className="input" placeholder="Intro Call" required value={newETName} onChange={(e) => setNewETName(e.target.value)} />
                          </div>
                          <div>
                            <label className="field-label">URL Slug</label>
                            <input className="input mono" placeholder="intro" required value={newETSlug} onChange={(e) => setNewETSlug(e.target.value)} />
                          </div>
                        </div>
                        <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(130px, 1fr))", gap: 10 }}>
                          <div>
                            <label className="field-label">Duration (min)</label>
                            <input className="input mono" type="number" min={5} max={480} value={newETDuration} onChange={(e) => setNewETDuration(Number(e.target.value))} />
                          </div>
                          <div>
                            <label className="field-label">Min notice (min)</label>
                            <input className="input mono" type="number" min={0} value={newETNotice} onChange={(e) => setNewETNotice(Number(e.target.value))} />
                          </div>
                          <div>
                            <label className="field-label">Buffer before</label>
                            <input className="input mono" type="number" min={0} value={newETBufferBefore} onChange={(e) => setNewETBufferBefore(Number(e.target.value))} />
                          </div>
                          <div>
                            <label className="field-label">Buffer after</label>
                            <input className="input mono" type="number" min={0} value={newETBufferAfter} onChange={(e) => setNewETBufferAfter(Number(e.target.value))} />
                          </div>
                        </div>
                        <div>
                          <label className="field-label">Location</label>
                          <input className="input" placeholder="Google Meet, Zoom, Phone, or address" value={newETLocation} onChange={(e) => setNewETLocation(e.target.value)} />
                        </div>
                        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12, flexWrap: "wrap" }}>
                          <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 12.5, color: "var(--text-secondary)", cursor: "pointer" }}>
                            <input type="checkbox" checked={newETApproval} onChange={(e) => setNewETApproval(e.target.checked)} />
                            Require host approval before confirming
                          </label>
                          <div style={{ display: "flex", gap: 8 }}>
                            <Button className="btn" type="button" onClick={() => setShowNewET(false)}>Cancel</Button>
                            <Button className="btn btn-primary" type="submit">Create event type</Button>
                          </div>
                        </div>
                      </form>
                    </div>
                  )}

                  <div className="panel">
                    {eventTypes.length === 0 ? (
                      <div className="empty-state">
                        No event types yet. Click <strong>+ New event type</strong> above to create your first booking link.
                      </div>
                    ) : (
                      eventTypes.map((et) => {
                        const link = `${bookingOrigin}/${acc.slug}/${et.slug}`;
                        return (
                          <div className="list-row" key={et.id}>
                            <div className="row-main">
                              <span className={`status-dot ${et.active ? "accent" : ""}`} />
                              <div style={{ minWidth: 0 }}>
                                <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                                  <span className="row-title">{et.name}</span>
                                  <span className="badge">{et.duration_min}m</span>
                                  {!et.active && <span className="badge">Paused</span>}
                                  {et.requires_approval && <span className="badge badge-warn">Approval</span>}
                                  {et.questions && et.questions.length > 0 && (
                                    <span className="badge">
                                      {et.questions.length} {et.questions.length === 1 ? "question" : "questions"}
                                    </span>
                                  )}
                                </div>
                                <div className="row-sub mono" style={{ fontSize: 11.5 }}>
                                  <a href={link} target="_blank" rel="noreferrer">
                                    {bookingOrigin.replace(/^https?:\/\//, "")}/{acc.slug}/{et.slug}
                                  </a>
                                  {et.location_value ? ` · ${et.location_value}` : ""}
                                </div>
                              </div>
                            </div>
                            <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                              <Button
                                className="btn btn-sm"
                                onClick={() => {
                                  setShowNewET(false);
                                  setPreviewET(null);
                                  setEditingET(et);
                                }}
                              >
                                Edit
                              </Button>
                              <Button className="btn btn-sm" onClick={() => copyText(`et-${et.id}`, link)}>
                                {copiedKey === `et-${et.id}` ? "Copied" : "Copy link"}
                              </Button>
                              <Button
                                className="btn btn-sm"
                                title="Generate a single-use link that expires after one booking"
                                onClick={async () => {
                                  setError(null);
                                  try {
                                    const created = await apiFetch<{ url: string; token: string }>(
                                      `/api/v1/event-types/${et.id}/single-use-links`,
                                      { method: "POST", body: JSON.stringify({}) },
                                    );
                                    const suUrl = `${bookingOrigin}/${acc.slug}/${et.slug}?token=${encodeURIComponent(created.token)}`;
                                    copyText(`su-${et.id}`, suUrl);
                                    setNotice(`Copied 1-time link for "${et.name}" (expires after 1 booking).`);
                                  } catch (err) {
                                    setError(err instanceof Error ? err.message : "Could not create single-use link");
                                  }
                                }}
                              >
                                {copiedKey === `su-${et.id}` ? "Copied 1-time" : "1-time link"}
                              </Button>
                              <Button className="btn btn-sm" onClick={() => setPreviewET(previewET?.id === et.id ? null : et)}>
                                {previewET?.id === et.id ? "Hide preview" : "Preview"}
                              </Button>
                            </div>
                          </div>
                        );
                      })
                    )}
                  </div>

                  {previewET && (
                    <div className="panel">
                      <div className="panel-head">
                        <span className="panel-title">Live embed preview · {previewET.name}</span>
                        <Button className="btn btn-sm" onClick={() => setPreviewET(null)}>Close</Button>
                      </div>
                      <div className="panel-pad">
                        <Booking ownerSlug={acc.slug} eventSlug={previewET.slug} onBooked={() => refreshAll()} />
                      </div>
                    </div>
                  )}
                </>
              )}

              {tab === "bookings" && (
                <div className="panel">
                  {filteredBookings.length === 0 ? (
                    <div className="empty-state">No bookings matching this filter.</div>
                  ) : (
                    filteredBookings.map((b) => (
                      <div className="list-row" key={b.id}>
                        <div className="row-main">
                          <span
                            className={`status-dot ${
                              b.status === "confirmed" ? "ok" : b.status === "pending_approval" ? "warn" : "danger"
                            }`}
                          />
                          <div style={{ minWidth: 0 }}>
                            <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                              <span className="row-title">{b.attendees?.[0]?.name || "Invitee"}</span>
                              <span className="muted" style={{ fontSize: 12 }}>{b.attendees?.[0]?.email}</span>
                              {b.attendees && b.attendees.length > 1 && (
                                <span className="badge" title={b.attendees.slice(1).map((a) => a.email).join(", ")}>
                                  +{b.attendees.length - 1} {b.attendees.length === 2 ? "guest" : "guests"}
                                </span>
                              )}
                              <span className={`badge ${b.status === "confirmed" ? "badge-ok" : "badge-warn"}`}>
                                {b.status}
                              </span>
                              {b.external_event_id && <span className="badge badge-accent">Synced</span>}
                              {b.meeting_url && (
                                <a
                                  href={b.meeting_url}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="badge badge-accent"
                                  style={{ textDecoration: "none" }}
                                >
                                  Join link &rarr;
                                </a>
                              )}
                            </div>
                            <div className="row-sub mono" style={{ fontSize: 11.5 }}>
                              {new Date(b.start_utc * 1000).toLocaleString(undefined, { timeZone: acc.timezone })} ({acc.timezone})
                            </div>
                            {(() => {
                              const et = eventTypes.find((x) => x.id === b.event_type_id);
                              const ansEntries = Object.entries(b.answers || {}).filter(([, v]) => Boolean(v));
                              if (ansEntries.length === 0 && !b.notes) return null;
                              return (
                                <div style={{ marginTop: 6, display: "flex", flexDirection: "column", gap: 3, fontSize: 12, color: "var(--text-secondary)" }}>
                                  {ansEntries.map(([qId, val]) => {
                                    const label = et?.questions?.find((q) => q.id === qId)?.label || qId;
                                    return (
                                      <div key={qId}>
                                        <span className="muted">{label}:</span> {val}
                                      </div>
                                    );
                                  })}
                                  {b.notes && (
                                    <div>
                                      <span className="muted">Notes:</span> {b.notes}
                                    </div>
                                  )}
                                </div>
                              );
                            })()}
                          </div>
                        </div>
                        <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                          {b.status === "pending_approval" && (
                            <>
                              <Button className="btn btn-sm btn-primary" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/approve`, { method: "POST" }); await refreshAll(); }}>Approve</Button>
                              <Button className="btn btn-sm btn-danger" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/decline`, { method: "POST" }); await refreshAll(); }}>Decline</Button>
                            </>
                          )}
                          {b.status === "confirmed" && (
                            <>
                              <Button className="btn btn-sm" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/no-show`, { method: "POST" }); await refreshAll(); }}>No-show</Button>
                              <Button className="btn btn-sm btn-danger" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/cancel`, { method: "POST" }); await refreshAll(); }}>Cancel</Button>
                            </>
                          )}
                        </div>
                      </div>
                    ))
                  )}
                </div>
              )}

              {tab === "workflows" && (
                <WorkflowsTab
                  account={acc}
                  bookingOrigin={bookingOrigin}
                  eventTypes={eventTypes}
                  onError={setError}
                />
              )}

              {tab === "calendars" && (
                <CalendarsTab connections={connections} onRefresh={refreshAll} onError={setError} />
              )}

              {tab === "schedules" && (
                <SchedulesTab schedules={schedules} defaultTimezone={acc.timezone} onRefresh={refreshAll} onError={setError} />
              )}

              {tab === "settings" && (
                <SettingsTab
                  account={acc}
                  eventTypes={eventTypes}
                  domains={domains}
                  bookingOrigin={bookingOrigin}
                  appTheme={theme}
                  onChangeAppTheme={setAppTheme}
                  onRefresh={refreshAll}
                  onNotice={setNotice}
                  onError={setError}
                />
              )}

              {tab === "resources" && (
                <>
                  {showNewRes && (
                    <div className="panel">
                      <div className="panel-head">
                        <h2 className="panel-title">New bookable resource</h2>
                      </div>
                      <form onSubmit={handleCreateResource} className="panel-pad" style={{ display: "flex", gap: 10, flexWrap: "wrap", alignItems: "flex-end" }}>
                        <div style={{ flex: 1, minWidth: 180 }}>
                          <label className="field-label">Resource name</label>
                          <input className="input" placeholder="Unit 4B Tour" required value={newResName} onChange={(e) => setNewResName(e.target.value)} />
                        </div>
                        <div style={{ flex: 1, minWidth: 160 }}>
                          <label className="field-label">URL slug</label>
                          <input className="input mono" placeholder="unit-4b" required value={newResSlug} onChange={(e) => setNewResSlug(e.target.value)} />
                        </div>
                        <Button className="btn btn-primary" type="submit">Create</Button>
                      </form>
                    </div>
                  )}

                  <div className="panel">
                    {resources.length === 0 ? (
                      <div className="empty-state">
                        No resources yet. Model rental units, meeting rooms, or delivery windows without creating fake calendar accounts.
                      </div>
                    ) : (
                      resources.map((r) => (
                        <div className="list-row" key={r.id}>
                          <div className="row-main">
                            <span className="status-dot accent" />
                            <div>
                              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                                <span className="row-title">{r.name}</span>
                                <span className="badge">/{r.slug}</span>
                              </div>
                              <div className="row-sub mono" style={{ fontSize: 11.5 }}>{r.timezone}</div>
                            </div>
                          </div>
                          <Button
                            className="btn btn-sm btn-danger"
                            onClick={async () => {
                              await apiFetch(`/api/v1/resources/${r.id}`, { method: "DELETE" });
                              await refreshAll();
                            }}
                          >
                            Delete
                          </Button>
                        </div>
                      ))
                    )}
                  </div>
                </>
              )}

              {tab === "agents" && (
                <div className="grid-2">
                  <div className="panel">
                    <div className="panel-head">
                      <h2 className="panel-title">Agent &amp; API Tokens</h2>
                      <span className="badge">CLI · MCP</span>
                    </div>
                    <div className="panel-pad stack" style={{ gap: 10 }}>
                      <form onSubmit={handleCreateToken} className="stack" style={{ gap: 8 }}>
                        <input className="input" placeholder="Token name (e.g. Claude Assistant)" required value={newTokenName} onChange={(e) => setNewTokenName(e.target.value)} />
                        <div style={{ display: "flex", gap: 8 }}>
                          <select className="input" value={newTokenScope} onChange={(e) => setNewTokenScope(e.target.value as "read" | "propose" | "act")}>
                            <option value="read">read — inspect only</option>
                            <option value="propose">propose — lands in host approval</option>
                            <option value="act">act — full management</option>
                          </select>
                          <Button className="btn btn-primary" type="submit">Create</Button>
                        </div>
                      </form>
                      {createdRawToken && (
                        <pre className="code-box">export VISICAL_TOKEN="{createdRawToken}"</pre>
                      )}
                    </div>
                    {tokens.length > 0 && (
                      <div style={{ borderTop: "1px solid var(--border)" }}>
                        {tokens.map((t) => (
                          <div className="list-row" key={t.id}>
                            <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                              <span className="row-title">{t.name}</span>
                              <span className="badge badge-accent">{t.scope}</span>
                            </div>
                            {!t.revoked_at ? (
                              <Button className="btn btn-sm btn-danger" onClick={async () => { await apiFetch(`/api/v1/tokens/${t.id}`, { method: "DELETE" }); await refreshAll(); }}>Revoke</Button>
                            ) : (
                              <span className="badge">revoked</span>
                            )}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>

                  <div className="panel">
                    <div className="panel-head">
                      <h2 className="panel-title">Embed Components</h2>
                      <span className="badge">@visioffice/booking</span>
                    </div>
                    <div className="panel-pad stack" style={{ gap: 12 }}>
                      <div>
                        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 6 }}>
                          <span className="field-label" style={{ margin: 0 }}>React component</span>
                          <Button
                            className="btn btn-sm btn-ghost"
                            onClick={() =>
                              copyText(
                                "embed-react",
                                `import { Booking } from "@visioffice/booking";\n\n<Booking\n  apiBaseUrl="${bookingOrigin}"\n  ownerSlug="${acc.slug}"\n  eventSlug="${eventTypes[0]?.slug || "30min"}"\n  onBooked={(b) => console.log(b)}\n/>`,
                              )
                            }
                          >
                            {copiedKey === "embed-react" ? "Copied" : "Copy"}
                          </Button>
                        </div>
                        <pre className="code-box">{`import { Booking } from "@visioffice/booking";

<Booking
  apiBaseUrl="${bookingOrigin}"
  ownerSlug="${acc.slug}"
  eventSlug="${eventTypes[0]?.slug || "30min"}"
  onBooked={(b) => console.log(b)}
/>`}</pre>
                      </div>
                      <div>
                        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 6 }}>
                          <span className="field-label" style={{ margin: 0 }}>Iframe embed</span>
                          <Button
                            className="btn btn-sm btn-ghost"
                            onClick={() =>
                              copyText(
                                "embed-iframe",
                                `<iframe src="${bookingOrigin}/embed/${acc.slug}/${eventTypes[0]?.slug || "30min"}" style="width:100%;height:620px;border:0;border-radius:10px"></iframe>`,
                              )
                            }
                          >
                            {copiedKey === "embed-iframe" ? "Copied" : "Copy"}
                          </Button>
                        </div>
                        <pre className="code-box">{`<iframe
  src="${bookingOrigin}/embed/${acc.slug}/${eventTypes[0]?.slug || "30min"}"
  style="width:100%;height:620px;border:0;border-radius:10px"
></iframe>`}</pre>
                      </div>
                    </div>
                  </div>

                  <div className="panel">
                    <div className="panel-head">
                      <h2 className="panel-title">Signed Webhooks</h2>
                      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                        <a href={`${bookingOrigin}/docs`} target="_blank" rel="noreferrer" className="badge" style={{ textDecoration: "none" }}>
                          API Docs ↗
                        </a>
                        <span className="badge">HMAC-SHA256</span>
                      </div>
                    </div>
                    <div className="panel-pad stack" style={{ gap: 12 }}>
                      <form onSubmit={handleCreateWebhook} style={{ display: "flex", gap: 8 }}>
                        <input className="input mono" placeholder="https://example.com/webhooks/visical" required value={newWebhookURL} onChange={(e) => setNewWebhookURL(e.target.value)} />
                        <Button className="btn" type="submit">Add</Button>
                      </form>
                      {webhooks.length === 0 ? (
                        <div className="muted">No webhooks configured yet.</div>
                      ) : (
                        <div style={{ border: "1px solid var(--border)", borderRadius: 6 }}>
                          {webhooks.map((w) => (
                            <div key={w.id} style={{ borderBottom: "1px solid var(--border)" }}>
                              <div className="list-row" style={{ borderBottom: "none" }}>
                                <span className="mono" style={{ fontSize: 11.5, wordBreak: "break-all" }}>{w.url}</span>
                                <div style={{ display: "flex", gap: 6, flexShrink: 0 }}>
                                  <Button
                                    className="btn btn-sm"
                                    disabled={testingWebhookId === w.id}
                                    onClick={async () => {
                                      setTestingWebhookId(w.id);
                                      setError(null);
                                      try {
                                        const res = await apiFetch<{ status: string; last_status_code: number; last_error?: string }>(
                                          `/api/v1/webhooks/${w.id}/test`,
                                          { method: "POST" },
                                        );
                                        setNotice(
                                          res.status === "delivered"
                                            ? `Webhook test delivered (HTTP ${res.last_status_code}).`
                                            : `Webhook test failed (${res.last_error || "HTTP " + res.last_status_code}).`,
                                        );
                                        if (openDeliveriesWebhookId === w.id) {
                                          const dl = await apiFetch<{ deliveries: typeof webhookDeliveries }>(`/api/v1/webhooks/${w.id}/deliveries?limit=15`);
                                          setWebhookDeliveries(dl.deliveries || []);
                                        }
                                      } catch (err) {
                                        setError(err instanceof Error ? err.message : "Test ping failed");
                                      } finally {
                                        setTestingWebhookId(null);
                                      }
                                    }}
                                  >
                                    {testingWebhookId === w.id ? "Sending..." : "Test"}
                                  </Button>
                                  <Button
                                    className="btn btn-sm btn-ghost"
                                    onClick={async () => {
                                      if (openDeliveriesWebhookId === w.id) {
                                        setOpenDeliveriesWebhookId(null);
                                        return;
                                      }
                                      const dl = await apiFetch<{ deliveries: typeof webhookDeliveries }>(`/api/v1/webhooks/${w.id}/deliveries?limit=15`);
                                      setWebhookDeliveries(dl.deliveries || []);
                                      setOpenDeliveriesWebhookId(w.id);
                                    }}
                                  >
                                    {openDeliveriesWebhookId === w.id ? "Hide logs" : "Deliveries"}
                                  </Button>
                                  <Button className="btn btn-sm btn-danger" onClick={async () => { await apiFetch(`/api/v1/webhooks/${w.id}`, { method: "DELETE" }); await refreshAll(); }}>Delete</Button>
                                </div>
                              </div>
                              {openDeliveriesWebhookId === w.id && (
                                <div style={{ padding: "8px 12px 12px", background: "var(--surface-2, rgba(0,0,0,0.03))" }}>
                                  {webhookDeliveries.length === 0 ? (
                                    <div className="muted" style={{ fontSize: 12 }}>No deliveries recorded yet.</div>
                                  ) : (
                                    <div className="stack" style={{ gap: 6 }}>
                                      {webhookDeliveries.map((d) => (
                                        <div key={d.id} style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8, fontSize: 11.5 }}>
                                          <div style={{ display: "flex", alignItems: "center", gap: 6, flexWrap: "wrap" }}>
                                            <span className="badge">{d.status}</span>
                                            <span className="mono">{d.event_type}</span>
                                            <span className="muted">HTTP {d.last_status_code || "—"} · {d.attempts}x</span>
                                            {d.last_error && <span className="muted">({d.last_error})</span>}
                                          </div>
                                          <Button
                                            className="btn btn-sm btn-ghost"
                                            onClick={async () => {
                                              await apiFetch(`/api/v1/webhooks/deliveries/${d.id}/replay`, { method: "POST" });
                                              setNotice(`Replayed ${d.event_type} delivery.`);
                                              const dl = await apiFetch<{ deliveries: typeof webhookDeliveries }>(`/api/v1/webhooks/${w.id}/deliveries?limit=15`);
                                              setWebhookDeliveries(dl.deliveries || []);
                                            }}
                                          >
                                            Replay
                                          </Button>
                                        </div>
                                      ))}
                                    </div>
                                  )}
                                </div>
                              )}
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>

                  <div className="panel">
                    <div className="panel-head">
                      <h2 className="panel-title">Audit Log &amp; Undo</h2>
                    </div>
                    {audit.length === 0 ? (
                      <div className="empty-state">No changes recorded yet.</div>
                    ) : (
                      audit.slice(0, 10).map((a) => (
                        <div className="list-row" key={a.id}>
                          <div>
                            <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                              <span className="badge">{a.actor_type}</span>
                              <span className="row-title" style={{ fontSize: 12.5 }}>{a.action} {a.entity_type}</span>
                            </div>
                          </div>
                          {!a.undone_at && ["schedule", "event_type", "resource"].includes(a.entity_type) && (
                            <Button className="btn btn-sm" onClick={async () => { await apiFetch(`/api/v1/audit/${a.id}/undo`, { method: "POST" }); await refreshAll(); }}>
                              Undo
                            </Button>
                          )}
                        </div>
                      ))
                    )}
                  </div>
                </div>
              )}
            </div>
          </div>
        )}
      </main>
    </div>
  );
}
