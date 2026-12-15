package network

import (
	"home-router/internal/iface"
	"net"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

func SetIP(mac string, cidr string) error {
	link, err := iface.FindInterfaceByMac(mac)
	if err != nil {
		return err
	}

	targetAddr, err := netlink.ParseAddr(cidr)
	if err != nil {
		return err
	}

	// 현재 시스템의 다른 인터페이스에 같은 IP가 남아있으면 제거 (lo 포함)
	allLinks, _ := netlink.LinkList()
	for _, l := range allLinks {
		if l.Attrs().Index == link.Attrs().Index {
			continue
		}
		addrs, _ := netlink.AddrList(l, netlink.FAMILY_V4)
		for _, addrInInterface := range addrs {
			if addrInInterface.IP == nil || targetAddr.IP == nil {
				continue
			}

			if addrInInterface.IP.Equal(targetAddr.IP) {
				if err := netlink.AddrDel(l, &addrInInterface); err != nil {
					return err
				}
			}
		}
	}

	err = netlink.AddrAdd(link, targetAddr)
	if err != nil {
		if err == unix.EEXIST {
			if err = netlink.AddrReplace(link, targetAddr); err != nil {
				return err
			}
		} else {
			return err
		}
	}

	return LinkUp(link)
}

// LinkUp brings the given interface up (e.g. so a DHCP client can send DISCOVER).
func LinkUp(link netlink.Link) error {
	return netlink.LinkSetUp(link)
}

func SetDefaultRoute(mac string, gateway net.IP) error {
	link, err := iface.FindInterfaceByMac(mac)
	if err != nil {
		return err
	}

	// WAN default route 설정 (이미 있으면 교체)
	err = netlink.RouteReplace(&netlink.Route{
		LinkIndex: link.Attrs().Index,
		Gw:        gateway,
	})
	if err != nil {
		return err
	}

	return nil
}

// Only remove the address and route recorded for this WAN lease.
func ClearWAN(mac, cidr string, gw net.IP) error {
	link, err := iface.FindInterfaceByMac(mac)
	if err != nil {
		return err
	}
	if gw != nil {
		err = netlink.RouteDel(&netlink.Route{LinkIndex: link.Attrs().Index, Gw: gw})
		if err != nil && err != unix.ESRCH {
			return err
		}
	}
	if cidr == "" {
		return nil
	}
	addr, err := netlink.ParseAddr(cidr)
	if err != nil {
		return err
	}
	err = netlink.AddrDel(link, addr)
	if err == unix.EADDRNOTAVAIL {
		return nil
	}
	return err
}
