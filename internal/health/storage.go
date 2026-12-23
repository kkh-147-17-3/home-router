package health

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type storage struct {
	db      *sql.DB
	queue   chan record
	done    chan struct{}
	failed  atomic.Bool
	dropped atomic.Uint64
}

type record struct {
	id       string
	at       int64
	data     []byte
	truncate bool
}

// Open is called once before starting collectors. The tracker remains usable
// with an in-memory history if persistence is unavailable.
func (t *Tracker) Open() error {
	path := t.cfg.Database
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	f.Close()
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA busy_timeout=2000; PRAGMA page_size=4096; PRAGMA journal_mode=WAL;
 PRAGMA synchronous=NORMAL; PRAGMA wal_autocheckpoint=128; PRAGMA journal_size_limit=2097152;
 PRAGMA max_page_count=16384;
 CREATE TABLE IF NOT EXISTS incidents(id TEXT PRIMARY KEY,updated INTEGER NOT NULL,data BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS last_update ON incidents(updated DESC);
 CREATE TABLE IF NOT EXISTS samples(at INTEGER PRIMARY KEY,data BLOB NOT NULL);`); err != nil {
		db.Close()
		return err
	}
	s := &storage{db: db, queue: make(chan record, 256), done: make(chan struct{})}
	// DNS and DHCP callbacks may already be recording observations. Load
	// into a private snapshot without blocking them on database I/O.
	previous := New(t.cfg, t.current.Days)
	if err = s.trim(previous.current.Days); err == nil {
		err = s.load(previous)
	}
	if err != nil {
		db.Close()
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.store = s
	go s.run(t.current.Days)
	t.hasHistory = len(previous.points) > 0 || len(previous.incidents) > 0
	t.current.Revision++
	t.points = previous.points
	for _, early := range t.incidents {
		t.persist(*early)
	}
	for id, inc := range previous.incidents {
		t.incidents[id] = inc
	}
	for key, inc := range previous.latest {
		if t.latest[key] == nil {
			t.latest[key] = inc
		}
	}
	t.prune(time.Now().UnixMilli())
	return nil
}

func (s *storage) load(t *Tracker) error {
	var interrupted []*Incident
	var size int
	if err := s.db.QueryRow("SELECT count(*) FROM samples").Scan(&size); err != nil {
		return err
	}
	if size > 0 {
		// Reserve some space for the next samples to avoid reallocating
		// the entire history immediately after a restart.
		t.points = make([]Point, 0, min(size, 7*17280)+720)
	}
	for index, q := range []string{"SELECT data FROM samples ORDER BY at", `SELECT data FROM incidents
 ORDER BY json_extract(CAST(data AS TEXT),'$.status')='open' DESC, updated DESC LIMIT 512`} {
		rows, err := s.db.Query(q)
		if err != nil {
			return err
		}
		for rows.Next() {
			var data []byte
			if err = rows.Scan(&data); err != nil {
				break
			}
			if index == 1 {
				var v Incident
				if err = json.Unmarshal(data, &v); err != nil {
					break
				}
				restored := t.restore(v)
				if v.Status == "open" {
					interrupted = append(interrupted, restored)
				}
			} else {
				var p Point
				if err = json.Unmarshal(data, &p); err != nil {
					break
				}
				t.points = append(t.points, p)
			}
		}
		rows.Close()
		if err != nil {
			return err
		}
		if rows.Err() != nil {
			return rows.Err()
		}
	}
	// Persist each interruption once, after releasing the single connection.
	for _, inc := range interrupted {
		b, err := json.Marshal(inc)
		if err != nil {
			return err
		}
		if _, err = s.db.Exec("UPDATE incidents SET updated=?,data=? WHERE id=?", inc.Last, b, inc.ID); err != nil {
			return err
		}
	}
	t.prune(time.Now().UnixMilli())
	return nil
}

func (s *storage) trim(days int) error {
	cutoff := time.Now().UnixMilli() - int64(days)*86400000
	if _, err := s.db.Exec("DELETE FROM samples WHERE at<?", cutoff); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM incidents WHERE
 (updated<? OR id IN (SELECT id FROM incidents ORDER BY json_extract(CAST(data AS TEXT),'$.status')='open' DESC, updated DESC LIMIT -1 OFFSET 512))
 AND json_extract(CAST(data AS TEXT),'$.status')!='open'`, cutoff)
	return err
}

func (t *Tracker) persist(value any) {
	if t.store == nil {
		return
	}
	var r record
	switch v := value.(type) {
	case Point:
		r.at = v.At
	case Incident:
		r.at = v.Last
		r.id = v.ID
	}
	data, err := json.Marshal(value)
	if err != nil || len(data) > 32768 {
		t.store.dropped.Add(1)
		return
	}
	r.data = data
	t.enqueue(r)
}

func (t *Tracker) enqueue(r record) {
	select {
	case t.store.queue <- r:
	default:
		t.store.dropped.Add(1)
	}
}

func (s *storage) run(days int) {
	defer close(s.done)
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := s.trim(days); err != nil {
				s.failed.Store(true)
			}
		case r, ok := <-s.queue:
			if !ok {
				return
			}
			var err error
			if r.truncate {
				_, err = s.db.Exec("DELETE FROM samples WHERE at>=?", r.at)
			} else if r.id == "" {
				_, err = s.db.Exec("INSERT OR REPLACE INTO samples(at,data) VALUES(?,?)", r.at, r.data)
			} else {
				_, err = s.db.Exec("INSERT OR REPLACE INTO incidents(id,updated,data) VALUES(?,?,?)", r.id, r.at, r.data)
			}
			s.failed.Store(err != nil)
			if err != nil {
				s.dropped.Add(1)
			}
		}
	}
}

// Close detaches the writer before draining it so a late subsystem callback
// cannot send to a closed channel.
func (t *Tracker) Close() error {
	t.mu.Lock()
	s := t.store
	if s == nil {
		t.mu.Unlock()
		return nil
	}
	for _, inc := range t.latest {
		if inc.Status == "open" || inc.dirty {
			t.persist(*inc)
		}
	}
	t.store = nil
	close(s.queue)
	t.mu.Unlock()
	<-s.done
	err := s.db.Close()
	if err == nil && s.failed.Load() {
		return errors.New("health history write failed")
	}
	return err
}
