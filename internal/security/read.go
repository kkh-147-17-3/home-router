package security

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"home-router/internal/config"
	"strconv"
	"strings"
)

type Row = map[string]any
type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func query(db queryer, q string, args ...any) ([]Row, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for rows.Next() {
		row := Row{}
		cells := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range cells {
			ptr[i] = &cells[i]
		}
		if err := rows.Scan(ptr...); err != nil {
			return nil, err
		}
		for i, c := range cols {
			v := cells[i]
			if c == "summary" || c == "params" || c == "data" {
				if str, ok := v.(string); ok {
					v = json.RawMessage(str)
				}
			}
			row[c] = v
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

const projection = `SELECT id,rule_id AS ruleId,rule_version AS ruleVersion,severity,status,target,reason,
 first_ms AS firstAt,last_ms AS lastAt,hit_count AS hits,revision,
 (SELECT count(*) FROM alert_events WHERE alert_id=a.id) AS evidenceCount FROM security_alerts a `

type Filter struct {
	Since, From, To                                                                  int64
	Status, Severity, Rule, Country, Kind, Peer, Service, Device, Result, Cursor, ID string
	Limit, Offset                                                                    int
}

func (s *Store) Alerts(f Filter) (Row, error) {
	w := "WHERE 1=1"
	args := []any{}
	add := func(expr string, v any) { w += " AND " + expr; args = append(args, v) }
	if f.From > 0 {
		add("first_ms>=?", f.From)
	}
	if f.To > 0 {
		add("first_ms<?", f.To)
	}
	if f.Status == "open" {
		w += " AND closed_ms IS NULL"
	} else if f.Status != "" {
		add("status=?", f.Status)
	}
	if f.Severity != "" {
		add("severity=?", f.Severity)
	}
	if f.Rule != "" {
		add("rule_id=?", f.Rule)
	}
	if f.Country != "" {
		w += " AND EXISTS(SELECT 1 FROM alert_events WHERE alert_id=a.id AND country=? AND observed_ms>=?)"
		args = append(args, f.Country, f.Since)
	}
	if f.Cursor != "" {
		add("(last_ms,id)<(SELECT last_ms,id FROM security_alerts WHERE id=?)", f.Cursor)
	}
	items, err := query(s.db, projection+w+" ORDER BY last_ms DESC,id DESC LIMIT ?", append(args, f.Limit+1)...)
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > f.Limit {
		items = items[:f.Limit]
		next = items[len(items)-1]["id"].(string)
	}
	return Row{"items": items, "nextCursor": next}, nil
}
func (s *Store) Detail(id string, offset int) (Row, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := query(tx, projection+" WHERE id=?", id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrMissing
	}
	item := items[0]
	proof, err := query(tx, `SELECT source,event_id AS eventId,role,observed_ms AS at,country,summary,
 CASE WHEN source='raw' THEN 'pending' WHEN EXISTS(SELECT 1 FROM security_events s WHERE s.event_id=e.event_id) THEN 'available' ELSE 'expired' END AS availability
 FROM alert_events e WHERE alert_id=? ORDER BY observed_ms,event_id LIMIT 50 OFFSET ?`, id, offset)
	if err != nil {
		return nil, err
	}
	for _, p := range proof {
		if p["source"] == "raw" {
			p["availability"] = "unavailable"
			if s.raw != nil {
				_, err := s.raw.ByID(p["eventId"].(string))
				if err == nil {
					p["availability"] = "available"
				} else if errors.Is(err, sql.ErrNoRows) {
					p["availability"] = "expired"
				}
			}
		}
	}
	item["evidence"] = proof
	item["history"], err = query(tx, `SELECT action,actor_ref AS actor,at_ms AS at,from_status AS previous,to_status AS status,note,revision,rule_id AS ruleId,rule_version AS ruleVersion FROM alert_history WHERE alert_id=? ORDER BY seq DESC LIMIT 200`, id)
	if err != nil {
		return nil, err
	}
	item["related"], err = query(tx, `SELECT data FROM security_events WHERE session_ref IN (SELECT json_extract(summary,'$.sessionRef') FROM alert_events WHERE alert_id=?) AND event_id NOT IN (SELECT event_id FROM alert_events WHERE alert_id=?) AND observed_ms>=? ORDER BY observed_ms LIMIT 50`, id, id, item["firstAt"])
	if err != nil {
		return nil, err
	}
	if item["ruleId"] == "login_failure" || item["ruleId"] == "suspicious_login" {
		item["context"], err = query(tx, `SELECT data FROM security_events WHERE peer_ip=? AND kind='auth.limited' AND observed_ms BETWEEN ? AND ? ORDER BY observed_ms LIMIT 50`, item["target"], item["firstAt"], item["lastAt"].(int64)+10*minute)
		if err != nil {
			return nil, err
		}
	}
	rules, err := query(tx, "SELECT params FROM detection_rules WHERE rule_id=? AND version=?", item["ruleId"], item["ruleVersion"])
	if err == nil && len(rules) > 0 {
		item["params"] = rules[0]["params"]
	}
	return item, err
}
func (s *Store) Overview(hours int) (Row, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.now().UnixMilli()
	var seq int64
	if err = tx.QueryRow("SELECT coalesce(max(seq),0) FROM alert_history").Scan(&seq); err != nil {
		return nil, err
	}
	result := Row{"asOf": now, "streamCursor": fmt.Sprintf("%s.%d", s.uid, seq)}
	for _, v := range []struct {
		k, q string
		args []any
	}{
		{"counts", "SELECT severity,count(*) AS total,sum(status='new') AS fresh FROM security_alerts WHERE closed_ms IS NULL GROUP BY severity", nil},
		{"latest", projection + "ORDER BY last_ms DESC LIMIT 10", nil},
		{"trend", "SELECT hour_utc AS at,value,coverage FROM security_stats_hourly WHERE metric='created' AND hour_utc>=? ORDER BY hour_utc", []any{now/hour*hour - int64(hours-1)*hour}},
		{"countries", "SELECT country,count(DISTINCT alert_id) AS total,max(CASE severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 ELSE 1 END) AS level FROM alert_events JOIN security_alerts ON id=alert_id WHERE closed_ms IS NULL AND country<>'' AND observed_ms>=? GROUP BY country", []any{now - int64(hours)*hour}},
		{"paths", "SELECT event_id AS eventId,alert_id AS alertId,severity FROM alert_events JOIN security_alerts ON id=alert_id WHERE closed_ms IS NULL AND country<>'' AND observed_ms>=? ORDER BY observed_ms DESC LIMIT 200", []any{now - 15000}},
	} {
		result[v.k], err = query(tx, v.q, v.args...)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
func (s *Store) Changes(cursor string) ([]Row, bool, error) {
	stream, number, ok := strings.Cut(cursor, ".")

	if !ok || stream != s.uid {
		return nil, true, nil
	}
	after, err := strconv.ParseInt(number, 10, 64)
	if err != nil || after < 0 {
		return nil, true, nil
	}
	var first, last int64
	if err := s.db.QueryRow("SELECT coalesce(min(seq),0),coalesce(max(seq),0) FROM alert_history").Scan(&first, &last); err != nil {
		return nil, false, err
	}
	if after > last || after < first-1 {
		return nil, true, nil
	}
	rows, err := query(s.db, "SELECT ?||'.'||seq AS cursor,seq,alert_id AS alertId,action,revision FROM alert_history WHERE seq>? ORDER BY seq LIMIT 201", s.uid, after)
	if err != nil {
		return nil, false, err
	}
	for i, r := range rows {
		if r["seq"].(int64) != after+int64(i)+1 {
			return nil, true, nil
		}
	}
	return rows, len(rows) > 200, nil
}
func (s *Store) Rules() ([]Row, error) {
	return query(s.db, `SELECT rule_id AS id,version,params,effective_ms AS effective,
 (SELECT max(last_ms) FROM security_alerts a WHERE a.rule_id=r.rule_id) AS lastAt,
 (SELECT count(*) FROM security_alerts a WHERE a.rule_id=r.rule_id AND a.status='false_positive') AS falsePositives,
 (SELECT count(*) FROM security_alerts a WHERE a.rule_id=r.rule_id AND a.status='expected') AS expected
 FROM detection_rules r WHERE (rule_id,version) IN (SELECT rule_id,max(version) FROM detection_rules GROUP BY rule_id) ORDER BY rule_id`)
}
func (s *Store) EditRule(actor string, r Rule) error {
	if !config.ValidRule(r.ID, r.Rule) {
		return ErrInvalid
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := loadRules(tx)
	if err != nil {
		return err
	}
	old := current[r.ID]
	if old.Version != r.Version {
		return ErrConflict
	}
	now := s.now().UnixMilli()
	if _, err = tx.Exec("INSERT INTO detection_rules VALUES(?,?,?,?)", r.ID, r.Version+1, encode(r.Rule), now); err != nil {
		return err
	}
	_, err = insertEvent(tx, Event{ID: uid(), At: now, Session: actor, Kind: "rule.changed", Target: r.ID, Before: encode(old.Rule), After: encode(r.Rule), Outcome: "success"})
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil && r.ID == "traffic_anomaly" {
		s.sampling.Store(r.Enabled)
	}
	return err
}
