package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"slides/db"
	"slides/fcmpush"
)

const maxFCMTokenLength = 4096

type PushWebConfig struct {
	APIKey            string `json:"apiKey"`
	AppID             string `json:"appId"`
	ProjectID         string `json:"projectId"`
	StorageBucket     string `json:"storageBucket"`
	AuthDomain        string `json:"authDomain"`
	MessagingSenderID string `json:"messagingSenderId"`
	MeasurementID     string `json:"measurementId"`
}

type PushStatusDTO struct {
	Enabled        bool          `json:"enabled"`
	Configured     bool          `json:"configured"`
	Ready          bool          `json:"ready"`
	ProjectID      string        `json:"project_id"`
	VAPIDPublicKey string        `json:"vapid_public_key"`
	WebConfig      PushWebConfig `json:"web_config"`
	TokenCount     int           `json:"token_count"`
	UserTokenCount int           `json:"user_token_count"`
	Error          string        `json:"error,omitempty"`
}

func pushStatusDTO(r *http.Request) PushStatusDTO {
	cfg := fcmpush.LoadConfig()
	status := PushStatusDTO{
		Enabled:        cfg.Enabled,
		Configured:     cfg.Configured(),
		Ready:          cfg.Ready(),
		ProjectID:      cfg.ProjectID,
		VAPIDPublicKey: cfg.VAPIDPublicKey,
		WebConfig: PushWebConfig{
			APIKey:            cfg.WebAPIKey,
			AppID:             cfg.WebAppID,
			ProjectID:         cfg.ProjectID,
			StorageBucket:     cfg.WebStorageBucket,
			AuthDomain:        cfg.WebAuthDomain,
			MessagingSenderID: cfg.WebMessagingSender,
			MeasurementID:     cfg.WebMeasurementID,
		},
	}
	status.TokenCount, _ = db.CountFCMTokens(0)
	if u := currentUser(r); u != nil {
		status.UserTokenCount, _ = db.CountFCMTokens(u.ID)
	}
	if !cfg.Enabled {
		status.Error = "Push notifications are disabled (set FCM_ENABLED=true)."
	} else if !cfg.Configured() {
		status.Error = "The Firebase service-account file is missing or unreadable."
	} else if !cfg.Ready() {
		status.Error = "The Firebase web config or VAPID public key is incomplete."
	}
	return status
}

// AdminGetPushStatus returns the web-push configuration and registration counts.
// @Summary  Get browser push status
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} PushStatusDTO
// @Router   /api/admin/push/status [get]
func AdminGetPushStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, pushStatusDTO(r))
}

// AdminRegisterPushToken stores this browser's FCM registration token.
// @Summary  Register browser push token
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body map[string]string true "token"
// @Success  200 {object} map[string]any
// @Failure  400 {object} map[string]string
// @Router   /api/admin/push/register [post]
func AdminRegisterPushToken(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Token     string `json:"token"`
		UserAgent string `json:"user_agent"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		jsonError(w, "a push registration token is required", http.StatusBadRequest)
		return
	}
	if len(req.Token) > maxFCMTokenLength {
		jsonError(w, "push registration token is too long", http.StatusBadRequest)
		return
	}
	agent := strings.TrimSpace(req.UserAgent)
	if agent == "" {
		agent = strings.TrimSpace(r.UserAgent())
	}
	if err := db.SaveFCMToken(u.ID, req.Token, agent); err != nil {
		log.Printf("save fcm token for user %d: %v", u.ID, err)
		jsonError(w, "could not store the push registration", http.StatusInternalServerError)
		return
	}
	count, _ := db.CountFCMTokens(u.ID)
	recordAuditStatus(r, "push.device.register", "push_device", u.ID,
		fmt.Sprintf("%s registered a push notification device", auditActorFromRequest(r).displayName()),
		map[string]any{"user_id": u.ID, "token_count": count}, "success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "token_count": count})
}

// AdminUnregisterPushToken removes this browser's registration.
// @Summary  Unregister browser push token
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body map[string]string true "token"
// @Success  200 {object} map[string]any
// @Failure  400 {object} map[string]string
// @Router   /api/admin/push/unregister [post]
func AdminUnregisterPushToken(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		jsonError(w, "a push registration token is required", http.StatusBadRequest)
		return
	}
	removed, err := db.DeleteFCMToken(u.ID, req.Token)
	if err != nil {
		jsonError(w, "could not remove the push registration", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "push.device.unregister", "push_device", u.ID,
		fmt.Sprintf("%s unregistered a push notification device", auditActorFromRequest(r).displayName()),
		map[string]any{"user_id": u.ID, "removed": removed}, "success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

// AdminTestPush sends a test notification to the signed-in user's devices.
// @Summary  Send a test push notification
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} map[string]any
// @Failure  400 {object} map[string]string
// @Failure  502 {object} map[string]string
// @Router   /api/admin/push/test [post]
func AdminTestPush(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		jsonError(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	cfg := fcmpush.LoadConfig()
	if !cfg.Configured() {
		jsonError(w, "push notifications are not configured", http.StatusBadRequest)
		return
	}
	tokens, err := db.ListFCMTokens(u.ID)
	if err != nil {
		jsonError(w, "could not load push registrations", http.StatusInternalServerError)
		return
	}
	if len(tokens) == 0 {
		jsonError(w, "no browser is registered for push notifications yet", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := fcmpush.Send(ctx, tokenStrings(tokens), "🧪 Slides push test", "If you can see this, browser push notifications are working.", "/admin")
	if err != nil {
		log.Printf("send test push: %v", err)
		jsonError(w, "Firebase rejected the test notification", http.StatusBadGateway)
		return
	}
	pruneFCMTokens(result.Invalid)
	recordAuditStatus(r, "push.test", "push_device", u.ID,
		fmt.Sprintf("%s sent a test push notification (%d sent, %d failed)", auditActorFromRequest(r).displayName(), result.Sent, result.Failed),
		map[string]any{"user_id": u.ID, "sent": result.Sent, "failed": result.Failed}, "success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": result.Sent, "failed": result.Failed})
}

// NotifyAdminsPush sends a best-effort notification to every registered admin
// browser. It is safe to call from a request path: failures are only logged.
func NotifyAdminsPush(title, body, link string) {
	cfg := fcmpush.LoadConfig()
	if !cfg.Configured() {
		return
	}
	tokens, err := db.ListFCMTokens(0)
	if err != nil || len(tokens) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := fcmpush.Send(ctx, tokenStrings(tokens), title, body, link)
		if err != nil {
			log.Printf("send admin push %q: %v", title, err)
			return
		}
		pruneFCMTokens(result.Invalid)
	}()
}

func tokenStrings(tokens []db.FCMToken) []string {
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, t.Token)
	}
	return out
}

func pruneFCMTokens(tokens []string) {
	if len(tokens) == 0 {
		return
	}
	if n, err := db.DeleteFCMTokens(tokens); err == nil {
		log.Printf("removed %d stale FCM token(s)", n)
	}
}

// PushServiceWorker serves the FCM service worker from the site root with the
// deployment's public web config substituted into the embedded template.
func PushServiceWorker(staticFS fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := fs.ReadFile(staticFS, "static/firebase-messaging-sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		cfg := fcmpush.LoadConfig()
		payload, _ := json.Marshal(map[string]string{
			"apiKey":            cfg.WebAPIKey,
			"authDomain":        cfg.WebAuthDomain,
			"projectId":         cfg.ProjectID,
			"storageBucket":     cfg.WebStorageBucket,
			"messagingSenderId": cfg.WebMessagingSender,
			"appId":             cfg.WebAppID,
			"measurementId":     cfg.WebMeasurementID,
		})
		body := strings.ReplaceAll(string(raw), "__FIREBASE_CONFIG__", string(payload))
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		_, _ = w.Write([]byte(body))
	}
}
