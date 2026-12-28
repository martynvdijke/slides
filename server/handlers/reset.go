package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"slides/db"
)

var (
	forgotIPMu    sync.Mutex
	forgotIP      = map[string][]time.Time{}
	forgotEmailMu sync.Mutex
	forgotEmail   = map[string][]time.Time{}
)

func rateLimitedIP(ip string) bool {
	forgotIPMu.Lock()
	defer forgotIPMu.Unlock()
	now := time.Now()
	cut := now.Add(-time.Minute)
	ts := forgotIP[ip]
	var keep []time.Time
	for _, t := range ts {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= 5 {
		forgotIP[ip] = keep
		return true
	}
	keep = append(keep, now)
	forgotIP[ip] = keep
	return false
}

func rateLimitedEmail(email string) bool {
	forgotEmailMu.Lock()
	defer forgotEmailMu.Unlock()
	now := time.Now()
	cut := now.Add(-time.Hour)
	ts := forgotEmail[email]
	var keep []time.Time
	for _, t := range ts {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= 3 {
		forgotEmail[email] = keep
		return true
	}
	keep = append(keep, now)
	forgotEmail[email] = keep
	return false
}

func baseURL(r *http.Request) string {
	if v := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// ForgotPassword creates a reset token and emails it.
func ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Username string `json:"username"`
	}
	auditForgot := func(username string, userID int64, outcome, reason string, extra map[string]any) {
		md := map[string]any{"username": username}
		if reason != "" {
			md["reason"] = reason
		}
		for k, v := range extra {
			md[k] = v
		}
		recordAuditActorStatus(r, auditActor{Type: "anonymous", ID: userID, Username: username, AuthMethod: "password"},
			"auth.password.reset_request", "user", userID,
			fmt.Sprintf("password reset requested for %q", username), md, outcome, http.StatusOK, true)
	}
	if err := decodeJSON(r, &req); err != nil {
		auditForgot("", 0, "failure", "invalid_request", nil)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	input := strings.TrimSpace(req.Email)
	if input == "" {
		input = strings.TrimSpace(req.Username)
	}
	if input == "" {
		auditForgot("", 0, "failure", "missing_identifier", nil)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	ip := clientIP(r)
	if rateLimitedIP(ip) {
		auditForgot(input, 0, "denied", "rate_limited_ip", nil)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	if rateLimitedEmail(strings.ToLower(input)) {
		auditForgot(input, 0, "denied", "rate_limited_email", nil)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	// lookup by email then username
	var user *db.User
	var err error
	user, err = db.GetUserByEmail(input)
	if err != nil || user == nil {
		user, err = db.GetUserByUsername(input)
		if err != nil || user == nil {
			auditForgot(input, 0, "success", "unknown_account", map[string]any{"matched": false})
			writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
			return
		}
	}
	if strings.TrimSpace(user.Email) == "" {
		// no email on file — still respond 200 but log
		log.Printf("password reset: user %s has no email, skipping send", user.Username)
		auditForgot(user.Username, user.ID, "success", "no_email_on_file", map[string]any{"matched": true})
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	// generate token
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		log.Printf("reset token rand: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	token := hex.EncodeToString(raw)
	h := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(h[:])
	exp := time.Now().Add(time.Hour)
	if err := db.CreatePasswordResetToken(hash, user.ID, exp); err != nil {
		log.Printf("create reset token: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
		return
	}
	link := baseURL(r) + "/reset?token=" + token
	body := "You requested a password reset.\n\nClick the link to reset your password (expires in 1 hour):\n" + link + "\n\nIf you did not request this, ignore this email."
	m := getMailer()
	sent := true
	if err := m.Send(user.Email, "Password reset", body); err != nil {
		sent = false
		log.Printf("send reset email: %v", err)
		// do not expose error to client (enumeration-safe)
	}
	auditForgot(user.Username, user.ID, "success", "", map[string]any{"matched": true, "email_sent": sent})
	writeJSON(w, http.StatusOK, map[string]string{"message": "If that account exists, a reset link has been sent."})
}

func ResetPassword(w http.ResponseWriter, r *http.Request) {
	failReset := func(userID int64, username, reason string, status int) {
		recordAuditActorStatus(r, auditActor{Type: "anonymous", ID: userID, Username: username, AuthMethod: "password"},
			"auth.password.reset.failure", "user", userID,
			fmt.Sprintf("password reset failed for %q", username),
			map[string]any{"reason": reason}, "failure", status, true)
	}
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		failReset(0, "", "invalid_request", http.StatusBadRequest)
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(req.Token)
	pw := req.NewPassword
	if pw == "" {
		pw = req.Password
	}
	if len(pw) < 8 {
		failReset(0, "", "weak_password", http.StatusBadRequest)
		jsonError(w, "password must be at least 8 characters", http.StatusBadRequest)
		return
	}
	if token == "" {
		failReset(0, "", "missing_token", http.StatusBadRequest)
		jsonError(w, "token is required", http.StatusBadRequest)
		return
	}
	h := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(h[:])
	rec, err := db.GetPasswordResetToken(hash)
	if err != nil {
		reason := "invalid_token"
		if err == sql.ErrNoRows {
			reason = "invalid_or_expired_token"
		}
		failReset(0, "", reason, http.StatusBadRequest)
		if err == sql.ErrNoRows {
			jsonError(w, "invalid or expired token", http.StatusBadRequest)
			return
		}
		jsonError(w, "invalid token", http.StatusBadRequest)
		return
	}
	if time.Now().After(rec.ExpiresAt) {
		_ = db.DeletePasswordResetToken(hash)
		failReset(rec.UserID, "", "expired_token", http.StatusBadRequest)
		jsonError(w, "invalid or expired token", http.StatusBadRequest)
		return
	}
	phash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		failReset(rec.UserID, "", "hash_error", http.StatusInternalServerError)
		jsonError(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := db.UpdateUserPassword(rec.UserID, string(phash)); err != nil {
		failReset(rec.UserID, "", "update_failed", http.StatusInternalServerError)
		jsonError(w, "failed to update password", http.StatusInternalServerError)
		return
	}
	_ = db.DeletePasswordResetTokensByUser(rec.UserID)
	u, _ := db.GetUserByID(rec.UserID)
	username := ""
	var uid int64 = rec.UserID
	if u != nil {
		username = u.Username
	}
	recordAuditActorStatus(r, auditActor{Type: "user", ID: uid, Username: username, AuthMethod: "password"},
		"auth.password.reset.success", "user", uid,
		fmt.Sprintf("password reset completed for %s", username),
		map[string]any{"username": username}, "success", http.StatusOK, true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
