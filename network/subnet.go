package network

import (
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
	"home-router/internal/iface"
	"net"
)

func SetIP(mac string, cidr string) error {
	link, err := iface.FindInterfaceByMac(mac)
	if err != nil {
		return err
	}

	ip, err := netlink.ParseAddr(cidr)
	if err != nil {
		return err
	}

	err = netlink.AddrAdd(link, ip)
	if err != nil {
		if err == unix.EEXIST {
			if err = netlink.AddrReplace(link, ip); err != nil {
				return err
			}
		} else {
			return err
		}
	}

	return netlink.LinkSetUp(link)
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
