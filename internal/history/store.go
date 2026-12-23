// Package history stores a bounded event journal independently of packet processing.
package history

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type Event struct {
	ID       string    `json:"eventId"`
	Ingested time.Time `json:"ingestedAt"`
}

func NewEvent() Event {
	var id [12]byte
	rand.Read(id[:])
	return Event{hex.EncodeToString(id[:]), time.Now().UTC()}
}

type item struct {
	kind     string
	ts       int64
	data     []byte
	updateID string
}
type Store struct {
	db         *sql.DB
	days       int
	queue      chan item
	stop, done chan struct{}
	dropped    atomic.Uint64
	failed     atomic.Bool
	maxPages   int
	mu         sync.RWMutex
	closed     bool
}

func Open(path string, days, mb int) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, queue: make(chan item, 4096), stop: make(chan struct{}), done: make(chan struct{}), days: days, maxPages: mb * 256}
	_, err = db.Exec(fmt.Sprintf(`PRAGMA busy_timeout=3000; PRAGMA page_size=4096; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA wal_autocheckpoint=256; PRAGMA journal_size_limit=4194304; PRAGMA max_page_count=%d;
 CREATE TABLE IF NOT EXISTS stream_meta (id INTEGER PRIMARY KEY, uid TEXT, trimmed INTEGER DEFAULT 0);
 INSERT OR IGNORE INTO stream_meta(id,uid) VALUES(1,lower(hex(randomblob(12))));
 CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,ts INTEGER NOT NULL,data TEXT NOT NULL);
 CREATE TRIGGER IF NOT EXISTS track_trim AFTER DELETE ON events BEGIN
 UPDATE stream_meta SET trimmed=old.id WHERE id=1 AND trimmed<old.id; END;
 CREATE INDEX IF NOT EXISTS by_kind ON events(kind,ts DESC,id DESC);
 CREATE INDEX IF NOT EXISTS by_time ON events(ts);
 CREATE INDEX IF NOT EXISTS by_event ON events(json_extract(data,'$.eventId'));`, s.maxPages))
	if err == nil {
		err = s.trim()
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	go s.run()
	return s, nil
}
func (s *Store) trim() error {
	if _, err := s.db.Exec("DELETE FROM events WHERE ts < ?", time.Now().AddDate(0, 0, -s.days).UnixMilli()); err != nil {
		return err
	}
	for {
		var n int
		if err := s.db.QueryRow("SELECT (SELECT page_count FROM pragma_page_count)-(SELECT freelist_count FROM pragma_freelist_count)").Scan(&n); err != nil {
			return err
		}
		if n < s.maxPages*8/10 {
			return nil
		}
		result, err := s.db.Exec("DELETE FROM events WHERE id IN (SELECT id FROM events ORDER BY ts LIMIT 1000)")
		if err != nil {
			return err
		}
		if count, _ := result.RowsAffected(); count == 0 {
			return errors.New("storage limit too small")
		}
	}
}
func (s *Store) Append(kind string, t time.Time, v any) {
	s.enqueue(item{kind: kind, ts: t.UnixMilli()}, v)
}

// UpdateWAN keeps the original row and cursor. Never recreate a trimmed or
// dropped observation. The shared queue orders updates after their insert.
func (s *Store) UpdateWAN(id string, v any) {
	if id != "" {
		s.enqueue(item{kind: "wan", updateID: id}, v)
	}
}

func (s *Store) enqueue(it item, v any) {
	if s == nil {
		return
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) > 8192 {
		s.dropped.Add(1)
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return
	}
	it.data = b
	select {
	case s.queue <- it:
	default:
		s.dropped.Add(1)
	}
}
func (s *Store) run() {
	defer close(s.done)
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-s.stop:
			for len(s.queue) > 0 {
				s.batch(<-s.queue)
			}
			return
		case <-timer.C:
			if err := s.trim(); err != nil {
				s.failed.Store(true)
			}
		case it := <-s.queue:
			s.batch(it)
		}
	}
}
func (s *Store) batch(first item) {
	rows := []item{first}
	for len(rows) < 128 && len(s.queue) > 0 {
		rows = append(rows, <-s.queue)
	}
	tx, err := s.db.Begin()
	if err == nil {
		for _, it := range rows {
			if it.updateID != "" {
				_, err = tx.Exec("UPDATE events SET data=? WHERE json_extract(data,'$.eventId')=? AND kind='wan'", string(it.data), it.updateID)
			} else {
				_, err = tx.Exec("INSERT INTO events(kind,ts,data) VALUES(?,?,?)", it.kind, it.ts, string(it.data))
			}
			if err != nil {
				break
			}
		}
		if err != nil {
			tx.Rollback()
		} else {
			err = tx.Commit()
		}
	}
	s.failed.Store(err != nil)
	if err != nil {
		s.dropped.Add(uint64(len(rows)))
		_ = s.trim()
	}
}
func (s *Store) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.stop)
	s.mu.Unlock()
	<-s.done
	s.db.Close()
}

type Filter struct {
	Kind, Country, Source, Domain, Client, Cursor, Protocol string
	From, To                                                int64
	Port, Limit                                             int
	Blocked                                                 bool
}

func (f Filter) where() (string, []any) {
	w := "kind=? AND ts>=? AND ts<=?"
	a := []any{f.Kind, f.From, f.To}
	add := func(expr string, v any) { w += " AND " + expr; a = append(a, v) }
	if f.Country != "" {
		add("json_extract(data,'$.countryCode')=?", f.Country)
	}
	if f.Source != "" {
		add("json_extract(data,'$.sourceIp')=?", f.Source)
	}
	if f.Protocol != "" {
		add("json_extract(data,'$.protocol')=?", f.Protocol)
	}
	if f.Port != 0 {
		add("json_extract(data,'$.destPort')=?", f.Port)
	}
	if f.Client != "" {
		add("json_extract(data,'$.clientIp')=?", f.Client)
	}
	if f.Domain != "" {
		add("instr(lower(json_extract(data,'$.domain')),?)>0", strings.ToLower(f.Domain))
	}
	if f.Blocked {
		w += " AND json_extract(data,'$.blocked')=1"
	}
	if f.Cursor != "" {
		add("(ts,id)<(SELECT ts,id FROM events WHERE json_extract(data,'$.eventId')=? LIMIT 1)", f.Cursor)
	}
	return w, a
}
func (s *Store) List(f Filter) ([]json.RawMessage, error) {
	where, args := f.where()
	rows, err := s.db.Query("SELECT data FROM events WHERE "+where+" ORDER BY ts DESC,id DESC LIMIT ?", append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, json.RawMessage(v))
	}
	return out, rows.Err()
}

type Group struct {
	Code     string `json:"code"`
	Count    int    `json:"count"`
	Unique   int    `json:"unique"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

func (s *Store) Groups(f Filter) ([]Group, error) {
	w, a := f.where()
	key := "country"
	if f.Country != "" {
		key = "country,port,proto"
	}
	rows, err := s.db.Query(`SELECT json_extract(data,'$.countryCode') AS country,count(*),count(DISTINCT json_extract(data,'$.sourceIp')),json_extract(data,'$.destPort') AS port,json_extract(data,'$.protocol') AS proto FROM events WHERE `+w+" GROUP BY "+key+" ORDER BY count(*) DESC,country,port,proto", a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.Code, &g.Count, &g.Unique, &g.Port, &g.Protocol); err != nil {
			return nil, err
		}
		if f.Country == "" {
			g.Port = 0
			g.Protocol = ""
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

// WriterHealth avoids a second full history query during host sampling.
func (s *Store) WriterHealth() (bool, uint64) {
	if s == nil {
		return false, 0
	}
	return !s.failed.Load(), s.dropped.Load()
}

func (s *Store) Status() map[string]any {
	if s == nil {
		return map[string]any{"available": false}
	}
	var oldest, latest sql.NullInt64
	err := s.db.QueryRow("SELECT MIN(ts),MAX(ts) FROM events WHERE kind='wan'").Scan(&oldest, &latest)
	return map[string]any{"available": err == nil && !s.failed.Load(), "first": oldest.Int64, "last": latest.Int64, "dropped": s.dropped.Load(), "pending": len(s.queue), "days": s.days}
}

// Replay follows insert order. A missing cursor or an excessive backlog
// requires a fresh snapshot rather than silently pretending to be current.
func (s *Store) Replay(cursor string, dns bool) ([]json.RawMessage, bool) {
	if s == nil {
		return nil, false
	}
	var id int64
	if err := s.db.QueryRow("SELECT id FROM events WHERE json_extract(data,'$.eventId')=?", cursor).Scan(&id); err != nil {
		return nil, false
	}
	rows, err := s.db.Query("SELECT data FROM events WHERE id>? AND (kind='dns')=? ORDER BY id LIMIT 201", id, dns)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var row string
		if rows.Scan(&row) != nil {
			return nil, false
		}
		result = append(result, json.RawMessage(row))
	}
	if rows.Err() != nil || len(result) > 200 {
		return nil, false
	}
	return result, true
}

type Record struct {
	Seq  int64
	Kind string
	Time int64
	Data json.RawMessage
}

func (s *Store) Position() (uid string, high, trimmed int64, err error) {
	err = s.db.QueryRow("SELECT uid,coalesce((SELECT seq FROM sqlite_sequence WHERE name='events'),0),trimmed FROM stream_meta WHERE id=1").Scan(&uid, &high, &trimmed)
	return
}
func (s *Store) ReadAfter(id int64, limit int) ([]Record, error) {
	return s.readRecords("SELECT id,kind,ts,data FROM events WHERE id>? ORDER BY id LIMIT ?", id, limit)
}
func (s *Store) readRecords(query string, args ...any) ([]Record, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var v Record
		var data string
		if err := rows.Scan(&v.Seq, &v.Kind, &v.Time, &data); err != nil {
			return nil, err
		}
		v.Data = json.RawMessage(data)
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) ByID(id string) (json.RawMessage, error) {
	var data string
	err := s.db.QueryRow("SELECT data FROM events WHERE json_extract(data,'$.eventId')=?", id).Scan(&data)
	return json.RawMessage(data), err
}

type Search struct {
	From, To, High, Before, Seq                      int64
	Kind, Peer, Country, Service, Device, Result, ID string
	Limit                                            int
}

func (s *Store) Search(f Search) ([]Record, error) {
	q := "SELECT id,kind,ts,data FROM events WHERE id<=? AND ts>=? AND ts<? AND (ts,id)<(?,?)"
	args := []any{f.High, f.From, f.To, f.Before, f.Seq}
	for _, filter := range [][2]string{
		{"kind", f.Kind}, {"coalesce(json_extract(data,'$.clientIp'),json_extract(data,'$.sourceIp'))", f.Peer},
		{"json_extract(data,'$.countryCode')", f.Country}, {"json_extract(data,'$.service')", f.Service},
		{"json_extract(data,'$.device')", f.Device}, {"json_extract(data,'$.eventId')", f.ID},
		{"CASE WHEN json_extract(data,'$.blocked')=1 THEN 'blocked' ELSE coalesce(json_extract(data,'$.rcode'),json_extract(data,'$.protocol')) END", f.Result},
	} {
		if filter[1] != "" {
			q += " AND " + filter[0] + "=?"
			args = append(args, filter[1])
		}
	}
	return s.readRecords(q+" ORDER BY ts DESC,id DESC LIMIT ?", append(args, f.Limit)...)
}
