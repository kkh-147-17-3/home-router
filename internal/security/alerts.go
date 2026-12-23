package security

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrConflict = errors.New("revision conflict")
	ErrMissing  = errors.New("not found")
)

func (a *analysis) attach(id, role string, e Event) {
	if e.Source == "" {
		e.Source = "audit"
	}
	a.exec(`INSERT OR IGNORE INTO alert_events SELECT ?,?,?,?,?,?,?
 WHERE (SELECT count(*) FROM alert_events WHERE alert_id=?)<200 OR ? IN ('observation','promotion','recovery')`, id, e.Source, e.ID, role, e.At, e.Country, encode(e), id, role)
}
func (a *analysis) track(id, action, actor string, at int64, prev, note, req string, status string) {
	if status != "" {
		a.exec("UPDATE security_alerts SET status=?,closed_ms=CASE WHEN ?='investigating' THEN NULL ELSE ? END WHERE id=?", status, status, at, id)
	}
	a.exec("UPDATE security_alerts SET revision=revision+1 WHERE id=?", id)
	a.exec(`INSERT INTO alert_history(alert_id,action,actor_ref,at_ms,from_status,to_status,note,request_id,revision,rule_id,rule_version)
 SELECT id,?,?,?,CASE WHEN ?='' AND ?<>'created' THEN status ELSE ? END,status,?,NULLIF(?,''),revision,rule_id,rule_version FROM security_alerts WHERE id=?`, action, actor, at, prev, action, prev, note, req, id)
}
func (a *analysis) recover(key string, e Event) {
	var id string
	if a.scan(a.tx.QueryRow(`SELECT id FROM security_alerts WHERE group_key=? AND closed_ms IS NULL AND NOT EXISTS(SELECT 1 FROM alert_events WHERE alert_id=security_alerts.id AND role='recovery') ORDER BY last_ms DESC LIMIT 1`, key), &id) {
		a.attach(id, "recovery", e)
		a.track(id, "recovered", "", e.At, "", "Normal operation restored", "", "")
	}
}
func (a *analysis) alert(c candidate) {
	if a.err != nil {
		return
	}
	e := c.trigger
	var id, severity, rule string
	var last int64
	var version int
	// Closing an incident must not let delayed observations recreate it.
	var closed int64
	a.scan(a.tx.QueryRow("SELECT coalesce(max(closed_ms),0) FROM security_alerts WHERE group_key=?", c.key), &closed)
	if closed >= e.At {
		return
	}
	ok := a.scan(a.tx.QueryRow(`SELECT id,severity,rule_id,last_ms,rule_version FROM security_alerts WHERE group_key=? AND closed_ms IS NULL AND NOT EXISTS (SELECT 1 FROM alert_events WHERE alert_id=security_alerts.id AND role='recovery') ORDER BY last_ms DESC LIMIT 1`, c.key), &id, &severity, &rule, &last, &version)
	action, role := "created", "trigger"
	promote := rule == "login_failure" && c.rule.ID == "suspicious_login"
	if !ok || !promote && (rule != c.rule.ID || version != c.rule.Version || !c.persistent && e.At-last > a.dedup) {
		id = uid()
		a.exec("INSERT INTO security_alerts VALUES(?,?,?,?,?,'new',?,?,?,?,1,0,NULL)", id, c.key, c.rule.ID, c.rule.Version, c.severity, c.target, c.reason, e.At, e.At)
		a.exec(`INSERT INTO security_stats_hourly VALUES(?,'created','all',1,1) ON CONFLICT DO UPDATE SET value=value+1`, e.At/hour*hour)
	} else {
		if c.persistent {
			return
		}
		var dup int
		if a.scan(a.tx.QueryRow("SELECT 1 FROM alert_events WHERE alert_id=? AND event_id=?", id, e.ID), &dup) {
			return
		}
		levels := []string{"low", "medium", "high", "critical"}
		action = "repeated"
		if slices.Index(levels, c.severity) > slices.Index(levels, severity) {
			action = "escalated"
			role = "promotion"
		}
		if slices.Index(levels, c.severity) >= slices.Index(levels, severity) {
			a.exec("UPDATE security_alerts SET rule_id=?,rule_version=?,severity=?,reason=? WHERE id=?", c.rule.ID, c.rule.Version, c.severity, c.reason, id)
		}
		a.exec("UPDATE security_alerts SET last_ms=max(last_ms,?),hit_count=hit_count+1 WHERE id=?", e.At, id)
	}
	a.attach(id, role, e)
	for _, v := range c.evidence {
		a.attach(id, "evidence", v)
	}
	a.track(id, action, "", e.At, "", c.reason, "", "")
}

type Change struct {
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	Note      string `json:"note"`
	RequestID string `json:"requestId"`
	Revision  int    `json:"revision"`
}

func (s *Store) Change(id, actor, action string, c Change) (int, error) {
	note := strings.TrimSpace(c.Note)
	if action == "status" {
		if !slices.Contains([]string{"investigating", "resolved", "false_positive", "expected"}, c.Status) {
			return 0, ErrInvalid
		}
		note = strings.TrimSpace(c.Reason)
	} else if action != "note" || c.Status != "" {
		return 0, ErrInvalid
	}
	if note == "" && c.Status != "investigating" || utf8.RuneCountInString(note) > 1000 || len(c.RequestID) < 8 || len(c.RequestID) > 128 {
		return 0, ErrInvalid
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var target, prev, by, body, kind string
	var rev int
	err = tx.QueryRow("SELECT alert_id,revision,actor_ref,action,note,to_status FROM alert_history WHERE request_id=?", c.RequestID).Scan(&target, &rev, &by, &kind, &body, &prev)
	if err == nil {
		if target != id || actor != by || action != kind || body != note || action == "status" && prev != c.Status {
			return 0, ErrConflict
		}
		return rev, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	err = tx.QueryRow("SELECT status,revision FROM security_alerts WHERE id=?", id).Scan(&prev, &rev)
	if err == sql.ErrNoRows {
		return 0, ErrMissing
	}
	if err != nil {
		return 0, err
	}
	if rev != c.Revision || action == "status" && (prev != "new" && prev != "investigating" || prev == c.Status) {
		return 0, ErrConflict
	}
	a := analysis{tx: tx}
	a.track(id, action, actor, s.now().UnixMilli(), prev, note, c.RequestID, c.Status)
	if a.err != nil {
		return 0, a.err
	}
	return rev + 1, tx.Commit()
}
