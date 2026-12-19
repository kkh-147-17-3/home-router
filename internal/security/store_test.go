package security

import (
	"home-router/internal/config"
	"path/filepath"
	"testing"
)

func testConfig(t *testing.T) config.Security {
	c := config.DefaultSecurity()
	c.Database = filepath.Join(t.TempDir(), "security.db")
	return c
}
func TestJournalRestart(t *testing.T) {
	c := testConfig(t)
	if s, err := Open(config.Security{}, nil); s != nil || err != nil {
		t.Fatal("disabled")
	}
	for i := 0; i < 2; i++ {
		s, err := Open(c, nil)
		if err != nil {
			t.Fatal(err)
		}
		e := Event{ID: "same", At: s.now().UnixMilli(), Kind: "auth.failure", Peer: "192.0.2.1"}
		if err = s.save([]Event{e, e}, nil); err != nil {
			t.Fatal(err)
		}
		var n int
		if err = s.db.QueryRow("select count(*) from security_events").Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		s.Close()
	}
}
