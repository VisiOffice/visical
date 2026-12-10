import React, { useEffect, useState } from "react";
import { Booking, type BookingBranding, type EventTypePublic } from "@visioffice/booking";

interface PublicHostResponse {
  owner_type: string;
  owner_slug: string;
  owner_name: string;
  owner_timezone: string;
  branding: BookingBranding;
  event_types: EventTypePublic[];
}

function initialsOf(name: string): string {
  const parts = (name || "V").trim().split(/\s+/).filter(Boolean);
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}

function LocationIcon({ type }: { type: string }) {
  const props = {
    width: 14,
    height: 14,
    viewBox: "0 0 16 16",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.5,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
  };
  if (type === "phone") {
    return (
      <svg {...props} aria-hidden="true">
        <path d="M3.5 2.5h2.4l1 2.7-1.4 1.1a8.5 8.5 0 004.2 4.2l1.1-1.4 2.7 1v2.4a1 1 0 01-1 1A10.5 10.5 0 012.5 3.5a1 1 0 011-1z" />
      </svg>
    );
  }
  if (type === "in_person") {
    return (
      <svg {...props} aria-hidden="true">
        <path d="M8 14s4.5-3.8 4.5-7.5a4.5 4.5 0 10-9 0C3.5 10.2 8 14 8 14z" />
        <circle cx="8" cy="6.5" r="1.5" />
      </svg>
    );
  }
  return (
    <svg {...props} aria-hidden="true">
      <rect x="2" y="4" width="8.5" height="8" rx="1.6" />
      <path d="M10.5 6.8l3.5-2v6.4l-3.5-2" />
    </svg>
  );
}

interface PublicHostPageProps {
  ownerSlug: string;
  onNavigate: (path: string) => void;
}

export function PublicHostPage({ ownerSlug, onNavigate }: PublicHostPageProps) {
  const [data, setData] = useState<PublicHostResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function load() {
      setLoading(true);
      setNotFound(false);
      setError(null);
      try {
        const res = await fetch(`/api/v1/public/hosts/${encodeURIComponent(ownerSlug)}`);
        if (res.status === 404) {
          if (!cancelled) setNotFound(true);
          return;
        }
        if (!res.ok) {
          throw new Error("Could not load this booking page.");
        }
        const json = (await res.json()) as PublicHostResponse;
        if (cancelled) return;
        setData(json);
        const hide = Boolean(json.branding?.hide_branding);
        document.title = hide
          ? `${json.owner_name} — Book a time`
          : `${json.owner_name} — Book a time | VisiCal`;
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : "Could not load this booking page.");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    load();
    return () => {
      cancelled = true;
    };
  }, [ownerSlug]);

  const theme = data?.branding?.booking_theme || "auto";
  const accent = data?.branding?.brand_color || "#14b8a6";
  const hideBranding = Boolean(data?.branding?.hide_branding);

  const shellStyle = {
    "--pub-accent": accent,
  } as React.CSSProperties;

  function handleCardClick(e: React.MouseEvent<HTMLAnchorElement>, path: string) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    onNavigate(path);
  }

  return (
    <div className="public-page-shell" data-vc-theme={theme} style={shellStyle}>
      <main className="public-host-container">
        {loading ? (
          <div className="public-host-card public-host-state" role="status" aria-live="polite">
            <div className="public-host-skeleton-avatar" />
            <div className="public-host-skeleton-line" style={{ width: 180 }} />
            <div className="public-host-skeleton-line" style={{ width: 260, opacity: 0.6 }} />
          </div>
        ) : notFound ? (
          <div className="public-host-card public-host-state" role="alert">
            <h1 className="public-host-notfound-title">Booking page not found</h1>
            <p className="public-host-muted">
              There isn&apos;t an active VisiCal booking page at <code>/{ownerSlug}</code>.
            </p>
            <a className="public-host-home-link" href="https://visical.app">
              Go to VisiCal &rarr;
            </a>
          </div>
        ) : error || !data ? (
          <div className="public-host-card public-host-state" role="alert">
            <div className="vc-error">{error || "Booking page unavailable."}</div>
          </div>
        ) : (
          <>
            <header className="public-host-header">
              {data.branding?.logo_url ? (
                <img
                  src={data.branding.logo_url}
                  alt={data.owner_name}
                  className="public-host-logo"
                />
              ) : (
                <div className="public-host-avatar" aria-hidden="true">
                  {initialsOf(data.owner_name)}
                </div>
              )}
              <h1 className="public-host-name">{data.owner_name}</h1>
              <p className="public-host-welcome">
                {data.branding?.welcome_message?.trim() ||
                  "Select a meeting type below to pick an open time."}
              </p>
            </header>

            {data.event_types.length === 0 ? (
              <div className="public-host-card public-host-state">
                <p className="public-host-muted" style={{ margin: 0 }}>
                  {data.owner_name} doesn&apos;t have any active booking links right now.
                </p>
              </div>
            ) : (
              <section className="public-et-list" aria-label="Meeting types">
                {data.event_types.map((et) => {
                  const href = `/${encodeURIComponent(data.owner_slug)}/${encodeURIComponent(et.slug)}`;
                  return (
                    <a
                      key={et.id}
                      href={href}
                      className="public-et-card"
                      onClick={(e) => handleCardClick(e, href)}
                    >
                      <div className="public-et-accent-bar" aria-hidden="true" />
                      <div className="public-et-body">
                        <div className="public-et-top">
                          <h2 className="public-et-title">{et.name}</h2>
                          <span className="public-et-arrow" aria-hidden="true">
                            &rarr;
                          </span>
                        </div>
                        {et.description && (
                          <p className="public-et-desc">{et.description}</p>
                        )}
                        <div className="public-et-meta">
                          <span className="public-et-pill">
                            <svg
                              width="13"
                              height="13"
                              viewBox="0 0 16 16"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="1.5"
                              strokeLinecap="round"
                              strokeLinejoin="round"
                              aria-hidden="true"
                            >
                              <circle cx="8" cy="8" r="5.5" />
                              <path d="M8 5v3.2l2.1 1.2" />
                            </svg>
                            {et.duration_min} min
                          </span>
                          {et.location_value && (
                            <span className="public-et-pill">
                              <LocationIcon type={et.location_type} />
                              {et.location_value}
                            </span>
                          )}
                          {et.requires_approval && (
                            <span className="public-et-pill public-et-pill-subtle">
                              Requires confirmation
                            </span>
                          )}
                        </div>
                      </div>
                    </a>
                  );
                })}
              </section>
            )}

            {!hideBranding && (
              <footer className="public-host-footer">
                <a href="https://visical.app" target="_blank" rel="noopener noreferrer">
                  Powered by <strong>VisiCal</strong>
                </a>
              </footer>
            )}
          </>
        )}
      </main>
    </div>
  );
}

interface PublicBookingStandaloneProps {
  ownerSlug: string;
  eventSlug: string;
  initialSlotUTC?: number;
  singleUseToken?: string;
  onNavigate: (path: string) => void;
}

export function PublicBookingStandalone({
  ownerSlug,
  eventSlug,
  initialSlotUTC,
  singleUseToken,
  onNavigate,
}: PublicBookingStandaloneProps) {
  const [ownerName, setOwnerName] = useState("");
  const [branding, setBranding] = useState<BookingBranding>({});

  const theme = branding.booking_theme || "auto";
  const accent = branding.brand_color || "#14b8a6";
  const hostHref = `/${encodeURIComponent(ownerSlug)}`;

  function handleBackClick(e: React.MouseEvent<HTMLAnchorElement>) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    onNavigate(hostHref);
  }

  return (
    <div
      className="public-page-shell"
      data-vc-theme={theme}
      style={{ "--pub-accent": accent } as React.CSSProperties}
    >
      <div className="public-booking-wrap">
        <div className="public-booking-nav">
          <a href={hostHref} className="public-back-link" onClick={handleBackClick}>
            &larr; {ownerName ? `All meeting types with ${ownerName}` : "All meeting types"}
          </a>
        </div>
        <Booking
          ownerSlug={ownerSlug}
          eventSlug={eventSlug}
          initialSlotUTC={initialSlotUTC}
          singleUseToken={singleUseToken}
          allowRedirect={true}
          hideBranding={false}
          updateDocumentTitle={true}
          onMetaLoaded={(meta) => {
            setOwnerName(meta.owner_name);
            setBranding(meta.branding);
          }}
        />
      </div>
    </div>
  );
}
