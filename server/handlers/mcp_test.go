package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"slides/db"
)

const mcpTestToken = "test-mcp-secret-token"

type mcpFixture struct {
	eventID    int64
	eventCode  string
	otherID    int64
	otherCode  string
	questionID int64
	draftID    int64
	secrets    []string
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	if err := db.Init(filepath.Join(t.TempDir(), "mcp-test.db")); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	t.Setenv("SLIDES_MCP_TOKEN", mcpTestToken)

	ev, err := db.CreateEvent("Meetup One", "meetup-one", "first event", "2026-01-01")
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	other, err := db.CreateEvent("Other Event", "other-event", "second event", "2026-02-02")
	if err != nil {
		t.Fatalf("create other event: %v", err)
	}
	if _, err := db.DB.Exec("UPDATE events SET status='closed' WHERE id=?", other.ID); err != nil {
		t.Fatalf("close other event: %v", err)
	}

	q, err := db.CreateQuestion(ev.ID, "poll", "live", "Favourite colour", []string{"red", "blue"}, false, true, 0, "", "")
	if err != nil {
		t.Fatalf("create question: %v", err)
	}
	if _, err := db.DB.Exec("UPDATE questions SET status='live', activated_at=? WHERE id=?", time.Now().UnixMilli(), q.ID); err != nil {
		t.Fatalf("activate question: %v", err)
	}
	draft, err := db.CreateQuestion(ev.ID, "open", "live", "Draft prompt", nil, false, false, 1, "", "")
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	if _, err := db.CreateQuestion(ev.ID, "nps", "feedback", "How likely to recommend?", nil, true, false, 0, "", ""); err != nil {
		t.Fatalf("create feedback: %v", err)
	}

	p1, err := db.GetOrCreateParticipant("participant-secret-token-abc", ev.ID)
	if err != nil {
		t.Fatalf("participant: %v", err)
	}
	if err := db.UpdateParticipantIdentity(p1, "Alice", "🙂", "#111111"); err != nil {
		t.Fatalf("identity: %v", err)
	}
	if _, err := db.DB.Exec("INSERT INTO answers (question_id, participant_id, value, status, is_correct, points_awarded) VALUES (?, ?, 'red', 'visible', 1, 150)", q.ID, p1); err != nil {
		t.Fatalf("insert answer: %v", err)
	}
	db.InvalidateQuestionStats(q.ID)
	db.InvalidateLeaderboard(ev.ID)

	qa, err := db.CreateQAWithParticipant(ev.ID, "Will this be recorded?", "Bob", p1, false)
	if err != nil {
		t.Fatalf("create qa: %v", err)
	}
	if err := db.UpdateQAStatus(qa.ID, "approved"); err != nil {
		t.Fatalf("approve qa: %v", err)
	}
	if _, _, err := db.ToggleVote(qa.ID, p1); err != nil {
		t.Fatalf("vote qa: %v", err)
	}
	if _, err := db.CreateQA(ev.ID, "Pending question", "Carol"); err != nil {
		t.Fatalf("create pending qa: %v", err)
	}
	if err := db.SubscribeRecap(ev.ID, p1, "secret-recap@example.com"); err != nil {
		t.Fatalf("subscribe recap: %v", err)
	}

	uid, err := db.CreateUser("admin", "hash", "admin")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := db.CreateSession("session-secret-token-xyz", uid, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := db.SaveFCMToken(uid, "fcm-secret-token-xyz", "ua"); err != nil {
		t.Fatalf("save fcm token: %v", err)
	}

	return &mcpFixture{
		eventID:    ev.ID,
		eventCode:  ev.Code,
		otherID:    other.ID,
		otherCode:  other.Code,
		questionID: q.ID,
		draftID:    draft.ID,
		secrets: []string{
			"participant-secret-token-abc",
			"secret-recap@example.com",
			"session-secret-token-xyz",
			"fcm-secret-token-xyz",
			"password_hash",
		},
	}
}

func mcpDoRequest(method, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/mcp", strings.NewReader(body))
	if headers == nil {
		headers = map[string]string{"Authorization": "Bearer " + mcpTestToken}
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	MCPAuth(http.HandlerFunc(HandleMCP)).ServeHTTP(rec, req)
	return rec
}

func mcpPostJSON(t *testing.T, payload any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return mcpDoRequest(http.MethodPost, string(b), nil)
}

type mcpEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeMCPEnvelope(t *testing.T, rec *httptest.ResponseRecorder) mcpEnvelope {
	t.Helper()
	var env mcpEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON-RPC envelope (%q): %v", rec.Body.String(), err)
	}
	return env
}

func callMCPTool(t *testing.T, name string, args any) (map[string]any, bool, string) {
	t.Helper()
	rec := mcpPostJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tool %s: expected HTTP 200, got %d: %s", name, rec.Code, rec.Body.String())
	}
	env := decodeMCPEnvelope(t, rec)
	if env.Error != nil {
		t.Fatalf("tool %s: unexpected RPC error %+v", name, env.Error)
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent map[string]any `json:"structuredContent"`
		IsError           bool           `json:"isError"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("tool %s: invalid result: %v", name, err)
	}
	if len(result.Content) == 0 || result.Content[0].Type != "text" {
		t.Fatalf("tool %s: missing text content", name)
	}
	return result.StructuredContent, result.IsError, result.Content[0].Text
}

func mcpSlice(t *testing.T, v any) []map[string]any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected object item, got %T", item)
		}
		out = append(out, m)
	}
	return out
}

func mcpNum(t *testing.T, v any) int {
	t.Helper()
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("expected number, got %T (%v)", v, v)
	}
	return int(f)
}

func TestMCP_Auth(t *testing.T) {
	newMCPFixture(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{"missing header", map[string]string{}},
		{"wrong token", map[string]string{"Authorization": "Bearer nope"}},
		{"wrong scheme", map[string]string{"Authorization": "Basic " + mcpTestToken}},
		{"empty bearer", map[string]string{"Authorization": "Bearer "}},
		{"cookie only", map[string]string{"Cookie": sessionCookie + "=session-secret-token-xyz"}},
	}
	for _, tc := range cases {
		rec := mcpDoRequest(http.MethodPost, body, tc.headers)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: expected 401, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer") {
			t.Errorf("%s: WWW-Authenticate = %q, want Bearer", tc.name, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", tc.name, got)
		}
		env := decodeMCPEnvelope(t, rec)
		if env.Error == nil || env.Error.Code != -32001 {
			t.Errorf("%s: expected -32001, got %+v", tc.name, env.Error)
		}
	}

	// Cookie plus a valid bearer still works (bearer is the only credential).
	rec := mcpDoRequest(http.MethodPost, body, map[string]string{
		"Authorization": "Bearer " + mcpTestToken,
		"Cookie":        sessionCookie + "=whatever",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Lowercase scheme is accepted per RFC 6750.
	rec = mcpDoRequest(http.MethodPost, body, map[string]string{"Authorization": "bearer " + mcpTestToken})
	if rec.Code != http.StatusOK {
		t.Fatalf("lowercase bearer: expected 200, got %d", rec.Code)
	}

	// Endpoint is disabled when the env var is empty, even with a token.
	t.Setenv("SLIDES_MCP_TOKEN", "")
	rec = mcpDoRequest(http.MethodPost, body, map[string]string{"Authorization": "Bearer " + mcpTestToken})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled server: expected 401, got %d", rec.Code)
	}
}

func TestMCP_MethodNotAllowed(t *testing.T) {
	newMCPFixture(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
		rec := mcpDoRequest(method, "", nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: expected 405, got %d", method, rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != "POST" {
			t.Errorf("%s: Allow = %q, want POST", method, got)
		}
		env := decodeMCPEnvelope(t, rec)
		if env.Error == nil || env.Error.Code != -32600 {
			t.Errorf("%s: expected -32600, got %+v", method, env.Error)
		}
	}
}

func TestMCP_Lifecycle(t *testing.T) {
	newMCPFixture(t)

	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		rec := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+`","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("initialize %s: expected 200, got %d: %s", version, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("MCP-Protocol-Version"); got != version {
			t.Errorf("initialize %s: MCP-Protocol-Version = %q", version, got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("initialize %s: Cache-Control = %q, want no-store", version, got)
		}
		env := decodeMCPEnvelope(t, rec)
		if env.Error != nil {
			t.Fatalf("initialize %s RPC error: %+v", version, env.Error)
		}
		var init struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools struct {
					ListChanged bool `json:"listChanged"`
				} `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Instructions string `json:"instructions"`
		}
		if err := json.Unmarshal(env.Result, &init); err != nil {
			t.Fatalf("decode initialize: %v", err)
		}
		if init.ProtocolVersion != version {
			t.Errorf("expected negotiated protocol %q, got %q", version, init.ProtocolVersion)
		}
		if init.ServerInfo.Name != "slides" || init.ServerInfo.Version != "1.0.0" {
			t.Errorf("unexpected serverInfo: %+v", init.ServerInfo)
		}
		if init.Capabilities.Tools.ListChanged {
			t.Error("expected capabilities.tools.listChanged=false")
		}
		if init.Instructions == "" {
			t.Error("expected non-empty instructions")
		}
	}

	// Unsupported protocol falls back to the legacy revision.
	rec := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`, nil)
	if got := rec.Header().Get("MCP-Protocol-Version"); got != mcpLegacyProtocol {
		t.Errorf("unsupported protocol: MCP-Protocol-Version = %q, want %q", got, mcpLegacyProtocol)
	}

	// Notification: 202, empty body.
	wn := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if wn.Code != http.StatusAccepted {
		t.Errorf("notification: expected 202, got %d", wn.Code)
	}
	if wn.Body.Len() != 0 {
		t.Errorf("notification: expected empty body, got %q", wn.Body.String())
	}

	// ping
	wp := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"ping"}`, nil)
	penv := decodeMCPEnvelope(t, wp)
	if penv.Error != nil {
		t.Fatalf("ping RPC error: %+v", penv.Error)
	}
	if strings.TrimSpace(string(penv.Result)) != "{}" {
		t.Errorf("ping result = %s, want {}", penv.Result)
	}

	// tools/list
	wl := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, nil)
	lenv := decodeMCPEnvelope(t, wl)
	if lenv.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", lenv.Error)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(lenv.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("tool %s has empty description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s schema type = %v, want object", tool.Name, tool.InputSchema["type"])
		}
		if tool.InputSchema["additionalProperties"] != false {
			t.Errorf("tool %s schema should disallow additionalProperties", tool.Name)
		}
	}
	if len(list.Tools) < 6 {
		t.Errorf("expected at least 6 read tools, got %d", len(list.Tools))
	}
	for _, want := range []string{"list_events", "get_event_state", "get_event_report", "get_event_leaderboard", "list_questions", "list_qa"} {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
	for _, want := range []string{"create_event", "update_event", "delete_event", "create_question", "update_question", "delete_question", "set_live_slide", "update_answer", "update_qa", "delete_qa", "upload_presentation", "delete_presentation", "send_recap", "sync_deck", "register_push_token", "update_branding_settings"} {
		if !names[want] {
			t.Errorf("tools/list missing write tool %s", want)
		}
	}
}

func TestMCP_Errors(t *testing.T) {
	newMCPFixture(t)

	// Malformed JSON.
	rec := mcpDoRequest(http.MethodPost, `{not-json`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON: expected 400, got %d", rec.Code)
	}
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32700 {
		t.Errorf("malformed JSON: expected -32700, got %+v", env.Error)
	}

	// Invalid JSON-RPC version.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid version: expected 400, got %d", rec.Code)
	}
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("invalid version: expected -32600, got %+v", env.Error)
	}

	// Empty method.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":1}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("missing method: expected 400, got %d", rec.Code)
	}

	// Batch requests are rejected.
	rec = mcpDoRequest(http.MethodPost, `[]`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("batch: expected 400, got %d", rec.Code)
	}
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("batch: expected -32600, got %+v", env.Error)
	}

	// Oversized body.
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("a", mcpMaxRequestBody) + `"}}`
	rec = mcpDoRequest(http.MethodPost, big, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: expected 413, got %d", rec.Code)
	}
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("oversized body: expected -32600, got %+v", env.Error)
	}

	// Unknown method.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":4,"method":"does/not/exist"}`, nil)
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32601 {
		t.Errorf("unknown method: expected -32601, got %+v", env.Error)
	}

	// Unknown tool.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nope"}}`, nil)
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("unknown tool: expected -32602, got %+v", env.Error)
	}

	// tools/call without name.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{}}`, nil)
	if env := decodeMCPEnvelope(t, rec); env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("missing tool name: expected -32602, got %+v", env.Error)
	}

	// Malformed tool arguments become an MCP tool error, not an RPC error.
	rec = mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_events","arguments":"bad"}}`, nil)
	env := decodeMCPEnvelope(t, rec)
	if env.Error != nil {
		t.Fatalf("invalid arguments should be tool error, got RPC error %+v", env.Error)
	}
	var toolErr struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(env.Result, &toolErr); err != nil {
		t.Fatalf("decode tool error: %v", err)
	}
	if !toolErr.IsError || len(toolErr.Content) == 0 || !strings.Contains(toolErr.Content[0].Text, "invalid tool arguments") {
		t.Errorf("expected tool error for invalid arguments, got %+v", toolErr)
	}

	// Invalid filter values.
	if _, isErr, text := callMCPTool(t, "list_events", map[string]any{"status": "bogus"}); !isErr || !strings.Contains(text, "status") {
		t.Errorf("invalid event status: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "list_questions", map[string]any{"event_code": "meetup-one", "kind": "bogus"}); !isErr || !strings.Contains(text, "kind") {
		t.Errorf("invalid question kind: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "list_qa", map[string]any{"event_code": "meetup-one", "status": "bogus"}); !isErr || !strings.Contains(text, "status") {
		t.Errorf("invalid qa status: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "get_event_state", map[string]any{}); !isErr || !strings.Contains(text, "provide event_id or event_code") {
		t.Errorf("missing event ref: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "get_event_state", map[string]any{"event_code": "missing"}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("unknown event: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "get_event_state", map[string]any{"event_id": 99999}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("unknown event id: isErr=%v text=%q", isErr, text)
	}
}

func TestMCP_Tools(t *testing.T) {
	fx := newMCPFixture(t)
	allText := strings.Builder{}

	// list_events
	out, isErr, text := callMCPTool(t, "list_events", map[string]any{})
	if isErr {
		t.Fatalf("list_events error: %s", text)
	}
	allText.WriteString(text)
	events := mcpSlice(t, out["events"])
	if len(events) != 2 || mcpNum(t, out["count"]) != 2 || mcpNum(t, out["total_matched"]) != 2 {
		t.Fatalf("expected 2 events, got %d (%v)", len(events), out["count"])
	}
	out, _, _ = callMCPTool(t, "list_events", map[string]any{"status": "closed"})
	if events = mcpSlice(t, out["events"]); len(events) != 1 || events[0]["code"] != fx.otherCode {
		t.Errorf("status filter: got %+v", events)
	}
	out, _, _ = callMCPTool(t, "list_events", map[string]any{"q": "MEETUP"})
	if events = mcpSlice(t, out["events"]); len(events) != 1 || events[0]["code"] != fx.eventCode {
		t.Errorf("q filter: got %+v", events)
	}
	out, _, _ = callMCPTool(t, "list_events", map[string]any{"limit": 1})
	if events = mcpSlice(t, out["events"]); len(events) != 1 || mcpNum(t, out["total_matched"]) != 2 {
		t.Errorf("limit: got %d (total %v)", len(events), out["total_matched"])
	}

	// get_event_state (by id and by code)
	out, isErr, text = callMCPTool(t, "get_event_state", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("get_event_state error: %s", text)
	}
	allText.WriteString(text)
	ev := out["event"].(map[string]any)
	if ev["code"] != fx.eventCode || ev["name"] != "Meetup One" {
		t.Errorf("unexpected event: %+v", ev)
	}
	active, ok := out["active_question"].(map[string]any)
	if !ok {
		t.Fatalf("expected active_question object, got %T", out["active_question"])
	}
	if active["prompt"] != "Favourite colour" || mcpNum(t, active["total"]) != 1 {
		t.Errorf("unexpected active question: %+v", active)
	}
	if qa := mcpSlice(t, out["qa"]); len(qa) != 2 {
		t.Errorf("expected 2 qa entries, got %d", len(qa))
	}
	if lb := mcpSlice(t, out["leaderboard"]); len(lb) != 1 || lb[0]["name"] != "Alice" || mcpNum(t, lb[0]["points"]) != 150 {
		t.Errorf("unexpected leaderboard: %+v", lb)
	}
	if fb, ok := out["feedback"].(map[string]any); !ok || len(mcpSlice(t, fb["questions"])) != 1 {
		t.Errorf("unexpected feedback: %+v", out["feedback"])
	}

	out2, isErr, text2 := callMCPTool(t, "get_event_state", map[string]any{"event_id": fx.eventID})
	if isErr {
		t.Fatalf("get_event_state by id error: %s", text2)
	}
	allText.WriteString(text2)
	if out2["event"].(map[string]any)["code"] != fx.eventCode {
		t.Errorf("state by id returned wrong event")
	}

	// get_event_report
	out, isErr, text = callMCPTool(t, "get_event_report", map[string]any{"event_id": fx.eventID})
	if isErr {
		t.Fatalf("get_event_report error: %s", text)
	}
	allText.WriteString(text)
	reportQ := mcpSlice(t, out["questions"])
	if len(reportQ) != 2 {
		t.Errorf("expected 2 questions in report, got %d", len(reportQ))
	}
	if fb := mcpSlice(t, out["feedback"]); len(fb) != 1 {
		t.Errorf("expected 1 feedback prompt in report, got %d", len(fb))
	}
	if qa := mcpSlice(t, out["qa"]); len(qa) != 2 {
		t.Errorf("expected 2 qa in report, got %d", len(qa))
	}
	stats := out["stats"].(map[string]any)
	if mcpNum(t, stats["participants"]) != 1 || mcpNum(t, stats["answers"]) != 1 {
		t.Errorf("unexpected report stats: %+v", stats)
	}

	// get_event_leaderboard
	out, isErr, text = callMCPTool(t, "get_event_leaderboard", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("get_event_leaderboard error: %s", text)
	}
	allText.WriteString(text)
	if lb := mcpSlice(t, out["leaderboard"]); len(lb) != 1 || lb[0]["name"] != "Alice" {
		t.Errorf("unexpected leaderboard tool output: %+v", lb)
	}

	// list_questions
	out, isErr, text = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("list_questions error: %s", text)
	}
	allText.WriteString(text)
	if qs := mcpSlice(t, out["questions"]); len(qs) != 2 || mcpNum(t, out["total_matched"]) != 2 {
		t.Errorf("expected 2 questions, got %d", len(qs))
	}
	out, _, _ = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode, "status": "live"})
	if qs := mcpSlice(t, out["questions"]); len(qs) != 1 || qs[0]["prompt"] != "Favourite colour" {
		t.Errorf("status filter: got %+v", qs)
	}
	out, _, _ = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode, "include_feedback": true})
	if qs := mcpSlice(t, out["questions"]); len(qs) != 3 {
		t.Errorf("include_feedback: expected 3, got %d", len(qs))
	}
	out, _, _ = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode, "kind": "open"})
	if qs := mcpSlice(t, out["questions"]); len(qs) != 1 || qs[0]["id"] != float64(fx.draftID) {
		t.Errorf("kind filter: got %+v", qs)
	}
	// Clamped limit: huge value is accepted and capped.
	out, isErr, text = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode, "limit": 99999})
	if isErr {
		t.Fatalf("limit clamp error: %s", text)
	}
	allText.WriteString(text)

	// list_qa
	out, isErr, text = callMCPTool(t, "list_qa", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("list_qa error: %s", text)
	}
	allText.WriteString(text)
	if qa := mcpSlice(t, out["qa"]); len(qa) != 2 || mcpNum(t, out["total_matched"]) != 2 {
		t.Errorf("expected 2 qa, got %d", len(qa))
	}
	out, _, _ = callMCPTool(t, "list_qa", map[string]any{"event_code": fx.eventCode, "status": "approved"})
	if qa := mcpSlice(t, out["qa"]); len(qa) != 1 || qa[0]["body"] != "Will this be recorded?" || mcpNum(t, qa[0]["votes"]) != 1 {
		t.Errorf("qa status filter: got %+v", qa)
	}
	out, _, _ = callMCPTool(t, "list_qa", map[string]any{"event_code": fx.eventCode, "status": "pending"})
	if qa := mcpSlice(t, out["qa"]); len(qa) != 1 || qa[0]["body"] != "Pending question" {
		t.Errorf("qa pending filter: got %+v", qa)
	}

	// No secrets may appear in any tool response.
	joined := allText.String()
	for _, secret := range fx.secrets {
		if strings.Contains(joined, secret) {
			t.Errorf("tool output leaked %q", secret)
		}
	}
}

func TestMCP_RoutePrecedence(t *testing.T) {
	newMCPFixture(t)
	mux := http.NewServeMux()
	mux.Handle("GET /api/admin/events", AdminAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("admin handler should not be reached")
	})))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	mux.Handle("POST /api/mcp", MCPAuth(http.HandlerFunc(HandleMCP)))
	for _, method := range []string{"GET", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"} {
		mux.Handle(method+" /api/mcp", MCPAuth(http.HandlerFunc(HandleMCP)))
	}
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+mcpTestToken)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+mcpTestToken)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/mcp through mux: expected 405, got %d", rec.Code)
	}
	if rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET /api/mcp through mux: Allow = %q, want POST", rec.Header().Get("Allow"))
	}

	// The SPA/auth routes still work alongside the MCP patterns.
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot {
		t.Fatalf("GET /: expected SPA fallback 418, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/admin/events", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/admin/events: expected admin handler 401, got %d", rec.Code)
	}
}
