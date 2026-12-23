package health

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func platformStats(dir string) (int64, int64, string) {
	total, free := int64(-1), int64(-1)
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) == nil {
		total = int64(st.Blocks) * int64(st.Bsize)
		free = int64(st.Bavail) * int64(st.Bsize)
	}
	var clock unix.Timex
	state := Unknown
	if _, err := unix.Adjtimex(&clock); err == nil {
		state = status(clock.Status&unix.STA_UNSYNC == 0)
	}
	return total, free, state
}

func (t *Tracker) watchLinks(ctx context.Context, src Sources) {
	for ctx.Err() == nil {
		events := make(chan netlink.LinkUpdate, 64)
		done := make(chan struct{})
		opt := netlink.LinkSubscribeOptions{ListExisting: true, ErrorCallback: func(err error) {
			if ctx.Err() == nil {
				t.Event("collector.netlink.gap", "Link notification gap", Warning, "An update could not be read. Counters will be reconciled.")
			}
		}}
		if err := netlink.LinkSubscribeWithOptions(events, done, opt); err == nil {
			t.observe("collector.netlink", "Link notifications", Warning, OK, "Watching WAN and LAN carrier events", 1)
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case e, ok := <-events:
					if !ok {
						goto stopped
					}
					if e.Link == nil {
						continue
					}
					a := e.Attrs()
					role := src.role(a.Name)
					if role == "" {
						continue
					}
					state := status(e.Header.Type != unix.RTM_DELLINK && e.IfInfomsg.Flags&unix.IFF_LOWER_UP != 0)
					note := "Carrier lost"
					if e.Header.Type == unix.RTM_DELLINK {
						note = "Device removed"
					} else if state == OK {
						note = "Carrier restored"
						if n := value("/sys/class/net/" + a.Name + "/speed"); n > 0 {
							note += fmt.Sprintf(" · %d Mb/s", n)
						}
					} else if a.Flags&net.FlagUp == 0 {
						note = "Interface administratively down"
					}
					t.link(time.Now().UnixMilli(), role, state, a.Name+" · "+note)
				}
			}
		stopped:
			close(done)
			for range events {
			} // unblock a sender already dispatching a notification
		} else {
			close(done)
		}
		if ctx.Err() != nil {
			return
		}
		t.observe("collector.netlink", "Link notifications", Warning, Failed, "Using 5-second interface samples only", 1)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func bindDevice(fd uintptr, name string) error {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("invalid device")
	}
	return unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, name)
}
