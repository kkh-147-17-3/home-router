package monitor

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ConnEntry represents a single conntrack connection.
type ConnEntry struct {
	PacketsSent  int64  `json:"packetsSent"`
	PacketsRecv  int64  `json:"packetsRecv"`
	BytesMissing bool   `json:"bytesMissing"`
	Protocol     string `json:"protocol"`
	State        string `json:"state"`
	SrcIP        string `json:"srcIp"`
	DstIP        string `json:"dstIp"`
	DstDomain    string `json:"dstDomain,omitempty"`
	DstOrg       string `json:"dstOrg,omitempty"`
	SrcPort      int    `json:"srcPort"`
	DstPort      int    `json:"dstPort"`
	BytesSent    int64  `json:"bytesSent"`
	BytesRecv    int64  `json:"bytesRecv"`
}

// HostTraffic aggregates traffic per internal host.
type HostTraffic struct {
	BytesMissing bool           `json:"bytesMissing"`
	IP           string         `json:"ip"`
	Hostname     string         `json:"hostname,omitempty"`
	BytesSent    int64          `json:"bytesSent"`
	BytesRecv    int64          `json:"bytesRecv"`
	Connections  int            `json:"connections"`
	TopDests     []EndpointStat `json:"topDestinations"`
}

// EndpointStat aggregates traffic to a single destination.
type EndpointStat struct {
	BytesMissing bool   `json:"bytesMissing"`
	IP           string `json:"ip"`
	Domain       string `json:"domain,omitempty"`
	Org          string `json:"org,omitempty"`
	Port         int    `json:"port"`
	Protocol     string `json:"protocol"`
	BytesSent    int64  `json:"bytesSent"`
	BytesRecv    int64  `json:"bytesRecv"`
	Connections  int    `json:"connections"`
}

// TrafficSummary is the top-level traffic overview.
type TrafficSummary struct {
	BytesMissing    bool           `json:"bytesMissing"`
	TotalSent       int64          `json:"totalSent"`
	TotalRecv       int64          `json:"totalRecv"`
	TotalConns      int            `json:"totalConnections"`
	Hosts           []HostTraffic  `json:"hosts"`
	TopDestinations []EndpointStat `json:"topDestinations"`
}

var stateRe = regexp.MustCompile(`\b(ESTABLISHED|TIME_WAIT|CLOSE_WAIT|SYN_SENT|SYN_RECV|FIN_WAIT|CLOSE|LAST_ACK)\b`)

// EnableConntrackAcct enables byte/packet counters in conntrack.
// Should be called once at startup (requires root).
func EnableConntrackAcct() {
	if err := os.WriteFile("/proc/sys/net/netfilter/nf_conntrack_acct", []byte("1"), 0644); err != nil {
		log.Print("[monitor] byte counters unavailable")
	}
}

// ReadConntrack reads conntrack entries from proc or falls back to conntrack CLI.
func ReadConntrack(lanSubnet string) ([]ConnEntry, error) {
	return readConntrack(lanSubnet, nil)
}

func readConntrack(lanSubnet string, established map[flow]bool) ([]ConnEntry, error) {
	_, lanNet, err := net.ParseCIDR(lanSubnet)
	if err != nil {
		return nil, fmt.Errorf("invalid LAN subnet: %w", err)
	}

	lines, err := readConntrackLines()
	if err != nil {
		return nil, err
	}

	var entries []ConnEntry
	for _, line := range lines {
		if entry, ok := parseConnSnapshot(line, lanNet, established); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// readConntrackLines tries /proc/net/nf_conntrack first, then conntrack -L.
func readConntrackLines() ([]string, error) {
	// Try proc file first
	data, err := os.ReadFile("/proc/net/nf_conntrack")
	if err == nil {
		return strings.Split(string(data), "\n"), nil
	}

	// Fallback: conntrack -L
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "conntrack", "-L", "-o", "extended").Output()
	if err != nil {
		// Last resort: read from /proc/net/ip_conntrack (older kernels)
		data, err2 := os.ReadFile("/proc/net/ip_conntrack")
		if err2 == nil {
			return strings.Split(string(data), "\n"), nil
		}
		return nil, fmt.Errorf("conntrack unavailable: proc=%v, cli=%v", err, err2)
	}
	return strings.Split(string(out), "\n"), nil
}

func parseConnLine(line string, lanNet *net.IPNet) (ConnEntry, bool) {
	return parseConnSnapshot(line, lanNet, nil)
}

func parseConnSnapshot(line string, lanNet *net.IPNet, established map[flow]bool) (ConnEntry, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return ConnEntry{}, false
	}

	fields := strings.Fields(line)
	if len(fields) < 6 {
		return ConnEntry{}, false
	}

	// Detect protocol: find tcp/udp/icmp in first few fields
	var proto string
	for _, f := range fields[:min(5, len(fields))] {
		switch f {
		case "tcp", "udp", "icmp":
			proto = f
		}
	}
	if proto == "" {
		return ConnEntry{}, false
	}

	state := ""
	if m := stateRe.FindString(line); m != "" {
		state = m
	}

	// Extract key=value pairs; conntrack has two direction halves
	kv := make(map[string][]string)
	for _, f := range fields {
		if idx := strings.Index(f, "="); idx > 0 {
			key := f[:idx]
			val := f[idx+1:]
			kv[key] = append(kv[key], val)
		}
	}

	srcIPs := kv["src"]
	dstIPs := kv["dst"]
	sports := kv["sport"]
	dports := kv["dport"]
	bytesVals := kv["bytes"]
	packetsVals := kv["packets"]

	if len(srcIPs) < 2 || len(dstIPs) < 2 {
		return ConnEntry{}, false
	}

	// Original direction: srcIPs[0] → dstIPs[0]
	srcIP := srcIPs[0]
	dstIP := dstIPs[0]

	// Only include connections originating from LAN
	if !lanNet.Contains(net.ParseIP(srcIP)) {
		// WAN observations are taken after DNAT, before any SNAT. The
		// reply's source is the actual destination at that hook.
		if established != nil && proto == "tcp" && state == "ESTABLISHED" &&
			strings.Contains(line, "[ASSURED]") && len(sports) == 2 {
			sp, _ := strconv.Atoi(sports[0])
			dp, _ := strconv.Atoi(sports[1])
			if sp > 0 && dp > 0 {
				established[flow{srcIP, srcIPs[1], proto, sp, dp}] = true
			}
		}
		return ConnEntry{}, false
	}

	// Skip LAN-to-LAN traffic
	if lanNet.Contains(net.ParseIP(dstIP)) {
		return ConnEntry{}, false
	}

	var srcPort, dstPort int
	if len(sports) > 0 {
		srcPort, _ = strconv.Atoi(sports[0])
	}
	if len(dports) > 0 {
		dstPort, _ = strconv.Atoi(dports[0])
	}

	var bytesSent, bytesRecv int64
	if len(bytesVals) >= 1 {
		bytesSent, _ = strconv.ParseInt(bytesVals[0], 10, 64)
	}
	if len(bytesVals) >= 2 {
		bytesRecv, _ = strconv.ParseInt(bytesVals[1], 10, 64)
	}

	var sentPackets, recvPackets int64
	if len(packetsVals) >= 2 {
		sentPackets, _ = strconv.ParseInt(packetsVals[0], 10, 64)
		recvPackets, _ = strconv.ParseInt(packetsVals[1], 10, 64)
	}
	return ConnEntry{
		PacketsSent: sentPackets, PacketsRecv: recvPackets, BytesMissing: len(bytesVals) < 2, Protocol: proto,
		State:     state,
		SrcIP:     srcIP,
		DstIP:     dstIP,
		SrcPort:   srcPort,
		DstPort:   dstPort,
		BytesSent: bytesSent,
		BytesRecv: bytesRecv,
	}, true
}

// BuildTrafficSummary aggregates conntrack entries into a summary.
// hostnames maps IP → hostname (from DHCP leases).
func BuildTrafficSummary(entries []ConnEntry, hostnames map[string]string) TrafficSummary {
	hostMap := make(map[string]*HostTraffic)
	hostDestMap := make(map[string]map[string]*EndpointStat)
	globalDestMap := make(map[string]*EndpointStat)

	var missing bool
	var totalSent, totalRecv int64

	for _, e := range entries {
		totalSent += e.BytesSent
		totalRecv += e.BytesRecv

		ht, ok := hostMap[e.SrcIP]
		if !ok {
			ht = &HostTraffic{IP: e.SrcIP, Hostname: hostnames[e.SrcIP]}
			hostMap[e.SrcIP] = ht
			hostDestMap[e.SrcIP] = make(map[string]*EndpointStat)
		}
		missing = missing || e.BytesMissing
		ht.BytesMissing = ht.BytesMissing || e.BytesMissing
		ht.BytesSent += e.BytesSent
		ht.BytesRecv += e.BytesRecv
		ht.Connections++

		destKey := fmt.Sprintf("%s:%d:%s", e.DstIP, e.DstPort, e.Protocol)

		ds, ok := hostDestMap[e.SrcIP][destKey]
		if !ok {
			ds = &EndpointStat{IP: e.DstIP, Port: e.DstPort, Protocol: e.Protocol}
			hostDestMap[e.SrcIP][destKey] = ds
		}
		ds.BytesMissing = ds.BytesMissing || e.BytesMissing
		ds.BytesSent += e.BytesSent
		ds.BytesRecv += e.BytesRecv
		ds.Connections++

		gds, ok := globalDestMap[destKey]
		if !ok {
			gds = &EndpointStat{IP: e.DstIP, Port: e.DstPort, Protocol: e.Protocol}
			globalDestMap[destKey] = gds
		}
		gds.BytesMissing = gds.BytesMissing || e.BytesMissing
		gds.BytesSent += e.BytesSent
		gds.BytesRecv += e.BytesRecv
		gds.Connections++
	}

	hosts := make([]HostTraffic, 0, len(hostMap))
	for ip, ht := range hostMap {
		ht.TopDests = sortEndpoints(hostDestMap[ip], 10)
		hosts = append(hosts, *ht)
	}
	sort.Slice(hosts, func(i, j int) bool {
		return (hosts[i].BytesSent + hosts[i].BytesRecv) > (hosts[j].BytesSent + hosts[j].BytesRecv)
	})

	topDests := sortEndpoints(globalDestMap, 20)

	return TrafficSummary{
		BytesMissing: missing, TotalSent: totalSent,
		TotalRecv:       totalRecv,
		TotalConns:      len(entries),
		Hosts:           hosts,
		TopDestinations: topDests,
	}
}

func sortEndpoints(m map[string]*EndpointStat, n int) []EndpointStat {
	result := make([]EndpointStat, 0, len(m))
	for _, ds := range m {
		result = append(result, *ds)
	}
	sort.Slice(result, func(i, j int) bool {
		return (result[i].BytesSent + result[i].BytesRecv) > (result[j].BytesSent + result[j].BytesRecv)
	})
	if len(result) > n {
		result = result[:n]
	}
	return result
}
