package handlers

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"slides/db"
)

const (
	mcpServerName       = "slides"
	mcpServerVersion    = "1.0.0"
	mcpLegacyProtocol   = "2025-11-25"
	mcpMaxRequestBody   = 4 << 20
	mcpDefaultListLimit = 100
	mcpMaxListLimit     = 500
)

// MCPAuth guards /api/mcp with a bearer token from SLIDES_MCP_TOKEN. It is
// intentionally separate from AdminAuth: no session cookie, CSRF token or OIDC
// redirect is accepted here. When SLIDES_MCP_TOKEN is empty the endpoint is
// disabled and every request is rejected.
func MCPAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := os.Getenv("SLIDES_MCP_TOKEN")
		token := ""
		if scheme, rest, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
			token = strings.TrimSpace(rest)
		}
		if expected == "" || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="slides-mcp"`)
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusUnauthorized, rpcResponse{
				JSONRPC: "2.0",
				ID:      rpcNullID,
				Error:   &rpcError{Code: -32001, Message: "unauthorized"},
			})
			return
		}
		next.ServeHTTP(w, r.WithContext(withMCPPrincipal(r.Context(), mcpPrincipal{Admin: true})))
	})
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var rpcNullID = json.RawMessage("null")

// HandleMCP is the HTTP entry point for /api/mcp. It implements JSON-RPC 2.0
// used by MCP Streamable HTTP: POST carries requests and notifications;
// GET/DELETE are not offered (405, as permitted by the spec). Callers must be
// authenticated by MCPAuth first.
func HandleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusMethodNotAllowed, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "method not allowed; use POST"},
		})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxRequestBody+1))
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "failed to read request body"},
		})
		return
	}
	if len(body) > mcpMaxRequestBody {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "request body too large"},
		})
		return
	}

	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "JSON-RPC batch requests are not supported"},
		})
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = rpcNullID
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32600, Message: "invalid JSON-RPC request"},
		})
		return
	}

	w.Header().Set("MCP-Protocol-Version", mcpNegotiateProtocol(req))
	w.Header().Set("Cache-Control", "no-store")

	// JSON-RPC notifications have no id and expect no response body.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rpcErr := dispatchMCP(withMCPHost(r.Context(), r.Host), req)
	if rpcErr != nil {
		writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	writeJSON(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// mcpSupportedLegacyProtocols lists the MCP revisions this server's initialize
// handshake supports.
var mcpSupportedLegacyProtocols = []string{
	"2024-11-05",
	"2025-03-26",
	"2025-06-18",
	"2025-11-25",
}

func mcpSupportedProtocol(version string) bool {
	for _, v := range mcpSupportedLegacyProtocols {
		if version == v {
			return true
		}
	}
	return false
}

func mcpNegotiateProtocol(req rpcRequest) string {
	if req.Method == "initialize" && len(req.Params) > 0 {
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			return params.ProtocolVersion
		}
	}
	return mcpLegacyProtocol
}

func dispatchMCP(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		version := mcpLegacyProtocol
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    mcpServerName,
				"version": mcpServerVersion,
			},
			"instructions": "Admin-scoped access to the Slides meetup database: read events, live state, questions and results, Q&A, leaderboard and end-of-event reports, and manage events, questions, slides, Q&A, presentations, recaps, decks, push registrations and safe settings. Use list_events to discover events (by numeric event_id or code), then get_event_state, get_event_report, get_event_leaderboard, list_questions or list_qa scoped to an event. Write tools require the admin-scoped bearer token.",
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{"tools": mcpToolDefinitions()}, nil

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "tools/call requires a tool name"}
		}
		if !mcpToolExists(params.Name) {
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
		}
		result, err := mcpCallTool(ctx, params.Name, params.Arguments)
		if err != nil {
			return mcpToolErrorResult(err.Error()), nil
		}
		return mcpToolResult(result), nil

	case "notifications/initialized", "notifications/cancelled":
		return map[string]any{}, nil

	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return map[string]any{}, nil
		}
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func mcpToolErrorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

func mcpToolResult(v any) map[string]any {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpToolErrorResult("failed to encode tool result")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(b)}},
		"structuredContent": v,
	}
}

func mcpInputSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpLimitSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"minimum":     1,
		"maximum":     mcpMaxListLimit,
		"description": "Maximum number of items to return (default 100, max 500).",
	}
}

func mcpEventRefSchema() map[string]any {
	return map[string]any{
		"event_id":   map[string]any{"type": "integer", "minimum": 1, "description": "Event ID (from list_events)."},
		"event_code": map[string]any{"type": "string", "description": "Event code (alternative to event_id)."},
	}
}

func mcpEventScopedSchema(extra map[string]any, required ...string) map[string]any {
	props := mcpEventRefSchema()
	for k, v := range extra {
		props[k] = v
	}
	return mcpInputSchema(props, required...)
}

func mcpToolDefinitions() []map[string]any {
	return append([]map[string]any{
		{
			"name":        "list_events",
			"description": "List events with their status, question/QA counters and feature flags. Supports filtering by status and a case-insensitive text match on name or code.",
			"inputSchema": mcpInputSchema(map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"open", "closed", "all"}, "description": "Filter by event status (default all)."},
				"q":      map[string]any{"type": "string", "description": "Case-insensitive substring match on event name or code."},
				"limit":  mcpLimitSchema(),
			}),
		},
		{
			"name":        "get_event_state",
			"description": "Get the current live state of one event: event details, active question with results, Q&A entries, feedback questions, leaderboard and current slide. Read-only (unlike the audience endpoint it does not lock timed questions).",
			"inputSchema": mcpEventScopedSchema(map[string]any{
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "get_event_report",
			"description": "Get the end-of-event report data for one event: summary stats, every question and feedback prompt with tallies/NPS, Q&A entries, leaderboard and current slide info.",
			"inputSchema": mcpEventScopedSchema(map[string]any{
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "get_event_leaderboard",
			"description": "Get the quiz leaderboard (top scorers by points) for one event.",
			"inputSchema": mcpEventScopedSchema(map[string]any{
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_questions",
			"description": "List questions for one event with options, status and aggregate results. Filter by kind, status, mode or feedback flag.",
			"inputSchema": mcpEventScopedSchema(map[string]any{
				"kind": map[string]any{
					"type":        "string",
					"enum":        []string{"poll", "multi", "ranking", "grid2x2", "yesno", "rating", "nps", "open", "wordcloud"},
					"description": "Filter by question kind.",
				},
				"status": map[string]any{
					"type":        "string",
					"enum":        []string{"draft", "live", "locked", "revealed", "closed"},
					"description": "Filter by question status.",
				},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"live", "feedback"},
					"description": "Filter by question mode.",
				},
				"include_feedback": map[string]any{"type": "boolean", "description": "Include feedback questions in the result (default false)."},
				"limit":            mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_qa",
			"description": "List audience Q&A entries for one event, ordered by votes, with optional status filter (pending, approved, answered, hidden).",
			"inputSchema": mcpEventScopedSchema(map[string]any{
				"status": map[string]any{
					"type":        "string",
					"enum":        []string{"pending", "approved", "answered", "hidden"},
					"description": "Filter by moderation status; omit for all statuses.",
				},
				"limit": mcpLimitSchema(),
			}),
		},
	}, mcpWriteToolDefinitions()...)
}

func mcpToolExists(name string) bool {
	for _, t := range mcpToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

func decodeMCPArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	return nil
}

func clampMCPLimit(limit int) int {
	if limit <= 0 {
		return mcpDefaultListLimit
	}
	if limit > mcpMaxListLimit {
		return mcpMaxListLimit
	}
	return limit
}

func mcpTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// resolveMCPEvent looks up an event by id or code. It never returns a raw SQL
// error to the caller so internal details do not leak.
func resolveMCPEvent(eventID int64, eventCode string) (*db.Event, error) {
	code := strings.TrimSpace(eventCode)
	if eventID <= 0 && code == "" {
		return nil, fmt.Errorf("provide event_id or event_code")
	}
	if eventID > 0 {
		ev, err := db.GetEventByID(eventID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && ev == nil) {
			return nil, fmt.Errorf("event %d not found", eventID)
		}
		if err != nil {
			log.Printf("mcp: event lookup by id %d: %v", eventID, err)
			return nil, fmt.Errorf("failed to load event")
		}
		return ev, nil
	}
	ev, err := db.GetEventByCode(code)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && ev == nil) {
		return nil, fmt.Errorf("event %q not found", code)
	}
	if err != nil {
		log.Printf("mcp: event lookup by code %q: %v", code, err)
		return nil, fmt.Errorf("failed to load event")
	}
	return ev, nil
}

func mcpCallTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "list_events":
		return toolMCPListEvents(rawArgs)
	case "get_event_state":
		return toolMCPGetEventState(rawArgs)
	case "get_event_report":
		return toolMCPGetEventReport(rawArgs)
	case "get_event_leaderboard":
		return toolMCPGetEventLeaderboard(rawArgs)
	case "list_questions":
		return toolMCPListQuestions(rawArgs)
	case "list_qa":
		return toolMCPListQA(rawArgs)
	default:
		return mcpCallWriteTool(ctx, name, rawArgs)
	}
}

func toolMCPListEvents(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Status string `json:"status"`
		Q      string `json:"q"`
		Limit  int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	switch status {
	case "", "all":
	case "open", "closed":
	default:
		return nil, fmt.Errorf("status must be open, closed, or all")
	}
	events, err := db.ListEvents()
	if err != nil {
		log.Printf("mcp: list_events: %v", err)
		return nil, fmt.Errorf("failed to list events")
	}
	brand, _ := db.GetBranding()
	q := strings.ToLower(strings.TrimSpace(args.Q))
	filtered := make([]EventDTO, 0, len(events))
	for i := range events {
		ev := &events[i]
		if status != "" && status != "all" && strings.ToLower(ev.Status) != status {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(ev.Name), q) && !strings.Contains(strings.ToLower(ev.Code), q) {
			continue
		}
		filtered = append(filtered, eventDTO(ev, brand))
	}
	total := len(filtered)
	limit := clampMCPLimit(args.Limit)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	return map[string]any{
		"events":        filtered,
		"count":         len(filtered),
		"total_matched": total,
	}, nil
}

func toolMCPGetEventState(rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Limit     int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	limit := clampMCPLimit(args.Limit)
	brand, _ := db.GetBranding()

	state := map[string]any{
		"event":           eventDTO(ev, brand),
		"active_question": nil,
		"qa":              []QADTO{},
		"feedback":        FeedbackDTO{Open: ev.FeedbackOpen, Questions: []QuestionDTO{}},
		"leaderboard":     []db.LeaderboardEntry{},
		"current_slide":   nil,
		"generated_at":    time.Now().UTC().Format(time.RFC3339),
	}

	// Read-only counterpart of buildState: it never activates/locks questions
	// and never creates participant rows.
	if q, err := db.GetActiveQuestion(ev.ID); err == nil && q != nil {
		state["active_question"] = questionDTO(*q, true)
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("mcp: active question %d: %v", ev.ID, err)
	}

	if qaRows, err := db.ListQA(ev.ID); err == nil {
		qa := make([]QADTO, 0, len(qaRows))
		for _, q := range qaRows {
			if len(qa) >= limit {
				break
			}
			qa = append(qa, qaDTO(q))
		}
		state["qa"] = qa
	} else {
		log.Printf("mcp: qa %d: %v", ev.ID, err)
	}

	if fb, err := db.ListFeedbackQuestions(ev.ID); err == nil {
		questions := make([]QuestionDTO, 0, len(fb))
		for _, q := range fb {
			if len(questions) >= limit {
				break
			}
			questions = append(questions, questionDTO(q, false))
		}
		state["feedback"] = FeedbackDTO{Open: ev.FeedbackOpen, Questions: questions}
	} else {
		log.Printf("mcp: feedback %d: %v", ev.ID, err)
	}

	if lb, err := db.GetLeaderboard(ev.ID); err == nil {
		if len(lb) > limit {
			lb = lb[:limit]
		}
		if lb != nil {
			state["leaderboard"] = lb
		}
	} else {
		log.Printf("mcp: leaderboard %d: %v", ev.ID, err)
	}

	if slide, ok := Broker.GetSlide(ev.Code); ok {
		state["current_slide"] = slide
	}

	return state, nil
}

func toolMCPGetEventReport(rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Limit     int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	limit := clampMCPLimit(args.Limit)
	brand, _ := db.GetBranding()

	summary, err := db.EventStats(ev.ID)
	if err != nil {
		log.Printf("mcp: event stats %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load event stats")
	}

	qs, err := db.ListQuestions(ev.ID)
	if err != nil {
		log.Printf("mcp: questions %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load questions")
	}
	fb, err := db.ListFeedbackQuestions(ev.ID)
	if err != nil {
		log.Printf("mcp: feedback questions %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load feedback")
	}
	questions := make([]QuestionDTO, 0, len(qs))
	for _, q := range qs {
		if len(questions) >= limit {
			break
		}
		questions = append(questions, questionDTO(q, true))
	}
	feedback := make([]QuestionDTO, 0, len(fb))
	for _, q := range fb {
		if len(feedback) >= limit {
			break
		}
		feedback = append(feedback, questionDTO(q, true))
	}

	qaRows, err := db.ListQA(ev.ID)
	if err != nil {
		log.Printf("mcp: qa %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load qa")
	}
	qa := make([]QADTO, 0, len(qaRows))
	for _, q := range qaRows {
		if len(qa) >= limit {
			break
		}
		qa = append(qa, qaDTO(q))
	}

	lb, err := db.GetLeaderboard(ev.ID)
	if err != nil {
		log.Printf("mcp: leaderboard %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load leaderboard")
	}
	if lb == nil {
		lb = []db.LeaderboardEntry{}
	}
	if len(lb) > limit {
		lb = lb[:limit]
	}

	report := map[string]any{
		"event":           eventDTO(ev, brand),
		"stats":           eventStatsSummaryDTO(*ev, *summary),
		"questions":       questions,
		"questions_total": len(qs),
		"feedback":        feedback,
		"feedback_total":  len(fb),
		"qa":              qa,
		"qa_total":        len(qaRows),
		"leaderboard":     lb,
		"generated_at":    time.Now().UTC().Format(time.RFC3339),
	}
	if slide, ok := Broker.GetSlide(ev.Code); ok {
		report["current_slide"] = slide
	}
	return report, nil
}

func toolMCPGetEventLeaderboard(rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Limit     int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	lb, err := db.GetLeaderboard(ev.ID)
	if err != nil {
		log.Printf("mcp: leaderboard %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load leaderboard")
	}
	if lb == nil {
		lb = []db.LeaderboardEntry{}
	}
	limit := clampMCPLimit(args.Limit)
	if len(lb) > limit {
		lb = lb[:limit]
	}
	return map[string]any{
		"event": map[string]any{
			"id":   ev.ID,
			"code": ev.Code,
			"name": ev.Name,
		},
		"leaderboard": lb,
		"count":       len(lb),
	}, nil
}

func toolMCPListQuestions(rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID         int64  `json:"event_id"`
		EventCode       string `json:"event_code"`
		Kind            string `json:"kind"`
		Status          string `json:"status"`
		Mode            string `json:"mode"`
		IncludeFeedback bool   `json:"include_feedback"`
		Limit           int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	if kind != "" && !db.ValidQuestionKind(kind) {
		return nil, fmt.Errorf("kind must be one of poll, multi, ranking, grid2x2, yesno, rating, nps, open, wordcloud")
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	switch status {
	case "", "draft", "live", "locked", "revealed", "closed":
	default:
		return nil, fmt.Errorf("status must be draft, live, locked, revealed, or closed")
	}
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	switch mode {
	case "", "live", "feedback":
	default:
		return nil, fmt.Errorf("mode must be live or feedback")
	}

	rows, err := db.ListQuestions(ev.ID)
	if err != nil {
		log.Printf("mcp: list_questions %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load questions")
	}
	all := make([]db.Question, 0, len(rows))
	all = append(all, rows...)
	if args.IncludeFeedback {
		fb, err := db.ListFeedbackQuestions(ev.ID)
		if err != nil {
			log.Printf("mcp: feedback questions %d: %v", ev.ID, err)
			return nil, fmt.Errorf("failed to load feedback")
		}
		all = append(all, fb...)
	}
	matched := make([]QuestionDTO, 0, len(all))
	for i := range all {
		q := all[i]
		if kind != "" && strings.ToLower(q.Kind) != kind {
			continue
		}
		if status != "" && strings.ToLower(q.Status) != status {
			continue
		}
		if mode != "" && strings.ToLower(q.Mode) != mode {
			continue
		}
		matched = append(matched, questionDTO(q, true))
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return map[string]any{
		"event_id":      ev.ID,
		"event_code":    ev.Code,
		"questions":     matched,
		"count":         len(matched),
		"total_matched": total,
	}, nil
}

func toolMCPListQA(rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Status    string `json:"status"`
		Limit     int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	var rows []db.QAQuestion
	if status == "" {
		rows, err = db.ListQA(ev.ID)
	} else {
		switch status {
		case "pending", "approved", "answered", "hidden":
			rows, err = db.ListQA(ev.ID, status)
		default:
			return nil, fmt.Errorf("status must be pending, approved, answered, or hidden")
		}
	}
	if err != nil {
		log.Printf("mcp: list_qa %d: %v", ev.ID, err)
		return nil, fmt.Errorf("failed to load qa")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]QADTO, 0, len(rows))
	for i := range rows {
		out = append(out, qaDTO(rows[i]))
	}
	return map[string]any{
		"event_id":      ev.ID,
		"event_code":    ev.Code,
		"qa":            out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}
