// Package security runs the local security journal independently of HTTP and packet processing.
package security

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"home-router/internal/config"
	"home-router/internal/history"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed migrations/001_init.sql
var schema string

const minute = int64(60000)
const hour = 60 * minute
const day = 24 * hour

// Only explicit, non-secret fields cross the journal boundary.
type Event struct {
	Fingerprint string `json:"-"`
	SharedProxy bool   `json:"sharedProxy,omitempty"`
	ID          string `json:"eventId"`
	At          int64  `json:"observedAt"`
	Ingested    int64  `json:"ingestedAt"`
	Kind        string `json:"kind"`
	Session     string `json:"sessionRef,omitempty"`
	Peer        string `json:"peerIp,omitempty"`
	Target      string `json:"target,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	Before      string `json:"before,omitempty"`
	After       string `json:"after,omitempty"`
	Apply       string `json:"apply,omitempty"`
	Save        string `json:"save,omitempty"`
	Rollback    string `json:"rollback,omitempty"`
	Device      string `json:"device,omitempty"`
	Country     string `json:"country,omitempty"`
	Service     string `json:"service,omitempty"`
	Count       int64  `json:"count,omitempty"`
	Source      string `json:"source,omitempty"`
}
type Rule struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Effective int64  `json:"effective"`
	config.Rule
}
type Store struct {
	cfg        config.Security
	db         *sql.DB
	raw        *history.Store
	queue      chan Event
	stop, done chan struct{}
	once       sync.Once
	sampling   atomic.Bool
	dropped    atomic.Uint64
	down       atomic.Int64
	lastOK     atomic.Int64
	lag        atomic.Int64
	uid        string
	now        func() time.Time
	healthMu   sync.RWMutex
	components map[string]Component
}

func uid() string         { return history.NewEvent().ID }
func encode(v any) string { b, _ := json.Marshal(v); return string(b) }
func Open(cfg config.Security, raw *history.Store) (*Store, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	dir := filepath.Dir(cfg.Database)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(cfg.Database, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", cfg.Database)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{cfg: cfg, db: db, raw: raw, queue: make(chan Event, 512), stop: make(chan struct{}), done: make(chan struct{}), now: time.Now, components: map[string]Component{}}
	if err = s.setup(); err != nil {
		db.Close()
		return nil, err
	}
	go s.run()
	return s, nil
}

func (s *Store) setup() error {
	var version int
	var err error
	if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 1 {
		return errors.New("unsupported security schema")
	}
	if version == 0 {
		var tables int
		if err = s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables); err != nil {
			return err
		}
		if tables != 0 {
			return errors.New("security database is not empty")
		}
	} else if err = s.db.QueryRow("SELECT stream_id FROM consumer_state WHERE source='self'").Scan(&s.uid); err != nil {
		return err
	}
	// Verify ownership before changing permissions or enabling WAL on an existing file.
	if err = os.Chmod(s.cfg.Database, 0600); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("PRAGMA busy_timeout=1500; PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA wal_autocheckpoint=256; PRAGMA journal_size_limit=4194304; PRAGMA max_page_count=%d;", s.cfg.MaxMB*256))
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 0 {
		if _, err = tx.Exec(schema); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO consumer_state VALUES('self',?,0,0)", uid()); err != nil {
			return err
		}
	}
	if err = tx.QueryRow("SELECT stream_id FROM consumer_state WHERE source='self'").Scan(&s.uid); err != nil {
		return err
	}
	for id, r := range s.cfg.Detection {
		if _, err = tx.Exec("INSERT OR IGNORE INTO detection_rules VALUES(?,1,?,0)", id, encode(r)); err != nil {
			return err
		}
	}
	rules, err := loadRules(tx)
	if err != nil {
		return err
	}
	s.sampling.Store(rules["traffic_anomaly"].Enabled)
	if s.raw != nil {
		stream, high, _, err := s.raw.Position()
		if err == nil {
			if _, err = tx.Exec("INSERT OR IGNORE INTO consumer_state VALUES('raw',?,?,?)", stream, high, s.now().UnixMilli()); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.trim()
}

func (s *Store) trim() error {
	now := s.now().UnixMilli()
	r := s.cfg.Retention
	if _, err := s.db.Exec("INSERT OR IGNORE INTO security_stats_hourly VALUES(?,'created','all',0,1)", now/hour*hour); err != nil {
		return err
	}
	for _, v := range []struct {
		table, column string
		cut           int64
	}{
		{"rule_state", "expires_ms", now},
		{"samples", "slot", now - 8*day},
		{"security_stats_hourly", "hour_utc", now - int64(r.Stats)*day},
		{"security_alerts", "closed_ms", now - int64(r.Alert)*day},
		{"security_events", "observed_ms", now - int64(r.Audit)*day},
		{"device_inventory", "last_seen", now - int64(r.Audit)*day},
	} {
		if _, err := s.db.Exec("DELETE FROM "+v.table+" WHERE rowid IN (SELECT rowid FROM "+v.table+" WHERE "+v.column+"<? LIMIT 512)", v.cut); err != nil {
			return err
		}
	}
	// Free old aggregates before audit rows. Keep open incidents even under pressure.
	for _, v := range [][2]string{{"samples", "slot"}, {"security_stats_hourly", "hour_utc"}, {"security_events", "observed_ms"}} {
		var n int
		if err := s.db.QueryRow("SELECT (SELECT page_count FROM pragma_page_count)-(SELECT freelist_count FROM pragma_freelist_count)").Scan(&n); err != nil {
			return err
		}
		if n < s.cfg.MaxMB*256*8/10 {
			break
		}
		if _, err := s.db.Exec("DELETE FROM "+v[0]+" WHERE rowid IN (SELECT rowid FROM "+v[0]+" WHERE "+v[1]+"<? ORDER BY "+v[1]+" LIMIT 512)", now-hour); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() { close(s.stop); <-s.done; s.db.Close() })
}
func (s *Store) TryRecord(e Event) {
	if s == nil {
		return
	}
	if e.ID == "" {
		e.ID = uid()
	}
	e.Ingested = s.now().UnixMilli()
	if e.At == 0 {
		e.At = e.Ingested
	}
	e.Source = "audit"
	select {
	case <-s.stop:
		return
	default:
	}
	select {
	case s.queue <- e:
	default:
		s.dropped.Add(1)
	}
}
func (s *Store) failure(n int) {
	s.dropped.Add(uint64(n))
	if s.down.CompareAndSwap(0, s.now().UnixMilli()) {
		log.Print("[security] journal unavailable")
	}
}
func (s *Store) run() {
	defer close(s.done)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	clean := time.NewTicker(time.Minute)
	defer clean.Stop()
	batch := func(first Event) {
		items := []Event{first}
		for len(items) < 64 && len(s.queue) > 0 {
			items = append(items, <-s.queue)
		}
		if err := s.save(items, nil); err != nil {
			s.failure(len(items))
		}
	}
	for {
		select {
		case <-s.stop:
			deadline := time.Now().Add(3 * time.Second)
			for len(s.queue) > 0 && time.Now().Before(deadline) {
				batch(<-s.queue)
			}
			return
		case e := <-s.queue:
			batch(e)
		case <-clean.C:
			if s.trim() != nil {
				s.failure(0)
			}
		case <-tick.C:
			if d := s.down.Load(); d != 0 {
				if s.save([]Event{{ID: uid(), At: s.now().UnixMilli(), Kind: "storage.gap", Target: "security.db", Before: time.UnixMilli(d).UTC().Format(time.RFC3339), Outcome: "recovered", Count: int64(s.dropped.Load())}}, nil) == nil {
					s.down.Store(0)
				}
			}
			if s.raw != nil && s.down.Load() == 0 {
				s.consume()
			}
		}
	}
}

type sourceBatch struct {
	stream string
	last   int64
	rows   []history.Record
}

func (s *Store) consume() {
	stream, high, trimmed, err := s.raw.Position()
	if err != nil {
		s.lag.Store(-1)
		return
	}
	var old string
	var last int64
	err = s.db.QueryRow("SELECT stream_id,last_seq FROM consumer_state WHERE source='raw'").Scan(&old, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.failure(0)
		return
	}
	if old != stream || last > high || trimmed > last {
		if old != stream || last > high {
			last = high
		} else {
			last = trimmed
		}
		if err = s.save([]Event{{ID: uid(), At: s.now().UnixMilli(), Kind: "storage.gap", Target: "events.db", Outcome: "gap"}}, &sourceBatch{stream: stream, last: last}); err != nil {
			s.failure(0)
		}
	}
	s.lag.Store(high - last)
	for range 8 {
		if high <= last {
			return
		}
		rows, err := s.raw.ReadAfter(last, 128)
		if err != nil || len(rows) == 0 {
			s.lag.Store(-1)
			return
		}
		last = rows[len(rows)-1].Seq
		if err = s.save(nil, &sourceBatch{stream, last, rows}); err != nil {
			s.failure(0)
			return
		}
		s.lag.Store(max(0, high-last))
	}
}

func insertEvent(tx *sql.Tx, e Event) (bool, error) {
	if e.Ingested == 0 {
		e.Ingested = e.At
	}
	e.Source = "audit"
	res, err := tx.Exec("INSERT INTO security_events(event_id,observed_ms,ingested_ms,kind,session_ref,peer_ip,target,outcome,data) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(event_id) DO NOTHING", e.ID, e.At, e.Ingested, e.Kind, e.Session, e.Peer, e.Target, e.Outcome, encode(e))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
func (s *Store) save(events []Event, b *sourceBatch) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rules, err := loadRules(tx)
	if err != nil {
		return err
	}
	a := analysis{tx: tx, rules: rules, dedup: int64(s.cfg.Dedup) * minute}
	for _, e := range events {
		if strings.TrimSpace(e.Kind) == "" || e.ID == "" {
			return errors.New("missing event fields")
		}
		if e.Kind == "sample.outbound" {
			a.sample(e, "traffic_anomaly", e.Count, 0)
			continue
		}
		if e.Fingerprint != "" {
			var prior string
			a.scan(tx.QueryRow("SELECT stream_id FROM consumer_state WHERE source='forwarding'"), &prior)
			a.exec("INSERT OR REPLACE INTO consumer_state VALUES('forwarding',?,0,?)", e.Fingerprint, e.At)
			if e.Kind == "config.snapshot" {
				if prior == "" || prior == e.Fingerprint {
					continue
				}
				e.Kind = "config.changed"
				e.Outcome = "unknown_actor"
				e.Target = "forwarding"
				e.Before, e.After = prior, e.Fingerprint
			}
		}
		if e.Kind == "storage.gap" {
			a.exec("INSERT INTO security_stats_hourly VALUES(?,'created','all',0,0) ON CONFLICT DO UPDATE SET coverage=0", e.At/hour*hour)
		}
		e.Source = "audit"
		ok, err := insertEvent(tx, e)
		if err != nil {
			return err
		}
		if ok {
			a.evaluate(e)
		}
	}
	if b != nil {
		for _, row := range b.rows {
			a.observe(row)
		}
		a.exec("INSERT OR REPLACE INTO consumer_state VALUES('raw',?,?,?)", b.stream, b.last, s.now().UnixMilli())
	}
	// Bound per-peer state even when many unrelated services are observed.
	var evicted int64
	if a.wanChanged && a.err == nil {
		res, err := tx.Exec("DELETE FROM rule_state WHERE rowid IN (SELECT rowid FROM rule_state WHERE key LIKE 'wan/%' ORDER BY expires_ms DESC LIMIT -1 OFFSET 4096)")
		if err != nil {
			return err
		}
		evicted, _ = res.RowsAffected()
	}
	if a.err != nil {
		return a.err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if evicted > 0 {
		s.dropped.Add(uint64(evicted))
	}
	s.lastOK.Store(s.now().UnixMilli())
	return nil
}
func loadRules(tx *sql.Tx) (map[string]Rule, error) {
	rows, err := tx.Query("SELECT rule_id,version,params,effective_ms FROM detection_rules WHERE (rule_id,version) IN (SELECT rule_id,max(version) FROM detection_rules GROUP BY rule_id)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Rule{}
	for rows.Next() {
		var r Rule
		var raw string
		if err = rows.Scan(&r.ID, &r.Version, &raw, &r.Effective); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &r.Rule); err != nil {
			return nil, err
		}
		out[r.ID] = r
	}
	return out, rows.Err()
}

func (s *Store) Sampling() bool { return s != nil && s.sampling.Load() }

// ForwardDigest ignores YAML ordering and never includes other configuration sections.
func ForwardDigest(entries []config.PortForwardEntry) string {
	keys := make([]string, 0, len(entries))
	for _, v := range entries {
		keys = append(keys, encode(v))
	}
	slices.Sort(keys)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(encode(keys))))
}

// RecordRevocation is called after the target and its streams are disconnected.
// Unlike background events, this management action reports its commit result.
func (s *Store) RecordRevocation(actor, target, peer string) bool {
	if s == nil {
		return false
	}
	event := Event{ID: uid(), At: s.now().UnixMilli(), Session: actor, Target: target, Peer: peer, Kind: "auth.revoked", Outcome: "success"}
	if err := s.save([]Event{event}, nil); err != nil {
		s.failure(1)
		return false
	}
	return true
}
