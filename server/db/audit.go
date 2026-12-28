package db

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AuditEntry is one append-only audit trail row. Actor fields are snapshots so
// entries survive account renames and deletions.
type AuditEntry struct {
	ID            int64     `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	ActorType     string    `json:"actor_type"`
	ActorID       int64     `json:"actor_id"`
	ActorUsername string    `json:"actor_username"`
	ActorRole     string    `json:"actor_role"`
	AuthMethod    string    `json:"auth_method"`
	IP            string    `json:"ip"`
	UserAgent     string    `json:"user_agent"`
	Action        string    `json:"action"`
	EntityType    string    `json:"entity_type"`
	EntityID      int64     `json:"entity_id"`
	TargetType    string    `json:"target_type"`
	TargetID      string    `json:"target_id"`
	Summary       string    `json:"summary"`
	Metadata      string    `json:"metadata"`
	Outcome       string    `json:"outcome"`
	Status        string    `json:"status"`
	HTTPStatus    int       `json:"http_status"`
}

// AuditInput is the write model for RecordAudit.
type AuditInput struct {
	ActorType     string
	ActorID       int64
	ActorUsername string
	ActorRole     string
	AuthMethod    string
	IP            string
	UserAgent     string
	Action        string
	EntityType    string
	EntityID      int64
	TargetType    string
	TargetID      string
	Summary       string
	Metadata      string
	Outcome       string
	HTTPStatus    int
}

// AuditFilter narrows ListAudit. Zero values mean "no filter".
type AuditFilter struct {
	Actor      string
	Action     string
	EntityType string
	EntityID   string
	TargetType string
	TargetID   string
	IP         string
	Outcome    string
	From       string
	To         string
	Limit      int
	Offset     int
}

func auditTableDDL() string {
	return `
	CREATE TABLE IF NOT EXISTS audit_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
		actor_type TEXT NOT NULL DEFAULT '',
		actor_id INTEGER NOT NULL DEFAULT 0,
		actor_username TEXT NOT NULL DEFAULT '',
		actor_role TEXT NOT NULL DEFAULT '',
		auth_method TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT '',
		user_agent TEXT NOT NULL DEFAULT '',
		action TEXT NOT NULL,
		entity_type TEXT NOT NULL DEFAULT '',
		entity_id INTEGER NOT NULL DEFAULT 0,
		target_type TEXT NOT NULL DEFAULT '',
		target_id TEXT NOT NULL DEFAULT '',
		summary TEXT NOT NULL DEFAULT '',
		metadata TEXT NOT NULL DEFAULT '{}',
		outcome TEXT NOT NULL DEFAULT 'success',
		http_status INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_audit_log_created_at ON audit_log(created_at);
	CREATE INDEX IF NOT EXISTS idx_audit_log_actor ON audit_log(actor_username, actor_id);
	CREATE INDEX IF NOT EXISTS idx_audit_log_action ON audit_log(action);
	CREATE INDEX IF NOT EXISTS idx_audit_log_target ON audit_log(target_type, target_id);
	CREATE INDEX IF NOT EXISTS idx_audit_log_entity ON audit_log(entity_type, entity_id);
	CREATE INDEX IF NOT EXISTS idx_audit_log_ip ON audit_log(ip);
	`
}

// RecordAudit appends one row. Append-only: there is deliberately no update or
// delete API; only PruneAudit removes rows.
func RecordAudit(in AuditInput) (int64, error) {
	if DB == nil {
		return 0, fmt.Errorf("audit: database not initialized")
	}
	if strings.TrimSpace(in.Action) == "" {
		return 0, fmt.Errorf("audit: action is required")
	}
	entityType := in.EntityType
	if entityType == "" {
		entityType = in.TargetType
	}
	targetType := in.TargetType
	if targetType == "" {
		targetType = entityType
	}
	targetID := in.TargetID
	entityID := in.EntityID
	if targetID == "" && entityID != 0 {
		targetID = fmt.Sprintf("%d", entityID)
	}
	if entityID == 0 {
		if n, err := parseInt64(targetID); err == nil {
			entityID = n
		}
	}
	outcome := in.Outcome
	if outcome == "" {
		outcome = "success"
	}
	metadata := in.Metadata
	if strings.TrimSpace(metadata) == "" {
		metadata = "{}"
	}
	userAgent := in.UserAgent
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	summary := in.Summary
	if len(summary) > 1000 {
		summary = summary[:1000]
	}
	res, err := DB.Exec(`INSERT INTO audit_log
		(created_at, actor_type, actor_id, actor_username, actor_role, auth_method, ip, user_agent,
		 action, entity_type, entity_id, target_type, target_id, summary, metadata, outcome, http_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		in.ActorType, in.ActorID, in.ActorUsername, in.ActorRole, in.AuthMethod, in.IP, userAgent,
		in.Action, entityType, entityID, targetType, targetID, summary, metadata, outcome, in.HTTPStatus)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func parseInt64(s string) (int64, error) {
	s = strings.TrimSpace(s)
	var n int64
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	_, err := fmt.Sscanf(s, "%d", &n)
	if err != nil || fmt.Sprintf("%d", n) != s {
		return 0, fmt.Errorf("not an integer")
	}
	return n, nil
}

// ListAudit returns audit entries newest-first matching the filter.
func ListAudit(f AuditFilter) ([]AuditEntry, error) {
	if DB == nil {
		return nil, fmt.Errorf("audit: database not initialized")
	}
	where := []string{"1=1"}
	args := []any{}
	add := func(clause string, v any) {
		where = append(where, clause)
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Actor); v != "" {
		add("(actor_username LIKE ? OR CAST(actor_id AS TEXT) = ? OR actor_type = ?)", "%"+v+"%")
		// The clause has three placeholders; append the remaining two args.
		args = append(args, v, v)
	}
	if v := strings.TrimSpace(f.Action); v != "" {
		add("action = ?", v)
	}
	if v := strings.TrimSpace(f.EntityType); v != "" {
		add("entity_type = ?", v)
	}
	if v := strings.TrimSpace(f.EntityID); v != "" {
		add("CAST(entity_id AS TEXT) = ?", v)
	}
	if v := strings.TrimSpace(f.TargetType); v != "" {
		add("target_type = ?", v)
	}
	if v := strings.TrimSpace(f.TargetID); v != "" {
		add("target_id = ?", v)
	}
	if v := strings.TrimSpace(f.IP); v != "" {
		add("ip = ?", v)
	}
	if v := strings.TrimSpace(f.Outcome); v != "" {
		add("outcome = ?", v)
	}
	if v := strings.TrimSpace(f.From); v != "" {
		add("created_at >= ?", normalizeAuditBound(v, false))
	}
	if v := strings.TrimSpace(f.To); v != "" {
		add("created_at <= ?", normalizeAuditBound(v, true))
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		if limit > 500 {
			limit = 500
		} else if limit <= 0 {
			limit = 100
		}
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query := "SELECT id, created_at, actor_type, actor_id, actor_username, actor_role, auth_method, ip, user_agent, action, entity_type, entity_id, target_type, target_id, summary, metadata, outcome, http_status FROM audit_log WHERE " +
		strings.Join(where, " AND ") + " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var created string
		if err := rows.Scan(&e.ID, &created, &e.ActorType, &e.ActorID, &e.ActorUsername, &e.ActorRole,
			&e.AuthMethod, &e.IP, &e.UserAgent, &e.Action, &e.EntityType, &e.EntityID,
			&e.TargetType, &e.TargetID, &e.Summary, &e.Metadata, &e.Outcome, &e.HTTPStatus); err != nil {
			return nil, err
		}
		if t, err := parseTime(created); err == nil {
			e.CreatedAt = t.UTC()
		}
		e.Status = e.Outcome
		out = append(out, e)
	}
	return out, rows.Err()
}

func normalizeAuditBound(v string, end bool) string {
	v = strings.TrimSpace(v)
	if len(v) == 10 {
		if end {
			return v + "T23:59:59.999Z"
		}
		return v + "T00:00:00.000Z"
	}
	if t, err := parseTime(v); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return v
}

// PruneAudit deletes audit entries older than the given number of days. A
// non-positive window means "keep forever" and deletes nothing.
func PruneAudit(retentionDays int) (int64, error) {
	if DB == nil {
		return 0, fmt.Errorf("audit: database not initialized")
	}
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format("2006-01-02T15:04:05.000Z")
	res, err := DB.Exec("DELETE FROM audit_log WHERE created_at < ?", cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// GetAuditRetentionDays returns the configured audit retention window in days.
// Zero means keep forever.
func GetAuditRetentionDays() (int, error) {
	var n sql.NullInt64
	err := DB.QueryRow("SELECT audit_retention_days FROM settings WHERE id=1").Scan(&n)
	if err != nil {
		return 0, err
	}
	if !n.Valid || n.Int64 < 0 {
		return 0, nil
	}
	return int(n.Int64), nil
}

// SetAuditRetentionDays stores the audit retention window in days.
func SetAuditRetentionDays(days int) error {
	if days < 0 {
		days = 0
	}
	_, err := DB.Exec("UPDATE settings SET audit_retention_days=?, updated_at=CURRENT_TIMESTAMP WHERE id=1", days)
	return err
}
