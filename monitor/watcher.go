package monitor

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const logPrefix = "HOME-ROUTER-WAN: "

var (
	srcRe   = regexp.MustCompile(`SRC=(\S+)`)
	dstRe   = regexp.MustCompile(`DST=(\S+)`)
	sptRe   = regexp.MustCompile(`SPT=(\d+)`)
	dptRe   = regexp.MustCompile(`DPT=(\d+)`)
	protoRe = regexp.MustCompile(`PROTO=(\S+)`)
)

// Watcher uses a single source for WAN observations, even when tracing fails.
type Watcher struct {
	wanIface  string
	accessLog *AccessLog
	geoCache  *GeoIPCache
	cancel    context.CancelFunc
	done      chan struct{}
}

// NewWatcher creates a Watcher and starts monitoring.
func NewWatcher(ctx context.Context, wanIface string, accessLog *AccessLog, geoCache *GeoIPCache) *Watcher {
	ctx, cancel := context.WithCancel(ctx)
	w := &Watcher{
		wanIface:  wanIface,
		accessLog: accessLog,
		geoCache:  geoCache,
		cancel:    cancel,
		done:      make(chan struct{}),
	}

	go w.watchLogs(ctx)

	return w
}

func (w *Watcher) addLogRules() bool {
	if err := exec.Command("iptables", "-I", "INPUT", "-i", w.wanIface,
		"-m", "state", "--state", "NEW",
		"-j", "LOG", "--log-prefix", logPrefix).Run(); err != nil {
		log.Printf("[Monitor] Could not add INPUT LOG rule: %v", err)
		return false
	}
	if err := exec.Command("iptables", "-I", "FORWARD", "-i", w.wanIface,
		"-m", "state", "--state", "NEW",
		"-j", "LOG", "--log-prefix", logPrefix).Run(); err != nil {
		log.Printf("[Monitor] Could not add FORWARD LOG rule: %v", err)
		return false
	}
	return true
}

func (w *Watcher) removeLogRules() {
	exec.Command("iptables", "-D", "INPUT", "-i", w.wanIface,
		"-m", "state", "--state", "NEW",
		"-j", "LOG", "--log-prefix", logPrefix).Run()
	exec.Command("iptables", "-D", "FORWARD", "-i", w.wanIface,
		"-m", "state", "--state", "NEW",
		"-j", "LOG", "--log-prefix", logPrefix).Run()
}

func (w *Watcher) watchLogs(ctx context.Context) {
	defer close(w.done)
	sshCtx, stopSSH := context.WithCancel(ctx)
	sshDone := make(chan struct{})
	go func() {
		defer close(sshDone)
		w.watchSSH(sshCtx)
	}()
	defer func() { stopSSH(); <-sshDone }()
	// Remove stale observation-only rules from an unclean shutdown or upgrade.
	w.removeLogRules()
	err := w.traceWAN(ctx)
	if ctx.Err() != nil {
		return
	}
	log.Printf("[Monitor] WAN verdict tracing unavailable (%v), using observation-only logging", err)
	defer w.removeLogRules()
	for ctx.Err() == nil && !w.addLogRules() {
		w.removeLogRules()
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return
		}
	}
	for ctx.Err() == nil {
		err := w.runJournalctl(ctx)
		if ctx.Err() != nil {
			return
		}
		log.Printf("[Monitor] journalctl stopped (%v), retrying", err)
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}

func (w *Watcher) runJournalctl(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "journalctl", "-k", "-f", "-n", "0",
		"--grep", logPrefix, "--no-pager", "-o", "short-unix")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("journalctl pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("journalctl start: %w", err)
	}

	w.accessLog.running.Store(true)
	defer w.accessLog.running.Store(false)
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if entry, ok := parseLine(line); ok {
			w.record(entry)
		}
	}

	if scanner.Err() != nil {
		_ = cmd.Process.Kill()
	}
	return cmd.Wait()
}

func (w *Watcher) record(entry AccessEntry) {
	geo := w.geoCache.Lookup(entry.SourceIP)
	entry.SharedProxy = w.geoCache.Trusted(entry.SourceIP)
	entry.Country = geo.Country
	entry.CountryCode = geo.CountryCode
	entry.Org = geo.Org
	entry.PortName = wellKnownPort(entry.DestPort, entry.Protocol)
	w.accessLog.Add(entry)
}

func parseLine(line string) (AccessEntry, bool) {
	if !strings.Contains(line, logPrefix) {
		return AccessEntry{}, false
	}

	srcMatch := srcRe.FindStringSubmatch(line)
	dstMatch := dstRe.FindStringSubmatch(line)
	dptMatch := dptRe.FindStringSubmatch(line)
	protoMatch := protoRe.FindStringSubmatch(line)

	if len(srcMatch) < 2 || len(protoMatch) < 2 {
		return AccessEntry{}, false
	}

	var destIP string
	if len(dstMatch) >= 2 {
		destIP = dstMatch[1]
	}

	var destPort int
	if len(dptMatch) >= 2 {
		destPort, _ = strconv.Atoi(dptMatch[1])
	}

	ts := time.Now()
	if fields := strings.Fields(line); len(fields) > 0 {
		if v, e := strconv.ParseFloat(fields[0], 64); e == nil {
			ts = time.Unix(0, int64(v*1e9))
		}
	}
	port := 0
	if m := sptRe.FindStringSubmatch(line); len(m) > 1 {
		port, _ = strconv.Atoi(m[1])
	}
	action := "UNKNOWN"
	reason := "WAN inbound"

	return AccessEntry{
		Timestamp: ts, SourcePort: port, Kind: "wan",
		localInput: strings.Contains(line, " OUT= "),
		initialSYN: strings.Contains(line+" ", " SYN ") && !strings.Contains(line+" ", " ACK "),
		SourceIP:   srcMatch[1],
		DestIP:     destIP,
		DestPort:   destPort,
		Protocol:   strings.ToLower(protoMatch[1]),
		Action:     action,
		Reason:     reason,
	}, true
}

// Stop halts the watcher.
func (w *Watcher) Stop() {
	if w.cancel != nil {
		w.cancel()
		<-w.done
	}
}
