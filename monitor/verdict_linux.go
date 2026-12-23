package monitor

import (
	"context"
	"encoding/binary"
	"errors"
	"log"
	"math"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const traceTable = "hr_wan_trace"

// A socket-owned table disappears on close, including abnormal process exit.
// The rules only enable tracing. Neither hook overrides a firewall verdict.
func installTrace(c *nftables.Conn, wan string) error {
	if len(wan) == 0 || len(wan) >= unix.IFNAMSIZ {
		return errors.New("invalid WAN interface")
	}
	table := c.CreateTable(&nftables.Table{Name: traceTable, Family: nftables.TableFamilyIPv4, Flags: nftables.TableFlagOwner})
	for name, hook := range map[string]*nftables.ChainHook{"input": nftables.ChainHookInput, "forward": nftables.ChainHookForward} {
		start := c.AddChain(&nftables.Chain{Name: name, Table: table, Type: nftables.ChainTypeFilter, Hooknum: hook, Priority: nftables.ChainPriorityFirst})
		c.AddRule(&nftables.Rule{Table: table, Chain: start, Exprs: []expr.Any{
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: append([]byte(wan), 0)},
			&expr.Ct{Key: expr.CtKeySTATE, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: binary.NativeEndian.AppendUint32(nil, expr.CtStateBitNEW)},
			&expr.Immediate{Register: 1, Data: []byte{1}},
			&expr.Meta{Key: expr.MetaKeyNFTRACE, SourceRegister: true, Register: 1},
		}})
		// ACCEPT in any earlier base chain is provisional. Observe passage at
		// the end of this hook, just before conntrack confirmation on INPUT.
		c.AddChain(&nftables.Chain{Name: name + "_end", Table: table, Type: nftables.ChainTypeFilter, Hooknum: hook, Priority: nftables.ChainPriorityRef(math.MaxInt32 - 1)})
	}
	return c.Flush()
}

type ruleKey struct {
	family       nftables.TableFamily
	table, chain string
	handle       uint64
}

type traceEvent struct {
	ruleKey
	id, kind, verdict  uint32
	network, transport []byte
}

func decodeTrace(b []byte) (traceEvent, bool) {
	var e traceEvent
	if len(b) < 4 {
		return e, false
	}
	e.family = nftables.TableFamily(b[0])
	if e.family != nftables.TableFamilyIPv4 && e.family != nftables.TableFamilyINet {
		return e, false
	}
	d, err := netlink.NewAttributeDecoder(b[4:])
	if err != nil {
		return e, false
	}
	d.ByteOrder = binary.BigEndian
	var hasID, hasVerdict bool
	for d.Next() {
		switch d.Type() {
		case unix.NFTA_TRACE_TABLE:
			e.table = d.String()
		case unix.NFTA_TRACE_CHAIN:
			e.chain = d.String()
		case unix.NFTA_TRACE_RULE_HANDLE:
			e.handle = d.Uint64()
		case unix.NFTA_TRACE_ID:
			e.id = d.Uint32()
			hasID = true // opaque correlation token
		case unix.NFTA_TRACE_TYPE:
			e.kind = d.Uint32()
		case unix.NFTA_TRACE_NETWORK_HEADER:
			e.network = d.Bytes()
		case unix.NFTA_TRACE_TRANSPORT_HEADER:
			e.transport = d.Bytes()
		case unix.NFTA_TRACE_POLICY:
			e.verdict = d.Uint32()
			hasVerdict = true
		case unix.NFTA_TRACE_VERDICT:
			d.Nested(func(v *netlink.AttributeDecoder) error {
				for v.Next() {
					if v.Type() == unix.NFTA_VERDICT_CODE {
						e.verdict = v.Uint32()
						hasVerdict = true
					}
				}
				return v.Err()
			})
		}
	}
	return e, d.Err() == nil && hasID && hasVerdict && e.table != "" && e.chain != "" && (e.kind == unix.NFT_TRACETYPE_RULE || e.kind == unix.NFT_TRACETYPE_POLICY)
}

func (e traceEvent) packet(now time.Time) (AccessEntry, bool) {
	h := e.network
	if len(h) < 20 || h[0]>>4 != 4 {
		return AccessEntry{}, false
	}
	a := AccessEntry{Kind: "wan", Timestamp: now, Reason: "WAN inbound", Action: "UNKNOWN",
		SourceIP: netip.AddrFrom4([4]byte(h[12:16])).String(), DestIP: netip.AddrFrom4([4]byte(h[16:20])).String()}
	switch h[9] {
	case unix.IPPROTO_TCP, unix.IPPROTO_UDP, unix.IPPROTO_SCTP:
		a.localInput = e.chain == "input"
		a.initialSYN = h[9] == unix.IPPROTO_TCP && len(e.transport) >= 14 && e.transport[13]&0x17 == 0x02
		a.Protocol = map[byte]string{unix.IPPROTO_TCP: "tcp", unix.IPPROTO_UDP: "udp", unix.IPPROTO_SCTP: "sctp"}[h[9]]
		if len(e.transport) >= 4 {
			a.SourcePort = int(binary.BigEndian.Uint16(e.transport))
			a.DestPort = int(binary.BigEndian.Uint16(e.transport[2:]))
		}
	case unix.IPPROTO_ICMP:
		a.Protocol = "icmp"
	default:
		a.Protocol = strconv.Itoa(int(h[9]))
	}
	return a, true
}

// Both REJECT and DROP report NF_DROP. Only attribute an explicit verdict
// when the kernel rule identified by the trace can still be inspected.
func ruleAction(c *nftables.Conn, k ruleKey) string {
	if k.handle == 0 {
		return "UNKNOWN"
	}
	t := &nftables.Table{Name: k.table, Family: k.family}
	r, err := c.GetRuleByHandle(t, &nftables.Chain{Name: k.chain, Table: t}, k.handle)
	if err != nil {
		return "UNKNOWN"
	}
	for _, x := range r.Exprs {
		switch v := x.(type) {
		case *expr.Reject:
			return "REJECT"
		case *expr.Target:
			if v.Name == "REJECT" {
				return "REJECT"
			}
		case *expr.Verdict:
			if v.Kind == expr.VerdictDrop {
				return "DROP"
			}
		}
	}
	return "UNKNOWN"
}

type observation struct {
	entry AccessEntry
	end   string
}

type traceTracker struct {
	pending map[uint32]observation
	resolve func(ruleKey) string
	emit    func(AccessEntry)
}

const traceTTL = time.Second

func (t *traceTracker) expire(now time.Time) {
	for id, p := range t.pending {
		if now.IsZero() || now.Sub(p.entry.Timestamp) >= traceTTL {
			delete(t.pending, id)
			t.emit(p.entry)
		}
	}
}

func (t *traceTracker) observe(e traceEvent, now time.Time) {
	own := e.family == nftables.TableFamilyIPv4 && e.table == traceTable
	p, found := t.pending[e.id]
	// An implicit end-of-chain trace can also be typed RULE, with no handle.
	if own && e.kind == unix.NFT_TRACETYPE_RULE && e.handle != 0 && (e.chain == "input" || e.chain == "forward") {
		if found {
			delete(t.pending, e.id)
			t.emit(p.entry)
		}
		if a, ok := e.packet(now); ok {
			// If two packets share an outstanding ID, neither verdict is reliable.
			if found || len(t.pending) >= 4096 {
				t.emit(a)
				return
			}
			t.pending[e.id] = observation{a, e.chain + "_end"}
		}
		return
	}
	if !found {
		return
	}
	if now.Sub(p.entry.Timestamp) >= traceTTL {
		delete(t.pending, e.id)
		t.emit(p.entry)
		return
	}
	switch {
	case own && e.kind == unix.NFT_TRACETYPE_POLICY && e.chain == p.end && e.verdict == uint32(expr.VerdictAccept):
		p.entry.Action = "ACCEPT"
	case !own && e.verdict == uint32(expr.VerdictDrop):
		if e.kind == unix.NFT_TRACETYPE_POLICY {
			p.entry.Action = "DROP"
		} else {
			p.entry.Action = t.resolve(e.ruleKey)
		}
	default:
		return
	}
	delete(t.pending, e.id)
	if p.entry.Action != "UNKNOWN" {
		p.entry.VerdictSource = "nftrace"
	}
	t.emit(p.entry)
}

func (w *Watcher) traceWAN(ctx context.Context) error {
	events, err := netlink.Dial(unix.NETLINK_NETFILTER, &netlink.Config{Groups: 1<<(unix.NFNLGRP_NFTRACE-1) | 1<<(unix.NFNLGRP_NFTABLES-1)})
	if err != nil {
		return err
	}
	defer events.Close()
	_ = events.SetReadBuffer(4 << 20)
	c, err := nftables.New(nftables.AsLasting())
	if err != nil {
		return err
	}
	defer c.CloseLasting()
	if err = installTrace(c, w.wanIface); err != nil {
		return err
	}
	w.accessLog.running.Store(true)
	w.accessLog.tracing.Store(true)
	defer w.accessLog.running.Store(false)
	defer w.accessLog.tracing.Store(false)
	log.Print("[Monitor] WAN IPv4 verdict tracing active")
	cache := make(map[ruleKey]string)
	tracker := traceTracker{pending: make(map[uint32]observation), emit: w.record, resolve: func(k ruleKey) string {
		if a, ok := cache[k]; ok {
			return a
		}
		a := ruleAction(c, k)
		if len(cache) < 4096 && a != "UNKNOWN" {
			cache[k] = a
		}
		return a
	}}
	defer tracker.expire(time.Time{})
	var deadline time.Time
	for ctx.Err() == nil {
		if now := time.Now(); !now.Before(deadline) {
			tracker.expire(now)
			deadline = now.Add(250 * time.Millisecond)
			if err := events.SetReadDeadline(deadline); err != nil {
				return err
			}
		}
		msgs, err := events.Receive()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if errors.Is(err, unix.ENOBUFS) {
			tracker.expire(time.Time{})
			clear(cache)
			w.accessLog.TraceOverruns.Add(1)
			continue
		}
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.Header.Type != unix.NFNL_SUBSYS_NFTABLES<<8|unix.NFT_MSG_TRACE {
				// Firewall transactions can replace a rule without changing its handle.
				clear(cache)
				continue
			}
			if e, ok := decodeTrace(m.Data); ok {
				tracker.observe(e, time.Now())
			}
		}
	}
	return ctx.Err()
}
