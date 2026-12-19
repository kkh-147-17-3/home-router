package security

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Component struct {
	Enabled bool   `json:"enabled"`
	Running bool   `json:"running"`
	Checked int64  `json:"checked"`
	LastOK  int64  `json:"lastOK"`
	Since   int64  `json:"since"`
	Dropped uint64 `json:"dropped"`
}
type analysis struct {
	wanChanged bool
	tx         *sql.Tx
	rules      map[string]Rule
	dedup      int64
	err        error
}

func (a *analysis) exec(query string, args ...any) {
	if a.err == nil {
		_, a.err = a.tx.Exec(query, args...)
	}
}
func (a *analysis) scan(row *sql.Row, out ...any) bool {
	err := row.Scan(out...)
	if err != nil && !errors.Is(err, sql.ErrNoRows) && a.err == nil {
		a.err = err
	}
	return err == nil
}

// Candidate carries only the evidence needed for a finding.
type candidate struct {
	rule                          Rule
	severity, key, target, reason string
	trigger                       Event
	evidence                      []Event
	persistent                    bool
}

func (a *analysis) evaluate(e Event) {
	key := e.Target
	emit := func(id, severity, reason string, proof ...Event) {
		r := a.rules[id]
		if !r.Enabled || e.At < r.Effective {
			return
		}
		group := id + ":" + key
		if strings.HasPrefix(id, "login_") || id == "suspicious_login" {
			group = "auth:" + key
		}
		a.alert(candidate{r, severity, group, key, reason, e, proof, id == "collector_failure" || e.Kind == "ddns.mismatch"})
	}
	switch e.Kind {
	case "auth.failure", "auth.success":
		key = e.Peer
		id := "login_failure"
		if e.Kind == "auth.success" {
			id = "suspicious_login"
		}
		r := a.rules[id]
		if !r.Enabled || key == "" {
			return
		}
		start := max(e.At-int64(r.Window)*minute, r.Effective-1)
		if e.Kind == "auth.failure" {
			var closed int64
			a.scan(a.tx.QueryRow("SELECT coalesce(max(closed_ms),0) FROM security_alerts WHERE group_key=?", "auth:"+key), &closed)
			start = max(start, closed)
		}
		// A successful login consumes the preceding failures for this address.
		var previous int64
		a.scan(a.tx.QueryRow("SELECT coalesce(max(seq),0) FROM security_events WHERE kind='auth.success' AND peer_ip=? AND observed_ms>=? AND event_id<>?", key, start, e.ID), &previous)
		rows, err := a.tx.Query("SELECT data FROM security_events WHERE kind='auth.failure' AND peer_ip=? AND observed_ms>? AND observed_ms<=? AND seq>? ORDER BY seq DESC LIMIT ?", key, start, e.At, previous, r.Threshold)
		if err != nil {
			a.err = err
			return
		}
		var proof []Event
		for rows.Next() {
			var v Event
			var data string
			if err = rows.Scan(&data); err != nil {
				break
			}
			if err = json.Unmarshal([]byte(data), &v); err != nil {
				break
			}
			proof = append(proof, v)
		}
		rows.Close()
		if err != nil {
			a.err = err
			return
		}
		if err = rows.Err(); err != nil {
			a.err = err
			return
		}
		if len(proof) < r.Threshold {
			return
		}
		reason := fmt.Sprintf("%d분 내 로그인 실패 %d회 이상", r.Window, r.Threshold)
		if e.Kind == "auth.success" {
			emit(id, "critical", reason+" 후 로그인 성공", proof...)
		} else {
			emit(id, "high", reason, proof...)
		}
	case "nat.forward.add", "nat.forward.remove", "nat.reapply":
		if e.Outcome != "success" {
			if e.Rollback == "failed" {
				emit("port_forward_failure", "critical", "포워딩 변경과 복구 모두 실패")
			} else {
				emit("port_forward_failure", "high", "포워딩 적용 또는 저장 실패")
			}
			return
		}
		if e.Kind != "nat.forward.add" {
			return
		}
		var data string
		var old Event
		if e.Session != "" && a.scan(a.tx.QueryRow("SELECT data FROM security_events WHERE kind='nat.forward.remove' AND session_ref=? AND target=? AND outcome='success' AND observed_ms>? AND observed_ms<=? ORDER BY seq DESC LIMIT 1", e.Session, key, e.At-10*minute, e.At), &data) && json.Unmarshal([]byte(data), &old) == nil && old.Before != e.After {
			emit("port_forward_change", "high", "같은 세션에서 포워딩 내부 대상 교체", old)
		} else {
			emit("port_forward_change", "medium", "새 포워딩 규칙 적용")
		}
	case "storage.gap":
		if key == "events.db" || key == "audit" || key == "security.db" {
			a.exec("UPDATE samples SET coverage=-1 WHERE slot>=?", e.At/(15*minute)*(15*minute)-15*minute)
		}
		emit("storage_failure", "high", "이벤트 저장 장애 또는 누락")
	case "collector.status":
		if e.Outcome == "recovered" {
			a.recover("collector_failure:"+key, e)
			return
		}
		if e.Count >= int64(a.rules["collector_failure"].Seconds)*1000 {
			emit("collector_failure", "high", "수집기 중단 지속")
		}
	case "dns.filter":
		if e.Outcome == "disabled" {
			emit("ad_filter_disabled", "low", "광고 필터 해제")
		}
	case "ddns.mismatch":
		key = e.Service + "/" + e.Target
		if e.Count >= int64(a.rules["ddns_failure"].Window)*minute {
			emit("ddns_failure", "medium", "WAN 주소와 DDNS 성공 주소 불일치")
		}
	case "dns.reload", "ddns.update":
		id := "blocklist_failure"
		label := "차단 목록"
		if e.Kind == "ddns.update" {
			id = "ddns_failure"
			label = "DDNS"
			key = e.Service + "/" + key
		}
		r := a.rules[id]
		if !r.Enabled {
			return
		}
		stateKey := fmt.Sprintf("%s/%d/%s", id, r.Version, key)
		if id == "ddns_failure" {
			// A change of provider or WAN address breaks the failure streak.
			a.exec("DELETE FROM rule_state WHERE key LIKE 'ddns_failure/%' AND key<>?", stateKey)
		}
		if e.Outcome == "success" {
			a.exec("DELETE FROM rule_state WHERE key=?", stateKey)
			a.recover(id+":"+key, e)
			return
		}
		var list []Event
		a.state(stateKey, e.At, &list)
		list = append(list, e)
		if len(list) >= r.Threshold {
			list = list[len(list)-r.Threshold:]
			emit(id, "medium", fmt.Sprintf("%s 갱신 %d회 연속 실패", label, r.Threshold), list...)
		}
		a.put(stateKey, e.At+day, list)
	case "lease.bound", "lease.initial", "lease.renew":
		if e.Device == "" {
			return
		}
		res, err := a.tx.Exec("INSERT OR IGNORE INTO device_inventory VALUES(?,?,?,?)", e.Device, e.At, e.At, key)
		if err != nil {
			a.err = err
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			a.exec("UPDATE device_inventory SET last_seen=?,label=? WHERE device_ref=?", e.At, key, e.Device)
		}
		if n == 1 && e.Kind == "lease.bound" {
			key = e.Device
			emit("new_device", "low", "처음 확인된 DHCP 임대")
		}
	}
}
func (a *analysis) state(k string, at int64, dst any) bool {
	var data string
	return a.scan(a.tx.QueryRow("SELECT data FROM rule_state WHERE key=? AND expires_ms>?", k, at), &data) && json.Unmarshal([]byte(data), dst) == nil
}
func (a *analysis) put(k string, expiry int64, v any) {
	a.exec("INSERT OR REPLACE INTO rule_state VALUES(?,?,?)", k, expiry, encode(v))
}
