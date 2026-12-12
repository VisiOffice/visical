import React, { useEffect, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { apiFetch } from "../api";

declare global {
  interface Window {
    turnstile?: {
      render: (
        el: HTMLElement,
        opts: {
          sitekey: string;
          theme?: "light" | "dark" | "auto";
          callback: (token: string) => void;
          "expired-callback"?: () => void;
          "error-callback"?: (errorCode?: string | number) => void;
        },
      ) => string;
      reset: (widgetId?: string) => void;
      remove: (widgetId: string) => void;
    };
  }
}

interface AuthScreenProps {
  mode: string;
  needsSetup: boolean;
  turnstileSiteKey?: string;
  initialError?: string | null;
  onAuthenticated: () => Promise<void>;
}

type TrustedView = "login" | "mfa" | "register" | "forgot" | "reset" | "unverified";

function isTopLevelWindow(): boolean {
  try {
    return window.self === window.top;
  } catch {
    return false;
  }
}

function computePostAuthNext(): string {
  const params = new URLSearchParams(window.location.search);
  const nextParam = params.get("next");
  if (nextParam && nextParam.startsWith("/") && !nextParam.startsWith("//") && !nextParam.includes("\\")) {
    return nextParam;
  }
  if (window.location.pathname === "/auth/reset") {
    return "/";
  }
  const path = window.location.pathname || "/";
  const cleanParams = new URLSearchParams(window.location.search);
  cleanParams.delete("confirmed");
  const qs = cleanParams.toString();
  return qs ? `${path}?${qs}` : path;
}

function TurnstileWidget({
  siteKey,
  onToken,
  onErrorCode,
  resetSignal,
}: {
  siteKey: string;
  onToken: (tok: string) => void;
  onErrorCode?: (code: string) => void;
  resetSignal: number;
}) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const widgetIdRef = useRef<string | null>(null);

  useEffect(() => {
    if (!siteKey) return;
    let cancelled = false;

    function mountWidget() {
      if (cancelled || !containerRef.current || !window.turnstile) return;
      if (widgetIdRef.current) {
        try {
          window.turnstile.remove(widgetIdRef.current);
        } catch {}
        widgetIdRef.current = null;
      }
      const theme =
        document.documentElement.getAttribute("data-theme") === "light" ? "light" : "dark";
      widgetIdRef.current = window.turnstile.render(containerRef.current, {
        sitekey: siteKey,
        theme,
        callback: (token) => {
          onErrorCode?.("");
          onToken(token);
        },
        "expired-callback": () => onToken(""),
        "error-callback": (code) => {
          onToken("");
          const c = code !== undefined ? String(code) : "unknown";
          console.error("[VisiCal] Cloudflare Turnstile error:", c, "host:", window.location.hostname);
          onErrorCode?.(c);
        },
      });
    }

    if (window.turnstile) {
      mountWidget();
    } else {
      const existing = document.querySelector<HTMLScriptElement>('script[data-visical-turnstile="1"]');
      if (!existing) {
        const s = document.createElement("script");
        s.src = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
        s.async = true;
        s.defer = true;
        s.dataset.visicalTurnstile = "1";
        s.onload = mountWidget;
        document.head.appendChild(s);
      } else {
        existing.addEventListener("load", mountWidget);
      }
    }

    return () => {
      cancelled = true;
      if (widgetIdRef.current && window.turnstile) {
        try {
          window.turnstile.remove(widgetIdRef.current);
        } catch {}
        widgetIdRef.current = null;
      }
    };
  }, [siteKey]);

  useEffect(() => {
    if (resetSignal > 0 && widgetIdRef.current && window.turnstile) {
      onToken("");
      try {
        window.turnstile.reset(widgetIdRef.current);
      } catch {}
    }
  }, [resetSignal]);

  if (!siteKey) return null;
  return <div ref={containerRef} style={{ minHeight: 65 }} />;
}

export function AuthScreen({
  mode,
  needsSetup,
  turnstileSiteKey,
  initialError,
  onAuthenticated,
}: AuthScreenProps) {
  const initialToken = new URLSearchParams(window.location.search).get("token") || "";
  const isResetPath = window.location.pathname === "/auth/reset" && initialToken !== "";

  const [view, setView] = useState<TrustedView>(isResetPath ? "reset" : "login");
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [mfaCode, setMfaCode] = useState("");
  const [resetToken, setResetToken] = useState(initialToken);
  const [turnstileToken, setTurnstileToken] = useState("");
  const [turnstileError, setTurnstileError] = useState("");
  const [turnstileReset, setTurnstileReset] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(initialError || null);
  const [info, setInfo] = useState<string | null>(
    new URLSearchParams(window.location.search).get("confirmed") === "1"
      ? "Your email is confirmed. Sign in below."
      : null,
  );

  function switchView(next: TrustedView) {
    setError(null);
    setInfo(null);
    setView(next);
    setTurnstileReset((n) => n + 1);
  }

  async function handleLocalSetup(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      await apiFetch("/api/v1/auth/setup", {
        method: "POST",
        body: JSON.stringify({
          email,
          name,
          slug,
          password,
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
        }),
      });
      await onAuthenticated();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Setup failed");
    } finally {
      setBusy(false);
    }
  }

  async function handleLogin(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInfo(null);
    setBusy(true);
    let navigating = false;
    try {
      const resp = await fetch("/api/v1/auth/login", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          email,
          password,
          turnstile_token: turnstileToken,
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
          next: computePostAuthNext(),
        }),
      });
      const data = await resp.json().catch(() => ({}));
      if (resp.status === 202 && data.mfa_required) {
        setMfaCode("");
        setView("mfa");
        return;
      }
      if (resp.status === 403 && data.email_unverified) {
        setView("unverified");
        return;
      }
      if (!resp.ok) {
        setError(data.error || "Sign in failed");
        setTurnstileReset((n) => n + 1);
        return;
      }
      if (typeof data.handoff_url === "string" && data.handoff_url && isTopLevelWindow()) {
        navigating = true;
        window.location.assign(data.handoff_url);
        return;
      }
      await onAuthenticated();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Sign in failed");
      setTurnstileReset((n) => n + 1);
    } finally {
      if (!navigating) setBusy(false);
    }
  }

  async function handleMFA(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    let navigating = false;
    try {
      const res = await apiFetch<{ handoff_url?: string }>("/api/v1/auth/mfa", {
        method: "POST",
        body: JSON.stringify({
          code: mfaCode,
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
          next: computePostAuthNext(),
        }),
      });
      if (res.handoff_url && isTopLevelWindow()) {
        navigating = true;
        window.location.assign(res.handoff_url);
        return;
      }
      await onAuthenticated();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Invalid code");
    } finally {
      if (!navigating) setBusy(false);
    }
  }

  async function handleRegister(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInfo(null);
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string }>("/api/v1/auth/register", {
        method: "POST",
        body: JSON.stringify({ name, email, password, turnstile_token: turnstileToken }),
      });
      setInfo(res.message);
      setView("unverified");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create account");
      setTurnstileReset((n) => n + 1);
    } finally {
      setBusy(false);
    }
  }

  async function handleResend(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string }>("/api/v1/auth/resend", {
        method: "POST",
        body: JSON.stringify({ email, turnstile_token: turnstileToken }),
      });
      setInfo(res.message);
      setTurnstileReset((n) => n + 1);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not resend email");
      setTurnstileReset((n) => n + 1);
    } finally {
      setBusy(false);
    }
  }

  async function handleForgot(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInfo(null);
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string }>("/api/v1/auth/forgot", {
        method: "POST",
        body: JSON.stringify({ email, turnstile_token: turnstileToken }),
      });
      setInfo(res.message);
      setTurnstileReset((n) => n + 1);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not send reset link");
      setTurnstileReset((n) => n + 1);
    } finally {
      setBusy(false);
    }
  }

  async function handleReset(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    setInfo(null);
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string }>("/api/v1/auth/reset", {
        method: "POST",
        body: JSON.stringify({ token: resetToken, password }),
      });
      setPassword("");
      setInfo(res.message);
      setView("login");
      window.history.replaceState({}, "", "/");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not reset password");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="brand-mark" style={{ marginBottom: 14, fontSize: 16 }}>
          <span className="brand-glyph">V</span>
          <span>VisiCal</span>
        </div>
        {error && <div className="vc-error" style={{ marginBottom: 12 }}>{error}</div>}
        {info && <div className="banner-ok" style={{ marginBottom: 12 }}>{info}</div>}

        {mode === "oidc" ? (
          <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>Sign in with your Visi Office account.</p>
            <a href="/auth/login" className="btn btn-primary" style={{ display: "inline-block", textDecoration: "none", textAlign: "center" }}>
              Sign in with Visi account
            </a>
          </div>
        ) : mode === "local" && needsSetup ? (
          <form onSubmit={handleLocalSetup} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>Create your self-hosted owner account.</p>
            <input className="input" placeholder="Full name" required value={name} onChange={(e) => setName(e.target.value)} />
            <input className="input" placeholder="Booking slug (e.g. robert)" required value={slug} onChange={(e) => setSlug(e.target.value)} />
            <input className="input" type="email" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
            <input className="input" type="password" placeholder="Password (min 8 chars)" minLength={8} required value={password} onChange={(e) => setPassword(e.target.value)} />
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Creating…" : "Create owner account"}
            </Button>
          </form>
        ) : mode === "local" ? (
          <form onSubmit={handleLogin} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <input className="input" type="email" autoComplete="username" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
            <input className="input" type="password" autoComplete="current-password" placeholder="Password" required value={password} onChange={(e) => setPassword(e.target.value)} />
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Signing in…" : "Sign in"}
            </Button>
          </form>
        ) : view === "mfa" ? (
          <form onSubmit={handleMFA} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>
              Enter the 6-digit code from your authenticator app, or a recovery code.
            </p>
            <input
              className="input"
              inputMode="numeric"
              autoComplete="one-time-code"
              placeholder="Authenticator code"
              required
              autoFocus
              value={mfaCode}
              onChange={(e) => setMfaCode(e.target.value)}
            />
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Verifying…" : "Continue"}
            </Button>
            <button type="button" className="btn" onClick={() => switchView("login")}>
              Back to sign in
            </button>
          </form>
        ) : view === "register" ? (
          <form onSubmit={handleRegister} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>Create your Visi Office account.</p>
            <input className="input" autoComplete="name" placeholder="Full name" required value={name} onChange={(e) => setName(e.target.value)} />
            <input className="input" type="email" autoComplete="email" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
            <input className="input" type="password" autoComplete="new-password" placeholder="Password (8+ characters)" minLength={8} required value={password} onChange={(e) => setPassword(e.target.value)} />
            {turnstileSiteKey && <TurnstileWidget siteKey={turnstileSiteKey} onToken={setTurnstileToken} onErrorCode={setTurnstileError} resetSignal={turnstileReset} />}
            {turnstileError && (
              <div className="muted" style={{ fontSize: 11.5 }}>
                Turnstile error code: <code>{turnstileError}</code>
                {turnstileError === "110200" ? ` — ${window.location.hostname} is not authorized on this Turnstile widget.` : ""}
              </div>
            )}
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Creating account…" : "Create account"}
            </Button>
            <button type="button" className="btn" onClick={() => switchView("login")}>
              Already have an account? Sign in
            </button>
          </form>
        ) : view === "unverified" ? (
          <form onSubmit={handleResend} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>
              Open the confirmation link we sent to <strong>{email}</strong> to finish setting up your account, then sign in.
            </p>
            {turnstileSiteKey && <TurnstileWidget siteKey={turnstileSiteKey} onToken={setTurnstileToken} onErrorCode={setTurnstileError} resetSignal={turnstileReset} />}
            {turnstileError && (
              <div className="muted" style={{ fontSize: 11.5 }}>
                Turnstile error code: <code>{turnstileError}</code>
                {turnstileError === "110200" ? ` — ${window.location.hostname} is not authorized on this Turnstile widget.` : ""}
              </div>
            )}
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Sending…" : "Send confirmation email again"}
            </Button>
            <button type="button" className="btn" onClick={() => switchView("login")}>
              Back to sign in
            </button>
          </form>
        ) : view === "forgot" ? (
          <form onSubmit={handleForgot} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>
              Enter your email and we’ll send a password reset link.
            </p>
            <input className="input" type="email" autoComplete="username" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
            {turnstileSiteKey && <TurnstileWidget siteKey={turnstileSiteKey} onToken={setTurnstileToken} onErrorCode={setTurnstileError} resetSignal={turnstileReset} />}
            {turnstileError && (
              <div className="muted" style={{ fontSize: 11.5 }}>
                Turnstile error code: <code>{turnstileError}</code>
                {turnstileError === "110200" ? ` — ${window.location.hostname} is not authorized on this Turnstile widget.` : ""}
              </div>
            )}
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Sending…" : "Send reset link"}
            </Button>
            <button type="button" className="btn" onClick={() => switchView("login")}>
              Back to sign in
            </button>
          </form>
        ) : view === "reset" ? (
          <form onSubmit={handleReset} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>Choose a new password for your Visi Office account.</p>
            {!initialToken && (
              <input className="input" placeholder="Reset token" required value={resetToken} onChange={(e) => setResetToken(e.target.value)} />
            )}
            <input className="input" type="password" autoComplete="new-password" placeholder="New password (8+ characters)" minLength={8} required value={password} onChange={(e) => setPassword(e.target.value)} />
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Saving…" : "Set new password"}
            </Button>
          </form>
        ) : (
          <form onSubmit={handleLogin} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
            <p className="muted" style={{ margin: 0 }}>Sign in with your Visi Office account.</p>
            <input className="input" type="email" autoComplete="username" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
            <input className="input" type="password" autoComplete="current-password" placeholder="Password" required value={password} onChange={(e) => setPassword(e.target.value)} />
            {turnstileSiteKey && <TurnstileWidget siteKey={turnstileSiteKey} onToken={setTurnstileToken} onErrorCode={setTurnstileError} resetSignal={turnstileReset} />}
            {turnstileError && (
              <div className="muted" style={{ fontSize: 11.5 }}>
                Turnstile error code: <code>{turnstileError}</code>
                {turnstileError === "110200" ? ` — ${window.location.hostname} is not authorized on this Turnstile widget.` : ""}
              </div>
            )}
            <Button className="btn btn-primary" type="submit" disabled={busy}>
              {busy ? "Signing in…" : "Sign in"}
            </Button>
            <div style={{ display: "flex", justifyContent: "space-between", gap: 8, fontSize: "0.85rem", marginTop: 4 }}>
              <button
                type="button"
                style={{ background: "none", border: "none", padding: 0, cursor: "pointer", color: "inherit", textDecoration: "underline" }}
                onClick={() => switchView("forgot")}
              >
                Forgot password?
              </button>
              <button
                type="button"
                style={{ background: "none", border: "none", padding: 0, cursor: "pointer", color: "inherit", textDecoration: "underline" }}
                onClick={() => switchView("register")}
              >
                Create account
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
}
