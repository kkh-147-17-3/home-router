package iface

import (
	"fmt"
	"github.com/vishvananda/netlink"
	"golang.org/x/net/context"
	"log"
	"time"
)

func FindInterfaceByMac(mac string) (netlink.Link, error) {
	links, err := netlink.LinkList() // 모든 인터페이스 가져오기
	if err != nil {
		return nil, err
	}

	for _, link := range links {
		if link.Attrs().HardwareAddr.String() == mac {
			return link, nil
		}
	}

	return nil, fmt.Errorf("Interface not found: %s", mac)
}

func WaitForInterface(mac string, ctx context.Context) (netlink.Link, error) {
	for {
		link, err := FindInterfaceByMac(mac)
		if err == nil {
			return link, nil
		}
		log.Printf("[Interface] Waiting for interface with MAC %s...", mac)
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
