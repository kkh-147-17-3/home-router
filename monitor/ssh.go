package monitor

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Use journald's trusted fields, not a client-supplied syslog identifier.
// Only retain the endpoint and time, never the account or key fingerprint.
var acceptedSSH = regexp.MustCompile(`^Accepted [^ ]+ for .+ from ([^ ]+) port ([0-9]+) ssh2(: .*|)$`)

type sshLogin struct {
	peer netip.AddrPort
	at   time.Time
	pid  string
}

func parseSSHLogin(line []byte) (sshLogin, bool) {
	var j struct {
		UID     string `json:"_UID"`
		PID     string `json:"_PID"`
		Comm    string `json:"_COMM"`
		Message string `json:"MESSAGE"`
		Micros  string `json:"__REALTIME_TIMESTAMP"`
	}
	if json.Unmarshal(line, &j) != nil || j.UID != "0" ||
		(j.Comm != "sshd" && j.Comm != "sshd-session" && j.Comm != "sshd-auth") {
		return sshLogin{}, false
	}
	pid, err := strconv.ParseUint(j.PID, 10, 32)
	m := acceptedSSH.FindStringSubmatch(j.Message)
	if err != nil || pid == 0 || m == nil {
		return sshLogin{}, false
	}
	addr, ipErr := netip.ParseAddr(m[1])
	port, portErr := strconv.ParseUint(m[2], 10, 16)
	us, timeErr := strconv.ParseInt(j.Micros, 10, 64)
	if ipErr != nil || !addr.Unmap().Is4() || portErr != nil || port == 0 || timeErr != nil || us <= 0 {
		return sshLogin{}, false
	}
	return sshLogin{netip.AddrPortFrom(addr.Unmap(), uint16(port)), time.UnixMicro(us).UTC(), j.PID}, true
}

// Linux prints addresses as native-endian 32-bit words in /proc/net/tcp{,6}.
func procEndpoint(s string) netip.AddrPort {
	host, service, _ := strings.Cut(s, ":")
	port, err := strconv.ParseUint(service, 16, 16)
	if err != nil || port == 0 || (len(host) != 8 && len(host) != 32) {
		return netip.AddrPort{}
	}
	var buf [16]byte
	for i := 0; i < len(host); i += 8 {
		word, err := strconv.ParseUint(host[i:i+8], 16, 32)
		if err != nil {
			return netip.AddrPort{}
		}
		binary.NativeEndian.PutUint32(buf[i/2:], uint32(word))
	}
	addr, _ := netip.AddrFromSlice(buf[:len(host)/2])
	return netip.AddrPortFrom(addr.Unmap(), uint16(port))
}

// The same client endpoint can be connected to other services. Only match
// sockets held by the privileged process which logged the authentication.
func sshInodes(pid string) map[string]bool {
	dir := filepath.Join("/proc", pid, "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	owned := make(map[string]bool)
	for _, fd := range fds {
		link, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if err == nil && strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") {
			owned[link[8:len(link)-1]] = true
		}
	}
	return owned
}

// OpenSSH reports the remote port. Resolve the local endpoint independently.
func sshSocket(peer netip.AddrPort, owned map[string]bool, files ...string) (flow, bool) {
	if len(owned) == 0 {
		return flow{}, false
	}
	var local netip.AddrPort
	for _, file := range files {
		f, err := os.Open(file)
		if errors.Is(err, os.ErrNotExist) && strings.HasSuffix(file, "tcp6") {
			continue
		}
		if err != nil {
			return flow{}, false
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 || fields[3] != "01" || !owned[fields[9]] || procEndpoint(fields[2]) != peer {
				continue
			}
			if local.IsValid() {
				return flow{}, false
			}
			local = procEndpoint(fields[1])
			if !local.Addr().Is4() {
				return flow{}, false
			}
		}
		if scanner.Err() != nil {
			return flow{}, false
		}
	}
	return flow{peer.Addr().String(), local.Addr().String(), "tcp", int(peer.Port()), int(local.Port())}, local.IsValid()
}

func (w *Watcher) watchSSH(ctx context.Context) {
	for ctx.Err() == nil {
		err := w.followSSH(ctx)
		if ctx.Err() != nil {
			return
		}
		log.Printf("[Monitor] SSH journal stopped (%v), retrying", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (w *Watcher) followSSH(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "journalctl", "--follow", "-n", "0", "--no-pager",
		"-o", "json", "--output-fields=_COMM,_UID,_PID,MESSAGE",
		"_UID=0", "_COMM=sshd", "_COMM=sshd-session", "_COMM=sshd-auth")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	w.accessLog.sshJournal.Store(true)
	defer w.accessLog.sshJournal.Store(false)
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		login, ok := parseSSHLogin(scanner.Bytes())
		if !ok || time.Since(login.at) > 5*time.Second || login.at.After(time.Now()) {
			continue
		}
		if key, ok := sshSocket(login.peer, sshInodes(login.pid), "/proc/net/tcp", "/proc/net/tcp6"); ok {
			w.accessLog.confirmConnections(map[flow]bool{key: true}, login.at, true)
		}
	}
	if scanner.Err() != nil {
		_ = cmd.Process.Kill()
	}
	return cmd.Wait()
}
