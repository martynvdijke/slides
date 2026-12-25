package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"slides/db"
)

// ── MCP principal / request context ──

type mcpPrincipal struct {
	Admin bool
}

type mcpPrincipalKey struct{}

type mcpHostKey struct{}

func withMCPPrincipal(ctx context.Context, p mcpPrincipal) context.Context {
	return context.WithValue(ctx, mcpPrincipalKey{}, p)
}

func withMCPHost(ctx context.Context, host string) context.Context {
	return context.WithValue(ctx, mcpHostKey{}, host)
}

func requireMCPAdmin(ctx context.Context) error {
	p, ok := ctx.Value(mcpPrincipalKey{}).(mcpPrincipal)
	if !ok || !p.Admin {
		return fmt.Errorf("admin role required")
	}
	return nil
}

// ── tool schemas ──

func mcpEventRefProps() map[string]any {
	return map[string]any{
		"event_id":   map[string]any{"type": "integer", "minimum": 1, "description": "Event ID (from list_events)."},
		"event_code": map[string]any{"type": "string", "description": "Event code (alternative to event_id)."},
	}
}

func mcpWriteEventScopedSchema(extra map[string]any, required ...string) map[string]any {
	props := mcpEventRefProps()
	for k, v := range extra {
		props[k] = v
	}
	return mcpInputSchema(props, required...)
}

func mcpQuestionIDProp() map[string]any {
	return map[string]any{"type": "integer", "minimum": 1, "description": "Question ID."}
}

func mcpWriteToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "create_event",
			"description": "Create a new event. The event code is generated from the name when omitted.",
			"inputSchema": mcpInputSchema(map[string]any{
				"name":        map[string]any{"type": "string", "description": "Event name."},
				"code":        map[string]any{"type": "string", "description": "Optional event code; generated when omitted or already taken."},
				"description": map[string]any{"type": "string", "description": "Event description."},
				"event_date":  map[string]any{"type": "string", "description": "Event date (YYYY-MM-DD)."},
			}, "name"),
		},
		{
			"name":        "update_event",
			"description": "Update an event's fields. Only supplied fields are changed.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"name":                map[string]any{"type": "string"},
				"code":                map[string]any{"type": "string"},
				"description":         map[string]any{"type": "string"},
				"event_date":          map[string]any{"type": "string"},
				"status":              map[string]any{"type": "string", "enum": []string{"draft", "live", "closed", "open"}},
				"feedback_open":       map[string]any{"type": "boolean"},
				"qa_slow_mode_s":      map[string]any{"type": "integer", "minimum": 0, "maximum": 3600},
				"results_published":   map[string]any{"type": "boolean"},
				"feature_live":        map[string]any{"type": "boolean"},
				"feature_qa":          map[string]any{"type": "boolean"},
				"feature_slides":      map[string]any{"type": "boolean"},
				"feature_feedback":    map[string]any{"type": "boolean"},
				"feature_leaderboard": map[string]any{"type": "boolean"},
			}),
		},
		{
			"name":        "delete_event",
			"description": "Delete an event and its dependent data.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{}),
		},
		{
			"name":        "clone_event",
			"description": "Clone an event, its questions and settings into a new event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"name": map[string]any{"type": "string", "description": "Name for the cloned event (defaults to the source name)."},
			}),
		},
		{
			"name":        "create_question",
			"description": "Create a question (or feedback prompt) for an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"kind":          map[string]any{"type": "string", "enum": []string{"poll", "multi", "ranking", "grid2x2", "yesno", "rating", "nps", "open", "wordcloud"}},
				"mode":          map[string]any{"type": "string", "enum": []string{"live", "feedback"}},
				"prompt":        map[string]any{"type": "string"},
				"options":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"position":      map[string]any{"type": "integer", "minimum": 0},
				"show_results":  map[string]any{"type": "boolean"},
				"is_feedback":   map[string]any{"type": "boolean"},
				"media_url":     map[string]any{"type": "string"},
				"media_type":    map[string]any{"type": "string", "enum": []string{"image", "video"}},
				"correct_index": map[string]any{"type": "integer", "minimum": 0},
				"points_base":   map[string]any{"type": "integer", "minimum": 0, "maximum": 10000},
				"duration_sec":  map[string]any{"type": "integer", "minimum": 0, "maximum": 180},
				"auto_close":    map[string]any{"type": "boolean"},
				"auto_reveal":   map[string]any{"type": "boolean"},
				"time_limit_s":  map[string]any{"type": "integer", "minimum": 0},
			}, "prompt"),
		},
		{
			"name":        "update_question",
			"description": "Update a question's fields. Only supplied fields are changed.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"question_id":         mcpQuestionIDProp(),
				"prompt":              map[string]any{"type": "string"},
				"kind":                map[string]any{"type": "string", "enum": []string{"poll", "multi", "ranking", "grid2x2", "yesno", "rating", "nps", "open", "wordcloud"}},
				"mode":                map[string]any{"type": "string", "enum": []string{"live", "feedback"}},
				"options":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"position":            map[string]any{"type": "integer", "minimum": 0},
				"status":              map[string]any{"type": "string", "enum": []string{"draft", "live", "locked", "revealed", "closed"}},
				"show_results":        map[string]any{"type": "boolean"},
				"is_feedback":         map[string]any{"type": "boolean"},
				"media_url":           map[string]any{"type": "string"},
				"media_type":          map[string]any{"type": "string", "enum": []string{"image", "video"}},
				"correct_index":       map[string]any{"type": "integer", "minimum": 0},
				"clear_correct_index": map[string]any{"type": "boolean", "description": "Clear the stored correct answer."},
				"points_base":         map[string]any{"type": "integer", "minimum": 0, "maximum": 10000},
				"duration_sec":        map[string]any{"type": "integer", "minimum": 0, "maximum": 180},
				"auto_close":          map[string]any{"type": "boolean"},
				"auto_reveal":         map[string]any{"type": "boolean"},
				"time_limit_s":        map[string]any{"type": "integer", "minimum": 0},
			}, "question_id"),
		},
		{
			"name":        "delete_question",
			"description": "Delete a question from an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"question_id": mcpQuestionIDProp(),
			}, "question_id"),
		},
		{
			"name":        "upload_question_media",
			"description": "Upload an image or video for a question prompt. Provide base64-encoded file bytes.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"filename":       map[string]any{"type": "string", "description": "Original file name including extension."},
				"content_base64": map[string]any{"type": "string", "description": "Base64-encoded file content."},
			}, "filename", "content_base64"),
		},
		{
			"name":        "activate_question",
			"description": "Activate a question for an event, optionally overriding its duration.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"question_id":  mcpQuestionIDProp(),
				"duration_sec": map[string]any{"type": "integer", "minimum": 0, "maximum": 180},
			}, "question_id"),
		},
		{
			"name":        "close_question",
			"description": "Close a question.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"question_id": mcpQuestionIDProp(),
			}, "question_id"),
		},
		{
			"name":        "reorder_questions",
			"description": "Reorder an event's questions using the complete ordered list of question IDs.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"order": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
			}, "order"),
		},
		{
			"name":        "next_question",
			"description": "Advance to the next queued question, or skip the current live question.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"skip": map[string]any{"type": "boolean", "description": "Skip the current live question instead of advancing."},
			}),
		},
		{
			"name":        "reveal_question",
			"description": "Reveal a locked or live question's results.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"question_id": mcpQuestionIDProp(),
			}, "question_id"),
		},
		{
			"name":        "set_podium",
			"description": "Show or hide the podium screen for an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"show": map[string]any{"type": "boolean"},
			}, "show"),
		},
		{
			"name":        "set_live_slide",
			"description": "Set the live slide for an event by index or move next/previous.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"index":  map[string]any{"type": "integer", "minimum": 1},
				"action": map[string]any{"type": "string", "enum": []string{"next", "prev"}},
			}),
		},
		{
			"name":        "update_answer",
			"description": "Change an answer's moderation visibility (visible, flagged or hidden).",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"answer_id": map[string]any{"type": "integer", "minimum": 1},
				"status":    map[string]any{"type": "string", "enum": []string{"visible", "flagged", "hidden"}},
			}, "answer_id", "status"),
		},
		{
			"name":        "update_qa",
			"description": "Update a Q&A entry's moderation status (approved, hidden or answered).",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"qa_id":  map[string]any{"type": "integer", "minimum": 1},
				"status": map[string]any{"type": "string", "enum": []string{"approved", "hidden", "answered"}},
			}, "qa_id", "status"),
		},
		{
			"name":        "delete_qa",
			"description": "Delete a Q&A entry from an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"qa_id": map[string]any{"type": "integer", "minimum": 1},
			}, "qa_id"),
		},
		{
			"name":        "upload_presentation",
			"description": "Upload a presentation file for an event. Provide base64-encoded file bytes.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"title":          map[string]any{"type": "string"},
				"speaker":        map[string]any{"type": "string"},
				"filename":       map[string]any{"type": "string", "description": "Original file name including extension."},
				"content_base64": map[string]any{"type": "string", "description": "Base64-encoded file content."},
			}, "filename", "content_base64"),
		},
		{
			"name":        "delete_presentation",
			"description": "Delete a presentation from an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"presentation_id": map[string]any{"type": "integer", "minimum": 1},
			}, "presentation_id"),
		},
		{
			"name":        "send_recap",
			"description": "Email the event recap to all resolved recipients (attendee opt-ins, host list and admin emails).",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{}),
		},
		{
			"name":        "delete_recap_subscription",
			"description": "Remove one attendee's recap email opt-in from an event.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"subscription_id": map[string]any{"type": "integer", "minimum": 1},
			}, "subscription_id"),
		},
		{
			"name":        "sync_deck",
			"description": "Synchronize an event's questions with a deck definition.",
			"inputSchema": mcpWriteEventScopedSchema(map[string]any{
				"deck_slug": map[string]any{"type": "string"},
				"slides": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"slide_id":      map[string]any{"type": "string"},
							"position":      map[string]any{"type": "integer"},
							"prompt":        map[string]any{"type": "string"},
							"kind":          map[string]any{"type": "string"},
							"options":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"points_base":   map[string]any{"type": "integer"},
							"correct_index": map[string]any{"type": "integer"},
							"duration_sec":  map[string]any{"type": "integer"},
							"time_limit_s":  map[string]any{"type": "integer"},
							"media_url":     map[string]any{"type": "string"},
							"media_type":    map[string]any{"type": "string"},
							"show_results":  map[string]any{"type": "boolean"},
							"activate":      map[string]any{"type": "string"},
						},
						"additionalProperties": false,
					},
				},
			}, "deck_slug", "slides"),
		},
		{
			"name":        "register_push_token",
			"description": "Register a browser push (FCM) token for the admin operator account.",
			"inputSchema": mcpInputSchema(map[string]any{
				"token":      map[string]any{"type": "string", "description": "FCM registration token."},
				"user_agent": map[string]any{"type": "string"},
			}, "token"),
		},
		{
			"name":        "unregister_push_token",
			"description": "Remove a browser push (FCM) token from the admin operator account.",
			"inputSchema": mcpInputSchema(map[string]any{
				"token": map[string]any{"type": "string", "description": "FCM registration token."},
			}, "token"),
		},
		{
			"name":        "update_branding_settings",
			"description": "Update the public event branding label.",
			"inputSchema": mcpInputSchema(map[string]any{
				"brand": map[string]any{"type": "string"},
			}, "brand"),
		},
		{
			"name":        "update_analytics_settings",
			"description": "Update the non-secret public analytics settings (Umami script URL, website ID, tracking toggle).",
			"inputSchema": mcpInputSchema(map[string]any{
				"umami_script_url": map[string]any{"type": "string"},
				"umami_website_id": map[string]any{"type": "string"},
				"tracking_enabled": map[string]any{"type": "boolean"},
			}),
		},
		{
			"name":        "update_filter_settings",
			"description": "Update the content filter configuration (enabled, blocked words, action flag/reject).",
			"inputSchema": mcpInputSchema(map[string]any{
				"enabled": map[string]any{"type": "boolean"},
				"words":   map[string]any{"type": "string"},
				"action":  map[string]any{"type": "string", "enum": []string{"flag", "reject"}},
			}),
		},
		{
			"name":        "update_recap_settings",
			"description": "Update the host recap recipient email list (non-secret).",
			"inputSchema": mcpInputSchema(map[string]any{
				"emails": map[string]any{"type": "string"},
			}),
		},
	}
}

func mcpWriteToolExists(name string) bool {
	for _, t := range mcpWriteToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

// ── argument decoding ──

func decodeMCPWriteArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("invalid tool arguments: unexpected trailing data")
	}
	return nil
}

// ── internal admin handler invocation ──

type mcpRecorder struct {
	code   int
	header http.Header
	buf    bytes.Buffer
}

func (r *mcpRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *mcpRecorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}

func (r *mcpRecorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.buf.Write(b)
}

func mcpAdminUser() (*db.User, error) {
	u, err := db.GetFirstAdminUser()
	if err != nil || u == nil {
		return nil, fmt.Errorf("admin user not found; complete setup first")
	}
	return u, nil
}

// invokeMCPAdminHandler runs an existing admin HTTP handler with a synthetic
// request carrying the same path values, JSON/multipart body and admin user
// context the REST route would have. It returns the decoded JSON response.
func invokeMCPAdminHandler(ctx context.Context, admin *db.User, h http.HandlerFunc, method, path, contentType string, body []byte, pathVals map[string]string) (any, int, error) {
	if admin != nil {
		ctx = withUser(ctx, admin)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, path, reader)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to build request")
	}
	if host, ok := ctx.Value(mcpHostKey{}).(string); ok && strings.TrimSpace(host) != "" {
		req.Host = host
	} else {
		req.Host = "localhost"
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range pathVals {
		req.SetPathValue(k, v)
	}
	rec := &mcpRecorder{}
	h(rec, req)
	status := rec.code
	if status == 0 {
		status = http.StatusOK
	}
	if status < 200 || status >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(rec.buf.Bytes(), &e) == nil && strings.TrimSpace(e.Error) != "" {
			return nil, status, fmt.Errorf("%s", e.Error)
		}
		return nil, status, fmt.Errorf("request failed with status %d", status)
	}
	if len(bytes.TrimSpace(rec.buf.Bytes())) == 0 {
		return map[string]any{"ok": true}, status, nil
	}
	var out any
	if err := json.Unmarshal(rec.buf.Bytes(), &out); err != nil {
		return nil, status, fmt.Errorf("failed to decode handler response")
	}
	return out, status, nil
}

func invokeMCPAdminJSON(ctx context.Context, admin *db.User, h http.HandlerFunc, method, path string, payload any, pathVals map[string]string) (any, error) {
	var body []byte
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("failed to encode request")
		}
		body = b
	}
	out, _, err := invokeMCPAdminHandler(ctx, admin, h, method, path, "application/json", body, pathVals)
	return out, err
}

func mcpEventPath(ev *db.Event, suffix string) string {
	return fmt.Sprintf("/api/admin/events/%d%s", ev.ID, suffix)
}

// ── write tool dispatch ──

func mcpCallWriteTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	if !mcpWriteToolExists(name) {
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
	if err := requireMCPAdmin(ctx); err != nil {
		return nil, err
	}
	switch name {
	case "create_event":
		return toolMCPCreateEvent(ctx, rawArgs)
	case "update_event":
		return toolMCPUpdateEvent(ctx, rawArgs)
	case "delete_event":
		return toolMCPDeleteEvent(ctx, rawArgs)
	case "clone_event":
		return toolMCPCloneEvent(ctx, rawArgs)
	case "create_question":
		return toolMCPCreateQuestion(ctx, rawArgs)
	case "update_question":
		return toolMCPUpdateQuestion(ctx, rawArgs)
	case "delete_question":
		return toolMCPDeleteQuestion(ctx, rawArgs)
	case "upload_question_media":
		return toolMCPUploadQuestionMedia(ctx, rawArgs)
	case "activate_question":
		return toolMCPActivateQuestion(ctx, rawArgs)
	case "close_question":
		return toolMCPCloseQuestion(ctx, rawArgs)
	case "reorder_questions":
		return toolMCPReorderQuestions(ctx, rawArgs)
	case "next_question":
		return toolMCPNextQuestion(ctx, rawArgs)
	case "reveal_question":
		return toolMCPRevealQuestion(ctx, rawArgs)
	case "set_podium":
		return toolMCPSetPodium(ctx, rawArgs)
	case "set_live_slide":
		return toolMCPSetLiveSlide(ctx, rawArgs)
	case "update_answer":
		return toolMCPUpdateAnswer(ctx, rawArgs)
	case "update_qa":
		return toolMCPUpdateQA(ctx, rawArgs)
	case "delete_qa":
		return toolMCPDeleteQA(ctx, rawArgs)
	case "upload_presentation":
		return toolMCPUploadPresentation(ctx, rawArgs)
	case "delete_presentation":
		return toolMCPDeletePresentation(ctx, rawArgs)
	case "send_recap":
		return toolMCPSendRecap(ctx, rawArgs)
	case "delete_recap_subscription":
		return toolMCPDeleteRecapSubscription(ctx, rawArgs)
	case "sync_deck":
		return toolMCPSyncDeck(ctx, rawArgs)
	case "register_push_token":
		return toolMCPRegisterPushToken(ctx, rawArgs)
	case "unregister_push_token":
		return toolMCPUnregisterPushToken(ctx, rawArgs)
	case "update_branding_settings":
		return toolMCPUpdateBrandingSettings(ctx, rawArgs)
	case "update_analytics_settings":
		return toolMCPUpdateAnalyticsSettings(ctx, rawArgs)
	case "update_filter_settings":
		return toolMCPUpdateFilterSettings(ctx, rawArgs)
	case "update_recap_settings":
		return toolMCPUpdateRecapSettings(ctx, rawArgs)
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

// ── events ──

func toolMCPCreateEvent(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Name        string `json:"name"`
		Code        string `json:"code"`
		Description string `json:"description"`
		EventDate   string `json:"event_date"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Name) == "" {
		return nil, fmt.Errorf("name is required")
	}
	return invokeMCPAdminJSON(ctx, nil, AdminCreateEvent, http.MethodPost, "/api/admin/events", args, nil)
}

func toolMCPUpdateEvent(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID            int64   `json:"event_id"`
		EventCode          string  `json:"event_code"`
		Name               *string `json:"name"`
		Code               *string `json:"code"`
		Description        *string `json:"description"`
		EventDate          *string `json:"event_date"`
		Status             *string `json:"status"`
		FeedbackOpen       *bool   `json:"feedback_open"`
		QASlowModeS        *int    `json:"qa_slow_mode_s"`
		ResultsPublished   *bool   `json:"results_published"`
		FeatureLive        *bool   `json:"feature_live"`
		FeatureQA          *bool   `json:"feature_qa"`
		FeatureSlides      *bool   `json:"feature_slides"`
		FeatureFeedback    *bool   `json:"feature_feedback"`
		FeatureLeaderboard *bool   `json:"feature_leaderboard"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if args.Name != nil {
		fields["name"] = *args.Name
	}
	if args.Code != nil {
		fields["code"] = *args.Code
	}
	if args.Description != nil {
		fields["description"] = *args.Description
	}
	if args.EventDate != nil {
		fields["event_date"] = *args.EventDate
	}
	if args.Status != nil {
		fields["status"] = *args.Status
	}
	if args.FeedbackOpen != nil {
		fields["feedback_open"] = *args.FeedbackOpen
	}
	if args.QASlowModeS != nil {
		fields["qa_slow_mode_s"] = *args.QASlowModeS
	}
	if args.ResultsPublished != nil {
		fields["results_published"] = *args.ResultsPublished
	}
	if args.FeatureLive != nil {
		fields["feature_live"] = *args.FeatureLive
	}
	if args.FeatureQA != nil {
		fields["feature_qa"] = *args.FeatureQA
	}
	if args.FeatureSlides != nil {
		fields["feature_slides"] = *args.FeatureSlides
	}
	if args.FeatureFeedback != nil {
		fields["feature_feedback"] = *args.FeatureFeedback
	}
	if args.FeatureLeaderboard != nil {
		fields["feature_leaderboard"] = *args.FeatureLeaderboard
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("no fields to update")
	}
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateEvent, http.MethodPatch, mcpEventPath(ev, ""), fields, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

func toolMCPDeleteEvent(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	if _, err := invokeMCPAdminJSON(ctx, nil, AdminDeleteEvent, http.MethodDelete, mcpEventPath(ev, ""), nil, map[string]string{"id": fmt.Sprintf("%d", ev.ID)}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": true, "event_id": ev.ID}, nil
}

func toolMCPCloneEvent(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Name      string `json:"name"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"name": args.Name}
	return invokeMCPAdminJSON(ctx, nil, AdminCloneEvent, http.MethodPost, mcpEventPath(ev, "/clone"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

// ── questions ──

func toolMCPCreateQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID      int64    `json:"event_id"`
		EventCode    string   `json:"event_code"`
		Kind         string   `json:"kind"`
		Mode         string   `json:"mode"`
		Prompt       string   `json:"prompt"`
		Options      []string `json:"options"`
		Position     int      `json:"position"`
		ShowResults  *bool    `json:"show_results"`
		IsFeedback   *bool    `json:"is_feedback"`
		MediaURL     string   `json:"media_url"`
		MediaType    string   `json:"media_type"`
		CorrectIndex *int     `json:"correct_index"`
		PointsBase   *int     `json:"points_base"`
		DurationSec  *int     `json:"duration_sec"`
		AutoClose    *bool    `json:"auto_close"`
		AutoReveal   *bool    `json:"auto_reveal"`
		TimeLimitS   *int     `json:"time_limit_s"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	body := map[string]any{
		"kind":       args.Kind,
		"mode":       args.Mode,
		"prompt":     args.Prompt,
		"options":    args.Options,
		"position":   args.Position,
		"media_url":  args.MediaURL,
		"media_type": args.MediaType,
	}
	if args.ShowResults != nil {
		body["show_results"] = *args.ShowResults
	}
	if args.IsFeedback != nil {
		body["is_feedback"] = *args.IsFeedback
	}
	if args.CorrectIndex != nil {
		body["correct_index"] = *args.CorrectIndex
	}
	if args.PointsBase != nil {
		body["points_base"] = *args.PointsBase
	}
	if args.DurationSec != nil {
		body["duration_sec"] = *args.DurationSec
	}
	if args.AutoClose != nil {
		body["auto_close"] = *args.AutoClose
	}
	if args.AutoReveal != nil {
		body["auto_reveal"] = *args.AutoReveal
	}
	if args.TimeLimitS != nil {
		body["time_limit_s"] = *args.TimeLimitS
	}
	return invokeMCPAdminJSON(ctx, nil, AdminCreateQuestion, http.MethodPost, mcpEventPath(ev, "/questions"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

func toolMCPUpdateQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID           int64     `json:"event_id"`
		EventCode         string    `json:"event_code"`
		QuestionID        int64     `json:"question_id"`
		Prompt            *string   `json:"prompt"`
		Kind              *string   `json:"kind"`
		Mode              *string   `json:"mode"`
		Options           *[]string `json:"options"`
		Position          *int      `json:"position"`
		Status            *string   `json:"status"`
		ShowResults       *bool     `json:"show_results"`
		IsFeedback        *bool     `json:"is_feedback"`
		MediaURL          *string   `json:"media_url"`
		MediaType         *string   `json:"media_type"`
		CorrectIndex      *int      `json:"correct_index"`
		ClearCorrectIndex bool      `json:"clear_correct_index"`
		PointsBase        *int      `json:"points_base"`
		DurationSec       *int      `json:"duration_sec"`
		AutoClose         *bool     `json:"auto_close"`
		AutoReveal        *bool     `json:"auto_reveal"`
		TimeLimitS        *int      `json:"time_limit_s"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QuestionID <= 0 {
		return nil, fmt.Errorf("question_id is required")
	}
	if args.ClearCorrectIndex && args.CorrectIndex != nil {
		return nil, fmt.Errorf("provide correct_index or clear_correct_index, not both")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if args.Prompt != nil {
		fields["prompt"] = *args.Prompt
	}
	if args.Kind != nil {
		fields["kind"] = *args.Kind
	}
	if args.Mode != nil {
		fields["mode"] = *args.Mode
	}
	if args.Options != nil {
		fields["options"] = *args.Options
	}
	if args.Position != nil {
		fields["position"] = *args.Position
	}
	if args.Status != nil {
		fields["status"] = *args.Status
	}
	if args.ShowResults != nil {
		fields["show_results"] = *args.ShowResults
	}
	if args.IsFeedback != nil {
		fields["is_feedback"] = *args.IsFeedback
	}
	if args.MediaURL != nil {
		fields["media_url"] = *args.MediaURL
	}
	if args.MediaType != nil {
		fields["media_type"] = *args.MediaType
	}
	if args.ClearCorrectIndex {
		fields["correct_index"] = nil
	} else if args.CorrectIndex != nil {
		fields["correct_index"] = *args.CorrectIndex
	}
	if args.PointsBase != nil {
		fields["points_base"] = *args.PointsBase
	}
	if args.DurationSec != nil {
		fields["duration_sec"] = *args.DurationSec
	}
	if args.AutoClose != nil {
		fields["auto_close"] = *args.AutoClose
	}
	if args.AutoReveal != nil {
		fields["auto_reveal"] = *args.AutoReveal
	}
	if args.TimeLimitS != nil {
		fields["time_limit_s"] = *args.TimeLimitS
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("no fields to update")
	}
	path := mcpEventPath(ev, fmt.Sprintf("/questions/%d", args.QuestionID))
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateQuestion, http.MethodPatch, path, fields, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QuestionID),
	})
}

func toolMCPDeleteQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID    int64  `json:"event_id"`
		EventCode  string `json:"event_code"`
		QuestionID int64  `json:"question_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QuestionID <= 0 {
		return nil, fmt.Errorf("question_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/questions/%d", args.QuestionID))
	if _, err := invokeMCPAdminJSON(ctx, nil, AdminDeleteQuestion, http.MethodDelete, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QuestionID),
	}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": true, "question_id": args.QuestionID}, nil
}

func toolMCPUploadQuestionMedia(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID       int64  `json:"event_id"`
		EventCode     string `json:"event_code"`
		Filename      string `json:"filename"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		return nil, fmt.Errorf("filename is required")
	}
	data, err := decodeMCPBase64(args.ContentBase64)
	if err != nil {
		return nil, err
	}
	if len(data) > maxVideoMediaBytes {
		return nil, fmt.Errorf("media upload is too large")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	if _, err := fw.Write(data); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	out, _, err := invokeMCPAdminHandler(ctx, nil, AdminUploadQuestionMedia, http.MethodPost, mcpEventPath(ev, "/questions/media"), mw.FormDataContentType(), buf.Bytes(), map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
	return out, err
}

func toolMCPActivateQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID     int64  `json:"event_id"`
		EventCode   string `json:"event_code"`
		QuestionID  int64  `json:"question_id"`
		DurationSec *int   `json:"duration_sec"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QuestionID <= 0 {
		return nil, fmt.Errorf("question_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	var body any
	if args.DurationSec != nil {
		body = map[string]any{"duration_sec": *args.DurationSec}
	}
	path := mcpEventPath(ev, fmt.Sprintf("/questions/%d/activate", args.QuestionID))
	return invokeMCPAdminJSON(ctx, nil, AdminActivateQuestion, http.MethodPost, path, body, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QuestionID),
	})
}

func toolMCPCloseQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID    int64  `json:"event_id"`
		EventCode  string `json:"event_code"`
		QuestionID int64  `json:"question_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QuestionID <= 0 {
		return nil, fmt.Errorf("question_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/questions/%d/close", args.QuestionID))
	return invokeMCPAdminJSON(ctx, nil, AdminCloseQuestion, http.MethodPost, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QuestionID),
	})
}

func toolMCPReorderQuestions(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64   `json:"event_id"`
		EventCode string  `json:"event_code"`
		Order     []int64 `json:"order"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Order == nil {
		return nil, fmt.Errorf("order is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"order": args.Order}
	return invokeMCPAdminJSON(ctx, nil, AdminReorderQuestions, http.MethodPost, mcpEventPath(ev, "/questions/reorder"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

func toolMCPNextQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Skip      *bool  `json:"skip"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	var body any
	if args.Skip != nil {
		body = map[string]any{"skip": *args.Skip}
	}
	return invokeMCPAdminJSON(ctx, nil, AdminNextQuestion, http.MethodPost, mcpEventPath(ev, "/questions/next"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

func toolMCPRevealQuestion(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID    int64  `json:"event_id"`
		EventCode  string `json:"event_code"`
		QuestionID int64  `json:"question_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QuestionID <= 0 {
		return nil, fmt.Errorf("question_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/questions/%d/reveal", args.QuestionID))
	return invokeMCPAdminJSON(ctx, nil, AdminRevealQuestion, http.MethodPost, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QuestionID),
	})
}

func toolMCPSetPodium(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Show      *bool  `json:"show"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Show == nil {
		return nil, fmt.Errorf("show is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"show": *args.Show}
	return invokeMCPAdminJSON(ctx, nil, AdminSetPodium, http.MethodPost, mcpEventPath(ev, "/podium"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

// ── live slide ──

func toolMCPSetLiveSlide(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		Index     *int   `json:"index"`
		Action    string `json:"action"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Index == nil && strings.TrimSpace(args.Action) == "" {
		return nil, fmt.Errorf("index or action required")
	}
	if args.Index != nil && strings.TrimSpace(args.Action) != "" {
		return nil, fmt.Errorf("provide index or action, not both")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if args.Index != nil {
		body["index"] = *args.Index
	}
	if args.Action != "" {
		body["action"] = args.Action
	}
	return invokeMCPAdminJSON(ctx, nil, AdminSlideControl, http.MethodPost, mcpEventPath(ev, "/slide"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

// ── answers & Q&A ──

func toolMCPUpdateAnswer(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		AnswerID  int64  `json:"answer_id"`
		Status    string `json:"status"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.AnswerID <= 0 {
		return nil, fmt.Errorf("answer_id is required")
	}
	if args.Status == "" {
		return nil, fmt.Errorf("status is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/answers/%d", args.AnswerID))
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateAnswer, http.MethodPatch, path, map[string]any{"status": args.Status}, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"aid": fmt.Sprintf("%d", args.AnswerID),
	})
}

func toolMCPUpdateQA(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		QAID      int64  `json:"qa_id"`
		Status    string `json:"status"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QAID <= 0 {
		return nil, fmt.Errorf("qa_id is required")
	}
	if args.Status == "" {
		return nil, fmt.Errorf("status is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	qa, err := db.GetQA(args.QAID)
	if err != nil || qa == nil {
		return nil, fmt.Errorf("qa entry not found")
	}
	if qa.EventID != ev.ID {
		return nil, fmt.Errorf("qa entry does not belong to event")
	}
	path := mcpEventPath(ev, fmt.Sprintf("/qa/%d", args.QAID))
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateQA, http.MethodPatch, path, map[string]any{"status": args.Status}, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QAID),
	})
}

func toolMCPDeleteQA(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
		QAID      int64  `json:"qa_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.QAID <= 0 {
		return nil, fmt.Errorf("qa_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	qa, err := db.GetQA(args.QAID)
	if err != nil || qa == nil {
		return nil, fmt.Errorf("qa entry not found")
	}
	if qa.EventID != ev.ID {
		return nil, fmt.Errorf("qa entry does not belong to event")
	}
	path := mcpEventPath(ev, fmt.Sprintf("/qa/%d", args.QAID))
	if _, err := invokeMCPAdminJSON(ctx, nil, AdminDeleteQA, http.MethodDelete, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"qid": fmt.Sprintf("%d", args.QAID),
	}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": true, "qa_id": args.QAID}, nil
}

// ── presentations ──

func toolMCPUploadPresentation(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID       int64  `json:"event_id"`
		EventCode     string `json:"event_code"`
		Title         string `json:"title"`
		Speaker       string `json:"speaker"`
		Filename      string `json:"filename"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		return nil, fmt.Errorf("filename is required")
	}
	data, err := decodeMCPBase64(args.ContentBase64)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("title", args.Title); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	if err := mw.WriteField("speaker", args.Speaker); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	if _, err := fw.Write(data); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("failed to build upload")
	}
	out, _, err := invokeMCPAdminHandler(ctx, nil, AdminUploadPresentation, http.MethodPost, mcpEventPath(ev, "/presentations"), mw.FormDataContentType(), buf.Bytes(), map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
	return out, err
}

func toolMCPDeletePresentation(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID        int64  `json:"event_id"`
		EventCode      string `json:"event_code"`
		PresentationID int64  `json:"presentation_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.PresentationID <= 0 {
		return nil, fmt.Errorf("presentation_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/presentations/%d", args.PresentationID))
	if _, err := invokeMCPAdminJSON(ctx, nil, AdminDeletePresentation, http.MethodDelete, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"pid": fmt.Sprintf("%d", args.PresentationID),
	}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": true, "presentation_id": args.PresentationID}, nil
}

// ── recap ──

func toolMCPSendRecap(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64  `json:"event_id"`
		EventCode string `json:"event_code"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	out, err := invokeMCPAdminJSON(ctx, nil, AdminSendRecap, http.MethodPost, mcpEventPath(ev, "/recap/send"), nil, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
	if err != nil {
		return nil, err
	}
	return redactRecapResult(out), nil
}

// redactRecapResult masks recipient addresses in the per-recipient send
// results so the MCP response does not expose attendee email addresses.
func redactRecapResult(out any) any {
	m, ok := out.(map[string]any)
	if !ok {
		return out
	}
	results, ok := m["results"].([]any)
	if !ok {
		return out
	}
	for _, item := range results {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if email, ok := row["email"].(string); ok && email != "" {
			row["email"] = maskMCPEmail(email)
		}
	}
	return m
}

func maskMCPEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return "***"
	}
	return email[:1] + "***@" + email[at+1:]
}

func toolMCPDeleteRecapSubscription(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID        int64  `json:"event_id"`
		EventCode      string `json:"event_code"`
		SubscriptionID int64  `json:"subscription_id"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.SubscriptionID <= 0 {
		return nil, fmt.Errorf("subscription_id is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	path := mcpEventPath(ev, fmt.Sprintf("/recap/%d", args.SubscriptionID))
	if _, err := invokeMCPAdminJSON(ctx, nil, AdminDeleteRecapSubscription, http.MethodDelete, path, nil, map[string]string{
		"id":  fmt.Sprintf("%d", ev.ID),
		"sid": fmt.Sprintf("%d", args.SubscriptionID),
	}); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "deleted": true, "subscription_id": args.SubscriptionID}, nil
}

// ── deck sync ──

func toolMCPSyncDeck(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		EventID   int64          `json:"event_id"`
		EventCode string         `json:"event_code"`
		DeckSlug  string         `json:"deck_slug"`
		Slides    []db.DeckSlide `json:"slides"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.DeckSlug) == "" {
		return nil, fmt.Errorf("deck_slug is required")
	}
	if args.Slides == nil {
		return nil, fmt.Errorf("slides is required")
	}
	ev, err := resolveMCPEvent(args.EventID, args.EventCode)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"deck_slug": args.DeckSlug, "slides": args.Slides}
	return invokeMCPAdminJSON(ctx, nil, AdminDeckSync, http.MethodPost, mcpEventPath(ev, "/deck/sync"), body, map[string]string{"id": fmt.Sprintf("%d", ev.ID)})
}

// ── push registrations ──

func toolMCPRegisterPushToken(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Token     string `json:"token"`
		UserAgent string `json:"user_agent"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Token) == "" {
		return nil, fmt.Errorf("a push registration token is required")
	}
	admin, err := mcpAdminUser()
	if err != nil {
		return nil, err
	}
	return invokeMCPAdminJSON(ctx, admin, AdminRegisterPushToken, http.MethodPost, "/api/admin/push/register", map[string]any{
		"token":      args.Token,
		"user_agent": args.UserAgent,
	}, nil)
}

func toolMCPUnregisterPushToken(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Token string `json:"token"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Token) == "" {
		return nil, fmt.Errorf("a push registration token is required")
	}
	admin, err := mcpAdminUser()
	if err != nil {
		return nil, err
	}
	return invokeMCPAdminJSON(ctx, admin, AdminUnregisterPushToken, http.MethodPost, "/api/admin/push/unregister", map[string]any{
		"token": args.Token,
	}, nil)
}

// ── safe non-secret settings ──

func toolMCPUpdateBrandingSettings(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Brand *string `json:"brand"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Brand == nil {
		return nil, fmt.Errorf("brand is required")
	}
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateBranding, http.MethodPut, "/api/admin/settings/branding", map[string]any{"brand": *args.Brand}, nil)
}

func toolMCPUpdateAnalyticsSettings(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		UmamiScriptURL  string `json:"umami_script_url"`
		UmamiWebsiteID  string `json:"umami_website_id"`
		TrackingEnabled *bool  `json:"tracking_enabled"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	body := map[string]any{
		"umami_script_url": args.UmamiScriptURL,
		"umami_website_id": args.UmamiWebsiteID,
	}
	if args.TrackingEnabled != nil {
		body["tracking_enabled"] = *args.TrackingEnabled
	}
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateAnalyticsSettings, http.MethodPut, "/api/admin/settings/analytics", body, nil)
}

func toolMCPUpdateFilterSettings(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Enabled *bool  `json:"enabled"`
		Words   string `json:"words"`
		Action  string `json:"action"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	body := map[string]any{
		"words":  args.Words,
		"action": args.Action,
	}
	if args.Enabled != nil {
		body["enabled"] = *args.Enabled
	}
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateFilterSettings, http.MethodPut, "/api/admin/settings/filter", body, nil)
}

func toolMCPUpdateRecapSettings(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Emails *string `json:"emails"`
	}
	if err := decodeMCPWriteArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Emails == nil {
		return nil, fmt.Errorf("emails is required")
	}
	return invokeMCPAdminJSON(ctx, nil, AdminUpdateRecapSettings, http.MethodPut, "/api/admin/settings/recap", map[string]any{"emails": *args.Emails}, nil)
}

func decodeMCPBase64(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("content_base64 is required")
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("content_base64 must be valid base64")
	}
	return data, nil
}
