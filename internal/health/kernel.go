package health

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type kernelLine struct {
	Message string `json:"MESSAGE"`
	Micro   string `json:"__REALTIME_TIMESTAMP"`
}

func (k kernelLine) timestamp() int64 { return number(k.Micro) / 1000 }

func kernelLink(src Sources, message string) (string, string, string) {
	for _, name := range []string{src.WAN, src.LAN} {
		before, after, found := strings.Cut(message, name+": Link is ")
		if !found || before != "" && !strings.HasSuffix(before, " ") {
			continue
		}
		if strings.HasPrefix(after, "Down") {
			return src.role(name), Failed, "Kernel · carrier lost"
		}
		if strings.HasPrefix(after, "Up") {
			detail := "Kernel · carrier restored"
			if m := negotiated.FindString(after); m != "" {
				detail += " · " + m
			}
			return src.role(name), OK, detail
		}
	}
	return "", "", ""
}

var negotiated = regexp.MustCompile(`[0-9.]+[GMK]bps/(Full|Half)( - flow control (rx/tx|tx|rx|off))?`)

// Import only paired link changes from the current boot and only into an
// empty store. Do not infer an outage across a reboot or a monitoring gap.
func (t *Tracker) backfill(src Sources, rows []kernelLine) {
	cutoff := t.current.Started - int64(t.current.Days)*86400000
	temp := New(t.cfg, t.current.Days)
	// journalctl can return matches newest first with --grep and -n.
	slices.SortStableFunc(rows, func(a, b kernelLine) int { return cmp.Compare(a.timestamp(), b.timestamp()) })
	for _, r := range rows {
		at := r.timestamp()
		if at < cutoff || at >= t.current.Started {
			continue
		}
		role, state, msg := kernelLink(src, r.Message)
		if role == "" {
			continue
		}
		temp.link(at, role, state, msg)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, inc := range temp.incidents {
		if inc.Status != "recovered" {
			continue
		}
		inc.Imported = true
		inc.Evidence = nil
		t.current.Revision++
		t.incidents[inc.ID] = inc
		t.persist(*inc)
	}
	t.prune(time.Now().UnixMilli())
}

var kernelSignals = []struct{ word, key, label, severity string }{
	{"usb disconnect", "usb.disconnect", "USB device disconnected", Warning},
	{"reset superspeed", "usb.reset", "USB device reset", Warning},
	{"reset high-speed", "usb.reset", "USB device reset", Warning},
	{"reset full-speed", "usb.reset", "USB device reset", Warning},
	{"netdev watchdog", "watchdog", "Network transmit timeout", Critical},
	{"nf_conntrack: table full", "conntrack", "Connection tracking table full", Critical},
	{"out of memory: killed process", "oom", "Out of memory kill", Critical},
	{"oom-kill", "oom", "Out of memory kill", Critical},
	{"throttl", "thermal", "Thermal throttling", Warning},
	{"i/o error", "io", "Storage I/O error", Critical},
	{"ethernet link down", "ethernet", "Ethernet link warning", Warning},
	{"ext4-fs error", "filesystem", "Filesystem error", Critical},
	{"pm: suspend entry", "suspend", "System entering suspend", Warning},
	{"pm: suspend exit", "resume", "System resumed", Info},
	{"soft lockup", "lockup", "CPU soft lockup", Critical},
	{"pcie bus error: severity=uncorrected", "pcie", "Uncorrected PCIe bus error", Critical},
}

func (t *Tracker) kernel(src Sources, r kernelLine) {
	at := r.timestamp()
	if at <= 0 {
		return
	}
	if role, state, msg := kernelLink(src, r.Message); role != "" {
		// Netlink owns precise live transitions. Enrich its recovery with PHY
		// negotiation data rather than counting the same event twice.
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.current.Checks["collector.netlink"].Status != OK {
			t.check(at, role+".link", strings.ToUpper(role)+" link", Critical, state, msg, 1)
		}
		if state == OK {
			t.current.Checks[role+".negotiation"] = Check{Key: role + ".negotiation", Label: strings.ToUpper(role) + " last negotiation", At: at, Since: at, Status: OK, Severity: Info, Detail: msg}
			if v := t.latest[role+".link"]; v != nil && v.Status == "recovered" && len(v.Timeline) > 0 && v.Last >= at-1000 && v.Last <= at+1000 {
				v.Timeline[len(v.Timeline)-1].Detail = msg
				t.current.Revision++
				t.persist(*v)
			}
		}
		return
	}
	m := strings.ToLower(r.Message)
	for _, s := range kernelSignals {
		if !strings.Contains(m, s.word) {
			continue
		}
		detail := "Kernel event · device not attributed"
		t.mu.Lock()
		for role, n := range t.current.Interfaces {
			if n.Name != "" && strings.Contains(r.Message, n.Name) || n.Bus != "" && strings.Contains(r.Message, strings.Split(n.Bus, ":")[0]+":") && strings.HasPrefix(s.key, "usb.") && strings.Contains(n.Bus, "-") {
				detail = strings.ToUpper(role) + " · " + n.Name
				break
			}
		}
		t.event(at, "hardware."+s.key, s.label, s.severity, detail)
		t.mu.Unlock()
		return
	}
}

func (t *Tracker) journal(ctx context.Context, src Sources, importHistory bool) {
	if importHistory {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		pattern := "(" + regexp.QuoteMeta(src.WAN) + "|" + regexp.QuoteMeta(src.LAN) + "): Link is (Up|Down)"
		cmd := exec.CommandContext(c, "journalctl", "-k", "-q", "-n", "500", "-o", "json", "--no-pager", "--grep", pattern, "--since", strconv.Itoa(t.current.Days)+" days ago")
		if out, err := cmd.Output(); err == nil {
			var rows []kernelLine
			for _, line := range strings.Split(string(out), "\n") {
				var r kernelLine
				if json.Unmarshal([]byte(line), &r) == nil {
					rows = append(rows, r)
				}
			}
			t.backfill(src, rows)
		}
		cancel()
		return
	}
	for ctx.Err() == nil {
		t.stream(ctx, src)
		if ctx.Err() != nil {
			return
		}
		t.observe("collector.kernel", "Kernel events", Warning, Failed, "Kernel journal unavailable. Link and counter sampling continue.", 1)
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

func (t *Tracker) stream(parent context.Context, src Sources) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	patterns := []string{"Link is (Up|Down)"}
	for _, s := range kernelSignals {
		patterns = append(patterns, regexp.QuoteMeta(s.word))
	}
	cmd := exec.CommandContext(ctx, "journalctl", "-k", "-q", "-f", "-n", "0", "--no-pager", "-o", "json", "--grep", "(?i)("+strings.Join(patterns, "|")+")")
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	// Do not mark a failed command as recovered on every retry.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			if ctx.Err() == nil {
				t.observe("collector.kernel", "Kernel events", Warning, OK, "Watching kernel link and hardware messages", 1)
			}
		}
	}()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(nil, 256*1024)
	for scan.Scan() {
		var r kernelLine
		if json.Unmarshal(scan.Bytes(), &r) == nil {
			t.kernel(src, r)
		}
	}
	cancel()
	cmd.Wait()
}
