package handlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"slides/db"
)

func mcpWriteToolNames(t *testing.T) map[string]bool {
	t.Helper()
	rec := mcpDoRequest(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list: %d %s", rec.Code, rec.Body.String())
	}
	env := decodeMCPEnvelope(t, rec)
	if env.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", env.Error)
	}
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	return names
}

func TestMCP_WriteAuthAndToolList(t *testing.T) {
	newMCPFixture(t)
	names := mcpWriteToolNames(t)
	for _, want := range []string{
		"create_event", "update_event", "delete_event", "clone_event",
		"create_question", "update_question", "delete_question", "upload_question_media",
		"activate_question", "close_question", "reorder_questions", "next_question",
		"reveal_question", "set_podium", "set_live_slide", "update_answer",
		"update_qa", "delete_qa", "upload_presentation", "delete_presentation",
		"send_recap", "delete_recap_subscription", "sync_deck",
		"register_push_token", "unregister_push_token",
		"update_branding_settings", "update_analytics_settings", "update_filter_settings", "update_recap_settings",
	} {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
	for _, excluded := range []string{
		"update_email_settings", "update_webhook_settings", "update_otel_settings",
		"test_push", "test_email", "test_webhook", "setup", "reset", "delete_account",
		"create_qa", "submit_answer", "vote_qa", "join_event", "recap_subscribe",
	} {
		if names[excluded] {
			t.Errorf("tools/list must not expose %s", excluded)
		}
	}

	// Writes require the bearer token: cookie-only and missing auth are rejected.
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_event","arguments":{"name":"Nope"}}}`
	for _, headers := range []map[string]string{
		{},
		{"Cookie": sessionCookie + "=session-secret-token-xyz"},
		{"Authorization": "Bearer wrong"},
	} {
		rec := mcpDoRequest(http.MethodPost, body, headers)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("write without bearer: expected 401, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	// A write call without an admin principal is rejected even if it reaches
	// the dispatcher directly (defense in depth beyond MCPAuth).
	raw := json.RawMessage(`{"name":"No Principal"}`)
	if _, err := mcpCallTool(context.Background(), "create_event", raw); err == nil || !strings.Contains(err.Error(), "admin role required") {
		t.Errorf("no principal: err = %v, want admin role required", err)
	}
	nonAdmin := withMCPPrincipal(context.Background(), mcpPrincipal{Admin: false})
	if _, err := mcpCallTool(nonAdmin, "create_event", raw); err == nil || !strings.Contains(err.Error(), "admin role required") {
		t.Errorf("non-admin principal: err = %v, want admin role required", err)
	}
	// Read tools still work without a principal.
	if _, err := mcpCallTool(context.Background(), "list_events", json.RawMessage(`{}`)); err != nil {
		t.Errorf("read tool without principal: %v", err)
	}
}

func TestMCP_EventWriteRoundTrip(t *testing.T) {
	fx := newMCPFixture(t)

	out, isErr, text := callMCPTool(t, "create_event", map[string]any{
		"name":        "MCP Created",
		"description": "created via mcp",
		"event_date":  "2026-12-01",
	})
	if isErr {
		t.Fatalf("create_event: %s", text)
	}
	createdID := int64(mcpNum(t, out["id"]))
	if createdID <= 0 || out["name"] != "MCP Created" || out["description"] != "created via mcp" {
		t.Fatalf("unexpected created event: %+v", out)
	}
	createdCode, _ := out["code"].(string)
	if createdCode == "" {
		t.Fatalf("created event has no code: %+v", out)
	}

	// Visible through the existing read tool.
	out, isErr, text = callMCPTool(t, "list_events", map[string]any{"q": "MCP Created"})
	if isErr {
		t.Fatalf("list_events: %s", text)
	}
	if events := mcpSlice(t, out["events"]); len(events) != 1 || int64(mcpNum(t, events[0]["id"])) != createdID {
		t.Fatalf("created event not listed: %+v", events)
	}

	// Update.
	out, isErr, text = callMCPTool(t, "update_event", map[string]any{
		"event_id":      createdID,
		"name":          "MCP Updated",
		"status":        "live",
		"feedback_open": true,
		"feature_qa":    false,
	})
	if isErr {
		t.Fatalf("update_event: %s", text)
	}
	if out["name"] != "MCP Updated" || out["status"] != "live" || out["feedback_open"] != true || out["feature_qa"] != false {
		t.Fatalf("unexpected updated event: %+v", out)
	}

	// Clone.
	out, isErr, text = callMCPTool(t, "clone_event", map[string]any{"event_id": createdID, "name": "MCP Clone"})
	if isErr {
		t.Fatalf("clone_event: %s", text)
	}
	cloneID := int64(mcpNum(t, out["id"]))
	if cloneID <= 0 || cloneID == createdID || out["name"] != "MCP Clone" {
		t.Fatalf("unexpected cloned event: %+v", out)
	}

	// Delete clone and original; both disappear from list_events.
	for _, id := range []int64{cloneID, createdID} {
		out, isErr, text = callMCPTool(t, "delete_event", map[string]any{"event_id": id})
		if isErr {
			t.Fatalf("delete_event %d: %s", id, text)
		}
		if out["deleted"] != true {
			t.Fatalf("delete_event %d result: %+v", id, out)
		}
	}
	out, isErr, text = callMCPTool(t, "list_events", map[string]any{"q": "MCP"})
	if isErr {
		t.Fatalf("list_events after delete: %s", text)
	}
	if events := mcpSlice(t, out["events"]); len(events) != 0 {
		t.Fatalf("deleted events still listed: %+v", events)
	}

	// Validation and not-found errors.
	if _, isErr, text := callMCPTool(t, "create_event", map[string]any{}); !isErr || !strings.Contains(text, "name is required") {
		t.Errorf("create_event missing name: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "create_event", map[string]any{"name": "X", "bogus": 1}); !isErr || !strings.Contains(text, "invalid tool arguments") {
		t.Errorf("create_event unknown field: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_event", map[string]any{"event_id": fx.eventID}); !isErr || !strings.Contains(text, "no fields") {
		t.Errorf("update_event no fields: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_event", map[string]any{"event_id": fx.eventID, "status": "bogus"}); !isErr || !strings.Contains(text, "invalid status") {
		t.Errorf("update_event invalid status: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_event", map[string]any{"event_id": 999999, "name": "x"}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("update_event missing: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "delete_event", map[string]any{"event_id": 999999}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("delete_event missing: isErr=%v text=%q", isErr, text)
	}
}

func TestMCP_QuestionWriteRoundTrip(t *testing.T) {
	fx := newMCPFixture(t)

	out, isErr, text := callMCPTool(t, "create_question", map[string]any{
		"event_code":    fx.eventCode,
		"kind":          "poll",
		"prompt":        "MCP Question",
		"options":       []string{"A", "B"},
		"correct_index": 1,
		"points_base":   50,
		"duration_sec":  30,
		"time_limit_s":  20,
		"auto_close":    true,
		"auto_reveal":   true,
		"show_results":  true,
	})
	if isErr {
		t.Fatalf("create_question: %s", text)
	}
	qid := int64(mcpNum(t, out["id"]))
	if qid <= 0 || out["prompt"] != "MCP Question" || mcpNum(t, out["points_base"]) != 50 || mcpNum(t, out["duration_sec"]) != 30 || mcpNum(t, out["time_limit_s"]) != 20 {
		t.Fatalf("unexpected created question: %+v", out)
	}
	if ci, ok := out["correct_index"].(float64); !ok || int(ci) != 1 {
		t.Fatalf("correct_index = %v, want 1", out["correct_index"])
	}

	// Visible via read tool.
	out, isErr, text = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode, "kind": "poll"})
	if isErr {
		t.Fatalf("list_questions: %s", text)
	}
	found := false
	for _, q := range mcpSlice(t, out["questions"]) {
		if int64(mcpNum(t, q["id"])) == qid {
			found = true
		}
	}
	if !found {
		t.Fatalf("created question not in list_questions")
	}

	// Update fields.
	out, isErr, text = callMCPTool(t, "update_question", map[string]any{
		"event_code":    fx.eventCode,
		"question_id":   qid,
		"prompt":        "MCP Question 2",
		"options":       []string{"X", "Y", "Z"},
		"correct_index": 2,
		"points_base":   75,
		"time_limit_s":  25,
		"status":        "draft",
	})
	if isErr {
		t.Fatalf("update_question: %s", text)
	}
	if out["prompt"] != "MCP Question 2" || mcpNum(t, out["points_base"]) != 75 || mcpNum(t, out["time_limit_s"]) != 25 || out["status"] != "draft" {
		t.Fatalf("unexpected updated question: %+v", out)
	}
	if ci, ok := out["correct_index"].(float64); !ok || int(ci) != 2 {
		t.Fatalf("updated correct_index = %v, want 2", out["correct_index"])
	}

	// Clear correct answer.
	out, isErr, text = callMCPTool(t, "update_question", map[string]any{
		"event_code":          fx.eventCode,
		"question_id":         qid,
		"clear_correct_index": true,
	})
	if isErr {
		t.Fatalf("clear correct_index: %s", text)
	}
	if out["correct_index"] != nil {
		t.Fatalf("correct_index not cleared: %+v", out)
	}

	// Lifecycle: activate, close, reveal.
	out, isErr, text = callMCPTool(t, "activate_question", map[string]any{"event_code": fx.eventCode, "question_id": qid, "duration_sec": 15})
	if isErr {
		t.Fatalf("activate_question: %s", text)
	}
	if out["status"] != "live" || mcpNum(t, out["duration_sec"]) != 15 {
		t.Fatalf("unexpected activated question: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "reveal_question", map[string]any{"event_code": fx.eventCode, "question_id": qid})
	if isErr {
		t.Fatalf("reveal_question: %s", text)
	}
	if out["status"] != "revealed" {
		t.Fatalf("unexpected revealed question: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "close_question", map[string]any{"event_code": fx.eventCode, "question_id": qid})
	if isErr {
		t.Fatalf("close_question: %s", text)
	}
	if out["status"] != "closed" {
		t.Fatalf("unexpected closed question: %+v", out)
	}

	// Reorder.
	out, isErr, text = callMCPTool(t, "reorder_questions", map[string]any{
		"event_code": fx.eventCode,
		"order":      []int64{qid, fx.draftID},
	})
	if isErr {
		t.Fatalf("reorder_questions: %s", text)
	}
	if out["ok"] != true {
		t.Fatalf("reorder result: %+v", out)
	}
	q, err := db.GetQuestion(qid)
	if err != nil || q == nil || q.Position != 0 {
		t.Fatalf("reordered position = %+v (%v), want 0", q, err)
	}
	draft, err := db.GetQuestion(fx.draftID)
	if err != nil || draft == nil || draft.Position != 1 {
		t.Fatalf("reordered draft position = %+v (%v), want 1", draft, err)
	}

	// Next advances to a queued draft, then skip closes it.
	out, isErr, text = callMCPTool(t, "next_question", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("next_question: %s", text)
	}
	nextID := int64(mcpNum(t, out["id"]))
	if nextID <= 0 || out["status"] != "live" {
		t.Fatalf("unexpected next question: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "next_question", map[string]any{"event_code": fx.eventCode, "skip": true})
	if isErr {
		t.Fatalf("next_question skip: %s", text)
	}
	if out["skipped"] != true {
		t.Fatalf("unexpected skip result: %+v", out)
	}
	skipped, _ := db.GetQuestion(nextID)
	if skipped == nil || skipped.Status != "closed" {
		t.Fatalf("skipped question status = %+v, want closed", skipped)
	}

	// Podium.
	out, isErr, text = callMCPTool(t, "set_podium", map[string]any{"event_code": fx.eventCode, "show": true})
	if isErr {
		t.Fatalf("set_podium: %s", text)
	}
	if out["show_podium"] != true {
		t.Fatalf("unexpected podium event: %+v", out)
	}
	state, isErr, text := callMCPTool(t, "get_event_state", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("get_event_state: %s", text)
	}
	if state["event"].(map[string]any)["show_podium"] != true {
		t.Fatalf("state show_podium not updated: %+v", state["event"])
	}

	// Delete.
	out, isErr, text = callMCPTool(t, "delete_question", map[string]any{"event_code": fx.eventCode, "question_id": qid})
	if isErr {
		t.Fatalf("delete_question: %s", text)
	}
	if out["deleted"] != true {
		t.Fatalf("delete_question result: %+v", out)
	}
	if q, err := db.GetQuestion(qid); err == nil && q != nil {
		t.Fatalf("question still exists after delete: %+v", q)
	}

	// Validation and cross-event scoping.
	if _, isErr, text := callMCPTool(t, "create_question", map[string]any{"event_code": fx.eventCode}); !isErr || !strings.Contains(text, "prompt is required") {
		t.Errorf("create_question missing prompt: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "create_question", map[string]any{"event_code": fx.eventCode, "prompt": "Bad", "kind": "bogus"}); !isErr || !strings.Contains(text, "unknown question kind") {
		t.Errorf("create_question invalid kind: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_question", map[string]any{"event_code": fx.otherCode, "question_id": fx.questionID, "prompt": "x"}); !isErr || !strings.Contains(text, "does not belong") {
		t.Errorf("update_question cross-event: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "delete_question", map[string]any{"event_code": fx.eventCode, "question_id": 999999}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("delete_question missing: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "activate_question", map[string]any{"event_code": fx.eventCode, "question_id": 999999}); !isErr {
		t.Errorf("activate_question missing should error, text=%q", text)
	}
}

func TestMCP_MediaAndPresentationWrite(t *testing.T) {
	fx := newMCPFixture(t)
	oldMediaDir := MediaDir
	MediaDir = t.TempDir()
	t.Cleanup(func() { MediaDir = oldMediaDir })

	// Question media upload.
	png := tinyPNG(t)
	out, isErr, text := callMCPTool(t, "upload_question_media", map[string]any{
		"event_code":     fx.eventCode,
		"filename":       "pixel.png",
		"content_base64": base64.StdEncoding.EncodeToString(png),
	})
	if isErr {
		t.Fatalf("upload_question_media: %s", text)
	}
	mediaURL, _ := out["url"].(string)
	if !strings.HasPrefix(mediaURL, "/media/") || out["media_type"] != "image" || out["filename"] != "pixel.png" {
		t.Fatalf("unexpected media result: %+v", out)
	}
	stored := strings.TrimPrefix(mediaURL, "/media/")
	if _, err := os.Stat(filepath.Join(MediaDir, stored)); err != nil {
		t.Fatalf("uploaded media file missing: %v", err)
	}

	// Attach media to a question and read it back.
	out, isErr, text = callMCPTool(t, "create_question", map[string]any{
		"event_code": fx.eventCode,
		"kind":       "open",
		"prompt":     "With media",
		"media_url":  mediaURL,
		"media_type": "image",
	})
	if isErr {
		t.Fatalf("create_question with media: %s", text)
	}
	if out["media_url"] != mediaURL || out["media_type"] != "image" {
		t.Fatalf("question media not stored: %+v", out)
	}

	// Bad uploads.
	if _, isErr, text := callMCPTool(t, "upload_question_media", map[string]any{"event_code": fx.eventCode, "filename": "x.png", "content_base64": "not-base64!"}); !isErr || !strings.Contains(text, "base64") {
		t.Errorf("invalid base64: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "upload_question_media", map[string]any{
		"event_code":     fx.eventCode,
		"filename":       "note.txt",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("plain text")),
	}); !isErr || !strings.Contains(text, "unsupported media type") {
		t.Errorf("unsupported media: isErr=%v text=%q", isErr, text)
	}

	// Presentation upload.
	pdf := []byte("%PDF-1.4 mcp presentation bytes")
	out, isErr, text = callMCPTool(t, "upload_presentation", map[string]any{
		"event_code":     fx.eventCode,
		"title":          "MCP Deck",
		"speaker":        "Ada",
		"filename":       "mcp-deck.pdf",
		"content_base64": base64.StdEncoding.EncodeToString(pdf),
	})
	if isErr {
		t.Fatalf("upload_presentation: %s", text)
	}
	pid := int64(mcpNum(t, out["id"]))
	if pid <= 0 || out["title"] != "MCP Deck" || out["speaker"] != "Ada" || out["filename"] != "mcp-deck.pdf" || mcpNum(t, out["size"]) != len(pdf) {
		t.Fatalf("unexpected presentation result: %+v", out)
	}
	row, err := db.GetPresentation(pid)
	if err != nil || row == nil {
		t.Fatalf("presentation row missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(MediaDir, row.Filename)); err != nil {
		t.Fatalf("presentation file missing: %v", err)
	}

	// Delete removes row and file.
	out, isErr, text = callMCPTool(t, "delete_presentation", map[string]any{"event_code": fx.eventCode, "presentation_id": pid})
	if isErr {
		t.Fatalf("delete_presentation: %s", text)
	}
	if out["deleted"] != true {
		t.Fatalf("delete_presentation result: %+v", out)
	}
	if p, err := db.GetPresentation(pid); err == nil && p != nil {
		t.Fatalf("presentation still exists after delete: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(MediaDir, row.Filename)); !os.IsNotExist(err) {
		t.Fatalf("presentation file still present after delete: %v", err)
	}

	// Cross-event delete is rejected.
	other, err := db.CreatePresentation(fx.otherID, "Other Deck", "", "other.pdf", "other.pdf", 10)
	if err != nil {
		t.Fatalf("create other presentation: %v", err)
	}
	if _, isErr, text := callMCPTool(t, "delete_presentation", map[string]any{"event_code": fx.eventCode, "presentation_id": other.ID}); !isErr || !strings.Contains(text, "does not belong") {
		t.Errorf("cross-event presentation delete: isErr=%v text=%q", isErr, text)
	}
	if p, err := db.GetPresentation(other.ID); err != nil || p == nil {
		t.Fatalf("cross-event delete removed presentation: %v", err)
	}
	if _, isErr, text := callMCPTool(t, "delete_presentation", map[string]any{"event_code": fx.eventCode, "presentation_id": 999999}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("missing presentation delete: isErr=%v text=%q", isErr, text)
	}
}

func TestMCP_ModerationQAAndRecapWrite(t *testing.T) {
	fx := newMCPFixture(t)

	// Answer moderation.
	var answerID int64
	if err := db.DB.QueryRow("SELECT id FROM answers LIMIT 1").Scan(&answerID); err != nil {
		t.Fatalf("find answer: %v", err)
	}
	out, isErr, text := callMCPTool(t, "update_answer", map[string]any{"event_code": fx.eventCode, "answer_id": answerID, "status": "hidden"})
	if isErr {
		t.Fatalf("update_answer: %s", text)
	}
	if out["ok"] != true || out["status"] != "hidden" {
		t.Fatalf("unexpected update_answer result: %+v", out)
	}
	var status string
	if err := db.DB.QueryRow("SELECT status FROM answers WHERE id=?", answerID).Scan(&status); err != nil || status != "hidden" {
		t.Fatalf("answer status = %q (%v), want hidden", status, err)
	}
	if _, isErr, text := callMCPTool(t, "update_answer", map[string]any{"event_code": fx.eventCode, "answer_id": answerID, "status": "bogus"}); !isErr || !strings.Contains(text, "invalid status") {
		t.Errorf("update_answer invalid status: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_answer", map[string]any{"event_code": fx.otherCode, "answer_id": answerID, "status": "visible"}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("update_answer cross-event: isErr=%v text=%q", isErr, text)
	}

	// Q&A moderation.
	qaRows, err := db.ListQA(fx.eventID)
	if err != nil || len(qaRows) != 2 {
		t.Fatalf("list qa: %d (%v)", len(qaRows), err)
	}
	var approvedID, pendingID int64
	for _, qa := range qaRows {
		if qa.Status == "approved" {
			approvedID = qa.ID
		} else if qa.Status == "pending" {
			pendingID = qa.ID
		}
	}
	if approvedID == 0 || pendingID == 0 {
		t.Fatalf("fixture qa ids missing: approved=%d pending=%d", approvedID, pendingID)
	}
	out, isErr, text = callMCPTool(t, "update_qa", map[string]any{"event_code": fx.eventCode, "qa_id": approvedID, "status": "hidden"})
	if isErr {
		t.Fatalf("update_qa: %s", text)
	}
	if out["ok"] != true {
		t.Fatalf("update_qa result: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "list_qa", map[string]any{"event_code": fx.eventCode, "status": "hidden"})
	if isErr {
		t.Fatalf("list_qa hidden: %s", text)
	}
	if qa := mcpSlice(t, out["qa"]); len(qa) != 1 || int64(mcpNum(t, qa[0]["id"])) != approvedID {
		t.Fatalf("hidden qa not listed: %+v", qa)
	}
	if _, isErr, text := callMCPTool(t, "update_qa", map[string]any{"event_code": fx.eventCode, "qa_id": pendingID, "status": "bogus"}); !isErr || !strings.Contains(text, "invalid status") {
		t.Errorf("update_qa invalid status: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "update_qa", map[string]any{"event_code": fx.otherCode, "qa_id": pendingID, "status": "approved"}); !isErr || !strings.Contains(text, "does not belong") {
		t.Errorf("update_qa cross-event: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "delete_qa", map[string]any{"event_code": fx.eventCode, "qa_id": pendingID}); isErr {
		t.Fatalf("delete_qa: %s", text)
	}
	if _, err := db.GetQA(pendingID); err == nil {
		t.Fatalf("qa still exists after delete")
	}
	if _, isErr, text := callMCPTool(t, "delete_qa", map[string]any{"event_code": fx.eventCode, "qa_id": pendingID}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("delete_qa missing: isErr=%v text=%q", isErr, text)
	}

	// Recap send with stubbed mailer.
	mm := &mockMailer{}
	oldMailer := mailer
	mailer = mm
	t.Cleanup(func() { mailer = oldMailer })
	out, isErr, text = callMCPTool(t, "send_recap", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("send_recap: %s", text)
	}
	if mcpNum(t, out["sent"]) != 1 || mcpNum(t, out["failed"]) != 0 {
		t.Fatalf("unexpected recap send result: %+v", out)
	}
	if len(mm.sent) != 1 || !strings.HasPrefix(mm.sent[0], "secret-recap@example.com|") {
		t.Fatalf("mailer sent = %v", mm.sent)
	}
	if strings.Contains(text, "secret-recap@example.com") {
		t.Errorf("send_recap output leaked full recipient email: %s", text)
	}

	// Delete recap subscription.
	subs, err := db.ListRecapSubscriptions(fx.eventID)
	if err != nil || len(subs) != 1 {
		t.Fatalf("recap subs: %d (%v)", len(subs), err)
	}
	out, isErr, text = callMCPTool(t, "delete_recap_subscription", map[string]any{"event_code": fx.eventCode, "subscription_id": subs[0].ID})
	if isErr {
		t.Fatalf("delete_recap_subscription: %s", text)
	}
	if out["deleted"] != true {
		t.Fatalf("delete_recap_subscription result: %+v", out)
	}
	if subs, _ := db.ListRecapSubscriptions(fx.eventID); len(subs) != 0 {
		t.Fatalf("recap subscription still exists: %+v", subs)
	}
	if _, isErr, text := callMCPTool(t, "delete_recap_subscription", map[string]any{"event_code": fx.eventCode, "subscription_id": subs[0].ID}); !isErr || !strings.Contains(text, "not found") {
		t.Errorf("delete_recap_subscription missing: isErr=%v text=%q", isErr, text)
	}
}

func TestMCP_SlideDeckPushAndSettingsWrite(t *testing.T) {
	fx := newMCPFixture(t)

	// Live slide control.
	out, isErr, text := callMCPTool(t, "set_live_slide", map[string]any{"event_code": fx.eventCode, "index": 2})
	if isErr {
		t.Fatalf("set_live_slide index: %s", text)
	}
	if out["ok"] != true || mcpNum(t, out["index"]) != 2 {
		t.Fatalf("unexpected set_live_slide result: %+v", out)
	}
	if slide, ok := Broker.GetSlide(fx.eventCode); !ok || slide.Index != 2 {
		t.Fatalf("broker slide = %+v (ok=%v), want index 2", slide, ok)
	}
	out, isErr, text = callMCPTool(t, "set_live_slide", map[string]any{"event_code": fx.eventCode, "action": "next"})
	if isErr {
		t.Fatalf("set_live_slide next: %s", text)
	}
	if mcpNum(t, out["index"]) != 3 {
		t.Fatalf("next slide index = %v, want 3", out["index"])
	}
	if _, isErr, text := callMCPTool(t, "set_live_slide", map[string]any{"event_code": fx.eventCode, "action": "bogus"}); !isErr || !strings.Contains(text, "invalid action") {
		t.Errorf("set_live_slide invalid action: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "set_live_slide", map[string]any{"event_code": fx.eventCode}); !isErr || !strings.Contains(text, "index or action required") {
		t.Errorf("set_live_slide missing args: isErr=%v text=%q", isErr, text)
	}

	// Deck sync.
	out, isErr, text = callMCPTool(t, "sync_deck", map[string]any{
		"event_code": fx.eventCode,
		"deck_slug":  "mcpdeck",
		"slides": []map[string]any{{
			"slide_id":     "s1",
			"position":     1,
			"prompt":       "Deck Question",
			"kind":         "poll",
			"options":      []string{"a", "b"},
			"points_base":  100,
			"show_results": true,
		}},
	})
	if isErr {
		t.Fatalf("sync_deck: %s", text)
	}
	if mcpNum(t, out["created"]) != 1 || mcpNum(t, out["updated"]) != 0 {
		t.Fatalf("unexpected sync_deck result: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "list_questions", map[string]any{"event_code": fx.eventCode})
	if isErr {
		t.Fatalf("list_questions after sync: %s", text)
	}
	foundDeck := false
	for _, q := range mcpSlice(t, out["questions"]) {
		if q["prompt"] == "Deck Question" && q["slide_id"] == "s1" {
			foundDeck = true
		}
	}
	if !foundDeck {
		t.Fatalf("deck question not listed")
	}
	out, isErr, text = callMCPTool(t, "sync_deck", map[string]any{
		"event_code": fx.eventCode,
		"deck_slug":  "mcpdeck",
		"slides": []map[string]any{{
			"slide_id": "s1",
			"position": 1,
			"prompt":   "Deck Question Updated",
			"kind":     "poll",
			"options":  []string{"a", "b"},
		}},
	})
	if isErr {
		t.Fatalf("sync_deck update: %s", text)
	}
	if mcpNum(t, out["updated"]) != 1 || mcpNum(t, out["created"]) != 0 {
		t.Fatalf("unexpected sync_deck update result: %+v", out)
	}
	if _, isErr, text := callMCPTool(t, "sync_deck", map[string]any{"event_code": fx.eventCode, "slides": []map[string]any{}}); !isErr || !strings.Contains(text, "deck_slug is required") {
		t.Errorf("sync_deck missing slug: isErr=%v text=%q", isErr, text)
	}
	if _, isErr, text := callMCPTool(t, "sync_deck", map[string]any{
		"event_code": fx.eventCode,
		"deck_slug":  "mcpdeck",
		"slides":     []map[string]any{{"slide_id": "s2", "prompt": "Bad", "kind": "bogus"}},
	}); !isErr || !strings.Contains(text, "unknown question kind") {
		t.Errorf("sync_deck invalid kind: isErr=%v text=%q", isErr, text)
	}

	// Push register/unregister.
	adminUser, err := db.GetFirstAdminUser()
	if err != nil || adminUser == nil {
		t.Fatalf("admin user: %v", err)
	}
	pushToken := "new-push-token-xyz"
	out, isErr, text = callMCPTool(t, "register_push_token", map[string]any{"token": pushToken, "user_agent": "mcp-test"})
	if isErr {
		t.Fatalf("register_push_token: %s", text)
	}
	if out["ok"] != true || mcpNum(t, out["token_count"]) != 2 {
		t.Fatalf("unexpected register_push_token result: %+v", out)
	}
	if strings.Contains(text, pushToken) {
		t.Errorf("register_push_token output leaked token")
	}
	tokens, err := db.ListFCMTokens(adminUser.ID)
	if err != nil {
		t.Fatalf("list fcm tokens: %v", err)
	}
	foundPush := false
	for _, tok := range tokens {
		if tok.Token == pushToken {
			foundPush = true
		}
	}
	if !foundPush {
		t.Fatalf("registered push token not stored")
	}
	out, isErr, text = callMCPTool(t, "unregister_push_token", map[string]any{"token": pushToken})
	if isErr {
		t.Fatalf("unregister_push_token: %s", text)
	}
	if out["ok"] != true || mcpNum(t, out["removed"]) != 1 {
		t.Fatalf("unexpected unregister_push_token result: %+v", out)
	}
	if strings.Contains(text, pushToken) {
		t.Errorf("unregister_push_token output leaked token")
	}
	if _, isErr, text := callMCPTool(t, "register_push_token", map[string]any{}); !isErr || !strings.Contains(text, "token is required") {
		t.Errorf("register_push_token missing token: isErr=%v text=%q", isErr, text)
	}

	// Safe non-secret settings.
	out, isErr, text = callMCPTool(t, "update_branding_settings", map[string]any{"brand": "MCP Brand"})
	if isErr {
		t.Fatalf("update_branding_settings: %s", text)
	}
	if out["brand"] != "MCP Brand" {
		t.Fatalf("branding result: %+v", out)
	}
	if brand, _ := db.GetBranding(); brand != "MCP Brand" {
		t.Fatalf("stored brand = %q", brand)
	}
	out, isErr, text = callMCPTool(t, "update_analytics_settings", map[string]any{
		"umami_script_url": "https://analytics.example.com/script.js",
		"umami_website_id": "site-1",
		"tracking_enabled": true,
	})
	if isErr {
		t.Fatalf("update_analytics_settings: %s", text)
	}
	if out["tracking_enabled"] != true || out["umami_website_id"] != "site-1" {
		t.Fatalf("analytics result: %+v", out)
	}
	out, isErr, text = callMCPTool(t, "update_filter_settings", map[string]any{"enabled": true, "words": "badword", "action": "reject"})
	if isErr {
		t.Fatalf("update_filter_settings: %s", text)
	}
	if out["enabled"] != true || out["action"] != "reject" || out["words"] != "badword" {
		t.Fatalf("filter result: %+v", out)
	}
	if _, isErr, text := callMCPTool(t, "update_filter_settings", map[string]any{"action": "bogus"}); !isErr || !strings.Contains(text, "invalid action") {
		t.Errorf("update_filter_settings invalid action: isErr=%v text=%q", isErr, text)
	}
	out, isErr, text = callMCPTool(t, "update_recap_settings", map[string]any{"emails": "host@example.com"})
	if isErr {
		t.Fatalf("update_recap_settings: %s", text)
	}
	if out["emails"] != "host@example.com" {
		t.Fatalf("recap settings result: %+v", out)
	}
	if s, err := db.GetRecapSettings(); err != nil || s.Emails != "host@example.com" {
		t.Fatalf("stored recap settings = %+v (%v)", s, err)
	}
	for _, secretKey := range []string{"password", "secret", "headers", "smtp_password"} {
		if strings.Contains(strings.ToLower(text), secretKey) {
			t.Errorf("settings output contains secret field %q: %s", secretKey, text)
		}
	}
}
