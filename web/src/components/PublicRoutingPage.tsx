import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import type { BookingBranding } from "@visioffice/booking";
import type { RoutingField } from "../api";

interface PublicRoutingResponse {
  owner_slug: string;
  owner_name: string;
  branding: BookingBranding;
  form: {
    id: string;
    slug: string;
    name: string;
    description: string;
    fields: RoutingField[];
  };
}

interface RoutingSubmitResponse {
  submission_id: string;
  matched_rule_id: string;
  action_type: "event_type" | "url" | "message";
  action_target: string;
  redirect_url?: string;
  message?: string;
}

function initialsOf(name: string): string {
  const parts = (name || "V").trim().split(/\s+/).filter(Boolean);
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}

interface PublicRoutingPageProps {
  ownerSlug: string;
  formSlug: string;
}

export function PublicRoutingPage({ ownerSlug, formSlug }: PublicRoutingPageProps) {
  const [data, setData] = useState<PublicRoutingResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [submitting, setSubmitting] = useState(false);
  const [resultMessage, setResultMessage] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function load() {
      setLoading(true);
      setNotFound(false);
      setError(null);
      try {
        const res = await fetch(
          `/api/v1/public/routing/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(formSlug)}`,
        );
        if (res.status === 404) {
          if (!cancelled) setNotFound(true);
          return;
        }
        if (!res.ok) {
          throw new Error("Could not load this routing form.");
        }
        const json = (await res.json()) as PublicRoutingResponse;
        if (cancelled) return;
        setData(json);
        const hide = Boolean(json.branding?.hide_branding);
        document.title = hide
          ? `${json.form.name} — ${json.owner_name}`
          : `${json.form.name} — ${json.owner_name} | VisiCal`;
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : "Could not load this routing form.");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    load();
    return () => {
      cancelled = true;
    };
  }, [ownerSlug, formSlug]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!data) return;
    setSubmitting(true);
    setError(null);
    try {
      const res = await fetch(
        `/api/v1/public/routing/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(formSlug)}/submit`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ answers }),
        },
      );
      const json = (await res.json()) as RoutingSubmitResponse & { error?: string };
      if (!res.ok) {
        throw new Error(json.error || "Could not submit form.");
      }
      if (json.redirect_url) {
        window.location.assign(json.redirect_url);
        return;
      }
      setResultMessage(json.message || "Thanks for reaching out — we will follow up shortly.");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not submit form.");
    } finally {
      setSubmitting(false);
    }
  }

  const theme = data?.branding?.booking_theme || "auto";
  const accent = data?.branding?.brand_color || "#14b8a6";
  const hideBranding = Boolean(data?.branding?.hide_branding);
  const shellStyle = { "--pub-accent": accent } as React.CSSProperties;

  return (
    <div className="public-page-shell" data-vc-theme={theme} style={shellStyle}>
      <main className="public-host-container" style={{ maxWidth: 560 }}>
        {loading ? (
          <div className="public-host-card public-host-state" role="status" aria-live="polite">
            <div className="public-host-skeleton-avatar" />
            <div className="public-host-skeleton-line" style={{ width: 180 }} />
            <div className="public-host-skeleton-line" style={{ width: 260, opacity: 0.6 }} />
          </div>
        ) : notFound ? (
          <div className="public-host-card public-host-state" role="alert">
            <h1 className="public-host-notfound-title">Form not found</h1>
            <p className="public-host-muted">
              There isn&apos;t an active VisiCal routing form at <code>/route/{ownerSlug}/{formSlug}</code>.
            </p>
            <a className="public-host-home-link" href="https://visical.app">
              Go to VisiCal &rarr;
            </a>
          </div>
        ) : !data ? (
          <div className="public-host-card public-host-state" role="alert">
            <div className="vc-error">{error || "Routing form unavailable."}</div>
          </div>
        ) : (
          <>
            <header className="public-host-header">
              {data.branding?.logo_url ? (
                <img src={data.branding.logo_url} alt={data.owner_name} className="public-host-logo" />
              ) : (
                <div className="public-host-avatar" aria-hidden="true">
                  {initialsOf(data.owner_name)}
                </div>
              )}
              <h1 className="public-host-name">{data.form.name}</h1>
              {data.form.description && <p className="public-host-welcome">{data.form.description}</p>}
            </header>

            <div className="public-host-card" style={{ padding: 24 }}>
              {resultMessage ? (
                <div style={{ textAlign: "center", padding: "12px 0" }}>
                  <h2 style={{ fontSize: 18, margin: "0 0 8px" }}>Thank you</h2>
                  <p className="public-host-muted" style={{ margin: 0, whiteSpace: "pre-wrap" }}>
                    {resultMessage}
                  </p>
                </div>
              ) : (
                <form onSubmit={handleSubmit} style={{ display: "flex", flexDirection: "column", gap: 14 }}>
                  {error && (
                    <div className="vc-error" role="alert">
                      {error}
                    </div>
                  )}

                  {data.form.fields.map((field) => {
                    const val = answers[field.id] || "";
                    return (
                      <div key={field.id} style={{ display: "flex", flexDirection: "column", gap: 5 }}>
                        <label htmlFor={`rf-${field.id}`} style={{ fontSize: 13, fontWeight: 500 }}>
                          {field.label}
                          {field.required && <span style={{ color: "var(--pub-accent)", marginLeft: 3 }}>*</span>}
                        </label>
                        {field.type === "textarea" ? (
                          <textarea
                            id={`rf-${field.id}`}
                            className="input"
                            rows={3}
                            required={field.required}
                            value={val}
                            onChange={(e) => setAnswers((prev) => ({ ...prev, [field.id]: e.target.value }))}
                          />
                        ) : field.type === "select" ? (
                          <select
                            id={`rf-${field.id}`}
                            className="input"
                            required={field.required}
                            value={val}
                            onChange={(e) => setAnswers((prev) => ({ ...prev, [field.id]: e.target.value }))}
                          >
                            <option value="">Select an option…</option>
                            {(field.options || []).map((opt) => (
                              <option key={opt} value={opt}>
                                {opt}
                              </option>
                            ))}
                          </select>
                        ) : (
                          <input
                            id={`rf-${field.id}`}
                            className="input"
                            type={field.type === "email" ? "email" : field.type === "phone" ? "tel" : "text"}
                            required={field.required}
                            value={val}
                            onChange={(e) => setAnswers((prev) => ({ ...prev, [field.id]: e.target.value }))}
                          />
                        )}
                      </div>
                    );
                  })}

                  <Button
                    type="submit"
                    className="btn btn-primary"
                    disabled={submitting}
                    style={{
                      marginTop: 6,
                      width: "100%",
                      justifyContent: "center",
                      background: "var(--pub-accent)",
                      borderColor: "var(--pub-accent)",
                    }}
                  >
                    {submitting ? "Routing…" : "Continue →"}
                  </Button>
                </form>
              )}
            </div>

            {!hideBranding && (
              <footer style={{ textAlign: "center", marginTop: 20, fontSize: 12, opacity: 0.7 }}>
                Powered by{" "}
                <a href="https://visical.app" style={{ color: "inherit", textDecoration: "underline" }}>
                  VisiCal
                </a>
              </footer>
            )}
          </>
        )}
      </main>
    </div>
  );
}
