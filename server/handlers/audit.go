package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"slides/db"
)

func serviceErrStatus(err error) int {
	var he *httpErr
	if errors.As(err, &he) && he.status != 0 {
		return he.status
	}
	var se *slowModeError
	if errors.As(err, &se) {
		return http.StatusTooManyRequests
	}
	return http.StatusInternalServerError
}

const auditStateKey ctxKey = "audit_state"

type auditState struct {
	mu      sync.Mutex
	audited bool
}

func (s *auditState) mark() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.audited = true
	s.mu.Unlock()
}

func (s *auditState) done() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.audited
}

type auditActor struct {
	Type       string
	ID         int64
	Username   string
	Role       string
	AuthMethod string
}

func participantAuditActor(pid int64) auditActor {
	if pid == 0 {
		return auditActor{Type: "anonymous", AuthMethod: "guest"}
	}
	return auditActor{Type: "participant", ID: pid, AuthMethod: "guest"}
}

func actorFromUser(u *db.User, method string) auditActor {
	if u == nil {
		return auditActor{Type: "anonymous", AuthMethod: method}
	}
	typ := "user"
	if u.Role == "admin" || u.Role == "" {
		typ = "admin"
	}
	if method == "" {
		method = "session"
	}
	return auditActor{Type: typ, ID: u.ID, Username: u.Username, Role: u.Role, AuthMethod: method}
}

func auditActorFromRequest(r *http.Request) auditActor {
	if u := currentUser(r); u != nil {
		return actorFromUser(u, "session")
	}
	if u := sessionUser(r); u != nil {
		return actorFromUser(u, "session")
	}
	return auditActor{Type: "anonymous", AuthMethod: "none"}
}

func (a auditActor) displayName() string {
	if a.Username != "" {
		return a.Username
	}
	if a.ID != 0 {
		return fmt.Sprintf("%s #%d", a.Type, a.ID)
	}
	return "anonymous"
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusResponseWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

var numericPathSegment = regexp.MustCompile(`^\d+$`)

func auditRouteTemplate(r *http.Request) string {
	path := r.URL.Path
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p != "" && numericPathSegment.MatchString(p) {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

func outcomeForStatus(code int) string {
	switch {
	case code >= 200 && code < 400:
		return "success"
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return "denied"
	default:
		return "failure"
	}
}

func statusForOutcome(outcome string) int {
	switch outcome {
	case "success":
		return http.StatusOK
	case "denied":
		return http.StatusForbidden
	default:
		return http.StatusBadRequest
	}
}

// AuditMiddleware records a safe fallback entry for any mutating request that
// did not write an explicit rich audit row through recordAudit. Successful
// explicit calls mark the request so no duplicate is written.
func AuditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := &auditState{}
		ctx := context.WithValue(r.Context(), auditStateKey, st)
		rw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r.WithContext(ctx))
		if !isMutatingMethod(r.Method) {
			return
		}
		if st.done() {
			return
		}
		action := "http." + strings.ToLower(r.Method) + "." + auditRouteTemplate(r)
		outcome := outcomeForStatus(rw.status)
		actor := auditActorFromRequest(r)
		summary := fmt.Sprintf("%s attempted %s %s (HTTP %d)", actor.displayName(), r.Method, auditRouteTemplate(r), rw.status)
		recordAuditActorStatus(r, actor, action, "", "", summary,
			map[string]any{"method": r.Method, "path": auditRouteTemplate(r), "http_status": rw.status},
			outcome, rw.status, false)
	})
}

func markAuditWritten(r *http.Request) {
	if st, ok := r.Context().Value(auditStateKey).(*auditState); ok && st != nil {
		st.mark()
	}
}

// recordAudit writes an explicit rich audit entry for the current request and
// marks the request as audited so the fallback middleware does not duplicate it.
func recordAudit(r *http.Request, action, targetType string, targetID any, summary string, metadata map[string]any, outcome string) {
	if outcome == "" {
		outcome = "success"
	}
	recordAuditActorStatus(r, auditActorFromRequest(r), action, targetType, targetID, summary, metadata, outcome, statusForOutcome(outcome), true)
}

func recordAuditStatus(r *http.Request, action, targetType string, targetID any, summary string, metadata map[string]any, outcome string, status int) {
	if outcome == "" {
		outcome = outcomeForStatus(status)
	}
	recordAuditActorStatus(r, auditActorFromRequest(r), action, targetType, targetID, summary, metadata, outcome, status, true)
}

func recordAuditActorStatus(r *http.Request, actor auditActor, action, targetType string, targetID any, summary string, metadata map[string]any, outcome string, status int, explicit bool) {
	if explicit {
		markAuditWritten(r)
	}
	metaJSON := encodeAuditMetadata(metadata)
	targetStr := ""
	var entityID int64
	switch v := targetID.(type) {
	case nil:
	case string:
		targetStr = strings.TrimSpace(v)
		if n, err := strconv.ParseInt(targetStr, 10, 64); err == nil && n >= 0 {
			entityID = n
		}
	case int:
		entityID = int64(v)
		if v > 0 {
			targetStr = strconv.Itoa(v)
		}
	case int64:
		entityID = v
		if v > 0 {
			targetStr = strconv.FormatInt(v, 10)
		}
	case int32:
		entityID = int64(v)
		if v > 0 {
			targetStr = strconv.FormatInt(int64(v), 10)
		}
	default:
		targetStr = fmt.Sprintf("%v", v)
	}
	if _, err := db.RecordAudit(db.AuditInput{
		ActorType:     actor.Type,
		ActorID:       actor.ID,
		ActorUsername: actor.Username,
		ActorRole:     actor.Role,
		AuthMethod:    actor.AuthMethod,
		IP:            clientIP(r),
		UserAgent:     truncateAudit(r.UserAgent(), 512),
		Action:        action,
		EntityType:    targetType,
		EntityID:      entityID,
		TargetType:    targetType,
		TargetID:      targetStr,
		Summary:       truncateAudit(summary, 1000),
		Metadata:      metaJSON,
		Outcome:       outcome,
		HTTPStatus:    status,
	}); err != nil {
		log.Printf("audit: record %s failed: %v", action, err)
	}
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func auditPreview(s string, max int) string {
	s = strings.TrimSpace(s)
	if max > 0 && len([]rune(s)) > max {
		return string([]rune(s)[:max]) + "…"
	}
	return s
}

func truncateAudit(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max]
}

// ── IP resolution ──

// clientIP returns the peer address, honouring X-Forwarded-For/X-Real-IP only
// when the direct peer is listed in TRUSTED_PROXIES (comma-separated IPs or
// CIDRs). Without that configuration forwarded headers are ignored.
func clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	peer = strings.Trim(peer, "[]")
	if !isTrustedProxy(peer) {
		return peer
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if cand == "" {
				continue
			}
			if host, _, err := net.SplitHostPort(cand); err == nil {
				cand = host
			}
			cand = strings.Trim(cand, "[]")
			if !isTrustedProxy(cand) {
				return cand
			}
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	return peer
}

func isTrustedProxy(ip string) bool {
	raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
	if raw == "" || ip == "" {
		return false
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(parsed) {
				return true
			}
			continue
		}
		if p := net.ParseIP(entry); p != nil && p.Equal(parsed) {
			return true
		}
	}
	return false
}

// ── Metadata redaction ──

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|cookie|authorization|api[_-]?key|apikey|private[_-]?key|credential|session|headers?|oauth|refresh)`)

func isSensitiveAuditKey(k string) bool {
	lower := strings.ToLower(strings.TrimSpace(k))
	// Safe boolean/count companions such as secret_changed, headers_set and
	// token_count never carry the secret itself.
	if strings.HasSuffix(lower, "_set") || strings.HasSuffix(lower, "_changed") || strings.HasSuffix(lower, "_count") {
		return false
	}
	return sensitiveKeyPattern.MatchString(k)
}

func encodeAuditMetadata(metadata map[string]any) string {
	if len(metadata) == 0 {
		return "{}"
	}
	clean := sanitizeAuditValue(metadata)
	b, err := json.Marshal(clean)
	if err != nil {
		return "{}"
	}
	if len(b) > 16384 {
		// Extremely large metadata is not useful in an audit row.
		return `{"truncated":true}`
	}
	return string(b)
}

func sanitizeAuditValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if isSensitiveAuditKey(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = sanitizeAuditValue(val)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if isSensitiveAuditKey(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = truncateAudit(val, 1000)
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, item := range t {
			out = append(out, sanitizeAuditValue(item))
		}
		return out
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			out = append(out, truncateAudit(s, 1000))
		}
		return out
	case string:
		return truncateAudit(t, 1000)
	default:
		return v
	}
}

// ── Admin query API ──

// AdminListAudit returns audit entries newest-first with filters.
// @Summary  List audit log
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    actor query string false "Actor username or id"
// @Param    action query string false "Action"
// @Param    target_type query string false "Target/entity type"
// @Param    target_id query string false "Target/entity id"
// @Param    ip query string false "Client IP"
// @Param    from query string false "Inclusive start date/datetime"
// @Param    to query string false "Inclusive end date/datetime"
// @Param    limit query int false "Page size (default 100, max 500)"
// @Param    offset query int false "Offset"
// @Success  200 {object} map[string]any
// @Router   /api/admin/audit [get]
func AdminListAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			jsonError(w, "invalid limit", http.StatusBadRequest)
			return
		}
		if n > 500 {
			n = 500
		}
		limit = n
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			jsonError(w, "invalid offset", http.StatusBadRequest)
			return
		}
		offset = n
	}
	entityType := strings.TrimSpace(q.Get("target_type"))
	if entityType == "" {
		entityType = strings.TrimSpace(q.Get("entity_type"))
	}
	entityID := strings.TrimSpace(q.Get("target_id"))
	if entityID == "" {
		entityID = strings.TrimSpace(q.Get("entity_id"))
	}
	outcome := strings.TrimSpace(q.Get("outcome"))
	if outcome == "" {
		outcome = strings.TrimSpace(q.Get("status"))
	}
	filter := db.AuditFilter{
		Actor:      q.Get("actor"),
		Action:     q.Get("action"),
		EntityType: entityType,
		EntityID:   entityID,
		TargetType: entityType,
		TargetID:   entityID,
		IP:         q.Get("ip"),
		Outcome:    outcome,
		From:       q.Get("from"),
		To:         q.Get("to"),
		Limit:      limit,
		Offset:     offset,
	}
	entries, err := db.ListAudit(filter)
	if err != nil {
		jsonError(w, "failed to list audit log", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"count":   len(entries),
		"limit":   limit,
		"offset":  offset,
	})
}

// auditTimeStamp is used by tests and convenience callers.
func auditTimeStamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
