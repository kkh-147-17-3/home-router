package monitor

import (
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-router/internal/history"
)

func TestSSHJournalAndSocket(t *testing.T) {
	const line = `{"_UID":"0","_PID":"123","_COMM":"sshd-session","__REALTIME_TIMESTAMP":"1700000000123456","MESSAGE":"Accepted publickey for test from 192.0.2.1 port 50000 ssh2: ED25519 SHA256:example"}`
	login, ok := parseSSHLogin([]byte(line))
	if !ok || login.peer.String() != "192.0.2.1:50000" || login.at.UnixMicro() != 1700000000123456 || login.pid != "123" {
		t.Fatal(login, ok)
	}
	password := strings.Replace(strings.Replace(line, "publickey", "password", 1), ": ED25519 SHA256:example", "", 1)
	if v, ok := parseSSHLogin([]byte(password)); !ok || v != login {
		t.Fatal("password authentication", v)
	}
	for _, bad := range []string{
		strings.Replace(line, "Accepted", "Failed", 1),
		strings.Replace(line, "Accepted", "Partial", 1),
		strings.Replace(line, "Accepted", "Invalid user Accepted", 1),
		strings.Replace(line, "50000", "65536", 1),
		strings.Replace(line, "sshd-session", "logger", 1),
		strings.Replace(line, "123\"", "../\"", 1),
		strings.Replace(line, `"0"`, `"1000"`, 1),
	} {
		if _, ok := parseSSHLogin([]byte(bad)); ok {
			t.Fatal("accepted invalid evidence", bad)
		}
	}
	dir := t.TempDir()
	tcp, tcp6 := filepath.Join(dir, "tcp"), filepath.Join(dir, "tcp6")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	owned := map[string]bool{"42": true}
	write(tcp, "0: 026433C6:0016 010200C0:C350 06 0 0 0 0 0 42\n1: 026433C6:0016 010200C0:C351 01 0 0 0 0 0 42\n")
	if _, ok := sshSocket(login.peer, owned, tcp, tcp6); ok {
		t.Fatal("closed socket or different peer port")
	}
	write(tcp6, "0: 0000000000000000FFFF0000026433C6:56CE 0000000000000000FFFF0000010200C0:C350 01 0 0 0 0 0 42\n")
	if _, ok := sshSocket(login.peer, map[string]bool{"43": true}, tcp, tcp6); ok {
		t.Fatal("socket belongs to a different process")
	}
	got, ok := sshSocket(login.peer, owned, tcp, tcp6)
	if !ok || got != (flow{"192.0.2.1", "198.51.100.2", "tcp", 50000, 22222}) {
		t.Fatal(got, ok)
	}
	write(tcp, "0: 026433C6:0016 010200C0:C350 01 0 0 0 0 0 43\n")
	owned["43"] = true
	if _, ok := sshSocket(login.peer, owned, tcp, tcp6); ok {
		t.Fatal("ambiguous local port")
	}
}

func TestWANConnectionEvidence(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Microsecond)
	const prefix = "1700000000.100000 " + logPrefix + "IN=eth0 OUT= SRC=192.0.2.1 DST=198.51.100.2 PROTO=TCP SPT=50000 DPT=2200 SYN "
	e, ok := parseLine(prefix)
	if !ok || !e.localInput || !e.initialSYN {
		t.Fatal(e)
	}
	e.Timestamp = at.Add(-time.Second)
	key := flow{e.SourceIP, e.DestIP, "tcp", 50000, 2200}
	for name, change := range map[string]func(*AccessEntry){
		"forward":      func(v *AccessEntry) { v.localInput = false },
		"udp":          func(v *AccessEntry) { v.Protocol = "udp" },
		"ack":          func(v *AccessEntry) { v.initialSYN = false },
		"blocked":      func(v *AccessEntry) { v.Action = "DROP" },
		"rejected":     func(v *AccessEntry) { v.Action = "REJECT" },
		"stale":        func(v *AccessEntry) { v.Timestamp = at.Add(-4 * time.Minute) },
		"future":       func(v *AccessEntry) { v.Timestamp = at.Add(time.Second) },
		"other port":   func(v *AccessEntry) { v.DestPort++ },
		"other client": func(v *AccessEntry) { v.SourcePort++ },
		"other host":   func(v *AccessEntry) { v.DestIP = "198.51.100.3" },
	} {
		t.Run(name, func(t *testing.T) {
			a := NewAccessLog(2)
			v := e
			change(&v)
			a.Add(v)
			a.confirmConnections(map[flow]bool{key: true}, at, true)
			if a.Recent(1)[0].SSHAuthenticatedAt != nil {
				t.Fatal("incorrect SSH success")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "events.db")
	db, err := history.Open(path, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	a := NewAccessLog(5)
	a.Store = db
	a.Add(e)
	a.Add(e)
	id := a.Recent(1)[0].ID
	tcpAt := at.Add(-time.Millisecond)
	a.confirmConnections(map[flow]bool{key: true}, tcpAt, false)
	if v := a.Recent(1)[0]; v.SSHAuthenticatedAt != nil || v.TCPConfirmedAt == nil {
		t.Fatal("TCP alone", v)
	}
	a.confirmConnections(map[flow]bool{key: true}, at, true)
	a.confirmConnections(map[flow]bool{key: true}, at.Add(time.Second), false)
	db.Close()
	db, err = history.Open(path, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.List(history.Filter{Kind: "wan", To: at.UnixMilli(), Limit: 10})
	if err != nil || len(rows) != 2 {
		t.Fatal(err, len(rows))
	}
	var got AccessEntry
	if err := json.Unmarshal(rows[0], &got); err != nil || got.ID != id || got.Action != "UNKNOWN" ||
		got.TCPConfirmedAt == nil || !got.TCPConfirmedAt.Equal(tcpAt) ||
		got.SSHAuthenticatedAt == nil || !got.SSHAuthenticatedAt.Equal(at) ||
		strings.Contains(string(rows[1]), "ConfirmedAt") || strings.Contains(string(rows[1]), "AuthenticatedAt") {
		t.Fatal(err, string(rows[0]), string(rows[1]))
	}
}

func TestConfirmedDNATConnection(t *testing.T) {
	_, lan, _ := net.ParseCIDR("192.168.1.0/24")
	const line = "ipv4 2 tcp 6 431999 ESTABLISHED src=192.0.2.1 dst=198.51.100.2 sport=50000 dport=22222 src=192.168.1.5 dst=192.0.2.1 sport=22 dport=50000 [ASSURED]"
	seen := make(map[flow]bool)
	parseConnSnapshot(strings.Replace(line, "ESTABLISHED", "SYN_RECV", 1), lan, seen)
	parseConnSnapshot(strings.Replace(line, "[ASSURED]", "", 1), lan, seen)
	if len(seen) != 0 {
		t.Fatal("unconfirmed", seen)
	}
	if _, ok := parseConnSnapshot(line, lan, seen); ok || !seen[flow{"192.0.2.1", "192.168.1.5", "tcp", 50000, 22}] {
		t.Fatal("wrong direction or tuple", seen)
	}
	if got := procEndpoint("010200C0:C350"); got != netip.MustParseAddrPort("192.0.2.1:50000") {
		t.Fatal(got)
	}
}
