package history

import (
	"path/filepath"
	"testing"
	"time"
)

func TestWANObservationBounds(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "events.db"), 1, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now().Add(-time.Hour).UnixMilli()
	for _, ms := range []int64{-9000, -3090, 4000, 12631, 20000} {
		if _, err = db.db.Exec("INSERT INTO events(kind,ts,data) VALUES('wan',?,'{}')", start+ms); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.db.Exec("INSERT INTO events(kind,ts,data) VALUES('dns',?,'{}')", start-1); err != nil {
		t.Fatal(err)
	}
	a, b, err := db.WANObservations(t.Context(), start, start+11593)
	if err != nil || a != start-3090 || b != start+12631 {
		t.Fatal(a, b, err)
	}
	_, b, err = db.WANObservations(t.Context(), start, 0)
	if err != nil || b != 0 {
		t.Fatal(b, err)
	}
	a, b, err = db.WANObservations(t.Context(), start+360000, start+370000)
	if err != nil || a != 0 || b != 0 {
		t.Fatal(a, b, err)
	}
}
