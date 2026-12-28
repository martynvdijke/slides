package handlers

import (
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"slides/db"
	"slides/otelcfg"
	"slides/webhook"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func genCode(name string) string {
	base := strings.ToLower(strings.TrimSpace(name))
	base = slugRe.ReplaceAllString(base, "-")
	base = strings.Trim(base, "-")
	if len(base) > 20 {
		base = base[:20]
		base = strings.Trim(base, "-")
	}
	if base == "" {
		base = "event"
	}
	for i := 0; i < 10; i++ {
		suffix := randomBase36(4)
		code := base + "-" + suffix
		exists, err := db.EventCodeExists(code)
		if err == nil && !exists {
			return code
		}
		if err != nil {
			return code
		}
	}
	return base + "-" + randomBase36(4) + fmt.Sprintf("%d", time.Now().UnixNano()%1000)
}

// genRoomCode produces a unique short join code for an event.
func genRoomCode() (string, error) {
	for i := 0; i < 20; i++ {
		rc, err := db.GenRoomCode()
		if err != nil {
			return "", err
		}
		exists, err := db.RoomCodeExists(rc)
		if err != nil {
			return "", err
		}
		if !exists {
			return rc, nil
		}
	}
	return db.GenRoomCode()
}

func randomBase36(n int) string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		num, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if num == nil {
			b[i] = chars[0]
		} else {
			b[i] = chars[num.Int64()]
		}
	}
	return string(b)
}

func ensureBranding(ev *db.Event) string {
	brand, _ := db.GetBranding()
	return brand
}

// AdminListEvents lists all events with question/QA counters.
// @Summary  List events
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {array} EventDTO
// @Router   /api/admin/events [get]
func AdminListEvents(w http.ResponseWriter, r *http.Request) {
	events, err := db.ListEvents()
	if err != nil {
		jsonError(w, "failed to list events", http.StatusInternalServerError)
		return
	}
	if events == nil {
		events = []db.Event{}
	}
	brand, _ := db.GetBranding()
	dtos := make([]EventDTO, 0, len(events))
	for i := range events {
		dtos = append(dtos, eventDTO(&events[i], brand))
	}
	writeJSON(w, http.StatusOK, dtos)
}

// AdminCreateEvent creates a new event.
// @Summary  Create event
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body map[string]string true "event payload"
// @Success  200 {object} EventDTO
// @Failure  400 {object} map[string]string
// @Router   /api/admin/events [post]
func AdminCreateEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Code        string `json:"code"`
		Description string `json:"description"`
		EventDate   string `json:"event_date"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Code = strings.TrimSpace(body.Code)
	if body.Name == "" {
		jsonError(w, "name is required", http.StatusBadRequest)
		return
	}
	code := body.Code
	if code == "" {
		code = genCode(body.Name)
	} else {
		exists, _ := db.EventCodeExists(code)
		if exists {
			code = genCode(body.Name)
		}
	}
	// ensure uniqueness loop
	for {
		exists, _ := db.EventCodeExists(code)
		if !exists {
			break
		}
		code = genCode(body.Name)
	}
	ev, err := db.CreateEvent(body.Name, code, body.Description, body.EventDate)
	if err != nil {
		jsonError(w, "failed to create event", http.StatusInternalServerError)
		return
	}
	if rc, err := genRoomCode(); err == nil {
		if err := db.SetEventRoomCode(ev.ID, rc); err == nil {
			ev.RoomCode = db.NormalizeRoomCode(rc)
		}
	}
	brand := ensureBranding(ev)
	writeJSON(w, http.StatusOK, eventDTO(ev, brand))
	recordAuditStatus(r, "event.create", "event", ev.ID,
		fmt.Sprintf("%s created event %q (%s)", auditActorFromRequest(r).displayName(), ev.Name, ev.Code),
		map[string]any{"name": ev.Name, "code": ev.Code, "event_date": ev.EventDate, "description": auditPreview(ev.Description, 200)},
		"success", http.StatusOK)
}

// AdminUpdateEvent updates an event.
// @Summary  Update event
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    body body map[string]any true "fields to update"
// @Success  200 {object} EventDTO
// @Failure  400 {object} map[string]string
// @Router   /api/admin/events/{id} [patch]
func AdminUpdateEvent(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	if id == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	existing, err := db.GetEventByID(id)
	if err != nil || existing == nil {
		writeLookupFailure(w, err, "event")
		return
	}
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	fields := map[string]any{}
	// status validation
	if v, ok := raw["status"]; ok {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			jsonError(w, "invalid status", http.StatusBadRequest)
			return
		}
		s = strings.TrimSpace(s)
		allowed := map[string]bool{"draft": true, "live": true, "closed": true, "open": true}
		if !allowed[s] {
			jsonError(w, "invalid status", http.StatusBadRequest)
			return
		}
		fields["status"] = s
	}
	if v, ok := raw["name"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		fields["name"] = strings.TrimSpace(s)
		if strings.TrimSpace(s) == "" {
			jsonError(w, "name is required", http.StatusBadRequest)
			return
		}
	}
	if v, ok := raw["description"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		fields["description"] = s
	}
	if v, ok := raw["event_date"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		fields["event_date"] = s
	}
	if v, ok := raw["feedback_open"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			// try int
			var n int
			if err2 := json.Unmarshal(v, &n); err2 == nil {
				fields["feedback_open"] = n != 0
			} else {
				jsonError(w, "invalid feedback_open", http.StatusBadRequest)
				return
			}
		} else {
			fields["feedback_open"] = b
		}
	}
	if v, ok := raw["qa_slow_mode_s"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 {
			jsonError(w, "invalid qa_slow_mode_s", http.StatusBadRequest)
			return
		}
		if n > 3600 {
			n = 3600
		}
		fields["qa_slow_mode_s"] = n
	}
	if v, ok := raw["results_published"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			var n int
			if err2 := json.Unmarshal(v, &n); err2 == nil {
				fields["results_published"] = n != 0
			} else {
				jsonError(w, "invalid results_published", http.StatusBadRequest)
				return
			}
		} else {
			fields["results_published"] = b
		}
	}
	for _, key := range []string{"feature_live", "feature_qa", "feature_slides", "feature_feedback", "feature_leaderboard"} {
		if v, ok := raw[key]; ok {
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				var n int
				if err2 := json.Unmarshal(v, &n); err2 == nil {
					fields[key] = n != 0
				} else {
					jsonError(w, "invalid "+key, http.StatusBadRequest)
					return
				}
			} else {
				fields[key] = b
			}
		}
	}
	// code handling
	var newCode string
	var codeProvided bool
	if v, ok := raw["code"]; ok {
		var s string
		_ = json.Unmarshal(v, &s)
		newCode = strings.TrimSpace(s)
		codeProvided = true
		if newCode != "" && newCode != existing.Code {
			exists, _ := db.EventCodeExists(newCode)
			if exists {
				jsonError(w, "code already exists", http.StatusConflict)
				return
			}
		}
	}
	// handle code update via direct SQL if provided and different
	if codeProvided && newCode != "" && newCode != existing.Code {
		if _, err := db.DB.Exec("UPDATE events SET code=? WHERE id=?", newCode, id); err != nil {
			log.Printf("update event code %d: %v", id, err)
			jsonError(w, "failed to update event code", http.StatusInternalServerError)
			return
		}
	}
	if len(fields) > 0 {
		if _, err := db.UpdateEvent(id, fields); err != nil {
			jsonError(w, "failed to update", http.StatusInternalServerError)
			return
		}
	}
	ev, err := db.GetEventByID(id)
	if err != nil || ev == nil {
		writeLookupFailure(w, err, "event")
		return
	}
	brand := ensureBranding(ev)
	writeJSON(w, http.StatusOK, eventDTO(ev, brand))
	changed := sortedMapKeys(fields)
	if codeProvided && newCode != "" && newCode != existing.Code {
		changed = append(changed, "code")
	}
	recordAuditStatus(r, "event.update", "event", id,
		fmt.Sprintf("%s updated event %q (%s): %s", auditActorFromRequest(r).displayName(), ev.Name, ev.Code, strings.Join(changed, ", ")),
		map[string]any{"event_id": id, "name": ev.Name, "code": ev.Code, "changed_fields": changed},
		"success", http.StatusOK)
	BroadcastEvent(id)
	if s, ok := fields["status"]; ok && s == "closed" {
		webhook.Notify(ev.Code, "event.closed", map[string]any{"event_code": ev.Code, "event_name": ev.Name, "event_id": ev.ID})
		NotifyAdminsPush("Event closed", ev.Name+" is closed.", "/admin")
	}
}

func AdminListParticipants(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	ev, err := db.GetEventByID(id)
	if err != nil || ev == nil {
		writeLookupFailureMessage(w, err, "event not found")
		return
	}
	parts, err := db.ListParticipants(id)
	if err != nil {
		jsonError(w, "failed", http.StatusInternalServerError)
		return
	}
	type dto struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		Emoji     string `json:"emoji"`
		Color     string `json:"color"`
		LastSeen  int64  `json:"last_seen"`
		CreatedAt string `json:"created_at"`
	}
	out := make([]dto, 0, len(parts))
	for _, p := range parts {
		out = append(out, dto{ID: p.ID, Name: p.DisplayName, Emoji: p.Emoji, Color: p.Color, LastSeen: p.LastSeen, CreatedAt: p.CreatedAt.Format("2006-01-02 15:04:05")})
	}
	_ = ev
	writeJSON(w, http.StatusOK, map[string]any{"count": len(out), "participants": out})
}

func AdminSlideControl(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	ev, err := db.GetEventByID(id)
	if err != nil || ev == nil {
		writeLookupFailureMessage(w, err, "event not found")
		return
	}
	var body struct {
		Index  *int   `json:"index"`
		Action string `json:"action"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	var idx int
	if body.Action != "" {
		cur, _ := Broker.GetSlide(ev.Code)
		switch body.Action {
		case "next":
			idx = cur.Index + 1
		case "prev":
			idx = cur.Index - 1
		default:
			jsonError(w, "invalid action", http.StatusBadRequest)
			return
		}
	} else if body.Index != nil {
		idx = *body.Index
	} else {
		jsonError(w, "index or action required", http.StatusBadRequest)
		return
	}
	if idx < 1 {
		idx = 1
	}
	cur, _ := Broker.GetSlide(ev.Code)
	s := cur
	s.Index = idx
	if s.Total == 0 {
		s.Total = cur.Total
	}
	// Resolve question for this slide index (admin remote mirrors presenter path).
	if q, err := db.FindQuestionBySlideIndex(ev.ID, idx); err == nil && q != nil {
		s.SlideID = q.SlideID
		s.DeckSlug = q.DeckSlug
		s.QuestionID = q.ID
		if qid := resolveSlideQuestionID(ev.ID, q.SlideID, q.DeckSlug); qid != 0 {
			s.QuestionID = qid
		}
		_ = ActivateQuestionForSlide(ev.ID, idx, s.SlideID, s.DeckSlug)
	} else {
		s.QuestionID = 0
		s.SlideID = ""
		s.DeckSlug = ""
	}
	Broker.SetSlide(ev.Code, s)
	Broker.BroadcastSlide(ev.Code, s)
	_ = Broker.BroadcastNav(ev.Code, idx)
	md := map[string]any{"event_id": ev.ID, "event_code": ev.Code, "index": idx}
	if body.Action != "" {
		md["action"] = body.Action
	}
	if s.QuestionID != 0 {
		md["question_id"] = s.QuestionID
	}
	recordAuditStatus(r, "slide.control", "event", ev.ID,
		fmt.Sprintf("%s moved event %s to slide %d", auditActorFromRequest(r).displayName(), ev.Code, idx),
		md, "success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "index": idx})
}

// AdminListAnswers lists stored answers for moderation, optionally filtered by
// visibility status and question. Flagged answers sort first.
func AdminListAnswers(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	if id == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	if _, err := db.GetEventByID(id); err != nil {
		writeLookupFailureMessage(w, err, "not found")
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	switch status {
	case "", "visible", "flagged", "hidden":
	default:
		jsonError(w, "invalid status", http.StatusBadRequest)
		return
	}
	var questionID int64
	if raw := r.URL.Query().Get("question_id"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			jsonError(w, "invalid question_id", http.StatusBadRequest)
			return
		}
		questionID = n
	}
	rows, err := db.ListAnswersForModeration(id, status, questionID)
	if err != nil {
		jsonError(w, "failed to list answers", http.StatusInternalServerError)
		return
	}
	out := make([]ModerationAnswerDTO, 0, len(rows))
	for _, a := range rows {
		out = append(out, moderationAnswerDTO(a))
	}
	writeJSON(w, http.StatusOK, out)
}

// AdminUpdateAnswer changes an answer's visibility: visible (approve or
// restore), flagged (send back to review) or hidden (withhold).
func AdminUpdateAnswer(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	aid := pathID(r, "aid")
	if id == 0 || aid == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req.Status = strings.TrimSpace(req.Status)
	switch req.Status {
	case "visible", "flagged", "hidden":
	default:
		jsonError(w, "invalid status", http.StatusBadRequest)
		return
	}
	qid, err := db.UpdateAnswerStatus(id, aid, req.Status)
	if err == sql.ErrNoRows {
		jsonError(w, "answer not found", http.StatusNotFound)
		return
	}
	if err != nil {
		jsonError(w, "failed to update answer", http.StatusInternalServerError)
		return
	}
	// Aggregates, leaderboard and live clients must all pick up the change.
	recordAuditStatus(r, "answer.update", "answer", aid,
		fmt.Sprintf("%s marked answer #%d as %s on event #%d", auditActorFromRequest(r).displayName(), aid, req.Status, id),
		map[string]any{"event_id": id, "answer_id": aid, "question_id": qid, "status": req.Status}, "success", http.StatusOK)
	db.InvalidateQuestionStats(qid)
	db.InvalidateLeaderboard(id)
	BroadcastEvent(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": req.Status})
}

// AdminDeleteEvent deletes an event.
// @Summary  Delete event
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Success  204 "no content"
// @Router   /api/admin/events/{id} [delete]
func AdminDeleteEvent(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	if id == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	existing, _ := db.GetEventByID(id)
	if err := db.DeleteEvent(id); err != nil {
		jsonError(w, "failed to delete", http.StatusInternalServerError)
		return
	}
	name := ""
	if existing != nil {
		name = existing.Name
	}
	recordAuditStatus(r, "event.delete", "event", id,
		fmt.Sprintf("%s deleted event %q (#%d)", auditActorFromRequest(r).displayName(), name, id),
		map[string]any{"event_id": id, "name": name}, "success", http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}

// AdminListQuestions lists questions for an event.
// @Summary  List questions
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Success  200 {array} QuestionDTO
// @Router   /api/admin/events/{id}/questions [get]
func AdminListQuestions(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qs, err := db.ListQuestions(eid)
	if err != nil {
		jsonError(w, "failed to list questions", http.StatusInternalServerError)
		return
	}
	// also append feedback questions so admin sees all (admin.js results includes feedback)
	fb, _ := db.ListFeedbackQuestions(eid)
	all := append(qs, fb...)
	if all == nil {
		all = []db.Question{}
	}
	dtos := make([]QuestionDTO, 0, len(all))
	for i := range all {
		dtos = append(dtos, questionDTO(all[i], true))
	}
	// already ordered by position via db queries; keep stable
	writeJSON(w, http.StatusOK, dtos)
}

// validateQuestionShape enforces per-kind option requirements.
func validateQuestionShape(kind string, opts []string) error {
	if !db.ValidQuestionKind(kind) {
		return fmt.Errorf("unknown question kind")
	}
	switch kind {
	case "poll", "multi", "ranking", "grid2x2":
		if len(opts) < 2 {
			return fmt.Errorf("%s requires at least 2 options", kind)
		}
		if kind == "ranking" && len(opts) > 10 {
			return fmt.Errorf("ranking supports at most 10 options")
		}
	}
	return nil
}

// validateCorrectIndex enforces that an optional correct answer is only set on
// the scored kinds (poll and yesno) and points at one of the available options.
// A nil index means the question is a non-scored interaction/feedback prompt.
func validateCorrectIndex(kind string, opts []string, correct *int) error {
	if correct == nil {
		return nil
	}
	switch kind {
	case "poll":
		if *correct < 0 || *correct >= len(opts) {
			return fmt.Errorf("correct_index must be between 0 and %d for a poll", len(opts)-1)
		}
	case "yesno":
		if *correct != 0 && *correct != 1 {
			return fmt.Errorf("correct_index must be 0 or 1 for a yesno question")
		}
	default:
		return fmt.Errorf("correct_index is only supported for poll and yesno questions")
	}
	return nil
}

// validateQuestionMedia checks an optional prompt media reference. media_url is
// either an uploaded /media/<name> path or an external http(s) URL.
func validateQuestionMedia(mediaURL, mediaType string) error {
	mediaURL = strings.TrimSpace(mediaURL)
	mediaType = strings.TrimSpace(mediaType)
	if mediaURL == "" {
		if mediaType != "" {
			return fmt.Errorf("media_type requires a media_url")
		}
		return nil
	}
	if mediaType != "image" && mediaType != "video" {
		return fmt.Errorf("media_type must be image or video")
	}
	if strings.HasPrefix(mediaURL, "/media/") {
		name := strings.TrimPrefix(mediaURL, "/media/")
		if name == "" || name != filepath.Base(name) || strings.Contains(name, "..") {
			return fmt.Errorf("invalid media url")
		}
		return nil
	}
	u, err := url.Parse(mediaURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("media_url must be an http(s) url or /media/ path")
	}
	return nil
}

// AdminCreateQuestion creates a question.
// @Summary  Create question
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    body body map[string]any true "question payload"
// @Success  200 {object} QuestionDTO
// @Router   /api/admin/events/{id}/questions [post]
// flexBool accepts either a JSON boolean or a JSON number (0/1) for a bool field.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "null" {
		return nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err == nil {
		*b = flexBool(v)
		return nil
	}
	var n int
	if err := json.Unmarshal(data, &n); err == nil {
		*b = flexBool(n != 0)
		return nil
	}
	return fmt.Errorf("invalid boolean value %q", s)
}

// boolValue dereferences the pointer, returning false when nil.
func (b *flexBool) boolValue() bool {
	if b == nil {
		return false
	}
	return bool(*b)
}

func validateDurationSec(v int) error {
	if v == 0 {
		return nil
	}
	if v < 5 || v > 180 {
		return fmt.Errorf("duration_sec must be 0 or between 5 and 180")
	}
	return nil
}

// validatePointsBase bounds a scored question's base so a host cannot award
// negative points (which would subtract from a participant's total) or an
// absurd score. Zero keeps its historical meaning: "unset", scored as 100.
func validatePointsBase(v int) error {
	if v < 0 || v > 10000 {
		return fmt.Errorf("points_base must be between 0 and 10000")
	}
	return nil
}

func AdminCreateQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	var body struct {
		Kind         string    `json:"kind"`
		Mode         string    `json:"mode"`
		Prompt       string    `json:"prompt"`
		Options      []string  `json:"options"`
		Position     int       `json:"position"`
		ShowResults  *bool     `json:"show_results"`
		IsFeedback   *bool     `json:"is_feedback"`
		MediaURL     string    `json:"media_url"`
		MediaType    string    `json:"media_type"`
		CorrectIndex *int      `json:"correct_index"`
		PointsBase   *int      `json:"points_base"`
		DurationSec  *int      `json:"duration_sec"`
		AutoClose    *flexBool `json:"auto_close"`
		AutoReveal   *flexBool `json:"auto_reveal"`
		TimeLimitS   *int      `json:"time_limit_s"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.Kind == "" {
		body.Kind = "poll"
	}
	if body.Mode == "" {
		body.Mode = "live"
	}
	body.Prompt = strings.TrimSpace(body.Prompt)
	if body.Prompt == "" {
		jsonError(w, "prompt is required", http.StatusBadRequest)
		return
	}
	if body.TimeLimitS != nil && *body.TimeLimitS < 0 {
		jsonError(w, "time_limit_s must be a non-negative integer", http.StatusBadRequest)
		return
	}
	if body.PointsBase != nil {
		if err := validatePointsBase(*body.PointsBase); err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	// trim options
	var opts []string
	for _, o := range body.Options {
		o = strings.TrimSpace(o)
		if o != "" {
			opts = append(opts, o)
		}
	}
	if opts == nil {
		opts = []string{}
	}
	if err := validateQuestionShape(body.Kind, opts); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := validateCorrectIndex(body.Kind, opts, body.CorrectIndex); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := validateQuestionMedia(body.MediaURL, body.MediaType); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Position == 0 {
		existing, _ := db.ListQuestions(eid)
		fb, _ := db.ListFeedbackQuestions(eid)
		body.Position = len(existing) + len(fb) + 1
	}
	showResults := true
	if body.ShowResults != nil {
		showResults = *body.ShowResults
	}
	isFeedback := false
	if body.IsFeedback != nil {
		isFeedback = *body.IsFeedback
	}
	q, err := db.CreateQuestion(eid, body.Kind, body.Mode, body.Prompt, opts, isFeedback, showResults, body.Position, strings.TrimSpace(body.MediaURL), strings.TrimSpace(body.MediaType))
	if err != nil {
		jsonError(w, "failed to create question", http.StatusInternalServerError)
		return
	}
	updateQuestion := func(fields map[string]any) bool {
		if _, err := db.UpdateQuestion(q.ID, fields); err != nil {
			log.Printf("update question %d: %v", q.ID, err)
			jsonError(w, "failed to update question", http.StatusInternalServerError)
			return false
		}
		updated, err := db.GetQuestion(q.ID)
		if err != nil || updated == nil {
			log.Printf("reload question %d: %v", q.ID, err)
			jsonError(w, "failed to update question", http.StatusInternalServerError)
			return false
		}
		q = updated
		return true
	}
	if body.DurationSec != nil {
		if err := validateDurationSec(*body.DurationSec); err != nil {
			if delErr := db.DeleteQuestion(q.ID); delErr != nil {
				log.Printf("delete invalid question %d: %v", q.ID, delErr)
			}
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !updateQuestion(map[string]any{"duration_sec": *body.DurationSec}) {
			return
		}
	}
	if body.AutoClose != nil && !updateQuestion(map[string]any{"auto_close": body.AutoClose.boolValue()}) {
		return
	}
	if body.AutoReveal != nil && !updateQuestion(map[string]any{"auto_reveal": body.AutoReveal.boolValue()}) {
		return
	}
	if body.CorrectIndex != nil && !updateQuestion(map[string]any{"correct_index": *body.CorrectIndex}) {
		return
	}
	if body.PointsBase != nil && !updateQuestion(map[string]any{"points_base": *body.PointsBase}) {
		return
	}
	if body.TimeLimitS != nil && !updateQuestion(map[string]any{"time_limit_s": *body.TimeLimitS}) {
		return
	}
	writeJSON(w, http.StatusOK, questionDTO(*q, true))
	recordAuditStatus(r, "question.create", "question", q.ID,
		fmt.Sprintf("%s created %s question #%d %q on event #%d", auditActorFromRequest(r).displayName(), q.Kind, q.ID, auditPreview(q.Prompt, 80), eid),
		map[string]any{"event_id": eid, "question_id": q.ID, "kind": q.Kind, "mode": q.Mode, "position": q.Position, "is_feedback": q.IsFeedback, "prompt": auditPreview(q.Prompt, 200)},
		"success", http.StatusOK)
	BroadcastEvent(eid)
}

// AdminUpdateQuestion updates a question.
// @Summary  Update question
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "question id"
// @Success  200 {object} QuestionDTO
// @Router   /api/admin/events/{id}/questions/{qid} [patch]
func AdminUpdateQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	if eid == 0 || qid == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	q, err := db.GetQuestion(qid)
	if err != nil || q == nil {
		writeLookupFailure(w, err, "question")
		return
	}
	if q.EventID != eid {
		jsonError(w, "question does not belong to event", http.StatusBadRequest)
		return
	}
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	fields := map[string]any{}
	for k, v := range raw {
		switch k {
		case "prompt":
			var s string
			_ = json.Unmarshal(v, &s)
			fields["prompt"] = strings.TrimSpace(s)
		case "kind":
			var s string
			_ = json.Unmarshal(v, &s)
			fields["kind"] = strings.TrimSpace(s)
		case "mode":
			var s string
			_ = json.Unmarshal(v, &s)
			fields["mode"] = strings.TrimSpace(s)
		case "options":
			var opts []string
			_ = json.Unmarshal(v, &opts)
			// trim
			var trimmed []string
			for _, o := range opts {
				o = strings.TrimSpace(o)
				if o != "" {
					trimmed = append(trimmed, o)
				}
			}
			if trimmed == nil {
				trimmed = []string{}
			}
			fields["options"] = trimmed
		case "position":
			var n int
			_ = json.Unmarshal(v, &n)
			fields["position"] = n
		case "status":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				jsonError(w, "status must be a string", http.StatusBadRequest)
				return
			}
			s = strings.TrimSpace(s)
			if !validQuestionStatus(s) {
				jsonError(w, "invalid status", http.StatusBadRequest)
				return
			}
			fields["status"] = s
		case "show_results":
			var b bool
			if err := json.Unmarshal(v, &b); err == nil {
				fields["show_results"] = b
			} else {
				var n int
				_ = json.Unmarshal(v, &n)
				fields["show_results"] = n != 0
			}
		case "is_feedback":
			var b bool
			if err := json.Unmarshal(v, &b); err == nil {
				fields["is_feedback"] = b
			} else {
				var n int
				_ = json.Unmarshal(v, &n)
				fields["is_feedback"] = n != 0
			}
		case "media_url":
			var s string
			_ = json.Unmarshal(v, &s)
			fields["media_url"] = strings.TrimSpace(s)
		case "media_type":
			var s string
			_ = json.Unmarshal(v, &s)
			fields["media_type"] = strings.TrimSpace(s)
		case "correct_index":
			if string(v) == "null" {
				fields["correct_index"] = nil
			} else {
				var n int
				if err := json.Unmarshal(v, &n); err == nil {
					fields["correct_index"] = n
				}
			}
		case "points_base":
			var n int
			_ = json.Unmarshal(v, &n)
			if err := validatePointsBase(n); err != nil {
				jsonError(w, err.Error(), http.StatusBadRequest)
				return
			}
			fields["points_base"] = n
		case "duration_sec":
			var n int
			_ = json.Unmarshal(v, &n)
			if err := validateDurationSec(n); err != nil {
				jsonError(w, err.Error(), http.StatusBadRequest)
				return
			}
			fields["duration_sec"] = n
		case "auto_close":
			var b bool
			if err := json.Unmarshal(v, &b); err == nil {
				fields["auto_close"] = b
			} else {
				var n int
				_ = json.Unmarshal(v, &n)
				fields["auto_close"] = n != 0
			}
		case "auto_reveal":
			var b bool
			if err := json.Unmarshal(v, &b); err == nil {
				fields["auto_reveal"] = b
			} else {
				var n int
				_ = json.Unmarshal(v, &n)
				fields["auto_reveal"] = n != 0
			}
		case "time_limit_s":
			var n int
			if err := json.Unmarshal(v, &n); err != nil || n < 0 {
				jsonError(w, "time_limit_s must be a non-negative integer", http.StatusBadRequest)
				return
			}
			fields["time_limit_s"] = n
		}
	}
	effKind := q.Kind
	if k, ok := fields["kind"].(string); ok && k != "" {
		effKind = k
	}
	effOpts := q.Options
	if o, ok := fields["options"].([]string); ok {
		effOpts = o
	}
	if err := validateQuestionShape(effKind, effOpts); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Validate the correct answer against the post-patch kind and options.
	effCorrect := q.CorrectIndex
	if v, ok := fields["correct_index"]; ok {
		if v == nil {
			effCorrect = nil
		} else if n, ok := v.(int); ok {
			effCorrect = &n
		}
	}
	if err := validateCorrectIndex(effKind, effOpts, effCorrect); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	effMediaURL := q.MediaURL
	if s, ok := fields["media_url"].(string); ok {
		effMediaURL = s
	}
	effMediaType := q.MediaType
	if s, ok := fields["media_type"].(string); ok {
		effMediaType = s
	}
	if err := validateQuestionMedia(effMediaURL, effMediaType); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Clear media_type when the url is cleared.
	if effMediaURL == "" {
		fields["media_type"] = ""
	}
	updated, err := db.UpdateQuestion(qid, fields)
	if err != nil {
		jsonError(w, "failed to update", http.StatusInternalServerError)
		return
	}
	_, hasStatus := fields["status"]
	_, hasLimit := fields["time_limit_s"]
	if hasStatus || hasLimit {
		// Re-arm the auto-lock when the lifecycle or the limit changed.
		scheduleAutoLock(updated)
	}
	writeJSON(w, http.StatusOK, questionDTO(*updated, true))
	changed := sortedMapKeys(fields)
	recordAuditStatus(r, "question.update", "question", qid,
		fmt.Sprintf("%s updated question #%d on event #%d: %s", auditActorFromRequest(r).displayName(), qid, eid, strings.Join(changed, ", ")),
		map[string]any{"event_id": eid, "question_id": qid, "changed_fields": changed, "status": updated.Status},
		"success", http.StatusOK)
	BroadcastEvent(eid)
}

// validQuestionStatus reports whether s is a supported question lifecycle
// status. locked and revealed are the quiz phase additions.
func validQuestionStatus(s string) bool {
	switch s {
	case "draft", "live", "locked", "revealed", "closed":
		return true
	}
	return false
}

// questionMediaTypes maps accepted media MIME types to stored extension and kind.
var questionMediaTypes = map[string]struct {
	Ext  string
	Kind string
}{
	"image/jpeg":      {".jpg", "image"},
	"image/png":       {".png", "image"},
	"image/gif":       {".gif", "image"},
	"image/webp":      {".webp", "image"},
	"image/avif":      {".avif", "image"},
	"video/mp4":       {".mp4", "video"},
	"video/webm":      {".webm", "video"},
	"video/quicktime": {".mov", "video"},
}

const (
	maxImageMediaBytes = 10 << 20
	maxVideoMediaBytes = 100 << 20
)

// AdminUploadQuestionMedia stores an image or video for use in a question prompt.
// @Summary  Upload question media
// @Tags     admin
// @Accept   multipart/form-data
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    file formData file true "media file"
// @Success  200 {object} MediaDTO
// @Router   /api/admin/events/{id}/questions/media [post]
func AdminUploadQuestionMedia(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	if eid == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	if ev, err := db.GetEventByID(eid); err != nil || ev == nil {
		writeLookupFailure(w, err, "event")
		return
	}
	if err := r.ParseMultipartForm(128 << 20); err != nil {
		jsonError(w, "invalid multipart form", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		jsonError(w, "file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()
	info, ok := questionMediaTypes[sniffMediaType(file, header.Filename)]
	if !ok {
		jsonError(w, "unsupported media type (images: jpeg, png, gif, webp, avif; videos: mp4, webm, mov)", http.StatusBadRequest)
		return
	}
	limit := int64(maxImageMediaBytes)
	if info.Kind == "video" {
		limit = maxVideoMediaBytes
	}
	if header.Size > limit {
		jsonError(w, fmt.Sprintf("%s uploads are limited to %d MB", info.Kind, limit>>20), http.StatusRequestEntityTooLarge)
		return
	}
	stored := uuid.NewString() + info.Ext
	dst, err := os.Create(filepath.Join(MediaDir, stored))
	if err != nil {
		jsonError(w, "failed to store media", http.StatusInternalServerError)
		return
	}
	defer dst.Close()
	if _, err := io.Copy(dst, file); err != nil {
		jsonError(w, "failed to store media", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "question.media.upload", "question_media", 0,
		fmt.Sprintf("%s uploaded %s media for event #%d", auditActorFromRequest(r).displayName(), info.Kind, eid),
		map[string]any{"event_id": eid, "media_type": info.Kind, "filename": header.Filename, "size": header.Size},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, MediaDTO{
		URL:       "/media/" + stored,
		MediaType: info.Kind,
		Filename:  header.Filename,
		Size:      header.Size,
	})
}

// sniffMediaType detects the media MIME type from content, falling back to the
// file extension when the content sniff returns a generic type.
func sniffMediaType(file multipart.File, filename string) string {
	head := make([]byte, 512)
	n, _ := io.ReadFull(file, head)
	_, _ = file.Seek(0, io.SeekStart)
	detected := http.DetectContentType(head[:n])
	if _, ok := questionMediaTypes[detected]; ok {
		return detected
	}
	if detected == "application/octet-stream" || detected == "text/plain" {
		switch strings.ToLower(filepath.Ext(filename)) {
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".png":
			return "image/png"
		case ".gif":
			return "image/gif"
		case ".webp":
			return "image/webp"
		case ".avif":
			return "image/avif"
		case ".mp4":
			return "video/mp4"
		case ".webm":
			return "video/webm"
		case ".mov":
			return "video/quicktime"
		}
	}
	return detected
}

// AdminDeleteQuestion deletes a question.
// @Summary  Delete question
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "question id"
// @Success  204 "no content"
// @Router   /api/admin/events/{id}/questions/{qid} [delete]
func AdminDeleteQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	if eid == 0 || qid == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	q, err := db.GetQuestion(qid)
	if err != nil || q == nil {
		writeLookupFailure(w, err, "question")
		return
	}
	if q.EventID != eid {
		jsonError(w, "question does not belong to event", http.StatusBadRequest)
		return
	}
	if err := db.DeleteQuestion(qid); err != nil {
		jsonError(w, "failed to delete", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "question.delete", "question", qid,
		fmt.Sprintf("%s deleted question #%d %q from event #%d", auditActorFromRequest(r).displayName(), qid, auditPreview(q.Prompt, 80), eid),
		map[string]any{"event_id": eid, "question_id": qid, "kind": q.Kind, "prompt": auditPreview(q.Prompt, 200)},
		"success", http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
	BroadcastEvent(eid)
}

// AdminActivateQuestion activates a question.
// @Summary  Activate question
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "question id"
// @Success  200 {object} QuestionDTO
// @Router   /api/admin/events/{id}/questions/{qid}/activate [post]
func AdminActivateQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	var body struct {
		DurationSec *int `json:"duration_sec"`
	}
	if r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	var override *int
	if body.DurationSec != nil {
		if err := validateDurationSec(*body.DurationSec); err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		// 0 means "no override, keep the question's own duration".
		if *body.DurationSec != 0 {
			override = body.DurationSec
		}
	}
	if err := db.ActivateQuestion(eid, qid, override); err != nil {
		jsonError(w, "failed to activate", http.StatusBadRequest)
		return
	}
	// webhook trigger question.activated
	if ev, _ := db.GetEventByID(eid); ev != nil {
		webhook.Notify(ev.Code, "question.activated", map[string]any{"event_code": ev.Code, "event_name": ev.Name, "question_id": qid})
	}
	q, err := db.GetQuestion(qid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("load activated question %d: %v", qid, err)
	}
	if err == nil && q != nil {
		scheduleAutoLock(q)
	}
	md := map[string]any{"event_id": eid, "question_id": qid}
	if override != nil {
		md["duration_sec"] = *override
	}
	recordAuditStatus(r, "question.activate", "question", qid,
		fmt.Sprintf("%s activated question #%d on event #%d", auditActorFromRequest(r).displayName(), qid, eid),
		md, "success", http.StatusOK)
	BroadcastEvent(eid)
	if err != nil || q == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, questionDTO(*q, true))
}

func AdminReorderQuestions(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	var body struct {
		Order []int64 `json:"order"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.Order == nil {
		jsonError(w, "order is required", http.StatusBadRequest)
		return
	}
	if err := db.ReorderQuestions(eid, body.Order); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	recordAuditStatus(r, "question.reorder", "event", eid,
		fmt.Sprintf("%s reordered questions on event #%d", auditActorFromRequest(r).displayName(), eid),
		map[string]any{"event_id": eid, "order": body.Order}, "success", http.StatusOK)
	BroadcastEvent(eid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func AdminNextQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	var body struct {
		Skip *bool `json:"skip"`
	}
	if r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	if body.Skip != nil && *body.Skip {
		if err := db.SkipLiveQuestion(eid); err != nil {
			jsonError(w, "failed to skip", http.StatusInternalServerError)
			return
		}
		recordAuditStatus(r, "question.next", "event", eid,
			fmt.Sprintf("%s skipped the live question on event #%d", auditActorFromRequest(r).displayName(), eid),
			map[string]any{"event_id": eid, "skipped": true}, "success", http.StatusOK)
		BroadcastEvent(eid)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "skipped": true})
		return
	}
	q, err := db.NextQueuedQuestion(eid)
	if err != nil {
		jsonError(w, "failed to advance", http.StatusInternalServerError)
		return
	}
	if q == nil {
		recordAuditStatus(r, "question.next", "event", eid,
			fmt.Sprintf("%s tried to advance the question queue on event #%d (no queued question)", auditActorFromRequest(r).displayName(), eid),
			map[string]any{"event_id": eid, "empty": true}, "success", http.StatusOK)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "empty": true})
		return
	}
	recordAuditStatus(r, "question.next", "question", q.ID,
		fmt.Sprintf("%s advanced event #%d to question #%d", auditActorFromRequest(r).displayName(), eid, q.ID),
		map[string]any{"event_id": eid, "question_id": q.ID, "empty": false}, "success", http.StatusOK)
	BroadcastEvent(eid)
	writeJSON(w, http.StatusOK, questionDTO(*q, true))
}

// AdminCloseQuestion closes a question.
// @Summary  Close question
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "question id"
// @Success  200 {object} QuestionDTO
// @Router   /api/admin/events/{id}/questions/{qid}/close [post]
func AdminCloseQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	if err := db.CloseQuestion(eid, qid); err != nil {
		jsonError(w, "failed to close", http.StatusBadRequest)
		return
	}
	recordAuditStatus(r, "question.close", "question", qid,
		fmt.Sprintf("%s closed question #%d on event #%d", auditActorFromRequest(r).displayName(), qid, eid),
		map[string]any{"event_id": eid, "question_id": qid}, "success", http.StatusOK)
	cancelAutoLock(qid)
	BroadcastEvent(eid)
	if ev, _ := db.GetEventByID(eid); ev != nil {
		webhook.Notify(ev.Code, "question.closed", map[string]any{"event_code": ev.Code, "event_name": ev.Name, "question_id": qid})
	}
	q, err := db.GetQuestion(qid)
	if err != nil || q == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, questionDTO(*q, true))
}

// AdminRevealQuestion reveals a locked (or still-live) question: it locks the
// question first if needed, publishes results and broadcasts the change.
// @Summary  Reveal question
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "question id"
// @Success  200 {object} QuestionDTO
// @Router   /api/admin/events/{id}/questions/{qid}/reveal [post]
func AdminRevealQuestion(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	if err := db.RevealQuestion(eid, qid); err != nil {
		jsonError(w, "failed to reveal", http.StatusBadRequest)
		return
	}
	recordAuditStatus(r, "question.reveal", "question", qid,
		fmt.Sprintf("%s revealed question #%d on event #%d", auditActorFromRequest(r).displayName(), qid, eid),
		map[string]any{"event_id": eid, "question_id": qid}, "success", http.StatusOK)
	cancelAutoLock(qid)
	BroadcastEvent(eid)
	q, err := db.GetQuestion(qid)
	if err != nil || q == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, questionDTO(*q, true))
}

// AdminSetPodium shows or hides the podium screen for an event.
// @Summary  Toggle podium
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    body body map[string]any true "podium toggle"
// @Success  200 {object} EventDTO
// @Router   /api/admin/events/{id}/podium [post]
func AdminSetPodium(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	var body struct {
		Show *bool `json:"show"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Show == nil {
		jsonError(w, "show is required", http.StatusBadRequest)
		return
	}
	ev, err := db.UpdateEvent(eid, map[string]any{"show_podium": *body.Show})
	if err != nil || ev == nil {
		jsonError(w, "failed to update podium", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "podium.set", "event", eid,
		fmt.Sprintf("%s set podium %s on event #%d", auditActorFromRequest(r).displayName(), map[bool]string{true: "visible", false: "hidden"}[*body.Show], eid),
		map[string]any{"event_id": eid, "show_podium": *body.Show}, "success", http.StatusOK)
	BroadcastEvent(eid)
	brand, _ := db.GetBranding()
	writeJSON(w, http.StatusOK, eventDTO(ev, brand))
}

// AdminListQA lists Q&A.
// @Summary  List Q&A
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Success  200 {array} QADTO
// @Router   /api/admin/events/{id}/qa [get]
func AdminListQA(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	rows, err := db.ListQA(eid)
	if err != nil {
		jsonError(w, "failed to list qa", http.StatusInternalServerError)
		return
	}
	if rows == nil {
		rows = []db.QAQuestion{}
	}
	dtos := make([]QADTO, 0, len(rows))
	for i := range rows {
		dtos = append(dtos, qaDTO(rows[i]))
	}
	writeJSON(w, http.StatusOK, dtos)
}

// AdminUpdateQA updates Q&A status.
// @Summary  Update Q&A status
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "qa id"
// @Param    body body map[string]string true "status payload"
// @Success  200 {object} map[string]bool
// @Router   /api/admin/events/{id}/qa/{qid} [patch]
func AdminUpdateQA(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	qid := pathID(r, "qid")
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	body.Status = strings.TrimSpace(body.Status)
	allowed := map[string]bool{"approved": true, "hidden": true, "answered": true}
	if !allowed[body.Status] {
		jsonError(w, "invalid status", http.StatusBadRequest)
		return
	}
	if err := db.UpdateQAStatus(qid, body.Status); err != nil {
		jsonError(w, "failed to update", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "qa.update", "qa_question", qid,
		fmt.Sprintf("%s marked Q&A #%d as %s on event #%d", auditActorFromRequest(r).displayName(), qid, body.Status, eid),
		map[string]any{"event_id": eid, "qa_id": qid, "status": body.Status}, "success", http.StatusOK)
	BroadcastEvent(eid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// AdminDeleteQA deletes a Q&A entry.
// @Summary  Delete Q&A
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    qid path int true "qa id"
// @Success  204 "no content"
// @Router   /api/admin/events/{id}/qa/{qid} [delete]
func AdminDeleteQA(w http.ResponseWriter, r *http.Request) {
	qid := pathID(r, "qid")
	if err := db.DeleteQA(qid); err != nil {
		jsonError(w, "failed to delete", http.StatusInternalServerError)
		return
	}
	eid := pathID(r, "id")
	recordAuditStatus(r, "qa.delete", "qa_question", qid,
		fmt.Sprintf("%s deleted Q&A #%d from event #%d", auditActorFromRequest(r).displayName(), qid, eid),
		map[string]any{"event_id": eid, "qa_id": qid}, "success", http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
	BroadcastEvent(eid)
}

// AdminListPresentations lists presentations.
// @Summary  List presentations
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Success  200 {array} PresentationDTO
// @Router   /api/admin/events/{id}/presentations [get]
func AdminListPresentations(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	rows, err := db.ListPresentations(eid)
	if err != nil {
		jsonError(w, "failed to list presentations", http.StatusInternalServerError)
		return
	}
	if rows == nil {
		rows = []db.Presentation{}
	}
	ev, _ := db.GetEventByID(eid)
	code := ""
	if ev != nil {
		code = ev.Code
	}
	dtos := make([]PresentationDTO, 0, len(rows))
	for i := range rows {
		dtos = append(dtos, presentationDTO(rows[i], code))
	}
	writeJSON(w, http.StatusOK, dtos)
}

// AdminUploadPresentation uploads a presentation.
// @Summary  Upload presentation
// @Tags     admin
// @Accept   mpfd
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    title formData string false "title"
// @Param    speaker formData string false "speaker"
// @Param    file formData file true "presentation"
// @Success  200 {object} PresentationDTO
// @Router   /api/admin/events/{id}/presentations [post]
func AdminUploadPresentation(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	// limit ~200MB
	if err := r.ParseMultipartForm(200 << 20); err != nil {
		jsonError(w, "file too large", http.StatusBadRequest)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	speaker := strings.TrimSpace(r.FormValue("speaker"))
	file, header, err := r.FormFile("file")
	if err != nil || header == nil {
		jsonError(w, "file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()
	origName := filepath.Base(header.Filename)
	ext := filepath.Ext(origName)
	storedName := uuid.NewString() + ext
	if err := os.MkdirAll(MediaDir, 0o755); err != nil {
		jsonError(w, "failed to store file", http.StatusInternalServerError)
		return
	}
	dest := filepath.Join(MediaDir, storedName)
	out, err := os.Create(dest)
	if err != nil {
		jsonError(w, "failed to store file", http.StatusInternalServerError)
		return
	}
	size, err := io.Copy(out, file)
	out.Close()
	if err != nil {
		_ = os.Remove(dest)
		jsonError(w, "failed to store file", http.StatusInternalServerError)
		return
	}
	// stat for actual size
	if fi, err := os.Stat(dest); err == nil {
		size = fi.Size()
	}
	displayFilename := origName
	if title == "" {
		title = origName
	}
	p, err := db.CreatePresentation(eid, title, speaker, storedName, displayFilename, size)
	if err != nil {
		_ = os.Remove(dest)
		jsonError(w, "failed to create presentation", http.StatusInternalServerError)
		return
	}
	// Need to return DTO with URL - need event code
	ev, _ := db.GetEventByID(eid)
	code := ""
	if ev != nil {
		code = ev.Code
	}
	// filename is the UUID name used on disk; the DTO reports the original
	// upload name so both the admin list and the download keep it.
	recordAuditStatus(r, "presentation.upload", "presentation", p.ID,
		fmt.Sprintf("%s uploaded presentation %q (#%d) to event #%d", auditActorFromRequest(r).displayName(), p.Title, p.ID, eid),
		map[string]any{"event_id": eid, "presentation_id": p.ID, "title": p.Title, "speaker": p.Speaker, "filename": displayFilename, "size": p.Size},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, presentationDTO(*p, code))
}

// AdminDeletePresentation deletes a presentation.
// @Summary  Delete presentation
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Param    id path int true "event id"
// @Param    pid path int true "presentation id"
// @Success  204 "no content"
// @Router   /api/admin/events/{id}/presentations/{pid} [delete]
func AdminDeletePresentation(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	pid := pathID(r, "pid")
	if eid == 0 || pid == 0 {
		jsonError(w, "invalid id", http.StatusBadRequest)
		return
	}
	p, err := db.GetPresentation(pid)
	if err != nil || p == nil {
		writeLookupFailure(w, err, "presentation")
		return
	}
	// The event in the path is load-bearing: a presentation may only be deleted
	// through the event that owns it.
	if p.EventID != eid {
		jsonError(w, "presentation does not belong to event", http.StatusBadRequest)
		return
	}
	if err := db.DeletePresentation(pid); err != nil {
		jsonError(w, "failed to delete", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "presentation.delete", "presentation", pid,
		fmt.Sprintf("%s deleted presentation %q (#%d) from event #%d", auditActorFromRequest(r).displayName(), p.Title, pid, eid),
		map[string]any{"event_id": eid, "presentation_id": pid, "title": p.Title, "filename": p.OriginalFilename},
		"success", http.StatusNoContent)
	// p.Filename is the stored (UUID) name the bytes live under.
	_ = os.Remove(filepath.Join(MediaDir, p.Filename))
	w.WriteHeader(http.StatusNoContent)
}

// AdminExportCSV exports event data as CSV.
// @Summary  Export CSV
// @Tags     admin
// @Produce  text/csv
// @Security CookieAuth
// @Param    id path int true "event id"
// @Success  200 {string} string "csv"
// @Router   /api/admin/events/{id}/export.csv [get]
func AdminExportCSV(w http.ResponseWriter, r *http.Request) {
	eid := pathID(r, "id")
	ev, err := db.GetEventByID(eid)
	if err != nil || ev == nil {
		writeLookupFailure(w, err, "event")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"meetup-%s.csv\"", ev.Code))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"type", "prompt", "answer", "author", "votes", "participant_id", "created_at"})
	// questions: include both regular and feedback
	qs, _ := db.ListQuestions(eid)
	fb, _ := db.ListFeedbackQuestions(eid)
	all := append(qs, fb...)
	for _, q := range all {
		st, _ := db.GetQuestionStats(q.ID)
		var results []db.Result
		if st != nil {
			results = st.Results
		}
		typ := "answer"
		if q.IsFeedback {
			typ = "feedback"
		}
		if len(results) == 0 {
			_ = cw.Write([]string{typ, q.Prompt, "", "", "", "", ""})
			continue
		}
		for _, res := range results {
			_ = cw.Write([]string{typ, q.Prompt, res.Label, "", fmt.Sprintf("%d", res.Count), "", ""})
		}
	}
	qaRows, _ := db.ListQA(eid)
	for _, qa := range qaRows {
		_ = cw.Write([]string{"qa", "", qa.Body, qa.Author, fmt.Sprintf("%d", qa.Votes), "", qa.CreatedAt.Format(time.RFC3339)})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		// Headers are already committed, so log rather than attempting a new status.
		log.Printf("export csv %d: %v", eid, err)
	}
}

// AdminGetAnalyticsSettings gets analytics settings.
// @Summary  Get analytics settings
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} AnalyticsDTO
// @Router   /api/admin/settings/analytics [get]
func AdminGetAnalyticsSettings(w http.ResponseWriter, r *http.Request) {
	s, err := db.GetAnalyticsSettings()
	if err != nil {
		jsonError(w, "failed to get settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, analyticsDTO(s))
}

// AdminUpdateAnalyticsSettings updates analytics settings.
// @Summary  Update analytics settings
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body map[string]any true "analytics payload"
// @Success  200 {object} AnalyticsDTO
// @Router   /api/admin/settings/analytics [put]
func AdminUpdateAnalyticsSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UmamiScriptURL  string `json:"umami_script_url"`
		UmamiWebsiteID  string `json:"umami_website_id"`
		TrackingEnabled *bool  `json:"tracking_enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	enabled := false
	if body.TrackingEnabled != nil {
		enabled = *body.TrackingEnabled
	}
	if err := db.UpdateAnalyticsSettings(body.UmamiScriptURL, body.UmamiWebsiteID, enabled); err != nil {
		jsonError(w, "failed to update", http.StatusInternalServerError)
		return
	}
	s, _ := db.GetAnalyticsSettings()
	recordAuditStatus(r, "settings.analytics.update", "settings", "analytics",
		fmt.Sprintf("%s updated analytics settings", auditActorFromRequest(r).displayName()),
		map[string]any{"tracking_enabled": enabled, "script_url_set": strings.TrimSpace(body.UmamiScriptURL) != "", "website_id_set": strings.TrimSpace(body.UmamiWebsiteID) != ""},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, analyticsDTO(s))
}

// FilterSettingsDTO is the admin view of the global content filter.
type FilterSettingsDTO struct {
	Enabled bool   `json:"enabled"`
	Words   string `json:"words"`
	Action  string `json:"action"`
}

// AdminGetFilterSettings gets the content filter configuration.
// @Summary  Get content filter settings
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} FilterSettingsDTO
// @Router   /api/admin/settings/filter [get]
func AdminGetFilterSettings(w http.ResponseWriter, r *http.Request) {
	s, err := db.GetFilterSettings()
	if err != nil {
		jsonError(w, "failed to load settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, FilterSettingsDTO{Enabled: s.Enabled, Words: s.Words, Action: s.Action})
}

// AdminUpdateFilterSettings updates the content filter configuration. Action
// must be "flag" (store for review) or "reject" (refuse the submission).
// @Summary  Update content filter settings
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body FilterSettingsDTO true "filter payload"
// @Success  200 {object} FilterSettingsDTO
// @Router   /api/admin/settings/filter [put]
func AdminUpdateFilterSettings(w http.ResponseWriter, r *http.Request) {
	var body FilterSettingsDTO
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	action := strings.TrimSpace(body.Action)
	if action == "" {
		action = "flag"
	}
	if action != "flag" && action != "reject" {
		jsonError(w, "invalid action", http.StatusBadRequest)
		return
	}
	if err := db.UpdateFilterSettings(body.Enabled, body.Words, action); err != nil {
		jsonError(w, "failed to update", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "settings.filter.update", "settings", "filter",
		fmt.Sprintf("%s updated content filter settings (%s)", auditActorFromRequest(r).displayName(), action),
		map[string]any{"enabled": body.Enabled, "action": action, "word_count": len(parseBlockedWords(body.Words))},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, FilterSettingsDTO{Enabled: body.Enabled, Words: body.Words, Action: action})
}

// AdminGetBranding gets branding.
// @Summary  Get branding
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} map[string]string
// @Router   /api/admin/settings/branding [get]
func AdminGetBranding(w http.ResponseWriter, r *http.Request) {
	b, _ := db.GetBranding()
	writeJSON(w, http.StatusOK, map[string]string{"brand": b})
}

// AdminUpdateBranding updates branding.
// @Summary  Update branding
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body map[string]string true "brand payload"
// @Success  200 {object} map[string]string
// @Router   /api/admin/settings/branding [put]
func AdminUpdateBranding(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Brand string `json:"brand"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := db.UpdateBranding(body.Brand); err != nil {
		log.Printf("update branding: %v", err)
		jsonError(w, "failed to update branding", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "settings.branding.update", "settings", "branding",
		fmt.Sprintf("%s updated branding", auditActorFromRequest(r).displayName()),
		map[string]any{"brand": auditPreview(body.Brand, 200)}, "success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]string{"brand": body.Brand})
}

// OTelValues is one view (stored or effective) of the OTel configuration.
type OTelValues struct {
	Endpoint    string `json:"endpoint"`
	ServiceName string `json:"service_name"`
	Headers     string `json:"headers"`
}

// OTelSettingsDTO reports the stored and the effective OpenTelemetry
// configuration, where each value came from, and whether a restart is needed.
type OTelSettingsDTO struct {
	Enabled         bool       `json:"enabled"`
	Endpoint        string     `json:"endpoint"`
	ServiceName     string     `json:"service_name"`
	Headers         string     `json:"headers"`
	Stored          OTelValues `json:"stored"`
	Effective       OTelValues `json:"effective"`
	Source          OTelValues `json:"source"`
	RestartRequired bool       `json:"restart_required"`
}

func otelSettingsDTO() OTelSettingsDTO {
	stored := otelcfg.Stored{}
	if s, err := db.GetOTelSettings(); err == nil {
		stored = otelcfg.Stored{Endpoint: s.Endpoint, ServiceName: s.ServiceName, Headers: s.Headers}
	}
	applied := otelcfg.Applied()
	return OTelSettingsDTO{
		Enabled:         applied.Enabled(),
		Endpoint:        applied.Endpoint,
		ServiceName:     applied.ServiceName,
		Headers:         applied.Headers,
		Stored:          OTelValues{Endpoint: stored.Endpoint, ServiceName: stored.ServiceName, Headers: stored.Headers},
		Effective:       OTelValues{Endpoint: applied.Endpoint, ServiceName: applied.ServiceName, Headers: applied.Headers},
		Source:          OTelValues{Endpoint: applied.EndpointSource, ServiceName: applied.ServiceNameSource, Headers: applied.HeadersSource},
		RestartRequired: otelcfg.RestartRequired(stored, applied),
	}
}

// AdminOTelStatus returns the effective OpenTelemetry status.
// @Summary  OTel status
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} OTelSettingsDTO
// @Router   /api/admin/otel/status [get]
func AdminOTelStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, otelSettingsDTO())
}

// AdminGetOTelSettings returns the stored and effective OTel settings.
// @Summary  Get OTel settings
// @Tags     admin
// @Produce  json
// @Security CookieAuth
// @Success  200 {object} OTelSettingsDTO
// @Router   /api/admin/settings/otel [get]
func AdminGetOTelSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, otelSettingsDTO())
}

// AdminUpdateOTelSettings stores new OTel settings; they apply on restart.
// @Summary  Update OTel settings
// @Tags     admin
// @Accept   json
// @Produce  json
// @Security CookieAuth
// @Param    body body object{endpoint=string,service_name=string,headers=string} true "OTel settings"
// @Success  200 {object} OTelSettingsDTO
// @Failure  400 {object} map[string]any
// @Router   /api/admin/settings/otel [put]
func AdminUpdateOTelSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint    string `json:"endpoint"`
		ServiceName string `json:"service_name"`
		Headers     string `json:"headers"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Endpoint = strings.TrimSpace(req.Endpoint)
	req.ServiceName = strings.TrimSpace(req.ServiceName)
	req.Headers = strings.TrimSpace(req.Headers)
	if req.Endpoint != "" {
		u, err := url.Parse(req.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			jsonError(w, "endpoint must be an http(s) url", http.StatusBadRequest)
			return
		}
	}
	if err := db.UpdateOTelSettings(req.Endpoint, req.ServiceName, req.Headers); err != nil {
		jsonError(w, "could not save settings", http.StatusInternalServerError)
		return
	}
	recordAuditStatus(r, "settings.otel.update", "settings", "otel",
		fmt.Sprintf("%s updated OpenTelemetry settings", auditActorFromRequest(r).displayName()),
		map[string]any{"endpoint": req.Endpoint, "service_name": req.ServiceName, "headers_set": req.Headers != ""},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, otelSettingsDTO())
}

func AdminCloneEvent(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	src, err := db.GetEventByID(id)
	if err != nil || src == nil {
		writeLookupFailureMessage(w, err, "not found")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = src.Name
	}
	// code generation try <code>-copy etc. Let db.CloneEvent handle uniqueness but we also generate candidate here
	candidate := src.Code + "-copy"
	exists, _ := db.EventCodeExists(candidate)
	if exists {
		for i := 2; i < 100; i++ {
			c := fmt.Sprintf("%s-copy%d", src.Code, i)
			ex, _ := db.EventCodeExists(c)
			if !ex {
				candidate = c
				break
			}
		}
		if ex, _ := db.EventCodeExists(candidate); ex {
			if rc, err := genRoomCode(); err == nil {
				candidate = src.Code + "-" + strings.ToLower(rc)
			}
		}
	}
	newID, err := db.CloneEvent(id, candidate, name)
	if err != nil {
		jsonError(w, "failed to clone", http.StatusInternalServerError)
		return
	}
	ev, err := db.GetEventByID(newID)
	if err != nil || ev == nil {
		jsonError(w, "failed to load cloned event", http.StatusInternalServerError)
		return
	}
	brand := ensureBranding(ev)
	recordAuditStatus(r, "event.clone", "event", ev.ID,
		fmt.Sprintf("%s cloned event #%d (%s) to event #%d %q (%s)", auditActorFromRequest(r).displayName(), id, src.Name, ev.ID, ev.Name, ev.Code),
		map[string]any{"source_event_id": id, "source_event_name": src.Name, "event_id": ev.ID, "name": ev.Name, "code": ev.Code},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, eventDTO(ev, brand))
}

func AdminGetWebhookSettings(w http.ResponseWriter, r *http.Request) {
	u, secret, enabled, events, err := db.GetWebhookSettings()
	if err != nil {
		jsonError(w, "failed", http.StatusInternalServerError)
		return
	}
	if events == nil {
		events = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": u, "enabled": enabled, "events": events, "webhook_secret_set": secret != ""})
}

func AdminUpdateWebhookSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL     *string  `json:"url"`
		Secret  *string  `json:"secret"`
		Enabled *bool    `json:"enabled"`
		Events  []string `json:"events"`
	}
	// capture raw to detect secret absence
	var raw map[string]json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	_ = json.Unmarshal(raw["url"], &body.URL)
	// Events may be absent
	if v, ok := raw["events"]; ok {
		_ = json.Unmarshal(v, &body.Events)
	}
	if v, ok := raw["enabled"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err == nil {
			body.Enabled = &b
		} else {
			var n int
			if err2 := json.Unmarshal(v, &n); err2 == nil {
				bb := n != 0
				body.Enabled = &bb
			}
		}
	}
	_, hasSecret := raw["secret"]
	if hasSecret {
		var s string
		_ = json.Unmarshal(raw["secret"], &s)
		body.Secret = &s
	}
	u, secret, enabled, events, err := db.GetWebhookSettings()
	if err != nil {
		jsonError(w, "failed", http.StatusInternalServerError)
		return
	}
	if body.URL != nil {
		u = strings.TrimSpace(*body.URL)
	}
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	if _, ok := raw["events"]; ok {
		events = body.Events
		if events == nil {
			events = []string{}
		}
	}
	if hasSecret {
		s := ""
		if body.Secret != nil {
			s = *body.Secret
		}
		if s != "" {
			secret = s
		} else if body.Secret != nil && s == "" {
			// empty string provided: if secret field explicitly empty, preserve? spec says empty/absent secret preserves stored one; so don't clear
		}
	}
	if err := db.UpdateWebhookSettings(u, secret, enabled, events); err != nil {
		jsonError(w, "failed to update", http.StatusInternalServerError)
		return
	}
	nu, ns, ne, nev, _ := db.GetWebhookSettings()
	if nev == nil {
		nev = []string{}
	}
	recordAuditStatus(r, "settings.webhooks.update", "settings", "webhooks",
		fmt.Sprintf("%s updated webhook settings", auditActorFromRequest(r).displayName()),
		map[string]any{"url_set": strings.TrimSpace(nu) != "", "enabled": ne, "events": nev, "secret_set": ns != "", "secret_changed": hasSecret},
		"success", http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"url": nu, "enabled": ne, "events": nev, "webhook_secret_set": ns != ""})
}

func AdminTestWebhook(w http.ResponseWriter, r *http.Request) {
	u, secret, _, _, err := db.GetWebhookSettings()
	if err != nil {
		jsonError(w, "failed", http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(u) == "" {
		recordAuditStatus(r, "settings.webhooks.test", "settings", "webhooks",
			fmt.Sprintf("%s attempted webhook test without a configured URL", auditActorFromRequest(r).displayName()),
			map[string]any{"configured": false}, "failure", http.StatusBadRequest)
		jsonError(w, "webhook url not configured", http.StatusBadRequest)
		return
	}
	// Use webhook.Sign for signature, mimic sender envelope
	envelope := map[string]any{"event": "test", "type": "test", "data": map[string]any{"message": "webhook test"}, "timestamp": time.Now().UnixMilli()}
	body, _ := json.Marshal(envelope)
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		jsonError(w, "failed to create request", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Webhook-Event", "test")
	if secret != "" {
		req.Header.Set("X-Signature", webhook.Sign(secret, body))
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		recordAuditStatus(r, "settings.webhooks.test", "settings", "webhooks",
			fmt.Sprintf("%s tested the webhook (delivery failed)", auditActorFromRequest(r).displayName()),
			map[string]any{"ok": false, "delivery_status": 0}, "failure", http.StatusOK)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "status": 0, "body": err.Error()})
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	trunc := string(b)
	if len(trunc) > 2048 {
		trunc = trunc[:2048]
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	outcome := "success"
	if !ok {
		outcome = "failure"
	}
	recordAuditStatus(r, "settings.webhooks.test", "settings", "webhooks",
		fmt.Sprintf("%s tested the webhook (status %d)", auditActorFromRequest(r).displayName(), resp.StatusCode),
		map[string]any{"ok": ok, "delivery_status": resp.StatusCode}, outcome, http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "status": resp.StatusCode, "body": trunc})
}

func AdminEventReport(w http.ResponseWriter, r *http.Request) {
	id := pathID(r, "id")
	ev, err := db.GetEventByID(id)
	if err != nil || ev == nil {
		writeLookupFailure(w, err, "event")
		return
	}
	brand, _ := db.GetBranding()
	qs, _ := db.ListQuestions(id)
	fb, _ := db.ListFeedbackQuestions(id)
	if qs == nil {
		qs = []db.Question{}
	}
	if fb == nil {
		fb = []db.Question{}
	}
	toReportQ := func(qlist []db.Question) []ReportQuestion {
		out := make([]ReportQuestion, 0, len(qlist))
		for _, q := range qlist {
			st, _ := db.GetQuestionStats(q.ID)
			var rows []ReportResultRow
			var nps *float64
			var avgRank *float64
			total := 0
			if st != nil {
				total = st.Total
				rows = make([]ReportResultRow, 0, len(st.Results))
				for _, rr := range st.Results {
					rows = append(rows, ReportResultRow{Label: rr.Label, Count: rr.Count})
				}
				if st.NPS != nil {
					v := float64(*st.NPS)
					nps = &v
				}
				// avg rank: average of AvgRank across ranking results if any
				if q.Kind == "ranking" && len(st.Results) > 0 {
					sum := 0.0
					cnt := 0
					for _, rr := range st.Results {
						if rr.Count > 0 {
							sum += rr.AvgRank
							cnt++
						}
					}
					if cnt > 0 {
						v := sum / float64(cnt)
						avgRank = &v
					}
				}
			}
			var ci *int
			if q.CorrectIndex != nil {
				v := *q.CorrectIndex
				ci = &v
			}
			out = append(out, ReportQuestion{Prompt: q.Prompt, Kind: q.Kind, Total: total, Results: rows, NPS: nps, AvgRank: avgRank, CorrectIndex: ci, ShowResults: q.ShowResults, Options: q.Options})
		}
		return out
	}
	questions := toReportQ(qs)
	feedback := toReportQ(fb)
	qaRows, _ := db.ListQA(id, "approved")
	var qa []ReportQA
	for _, q := range qaRows {
		qa = append(qa, ReportQA{Body: q.Body, Author: q.Author, Votes: q.Votes})
	}
	if qa == nil {
		qa = []ReportQA{}
	}
	lb, _ := db.GetLeaderboard(id)
	var leaderboard []ReportLeaderboardRow
	for _, e := range lb {
		leaderboard = append(leaderboard, ReportLeaderboardRow{Rank: e.Rank, Name: e.Name, Emoji: e.Emoji, Color: e.Color, Points: e.Points})
	}
	if leaderboard == nil {
		leaderboard = []ReportLeaderboardRow{}
	}
	stats, _ := db.EventStats(id)
	statsMap := map[string]any{}
	if stats != nil {
		statsMap["participants"] = stats.Participants
		statsMap["answers"] = stats.Answers
		statsMap["qa_total"] = stats.QA
		statsMap["questions"] = stats.Questions
		statsMap["votes"] = stats.Votes
	}
	data := ReportData{Event: ReportEvent{Name: ev.Name, Code: ev.Code, Description: ev.Description, Date: ev.EventDate, Status: ev.Status, Brand: brand}, GeneratedAt: time.Now(), Questions: questions, Feedback: feedback, QA: qa, Leaderboard: leaderboard, Stats: statsMap}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"event-%s-report.html\"", ev.Code))
	if err := RenderEventReport(w, data); err != nil {
		log.Printf("report render: %v", err)
	}
}
