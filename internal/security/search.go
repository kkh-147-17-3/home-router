package security

import (
	"encoding/base64"
	"encoding/json"
	"home-router/internal/history"
	"math"
)

type position struct{ High, At, Seq int64 }
type cursor struct {
	Audit, Raw position
	To         int64
}

func (s *Store) Events(f Filter) (Row, error) {
	c := cursor{To: f.To}
	if f.Cursor == "" {
		if c.To == 0 {
			c.To = s.now().UnixMilli() + 1
		}
		c.Audit.At = c.To
		c.Raw.At = c.To
		c.Audit.Seq = math.MaxInt64
		c.Raw.Seq = math.MaxInt64
		if err := s.db.QueryRow("SELECT coalesce(max(seq),0) FROM security_events").Scan(&c.Audit.High); err != nil {
			return nil, err
		}
		if s.raw != nil {
			_, c.Raw.High, _, _ = s.raw.Position()
		}
	} else {
		data, err := base64.RawURLEncoding.DecodeString(f.Cursor)
		if err != nil || json.Unmarshal(data, &c) != nil || c.To <= 0 {
			return nil, ErrInvalid
		}
	}
	w := "SELECT seq,observed_ms,data FROM security_events WHERE seq<=? AND observed_ms>=? AND observed_ms<? AND (observed_ms,seq)<(?,?)"
	args := []any{c.Audit.High, f.From, c.To, c.Audit.At, c.Audit.Seq}
	for _, v := range [][2]string{{"kind", f.Kind}, {"peer_ip", f.Peer}, {"outcome", f.Result}, {"event_id", f.ID}, {"json_extract(data,'$.country')", f.Country}, {"json_extract(data,'$.service')", f.Service}, {"json_extract(data,'$.device')", f.Device}} {
		if v[1] != "" {
			w += " AND " + v[0] + "=?"
			args = append(args, v[1])
		}
	}
	audit, err := query(s.db, w+" ORDER BY observed_ms DESC,seq DESC LIMIT ?", append(args, f.Limit+1)...)
	if err != nil {
		return nil, err
	}
	var raw []history.Record
	if s.raw != nil {
		raw, err = s.raw.Search(history.Search{From: f.From, To: c.To, High: c.Raw.High, Before: c.Raw.At, Seq: c.Raw.Seq, Limit: f.Limit + 1, Kind: f.Kind, Peer: f.Peer, Result: f.Result, Device: f.Device, Country: f.Country, Service: f.Service, ID: f.ID})
	}
	partial := s.raw == nil || err != nil
	out := []Event{}
	for len(out) < f.Limit && (len(audit) > 0 || len(raw) > 0) {
		if len(raw) == 0 || len(audit) > 0 && audit[0]["observed_ms"].(int64) >= raw[0].Time {
			row := audit[0]
			audit = audit[1:]
			var e Event
			if err = json.Unmarshal(row["data"].(json.RawMessage), &e); err != nil {
				return nil, err
			}
			c.Audit.At, c.Audit.Seq = e.At, row["seq"].(int64)
			out = append(out, e)
		} else {
			row := raw[0]
			raw = raw[1:]
			c.Raw.At, c.Raw.Seq = row.Time, row.Seq
			out = append(out, rawEvent(row))
		}
	}
	next := ""
	if len(audit)+len(raw) > 0 {
		next = base64.RawURLEncoding.EncodeToString([]byte(encode(c)))
	}
	return Row{"items": out, "nextCursor": next, "partial": partial, "to": c.To, "auditDays": s.cfg.Retention.Audit}, nil
}
