package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/calendar"
	"github.com/VisiOffice/visical/internal/cli"
	"github.com/VisiOffice/visical/internal/core"
	"github.com/VisiOffice/visical/internal/crypto"
	"github.com/VisiOffice/visical/internal/mcp"
	"github.com/VisiOffice/visical/internal/notify"
	"github.com/VisiOffice/visical/internal/server"
	"github.com/VisiOffice/visical/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "serve":
		runServe(os.Args[2:])
	case "oauth-client":
		runOAuthClient(os.Args[2:])
	case "cli":
		os.Exit(cli.Run(os.Args[2:], os.Stdout, os.Stderr))
	case "mcp":
		if err := mcp.ServeStdio(os.Stdin, os.Stdout); err != nil {
			log.Fatalf("mcp: %v", err)
		}
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println("VisiCal — open-source scheduling engine")
	fmt.Println("")
	fmt.Println("Usage:")
	fmt.Println("  visical serve [flags]          Start the VisiCal HTTP server (SQLite default)")
	fmt.Println("  visical oauth-client <action>  Manage OAuth 2.0 clients (create, list, revoke)")
	fmt.Println("  visical cli <cmd>              Invoke any VisiCal API operation from the terminal")
	fmt.Println("  visical mcp                    Run the Model Context Protocol (MCP) server over stdio")
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", envOr("VISICAL_ADDR", ":8080"), "HTTP listen address")
	publicURL := fs.String("public-url", envOr("VISICAL_PUBLIC_URL", "http://localhost:8080"), "Public booking link URL (configured at runtime)")
	appURL := fs.String("app-url", envOr("VISICAL_APP_URL", ""), "Host app origin for OIDC callbacks/cookies (defaults to public-url)")
	dbPath := fs.String("db", envOr("DATABASE_URL", envOr("VISICAL_DB", "visical.db")), "Database URL (postgres://...) or SQLite file path")
	webDir := fs.String("web-dir", envOr("VISICAL_WEB_DIR", ""), "Optional built web frontend directory")
	oidcIssuer := fs.String("oidc-issuer", os.Getenv("VISICAL_OIDC_ISSUER"), "Optional OIDC issuer URL")
	oidcClientID := fs.String("oidc-client-id", os.Getenv("VISICAL_OIDC_CLIENT_ID"), "OIDC client ID")
	oidcClientSecret := fs.String("oidc-client-secret", os.Getenv("VISICAL_OIDC_CLIENT_SECRET"), "OIDC client secret")
	trustedAuth := fs.Bool("trusted-auth", os.Getenv("VISICAL_TRUSTED_AUTH") == "1", "Use headless API-only sign-in against issuer /api/apps/auth/*")
	turnstileSiteKey := fs.String("turnstile-site-key", os.Getenv("VISICAL_TURNSTILE_SITE_KEY"), "Optional Cloudflare Turnstile site key for headless auth forms")
	sessionTTLStr := fs.String("session-ttl", envOr("VISICAL_SESSION_TTL", "720h"), "Browser session lifetime (Go duration, default 720h / 30 days)")
	encryptionKey := fs.String("encryption-key", os.Getenv("VISICAL_ENCRYPTION_KEY"), "32-byte key for encrypting calendar tokens at rest")
	googleClientID := fs.String("google-client-id", os.Getenv("VISICAL_GOOGLE_CLIENT_ID"), "Google OAuth client ID")
	googleClientSecret := fs.String("google-client-secret", os.Getenv("VISICAL_GOOGLE_CLIENT_SECRET"), "Google OAuth client secret")
	msClientID := fs.String("microsoft-client-id", os.Getenv("VISICAL_MICROSOFT_CLIENT_ID"), "Microsoft OAuth client ID")
	msClientSecret := fs.String("microsoft-client-secret", os.Getenv("VISICAL_MICROSOFT_CLIENT_SECRET"), "Microsoft OAuth client secret")
	msTenant := fs.String("microsoft-tenant", envOr("VISICAL_MICROSOFT_TENANT", "common"), "Microsoft OAuth tenant")
	emailFrom := fs.String("email-from", envOr("VISICAL_EMAIL_FROM", "VisiCal <noreply@visical.app>"), "From address for booking emails")
	resendAPIKey := fs.String("resend-api-key", os.Getenv("VISICAL_RESEND_API_KEY"), "Resend API key (self-hosted email)")
	sesRegion := fs.String("ses-region", envOr("VISICAL_SES_REGION", envOr("AWS_REGION", "us-east-1")), "AWS SES region (hosted email)")
	sesAccessKey := fs.String("ses-access-key", envOr("VISICAL_SES_ACCESS_KEY_ID", os.Getenv("AWS_ACCESS_KEY_ID")), "AWS SES access key ID")
	sesSecretKey := fs.String("ses-secret-key", envOr("VISICAL_SES_SECRET_ACCESS_KEY", os.Getenv("AWS_SECRET_ACCESS_KEY")), "AWS SES secret access key")
	sesSessionToken := fs.String("ses-session-token", os.Getenv("AWS_SESSION_TOKEN"), "Optional AWS STS session token")
	production := fs.Bool("production", os.Getenv("VISICAL_PRODUCTION") == "1", "Enable production cookie/HTTPS rules")
	disableBackgroundJobs := fs.Bool("disable-background-jobs", os.Getenv("VISICAL_DISABLE_BACKGROUND_JOBS") == "1", "Disable periodic reminders, workflows, webhook retries, and calendar sync")
	mailURL := fs.String("mail-url", os.Getenv("VISICAL_MAIL_URL"), "Optional VisiMail base URL for sending iTIP invite replies")
	mailSecret := fs.String("mail-secret", os.Getenv("VISICAL_MAIL_SECRET"), "Shared secret for the VisiMail invite-reply hook (VisiMail's VMAIL_VISICAL_SECRET); the hook is off without it")
	oauthTrustedClients := fs.String("oauth-trusted-clients", os.Getenv("VISICAL_OAUTH_TRUSTED_CLIENTS"), "Comma-separated confidential OAuth client_ids trusted as first-party suite apps (skip consent for calendar scopes)")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer st.Close()

	eng, err := core.NewEngine(ctx)
	if err != nil {
		log.Fatalf("init Odin WASM core: %v", err)
	}
	defer eng.Close(ctx)

	authOrigin := *appURL
	if authOrigin == "" {
		authOrigin = *publicURL
	}

	sessionTTL, err := time.ParseDuration(*sessionTTLStr)
	if err != nil || sessionTTL <= 0 {
		log.Fatalf("invalid session-ttl %q: %v", *sessionTTLStr, err)
	}
	if sec := strings.TrimSpace(*mailSecret); sec != "" && len(sec) < 32 {
		log.Fatalf("VISICAL_MAIL_SECRET must be at least 32 characters")
	}

	authMgr, err := auth.NewManager(ctx, st, auth.Config{
		OIDCIssuer:       *oidcIssuer,
		OIDCClientID:     *oidcClientID,
		OIDCClientSecret: *oidcClientSecret,
		TrustedAuth:      *trustedAuth,
		TurnstileSiteKey: *turnstileSiteKey,
		SessionTTL:       sessionTTL,
		PublicOrigin:     authOrigin,
		Production:       *production,
	})
	if err != nil {
		log.Fatalf("init auth: %v", err)
	}
	defer authMgr.Close()

	var box *crypto.Box
	if *encryptionKey != "" {
		box, err = crypto.NewBox(*encryptionKey)
	} else if *production {
		log.Fatalf("VISICAL_ENCRYPTION_KEY is required in production")
	} else {
		box, err = crypto.NewRandomBox()
	}
	if err != nil {
		log.Fatalf("init encryption box: %v", err)
	}

	calSvc := calendar.NewService(
		st,
		box,
		calendar.ServiceConfig{
			PublicURL:        *publicURL,
			WebhookSecretKey: *encryptionKey,
		},
		calendar.NewGoogleProvider(calendar.GoogleConfig{
			ClientID:     *googleClientID,
			ClientSecret: *googleClientSecret,
		}),
		calendar.NewMicrosoftProvider(calendar.MicrosoftConfig{
			ClientID:     *msClientID,
			ClientSecret: *msClientSecret,
			Tenant:       *msTenant,
		}),
	)

	var emailSender notify.Sender = notify.LogSender{}
	switch {
	case *resendAPIKey != "":
		emailSender, err = notify.NewResendSender(notify.ResendConfig{
			APIKey: *resendAPIKey,
			From:   *emailFrom,
		})
	case *sesAccessKey != "" && *sesSecretKey != "":
		emailSender, err = notify.NewSESv2Sender(notify.SESConfig{
			Region:          *sesRegion,
			AccessKeyID:     *sesAccessKey,
			SecretAccessKey: *sesSecretKey,
			SessionToken:    *sesSessionToken,
			From:            *emailFrom,
		})
	}
	if err != nil {
		log.Fatalf("init email sender: %v", err)
	}
	notifySvc := notify.NewService(st, emailSender, notify.ServiceConfig{
		PublicURL: *publicURL,
		From:      *emailFrom,
	})

	var altAppURLs []string
	if rawAlt := strings.TrimSpace(os.Getenv("VISICAL_ALT_APP_URLS")); rawAlt != "" {
		for _, part := range strings.Split(rawAlt, ",") {
			if trimmed := strings.TrimRight(strings.TrimSpace(part), "/"); trimmed != "" {
				altAppURLs = append(altAppURLs, trimmed)
			}
		}
	}

	var trustedOAuthClientIDs []string
	if rawTrusted := strings.TrimSpace(*oauthTrustedClients); rawTrusted != "" {
		for _, part := range strings.Split(rawTrusted, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				trustedOAuthClientIDs = append(trustedOAuthClientIDs, trimmed)
			}
		}
	}

	srv := server.New(st, eng, authMgr, server.Config{
		PublicURL:             *publicURL,
		AppURL:                authOrigin,
		AltAppURLs:            altAppURLs,
		WebDir:                *webDir,
		Production:            *production,
		Calendar:              calSvc,
		Notify:                notifySvc,
		EncryptionBox:         box,
		MailURL:               *mailURL,
		MailSecret:            *mailSecret,
		TrustedOAuthClientIDs: trustedOAuthClientIDs,
		DefaultTwilio: notify.TwilioConfig{
			AccountSID: os.Getenv("VISICAL_TWILIO_ACCOUNT_SID"),
			AuthToken:  os.Getenv("VISICAL_TWILIO_AUTH_TOKEN"),
			FromNumber: os.Getenv("VISICAL_TWILIO_FROM_NUMBER"),
		},
	})

	// Background workers: pre-meeting reminders & workflow runs (1m), calendar fallback reconciliation (5m).
	jobsLabel := "enabled"
	if *disableBackgroundJobs {
		jobsLabel = "disabled"
	} else {
		go func() {
			remTick := time.NewTicker(time.Minute)
			calTick := time.NewTicker(5 * time.Minute)
			defer remTick.Stop()
			defer calTick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-remTick.C:
					_, _ = notifySvc.SendDueReminders(ctx)
					_, _ = srv.ProcessDueWorkflowRuns(ctx)
					_, _ = srv.ProcessDueWebhookDeliveries(ctx)
				case <-calTick.C:
					_, _ = calSvc.ReconcileAll(ctx)
				}
			}
		}()
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	dbLabel := "sqlite"
	if len(*dbPath) >= 8 && (*dbPath)[:8] == "postgres" {
		dbLabel = "postgres"
	}
	go func() {
		log.Printf("VisiCal listening on %s (public=%s, auth=%s, email=%s, db=%s, jobs=%s)", *addr, *publicURL, authMgr.Mode(), notifySvc.SenderName(), dbLabel, jobsLabel)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			*s = append(*s, trimmed)
		}
	}
	return nil
}

func runOAuthClient(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: visical oauth-client <create|list|revoke> [flags]")
		os.Exit(2)
	}
	ctx := context.Background()
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("oauth-client create", flag.ExitOnError)
		dbPath := fs.String("db", envOr("DATABASE_URL", envOr("VISICAL_DB", "visical.db")), "Database URL (postgres://...) or SQLite file path")
		name := fs.String("name", "", "Human-readable application name (e.g. \"Visi Mail\")")
		var redirectURIs stringSliceFlag
		fs.Var(&redirectURIs, "redirect-uri", "Exact redirect URI (repeatable or comma-separated)")
		scopes := fs.String("scopes", store.OAuthScopeCalendarRead+" "+store.OAuthScopeCalendarWrite, "Space-separated allowed scopes")
		production := fs.Bool("production", os.Getenv("VISICAL_PRODUCTION") == "1", "Enforce https-only redirect URIs")
		_ = fs.Parse(args[1:])

		if strings.TrimSpace(*name) == "" {
			log.Fatalf("--name is required")
		}
		if len(redirectURIs) == 0 {
			log.Fatalf("at least one --redirect-uri is required")
		}
		for _, uri := range redirectURIs {
			if err := server.ValidateOAuthRedirectURI(uri, *production); err != nil {
				log.Fatalf("invalid redirect URI %q: %v", uri, err)
			}
		}
		for _, sc := range strings.Fields(*scopes) {
			if !store.IsValidOAuthScope(sc) {
				log.Fatalf("unsupported scope %q (allowed: %s)", sc, strings.Join(store.AllOAuthScopes(), ", "))
			}
		}

		st, err := store.Open(ctx, *dbPath)
		if err != nil {
			log.Fatalf("open database: %v", err)
		}
		defer st.Close()

		var rawSecBytes [32]byte
		if _, err := rand.Read(rawSecBytes[:]); err != nil {
			log.Fatalf("generate secret: %v", err)
		}
		rawSecret := "vcs_" + base64.RawURLEncoding.EncodeToString(rawSecBytes[:])

		cli := &store.OAuthClient{
			Name:             strings.TrimSpace(*name),
			ClientSecretHash: auth.HashToken(rawSecret),
			RedirectURIs:     []string(redirectURIs),
			AllowedScopes:    strings.Join(strings.Fields(*scopes), " "),
		}
		if err := st.CreateOAuthClient(ctx, cli); err != nil {
			log.Fatalf("create oauth client: %v", err)
		}
		fmt.Printf("Created OAuth client %q\n", cli.Name)
		fmt.Printf("  client_id:     %s\n", cli.ClientID)
		fmt.Printf("  client_secret: %s\n", rawSecret)
		fmt.Printf("  redirect_uris: %s\n", strings.Join(cli.RedirectURIs, ", "))
		fmt.Printf("  scopes:        %s\n", cli.AllowedScopes)
		fmt.Println("")
		fmt.Println("Save client_secret now (e.g. in VisiPass). It is stored hashed and will not be shown again.")

	case "list":
		fs := flag.NewFlagSet("oauth-client list", flag.ExitOnError)
		dbPath := fs.String("db", envOr("DATABASE_URL", envOr("VISICAL_DB", "visical.db")), "Database URL (postgres://...) or SQLite file path")
		_ = fs.Parse(args[1:])

		st, err := store.Open(ctx, *dbPath)
		if err != nil {
			log.Fatalf("open database: %v", err)
		}
		defer st.Close()

		clients, err := st.ListOAuthClients(ctx)
		if err != nil {
			log.Fatalf("list oauth clients: %v", err)
		}
		if len(clients) == 0 {
			fmt.Println("No active OAuth clients.")
			return
		}
		for _, c := range clients {
			fmt.Printf("%s  %s  scopes=[%s]  redirects=[%s]\n",
				c.ClientID, c.Name, c.AllowedScopes, strings.Join(c.RedirectURIs, ", "))
		}

	case "revoke":
		fs := flag.NewFlagSet("oauth-client revoke", flag.ExitOnError)
		dbPath := fs.String("db", envOr("DATABASE_URL", envOr("VISICAL_DB", "visical.db")), "Database URL (postgres://...) or SQLite file path")
		clientID := fs.String("client-id", "", "OAuth client_id to revoke")
		_ = fs.Parse(args[1:])

		if strings.TrimSpace(*clientID) == "" {
			log.Fatalf("--client-id is required")
		}
		st, err := store.Open(ctx, *dbPath)
		if err != nil {
			log.Fatalf("open database: %v", err)
		}
		defer st.Close()

		if err := st.RevokeOAuthClient(ctx, strings.TrimSpace(*clientID), store.NowUnix()); err != nil {
			log.Fatalf("revoke oauth client: %v", err)
		}
		fmt.Printf("Revoked OAuth client %s and all its grants/tokens.\n", *clientID)

	default:
		fmt.Fprintf(os.Stderr, "unknown oauth-client action %q (expected create, list, or revoke)\n", args[0])
		os.Exit(2)
	}
}
