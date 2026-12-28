package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"slides/db"
)

func auditTestInit(t *testing.T) {
	t.Helper()
	if err := db.Init(filepath.Join(t.TempDir(), "audit.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
}

func auditTestAdmin(t *testing.T) (int64, string) {
	t.Helper()
	id, err := db.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	tok := "test-session-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := db.CreateSession(tok, id, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return id, tok
}

func auditRows(t *testing.T, f db.AuditFilter) []db.AuditEntry {
	t.Helper()
	rows, err := db.ListAudit(f)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	return rows
}

func TestAdminMutationAuditAndFallback(t *testing.T) {
	auditTestInit(t)
	adminID, tok := auditTestAdmin(t)

	adminMux := http.NewServeMux()
	adminMux.HandleFunc("POST /api/admin/events", AdminCreateEvent)
	adminMux.HandleFunc("POST /api/admin/events/{id}/questions", AdminCreateQuestion)
	adminMux.HandleFunc("POST /api/admin/events/{id}/noop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := AuditMiddleware(AdminAuth(adminMux))

	do := func(method, path, body, ua string, withCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.RemoteAddr = "198.51.100.7:4321"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", ua)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: "meetup_session", Value: tok})
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	rr := do("POST", "/api/admin/events", `{"name":"Audit Conf","code":"AUDIT"}`, "audit-test/1.0", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("create event = %d %s", rr.Code, rr.Body.String())
	}
	var ev EventDTO
	if err := json.Unmarshal(rr.Body.Bytes(), &ev); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	rows := auditRows(t, db.AuditFilter{Action: "event.create"})
	if len(rows) != 1 {
		t.Fatalf("event.create rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.ActorType != "admin" || row.ActorID != adminID || row.ActorUsername != "admin" || row.ActorRole != "admin" || row.AuthMethod != "session" {
		t.Fatalf("actor snapshot = %+v", row)
	}
	if row.IP != "198.51.100.7" || row.UserAgent != "audit-test/1.0" {
		t.Fatalf("ip/ua = %q %q", row.IP, row.UserAgent)
	}
	if row.TargetType != "event" || row.EntityType != "event" || row.EntityID != ev.ID || row.TargetID != strconv.FormatInt(ev.ID, 10) {
		t.Fatalf("target = %+v", row)
	}
	if row.Outcome != "success" || row.HTTPStatus != 200 {
		t.Fatalf("outcome/status = %q %d", row.Outcome, row.HTTPStatus)
	}
	if !strings.Contains(row.Metadata, `"code":"AUDIT"`) || !strings.Contains(row.Metadata, `"name":"Audit Conf"`) {
		t.Fatalf("metadata missing event details: %s", row.Metadata)
	}

	eid := strconv.FormatInt(ev.ID, 10)
	rr = do("POST", "/api/admin/events/"+eid+"/questions", `{"kind":"poll","prompt":"Pick one","options":["A","B"]}`, "audit-test/2.0", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("create question = %d %s", rr.Code, rr.Body.String())
	}
	rows = auditRows(t, db.AuditFilter{Action: "question.create"})
	if len(rows) != 1 {
		t.Fatalf("question.create rows = %d, want 1", len(rows))
	}
	qrow := rows[0]
	if qrow.ActorUsername != "admin" || qrow.TargetType != "question" || qrow.EntityID == 0 || qrow.IP != "198.51.100.7" {
		t.Fatalf("question audit = %+v", qrow)
	}
	if !strings.Contains(qrow.Metadata, `"event_id":`+eid) || !strings.Contains(qrow.Metadata, `"kind":"poll"`) {
		t.Fatalf("question metadata = %s", qrow.Metadata)
	}

	// Two explicit operations produced exactly two rows (middleware did not duplicate).
	all := auditRows(t, db.AuditFilter{})
	if len(all) != 2 {
		t.Fatalf("audit rows after explicit calls = %d, want 2", len(all))
	}

	// Fallback middleware records an unannotated mutation.
	rr = do("POST", "/api/admin/events/"+eid+"/noop", `{}`, "audit-test/3.0", true)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("noop = %d", rr.Code)
	}
	fb := auditRows(t, db.AuditFilter{Action: "http.post./api/admin/events/{id}/noop"})
	if len(fb) != 1 || fb[0].Outcome != "success" || fb[0].HTTPStatus != 204 || fb[0].ActorUsername != "admin" || fb[0].IP != "198.51.100.7" {
		t.Fatalf("fallback audit = %+v", fb)
	}

	// Denied mutation (no session) is recorded with outcome denied.
	rr = do("POST", "/api/admin/events", `{"name":"Nope"}`, "audit-test/4.0", false)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauth create = %d, want 401", rr.Code)
	}
	denied := auditRows(t, db.AuditFilter{Outcome: "denied"})
	if len(denied) != 1 || denied[0].HTTPStatus != 401 || denied[0].ActorType != "anonymous" || denied[0].IP != "198.51.100.7" {
		t.Fatalf("denied audit = %+v", denied)
	}
}

func TestLoginSuccessFailureAndLogoutAudit(t *testing.T) {
	auditTestInit(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse-battery"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	uid, err := db.CreateUser("alice", string(hash), "admin")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", Login)
	mux.HandleFunc("POST /api/auth/logout", Logout)

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "198.51.100.8:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "login-test/1.0")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	rr := post("/api/auth/login", `{"username":"alice","password":"wrong-password-123"}`)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("bad login = %d", rr.Code)
	}
	fails := auditRows(t, db.AuditFilter{Action: "auth.login.failure"})
	if len(fails) != 1 {
		t.Fatalf("login failure rows = %d", len(fails))
	}
	f := fails[0]
	if f.ActorUsername != "alice" || f.AuthMethod != "password" || f.IP != "198.51.100.8" || f.Outcome != "failure" || f.HTTPStatus != 401 {
		t.Fatalf("failure audit = %+v", f)
	}
	blob, _ := json.Marshal(f)
	if strings.Contains(string(blob), "wrong-password-123") || strings.Contains(string(blob), "correct-horse-battery") {
		t.Fatalf("password leaked into audit: %s", blob)
	}

	rr = post("/api/auth/login", `{"username":"alice","password":"correct-horse-battery"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rr.Code, rr.Body.String())
	}
	ok := auditRows(t, db.AuditFilter{Action: "auth.login.success"})
	if len(ok) != 1 {
		t.Fatalf("login success rows = %d", len(ok))
	}
	o := ok[0]
	if o.ActorID != uid || o.ActorUsername != "alice" || o.ActorRole != "admin" || o.AuthMethod != "password" || o.Outcome != "success" || o.TargetType != "user" || o.EntityID != uid {
		t.Fatalf("success audit = %+v", o)
	}
	blob, _ = json.Marshal(o)
	if strings.Contains(string(blob), "correct-horse-battery") {
		t.Fatalf("password leaked into success audit: %s", blob)
	}

	var sess *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookie {
			sess = c
		}
	}
	if sess == nil {
		t.Fatal("login did not set session cookie")
	}
	req := httptest.NewRequest("POST", "/api/auth/logout", nil)
	req.RemoteAddr = "198.51.100.8:5555"
	req.AddCookie(sess)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("logout = %d", rr.Code)
	}
	logouts := auditRows(t, db.AuditFilter{Action: "auth.logout"})
	if len(logouts) != 1 || logouts[0].ActorID != uid || logouts[0].ActorUsername != "alice" || logouts[0].IP != "198.51.100.8" {
		t.Fatalf("logout audit = %+v", logouts)
	}
}

func TestPublicAnswerAuditIP(t *testing.T) {
	auditTestInit(t)
	ev, err := db.CreateEvent("Pub", "PUB", "", "")
	if err != nil {
		t.Fatal(err)
	}
	q, err := db.CreateQuestion(ev.ID, "poll", "live", "Q?", []string{"A", "B"}, false, true, 1, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ActivateQuestion(ev.ID, q.ID, nil); err != nil {
		t.Fatal(err)
	}
	pid, err := db.GetOrCreateParticipant("device-token-secret-xyz", ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	js, err := db.CreateJoinSession(pid, ev.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/events/{code}/answers", SubmitAnswer)
	body := `{"question_id":` + strconv.FormatInt(q.ID, 10) + `,"value":"A"}`
	req := httptest.NewRequest("POST", "/api/events/PUB/answers", strings.NewReader(body))
	req.RemoteAddr = "198.51.100.9:5555"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: joinCookie, Value: js.Token})
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("answer = %d %s", rr.Code, rr.Body.String())
	}
	rows := auditRows(t, db.AuditFilter{Action: "answer.submit"})
	if len(rows) != 1 {
		t.Fatalf("answer audit rows = %d", len(rows))
	}
	row := rows[0]
	if row.ActorType != "participant" || row.ActorID != pid || row.IP != "198.51.100.9" || row.TargetType != "question" || row.EntityID != q.ID || row.Outcome != "success" {
		t.Fatalf("answer audit = %+v", row)
	}
	blob, _ := json.Marshal(row)
	for _, secret := range []string{"device-token-secret-xyz", js.Token} {
		if strings.Contains(string(blob), secret) {
			t.Fatalf("participant credential leaked into audit: %s", blob)
		}
	}
}

func TestAdminAuditAPIAuthAndFilters(t *testing.T) {
	auditTestInit(t)
	_, tok := auditTestAdmin(t)
	for _, in := range []db.AuditInput{
		{ActorType: "admin", ActorID: 1, ActorUsername: "alice", Action: "event.create", EntityType: "event", EntityID: 7, IP: "203.0.113.1", Outcome: "success", HTTPStatus: 200, Summary: "alice created event #7", Metadata: `{"name":"A"}`},
		{ActorType: "admin", ActorID: 1, ActorUsername: "alice", Action: "question.update", EntityType: "question", EntityID: 9, IP: "203.0.113.1", Outcome: "success", HTTPStatus: 200, Summary: "alice updated question #9"},
		{ActorType: "anonymous", ActorUsername: "bob", Action: "auth.login.failure", EntityType: "user", EntityID: 2, IP: "203.0.113.2", Outcome: "failure", HTTPStatus: 401, Summary: "failed login for bob"},
	} {
		if _, err := db.RecordAudit(in); err != nil {
			t.Fatalf("RecordAudit: %v", err)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /api/admin/audit", AdminAuth(http.HandlerFunc(AdminListAudit)))

	do := func(target string, withCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", target, nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: "meetup_session", Value: tok})
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	if rr := do("/api/admin/audit", false); rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauth audit api = %d, want 401", rr.Code)
	}
	rr := do("/api/admin/audit", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("audit api = %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Entries []db.AuditEntry `json:"entries"`
		Count   int             `json:"count"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Count != 3 || len(resp.Entries) != 3 || resp.Entries[0].Action != "auth.login.failure" {
		t.Fatalf("unfiltered response = %+v", resp)
	}
	rr = do("/api/admin/audit?actor=alice&action=event.create&target_type=event&target_id=7&ip=203.0.113.1", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("filtered audit api = %d", rr.Code)
	}
	resp.Entries = nil
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Count != 1 || resp.Entries[0].EntityID != 7 {
		t.Fatalf("filtered result = %+v", resp)
	}
	rr = do("/api/admin/audit?limit=1&offset=1", true)
	resp.Entries = nil
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Count != 1 || resp.Entries[0].Action != "question.update" {
		t.Fatalf("paged result = %+v", resp)
	}
	if rr := do("/api/admin/audit?limit=abc", true); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad limit = %d, want 400", rr.Code)
	}
}

func TestAuditRedactionAndClientIP(t *testing.T) {
	auditTestInit(t)
	req := httptest.NewRequest("POST", "/api/admin/settings/email", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	req.Header.Set("User-Agent", "redact-test/1.0")
	if got := clientIP(req); got != "203.0.113.5" {
		t.Fatalf("clientIP without trusted proxy = %q, want 203.0.113.5", got)
	}
	recordAudit(req, "settings.test", "settings", "x", "summary", map[string]any{
		"password":      "supersecret",
		"api_token":     "tok-123",
		"cookie":        "meetup_session=abc",
		"Authorization": "Bearer abc",
		"headers":       "Authorization=Bearer xyz",
		"nested":        map[string]any{"secret": "xyz", "safe": "ok"},
		"safe":          "visible",
	}, "success")
	rows := auditRows(t, db.AuditFilter{Action: "settings.test"})
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].IP != "203.0.113.5" {
		t.Fatalf("stored ip = %q, want peer address when proxy untrusted", rows[0].IP)
	}
	for _, leaked := range []string{"supersecret", "tok-123", "meetup_session=abc", "Bearer abc", "Bearer xyz", `"xyz"`} {
		if strings.Contains(rows[0].Metadata, leaked) {
			t.Fatalf("metadata leaked %q: %s", leaked, rows[0].Metadata)
		}
	}
	if !strings.Contains(rows[0].Metadata, "[redacted]") || !strings.Contains(rows[0].Metadata, `"safe":"visible"`) {
		t.Fatalf("metadata redaction unexpected: %s", rows[0].Metadata)
	}

	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8")
	req2 := httptest.NewRequest("POST", "/api/admin/settings/email", nil)
	req2.RemoteAddr = "10.0.0.2:9999"
	req2.Header.Set("X-Forwarded-For", "198.51.100.77, 10.0.0.3")
	if got := clientIP(req2); got != "198.51.100.77" {
		t.Fatalf("clientIP with trusted proxy = %q, want 198.51.100.77", got)
	}
}
