package health

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

func read(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
func number(s string) int64 {
	v, e := strconv.ParseInt(s, 10, 64)
	if e != nil {
		return -1
	}
	return v
}
func value(path string) int64 { return number(read(path)) }
func delta(current, last int64) int64 {
	if current < last || last < 0 {
		return -1
	}
	return current - last
}

type ticks struct{ total, idle, wait, soft int64 }

func parseCPU(raw string) map[string]ticks {
	result := map[string]ticks{}
	for _, l := range strings.Split(raw, "\n") {
		f := strings.Fields(l)
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") || f[0] != "cpu" && number(f[0][3:]) < 0 {
			continue
		}
		v := ticks{idle: number(f[4]), wait: number(f[5]), soft: number(f[7])}
		for _, s := range f[1:9] {
			n := number(s)
			if n < 0 {
				v.total = -1
				break
			}
			v.total += n
		}
		if v.total >= 0 {
			result[f[0]] = v
		}
	}
	return result
}

func usage(current, prev map[string]ticks, h *Host) {
	h.CPU, h.IOwait, h.SoftIRQ = -1, -1, -1
	lastCore := int64(-1)
	for name := range current {
		if strings.HasPrefix(name, "cpu") {
			lastCore = max(lastCore, min(8191, number(name[3:])))
		}
	}
	for i := -1; i <= int(lastCore); i++ {
		name := "cpu"
		if i >= 0 {
			name += strconv.Itoa(i)
		}
		p, exists := prev[name]
		c, ok := current[name]
		n := delta(c.total, p.total)
		busy := -1.0
		if exists && ok && n > 0 {
			idle := delta(c.idle, p.idle)
			wait := delta(c.wait, p.wait)
			if idle >= 0 {
				busy = percent(n-idle-max(0, wait), n)
			}
			if i < 0 {
				h.CPU = busy
				h.IOwait = percent(wait, n)
				h.SoftIRQ = percent(delta(c.soft, p.soft), n)
			}
		}
		if i >= 0 {
			h.Cores = append(h.Cores, busy)
		}
	}
}

func parseMemory(raw string, h *Host) {
	h.Memory, h.Available, h.Swap, h.SwapFree = -1, -1, -1, -1
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n := number(f[1])
		if n < 0 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			h.Memory = n * 1024
		case "MemAvailable:":
			h.Available = n * 1024
		case "SwapTotal:":
			h.Swap = n * 1024
		case "SwapFree:":
			h.SwapFree = n * 1024
		}
	}
}

func softDrops(raw string) int64 {
	var total int64
	if raw == "" {
		return -1
	}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, e := strconv.ParseInt(f[1], 16, 64)
		if e != nil {
			return -1
		}
		total += n
	}
	return total
}

func temperature() float64 {
	mx := -1.0
	for _, pattern := range []string{"/sys/class/thermal/thermal_zone*/temp", "/sys/class/hwmon/hwmon*/temp*_input"} {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			n := value(path)
			if n > 0 && n < 150000 {
				mx = max(mx, float64(n)/1000)
			}
		}
	}
	return round(mx)
}

func pci() []PCI {
	ports, _ := filepath.Glob("/sys/bus/pci/devices/*/aer_rootport_total_err_cor")
	result := []PCI{}
	for _, port := range ports {
		dir := filepath.Dir(port)
		d := PCI{Address: filepath.Base(dir), Corrected: value(port), NonFatal: value(dir + "/aer_rootport_total_err_nonfatal"), Fatal: value(dir + "/aer_rootport_total_err_fatal")}
		children, _ := filepath.Glob(dir + "/????:??:??.?/driver")
		for _, child := range children {
			if driver, err := os.Readlink(child); err == nil {
				if d.Device != "" {
					d.Device += ", "
				}
				d.Device += filepath.Base(driver)
			}
		}
		result = append(result, d)
	}
	return result
}

type sampler struct {
	prev       map[string]ticks
	drops      int64
	interfaces map[string]Interface
	at         time.Time
	arp        map[string]string
	gc         uint32
	gcReady    bool
}

func (s *sampler) host(dir string) Host {
	h := Host{Kernel: read("/proc/sys/kernel/osrelease"), Uptime: number(strings.Split(read("/proc/uptime"), ".")[0]), Temperature: temperature(), PCI: pci(), FD: -1, FDLimit: -1}
	current := parseCPU(read("/proc/stat"))
	usage(current, s.prev, &h)
	cur := softDrops(read("/proc/net/softnet_stat"))
	h.SoftDrops = -1
	if s.prev != nil {
		h.SoftDrops = delta(cur, s.drops)
	}
	s.prev, s.drops = current, cur
	parseMemory(read("/proc/meminfo"), &h)
	h.Disk, h.DiskFree, h.NTP = platformStats(dir)
	if fds, err := os.ReadDir("/proc/self/fd"); err == nil {
		h.FD = int64(len(fds))
	}
	for _, line := range strings.Split(read("/proc/self/limits"), "\n") {
		if strings.HasPrefix(line, "Max open files") {
			f := strings.Fields(line)
			if len(f) > 3 {
				h.FDLimit = number(f[3])
			}
		}
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	h.Goroutines = runtime.NumGoroutine()
	h.Heap, h.Sys, h.GCs = mem.HeapAlloc, mem.Sys, mem.NumGC
	h.Pause = -1
	if s.gcReady {
		h.Pause = 0
		for i, n := uint32(0), min(mem.NumGC-s.gc, uint32(len(mem.PauseNs))); i < n; i++ {
			h.Pause = max(h.Pause, round(float64(mem.PauseNs[(mem.NumGC-1-i)%256])/1e6))
		}
	}
	s.gcReady = true
	s.gc = mem.NumGC
	return h
}

var counters = []string{"rx_bytes", "tx_bytes", "rx_packets", "tx_packets", "rx_errors", "tx_errors", "rx_dropped", "tx_dropped", "rx_crc_errors", "rx_frame_errors", "rx_fifo_errors", "rx_missed_errors", "tx_fifo_errors", "collisions"}

func rate(i *Interface, old Interface, elapsed float64) {
	i.Delta = map[string]int64{}
	i.RX, i.TX = -1, -1
	if i.Name != old.Name || elapsed <= 0 {
		return
	}
	for k, n := range i.Counters {
		if prev, ok := old.Counters[k]; ok && n >= prev {
			i.Delta[k] = n - prev
		}
	}
	if n, ok := i.Delta["rx_bytes"]; ok {
		i.RX = round(float64(n) * 8 / elapsed / 1e6)
	}
	if n, ok := i.Delta["tx_bytes"]; ok {
		i.TX = round(float64(n) * 8 / elapsed / 1e6)
	}
}

func nic(name string, old Interface, elapsed float64) Interface {
	dir := "/sys/class/net/" + name
	i := Interface{Name: name, Link: Unknown, Speed: value(dir + "/speed"), Duplex: read(dir + "/duplex"), Changes: value(dir + "/carrier_changes"), Counters: map[string]int64{}}
	switch read(dir + "/carrier") {
	case "1":
		i.Link = OK
	case "0":
		i.Link = Failed
	default:
		if _, err := os.Stat(dir); os.IsNotExist(err) || read(dir+"/operstate") == "down" {
			i.Link = Failed
		}
	}
	if driver, err := os.Readlink(dir + "/device/driver"); err == nil {
		i.Driver = filepath.Base(driver)
	}
	if path, err := filepath.EvalSymlinks(dir + "/device"); err == nil {
		i.Bus = filepath.Base(path)
		if strings.Contains(path, "/usb") {
			path = filepath.Dir(path)
		}
		i.Power = read(path + "/power/runtime_status")
	}
	for _, k := range counters {
		if n := value(dir + "/statistics/" + k); n >= 0 {
			i.Counters[k] = n
		}
	}
	rate(&i, old, elapsed)
	return i
}

// /proc/net/route contains IPv4 addresses in native byte order.
func route(raw, wan string) (string, int, string) {
	if raw == "" {
		return "", 0, Unknown
	}
	count := 0
	var gateway string
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, e := strconv.ParseUint(f[3], 16, 32)
		if e != nil || flags&1 == 0 {
			continue
		}
		count++
		if f[0] != wan {
			continue
		}
		n, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil {
			continue
		}
		var ip [4]byte
		binary.NativeEndian.PutUint32(ip[:], uint32(n))
		gateway = netip.AddrFrom4(ip).String()
	}
	return gateway, count, status(gateway != "")
}

func (s *sampler) trackARP(raw, wan, lan, gateway string, t *Tracker) {
	next := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[2] != "0x2" || !(f[5] == lan || f[5] == wan && f[0] == gateway) {
			continue
		}
		key := f[5] + "/" + f[0]
		if old, ok := s.arp[key]; ok && old != f[3] {
			label := "LAN neighbor changed"
			if f[5] == wan {
				label = "WAN gateway neighbor changed"
			}
			t.Event("network.arp."+f[5], label, Info, "The hardware address for a known IP changed. This can also occur after a new lease.")
		}
		next[key] = f[3]
	}
	s.arp = next
}

func (t *Tracker) publishInterface(at int64, role string, i, old Interface) {
	k := role + ".link"
	name := strings.ToUpper(role)
	if t.current.Checks[k].At > at {
		i.Link = t.current.Checks[k].Status
	} else {
		detail := i.Name + " · " + i.Link
		if i.Link == OK && i.Speed > 0 {
			detail = fmt.Sprintf("%s · %d Mb/s %s", i.Name, i.Speed, i.Duplex)
		}
		t.check(at, k, name+" link", Critical, i.Link, detail, 1)
	}
	t.current.Interfaces[role] = i
	if i.Link == OK && i.Speed > 0 {
		// During an outage sysfs returns -1. Keep the last negotiated
		// rate so a downgrade is still detected when the link comes back.
		if last := t.lastSpeed[role]; last > 0 && last != i.Speed {
			t.event(at, role+".speed", name+" link speed changed", Warning, fmt.Sprintf("%d → %d Mb/s", last, i.Speed))
		}
		t.lastSpeed[role] = i.Speed
	}
	if i.Changes > 0 && old.Name != "" && old.Changes >= 0 && i.Changes-old.Changes >= 2 && i.Link == old.Link && t.current.Checks[k].Since < at-5000 {
		t.event(at, role+".flap", name+" carrier changes", Warning, fmt.Sprintf("%d changes between samples. Exact downtime unknown.", i.Changes-old.Changes))
	}
	for _, v := range []struct {
		key, label string
		limit      int64
	}{
		{"rx_crc_errors", "CRC errors", 1}, {"rx_errors", "Receive errors", 1}, {"tx_errors", "Transmit errors", 1}, {"rx_missed_errors", "Missed frames", 1}, {"rx_fifo_errors", "Receive FIFO errors", 1},
	} {
		if n := i.Delta[v.key]; n >= v.limit {
			t.event(at, role+"."+v.key, name+" · "+v.label, Warning, fmt.Sprintf("+%d since the previous sample", n))
		}
	}
	d, hasDrops := i.Delta["rx_dropped"]
	if pkts, ok := i.Delta["rx_packets"]; ok && hasDrops {
		t.check(at, role+".drops", name+" receive drops", Warning, status(d < 100 || d*100 < pkts), fmt.Sprintf("%d dropped · %d received in the last interval", d, pkts), 2)
	} else {
		t.check(at, role+".drops", name+" receive drops", Warning, Unknown, "Waiting for packet counters", 2)
	}
}

func comparePCI(previous, current []PCI, t *Tracker, at int64) {
	for _, v := range current {
		idx := slices.IndexFunc(previous, func(p PCI) bool { return p.Address == v.Address })
		if idx < 0 {
			continue
		}
		old := previous[idx]
		corrected := delta(v.Corrected, old.Corrected)
		fatal, nonFatal := delta(v.Fatal, old.Fatal), delta(v.NonFatal, old.NonFatal)
		if fatal > 0 || nonFatal > 0 {
			t.event(at, "hardware.aer."+v.Address, "PCIe uncorrectable error", Critical, fmt.Sprintf("%s %s · fatal +%d / non-fatal +%d", v.Address, v.Device, max(0, fatal), max(0, nonFatal)))
		} else if corrected >= 1 {
			t.event(at, "hardware.corrected."+v.Address, "Corrected PCIe error", Info, fmt.Sprintf("%s %s · +%d corrected", v.Address, v.Device, corrected))
		}
	}
}
