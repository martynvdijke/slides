// Package main is the meetup server: audience interaction (live polls, Q&A,
// word clouds), end-of-event feedback, presentation uploads and an admin
// console, all in a single binary with an embedded vanilla-JS frontend.
package main

// @title Meetup API
// @version 1.0
// @description Audience interaction API for meetups: live questions, Q&A board, word clouds, feedback, presentations, QR codes and admin console. Audience requests get an anonymous participant cookie automatically.
// @BasePath /
// @securityDefinitions.apikey CookieAuth
// @in header
// @name Cookie
// @description Admin session cookie (meetup_session) issued by POST /api/auth/login or the OIDC flow.

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	httpSwagger "github.com/swaggo/http-swagger/v2"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"slides/db"
	_ "slides/docs"
	"slides/handlers"
)

//go:embed static/*
var staticFiles embed.FS

// Version is bumped by semantic-release.
var Version = "1.1.0"

func main() {
	port := getEnv("PORT", "6270")
	dbPath := getEnv("DB_PATH", "./slides.db")
	handlers.MediaDir = getEnv("MEDIA_DIR", "./media")
	decksDir := getEnv("DECKS_DIR", "./dist")
	initCORS()

	if err := os.MkdirAll(handlers.MediaDir, 0o755); err != nil {
		log.Fatalf("create media dir: %v", err)
	}
	if err := db.Init(dbPath); err != nil {
		log.Fatalf("init database: %v", err)
	}
	defer db.Close()
	if err := db.DeleteExpiredSessions(); err != nil {
		log.Printf("cleanup sessions: %v", err)
	}
	if _, err := db.DeleteExpiredJoinSessions(); err != nil {
		log.Printf("cleanup join sessions: %v", err)
	}
	if envTruthy("SEED_FEATURE_TEST") {
		ev, created, err := db.EnsureEvent("feature-test", "Feature test", "Deterministic event for the feature-test deck")
		switch {
		case err != nil:
			log.Printf("seed feature-test event: %v", err)
		case created:
			log.Printf("seeded feature-test event code=%s room=%s", ev.Code, ev.RoomCode)
		default:
			log.Printf("feature-test event present code=%s room=%s", ev.Code, ev.RoomCode)
		}
	}
	if envTruthy("SEED_DECK_QUESTIONS") {
		if err := db.SeedDeckQuestionsFromDir(decksDir); err != nil {
			log.Printf("seed deck questions: %v", err)
		}
	}

	mux := http.NewServeMux()

	// ── Setup + auth (no session required) ──
	mux.HandleFunc("GET /api/setup/status", handlers.SetupStatus)
	mux.HandleFunc("POST /api/setup", handlers.Setup)
	mux.HandleFunc("POST /api/auth/login", handlers.Login)
	mux.HandleFunc("POST /api/auth/logout", handlers.Logout)
	mux.HandleFunc("POST /api/auth/forgot-password", handlers.ForgotPassword)
	mux.HandleFunc("POST /api/auth/reset-password", handlers.ResetPassword)
	mux.Handle("GET /api/auth/me", handlers.AuthMiddleware(http.HandlerFunc(handlers.Me)))
	mux.HandleFunc("GET /api/auth/oidc/status", handlers.OIDCStatus)
	mux.HandleFunc("GET /api/auth/oidc/login", handlers.OIDCLogin)
	mux.HandleFunc("GET /api/auth/oidc/callback", handlers.OIDCCallback)
	mux.HandleFunc("GET /api/auth/oidc/logout", handlers.OIDCLogout)

	// ── Health probe (used by the container healthcheck) ──
	mux.HandleFunc("GET /healthz", handlers.Health)

	// ── Public audience API (anonymous participant cookie) ──
	mux.HandleFunc("GET /api/events/{code}", handlers.GetEvent)
	mux.HandleFunc("GET /api/events/{code}/state", handlers.GetEventState)
	mux.HandleFunc("GET /ws/events/{code}", handlers.EventWS)
	mux.HandleFunc("POST /api/events/{code}/answers", handlers.SubmitAnswer)
	mux.HandleFunc("GET /api/events/{code}/qa", handlers.ListPublicQA)
	mux.HandleFunc("POST /api/events/{code}/qa", handlers.CreateQA)
	mux.HandleFunc("POST /api/events/{code}/qa/{id}/vote", handlers.VoteQA)
	mux.HandleFunc("GET /api/events/{code}/presentations", handlers.ListPublicPresentations)
	mux.HandleFunc("GET /api/events/{code}/presentations/{id}/download", handlers.DownloadPresentation)
	mux.HandleFunc("GET /api/events/{code}/qr.png", handlers.EventQR)
	mux.HandleFunc("GET /api/events/{code}/leaderboard", handlers.PublicGetLeaderboard)
	mux.HandleFunc("GET /api/events/{code}/participants", handlers.PublicListParticipants)
	mux.HandleFunc("GET /api/events/{code}/results", handlers.GetEventResults)
	mux.HandleFunc("POST /api/events/{code}/recap/subscribe", handlers.RecapSubscribe)
	mux.HandleFunc("POST /api/events/{code}/recap/unsubscribe", handlers.RecapUnsubscribe)
	mux.HandleFunc("POST /api/events/{code}/join", handlers.JoinEvent)
	mux.HandleFunc("GET /api/join/{room}", handlers.ResolveRoom)
	mux.HandleFunc("GET /api/settings/analytics", handlers.PublicGetAnalyticsSettings)

	// ── Uploaded question media (public inline, UUID file names) ──
	mux.HandleFunc("GET /media/{name}", handlers.ServeMedia)

	// ── Read-only MCP server (Streamable HTTP, JSON-RPC 2.0) ──
	// Bearer-token only (SLIDES_MCP_TOKEN); deliberately outside the admin
	// cookie/CSRF auth so machine clients can reach it. Non-POST methods are
	// routed to the same handler so they get a JSON 405 + Allow: POST instead
	// of falling through to the SPA. A methodless "/api/mcp" pattern would
	// conflict with the "GET /" fallback, hence one pattern per method.
	mcpHandler := handlers.MCPAuth(http.HandlerFunc(handlers.HandleMCP))
	mux.Handle("POST /api/mcp", mcpHandler)
	for _, method := range []string{"GET", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"} {
		mux.Handle(method+" /api/mcp", mcpHandler)
	}

	// ── Admin API (session required) ──
	adminMux := http.NewServeMux()
	adminMux.HandleFunc("GET /api/admin/events", handlers.AdminListEvents)
	adminMux.HandleFunc("POST /api/admin/events", handlers.AdminCreateEvent)
	adminMux.HandleFunc("PATCH /api/admin/events/{id}", handlers.AdminUpdateEvent)
	adminMux.HandleFunc("DELETE /api/admin/events/{id}", handlers.AdminDeleteEvent)
	adminMux.HandleFunc("GET /api/admin/events/{id}/questions", handlers.AdminListQuestions)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions", handlers.AdminCreateQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/media", handlers.AdminUploadQuestionMedia)
	adminMux.HandleFunc("PATCH /api/admin/events/{id}/questions/{qid}", handlers.AdminUpdateQuestion)
	adminMux.HandleFunc("DELETE /api/admin/events/{id}/questions/{qid}", handlers.AdminDeleteQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/{qid}/activate", handlers.AdminActivateQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/{qid}/close", handlers.AdminCloseQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/reorder", handlers.AdminReorderQuestions)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/next", handlers.AdminNextQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions/{qid}/reveal", handlers.AdminRevealQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/podium", handlers.AdminSetPodium)
	adminMux.HandleFunc("GET /api/admin/events/{id}/qa", handlers.AdminListQA)
	adminMux.HandleFunc("PATCH /api/admin/events/{id}/qa/{qid}", handlers.AdminUpdateQA)
	adminMux.HandleFunc("DELETE /api/admin/events/{id}/qa/{qid}", handlers.AdminDeleteQA)
	adminMux.HandleFunc("GET /api/admin/events/{id}/answers", handlers.AdminListAnswers)
	adminMux.HandleFunc("PATCH /api/admin/events/{id}/answers/{aid}", handlers.AdminUpdateAnswer)
	adminMux.HandleFunc("GET /api/admin/events/{id}/presentations", handlers.AdminListPresentations)
	adminMux.HandleFunc("POST /api/admin/events/{id}/presentations", handlers.AdminUploadPresentation)
	adminMux.HandleFunc("DELETE /api/admin/events/{id}/presentations/{pid}", handlers.AdminDeletePresentation)
	adminMux.HandleFunc("GET /api/admin/events/{id}/export.csv", handlers.AdminExportCSV)
	adminMux.HandleFunc("GET /api/admin/events/{id}/leaderboard", handlers.AdminGetLeaderboard)
	adminMux.HandleFunc("GET /api/admin/events/{id}/participants", handlers.AdminListParticipants)
	adminMux.HandleFunc("POST /api/admin/events/{id}/slide", handlers.AdminSlideControl)
	adminMux.HandleFunc("GET /api/admin/events/{id}/recap", handlers.AdminListRecapSubscriptions)
	adminMux.HandleFunc("DELETE /api/admin/events/{id}/recap/{sid}", handlers.AdminDeleteRecapSubscription)
	adminMux.HandleFunc("GET /api/admin/events/{id}/recap/preview", handlers.AdminGetRecapPreview)
	adminMux.HandleFunc("POST /api/admin/events/{id}/recap/send", handlers.AdminSendRecap)
	adminMux.HandleFunc("GET /api/admin/stats", handlers.AdminGetStats)
	adminMux.HandleFunc("GET /api/admin/events/{id}/stats", handlers.AdminGetEventStats)
	adminMux.HandleFunc("GET /api/admin/push/status", handlers.AdminGetPushStatus)
	adminMux.HandleFunc("POST /api/admin/push/register", handlers.AdminRegisterPushToken)
	adminMux.HandleFunc("POST /api/admin/push/unregister", handlers.AdminUnregisterPushToken)
	adminMux.HandleFunc("POST /api/admin/push/test", handlers.AdminTestPush)
	adminMux.HandleFunc("GET /api/admin/settings/analytics", handlers.AdminGetAnalyticsSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/analytics", handlers.AdminUpdateAnalyticsSettings)
	adminMux.HandleFunc("GET /api/admin/settings/branding", handlers.AdminGetBranding)
	adminMux.HandleFunc("PUT /api/admin/settings/branding", handlers.AdminUpdateBranding)
	adminMux.HandleFunc("GET /api/admin/otel/status", handlers.AdminOTelStatus)
	adminMux.HandleFunc("GET /api/admin/settings/otel", handlers.AdminGetOTelSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/otel", handlers.AdminUpdateOTelSettings)
	adminMux.HandleFunc("GET /api/admin/settings/email", handlers.AdminGetEmailSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/email", handlers.AdminUpdateEmailSettings)
	adminMux.HandleFunc("POST /api/admin/settings/email/test", handlers.AdminTestEmail)
	adminMux.HandleFunc("POST /api/admin/events/{id}/clone", handlers.AdminCloneEvent)
	adminMux.HandleFunc("GET /api/admin/events/{id}/report", handlers.AdminEventReport)
	adminMux.HandleFunc("GET /api/admin/settings/webhooks", handlers.AdminGetWebhookSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/webhooks", handlers.AdminUpdateWebhookSettings)
	adminMux.HandleFunc("POST /api/admin/settings/webhooks/test", handlers.AdminTestWebhook)
	adminMux.HandleFunc("GET /api/admin/settings/filter", handlers.AdminGetFilterSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/filter", handlers.AdminUpdateFilterSettings)
	adminMux.HandleFunc("GET /api/admin/settings/recap", handlers.AdminGetRecapSettings)
	adminMux.HandleFunc("PUT /api/admin/settings/recap", handlers.AdminUpdateRecapSettings)
	adminMux.HandleFunc("POST /api/admin/events/{id}/deck/sync", handlers.AdminDeckSync)
	adminMux.HandleFunc("GET /api/admin/audit", handlers.AdminListAudit)
	adminChain := handlers.AuditMiddleware(handlers.AdminAuth(adminMux))
	for _, method := range []string{"GET", "POST", "PATCH", "DELETE", "PUT"} {
		mux.Handle(method+" /api/admin/", adminChain)
	}
	// Admin live statistics WebSocket (session-protected).
	mux.Handle("GET /ws/admin/events/{id}/stats", handlers.AdminAuth(http.HandlerFunc(handlers.AdminEventStatsWS)))

	// ── Swagger UI (offline, assets embedded in the binary) ──
	mux.Handle("GET /swagger/", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))

	// ── Embedded SPA (admin console, audience page, projector view) ──
	staticSub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatalf("static files: %v", err)
	}
	staticHandler := http.FileServer(http.FS(staticSub))
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path = "/" + name
			staticHandler.ServeHTTP(w, r)
		}
	}
	mux.HandleFunc("GET /e/{code}", page("audience.html"))
	mux.HandleFunc("GET /live/{code}", page("live.html"))
	mux.HandleFunc("GET /admin", page("admin.html"))
	mux.HandleFunc("GET /join", page("join.html"))
	// Exact root landing: Host/Audience split entry. The pattern /{$} matches
	// only "/", so deck subpaths (e.g. /meetup/) and assets still fall through
	// to the catch-all file server below.
	mux.HandleFunc("GET /{$}", page("entry.html"))
	// Serve the built deck overview directly. http.FileServer (the catch-all
	// below) redirects /index.html to /, which now serves the host/join entry
	// page, so "Browse decks" would bounce straight back to the entry. Serving
	// the file content keeps the relative deck links (./meetup/) working.
	mux.HandleFunc("GET /index.html", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(filepath.Join(decksDir, "index.html"))
		if err != nil {
			http.Error(w, "No built deck index found — run npm run build.", http.StatusNotFound)
			return
		}
		defer f.Close()
		mod := time.Now()
		if fi, statErr := f.Stat(); statErr == nil {
			mod = fi.ModTime()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", mod, f)
	})
	mux.HandleFunc("GET /reset", page("reset.html"))
	// FCM requires the service worker at the origin root. It is generated from
	// the embedded template so the public web config comes from the runtime env.
	mux.HandleFunc("GET /firebase-messaging-sw.js", handlers.PushServiceWorker(staticFiles))
	// Public results page: served noindex, code is read client-side.
	mux.HandleFunc("GET /results/{code}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex")
		r.URL.Path = "/results.html"
		staticHandler.ServeHTTP(w, r)
	})
	// SPA assets live at the site root, next to the built decks.
	for _, asset := range []string{"app.js", "admin.js", "live.js", "join.js", "reset.js", "results.js", "push.js", "tailwind.css", "tokens.css", "logo.svg"} {
		mux.HandleFunc("GET /"+asset, page(asset))
	}

	// ── Built Slidev decks + overview landing page ──
	// The deck build (npm run build) writes dist/<deck>/ plus dist/index.html.
	// In the container DECKS_DIR points at that output; locally it defaults to
	// ./dist. When absent we fall back to the embedded SPA so `go run` still
	// serves a usable admin/audience app.
	if info, statErr := os.Stat(decksDir); statErr == nil && info.IsDir() {
		log.Printf("serving slide decks from %s", decksDir)
		mux.Handle("GET /", http.FileServer(http.Dir(decksDir)))
	} else {
		log.Printf("decks dir %q not found; serving embedded app only", decksDir)
		mux.Handle("GET /", staticHandler)
	}

	// OpenTelemetry: opt-in via OTEL_* env vars, no-op otherwise. The handler
	// is always wrapped so spans/metrics appear as soon as an endpoint is set.
	shutdownOTel, err := setupOTel(context.Background())
	if err != nil {
		log.Printf("OpenTelemetry setup failed, continuing without it: %v", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownOTel(flushCtx); err != nil {
			log.Printf("OpenTelemetry shutdown: %v", err)
		}
	}()

	handler := otelhttp.NewHandler(withMiddleware(mux), otelServiceName(),
		otelhttp.WithServerName(otelServiceName()))

	// Drain in-flight requests and flush telemetry on SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	handlers.StartReaper(ctx, time.Second)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = db.DeleteExpiredJoinSessions()
			}
		}
	}()

	srv := &http.Server{Addr: ":" + port, Handler: handler}
	go func() {
		log.Printf("slides server starting on :%s", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("slides server shutting down")
	handlers.Broker.Close()
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Printf("http server shutdown: %v", err)
	}
}

// CORS configuration. By default any origin may read the public API without
// credentials (so GitHub Pages decks can fetch state and open the WS). Origins
// listed in CORS_ORIGINS additionally get Access-Control-Allow-Credentials so
// the in-slide presenter panel can use the admin API cross-origin. Use "*" in
// CORS_ORIGINS to allow any origin, still without credentials.
var (
	corsAllowAll bool
	corsAllowed  = map[string]bool{}
)

func initCORS() {
	for _, raw := range strings.Split(os.Getenv("CORS_ORIGINS"), ",") {
		origin := strings.TrimSpace(raw)
		if origin == "" {
			continue
		}
		if origin == "*" {
			corsAllowAll = true
			continue
		}
		corsAllowed[strings.TrimRight(origin, "/")] = true
	}
}

func withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// The embedded UI uses inline scripts/styles, and the app is loaded both
		// standalone and inside deck iframes, so framing is intentionally not
		// restricted here. Everything else is limited to same-origin resources.
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' 'unsafe-inline' https:; "+
				"style-src 'self' 'unsafe-inline' https:; "+
				"img-src 'self' data: blob: https:; "+
				"media-src 'self' blob:; "+
				"font-src 'self' data: https://fonts.gstatic.com; "+
				"connect-src 'self' ws: wss:; "+
				"object-src 'none'; base-uri 'self'; form-action 'self'")
		if origin := r.Header.Get("Origin"); origin != "" {
			normalized := strings.TrimRight(origin, "/")
			w.Header().Add("Vary", "Origin")
			switch {
			case corsAllowed[normalized]:
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			case corsAllowAll:
				w.Header().Set("Access-Control-Allow-Origin", "*")
			default:
				// Read-only reflection: any origin may read public data, but
				// cookies are never accepted without an explicit allowlist.
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

// envTruthy reports whether an env var is set to a truthy value
// (1/true/yes/on, case-insensitive).
func envTruthy(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
