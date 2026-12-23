//go:build linux

package dhcp

import (
	"context"
	"errors"
	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"log"
	"net"
	"time"
)

// A nil update invalidates the last lease.
func RunClient(iface string, ctx context.Context) (<-chan *nclient4.Lease, error) {
	return RunClientObserved(iface, ctx, nil)
}

func RunClientObserved(iface string, ctx context.Context, observe func(string, time.Time)) (<-chan *nclient4.Lease, error) {
	out := make(chan *nclient4.Lease)
	go func() {
		defer close(out)
		send := func(l *nclient4.Lease) bool {
			select {
			case out <- l:
				return true
			case <-ctx.Done():
				return false
			}
		}
		var current *nclient4.Lease
		var expires, rebind time.Time
		delay := time.Duration(0)
		retry := 3 * time.Second
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if current != nil && !time.Now().Before(expires) {
				current = nil
				if observe != nil {
					observe("expired", expires)
				}
				if !send(nil) {
					return
				}
			}
			var cancel context.CancelFunc
			attempt := ctx
			if current != nil {
				deadline := expires
				if time.Now().Before(rebind) {
					deadline = rebind
				}
				attempt, cancel = context.WithDeadline(ctx, deadline)
			}
			next, err := doDHCP(attempt, iface, current, current != nil && !time.Now().Before(rebind))
			if cancel != nil {
				cancel()
			}
			if err != nil {
				var nak *nclient4.ErrNak
				if errors.As(err, &nak) && current != nil {
					current = nil
					if observe != nil {
						observe("nak", time.Time{})
					}
					if !send(nil) {
						return
					}
				} else if observe != nil && ctx.Err() == nil {
					observe("retry", expires)
				}
				delay = retry
				retry = min(retry*2, time.Minute)
				if current != nil {
					delay = min(delay, time.Until(expires))
					if time.Now().Before(rebind) {
						delay = min(delay, time.Until(rebind))
					}
				}
				log.Printf("[DHCP] WAN retry in %s", delay)
				continue
			}
			ttl := next.ACK.IPAddressLeaseTime(0)
			bits, _ := next.ACK.SubnetMask().Size()
			if ttl <= 0 || bits == 0 || len(next.ACK.Router()) == 0 || next.ACK.YourIPAddr.IsUnspecified() || next.ACK.YourIPAddr.To4() == nil {
				if observe != nil {
					observe("retry", expires)
				}
				delay = time.Second
				continue
			}
			retry = 3 * time.Second
			current = next
			t1 := next.ACK.IPAddressRenewalTime(ttl / 2)
			t2 := next.ACK.IPAddressRebindingTime(ttl * 7 / 8)
			if t1 <= 0 || t1 >= t2 || t2 >= ttl {
				t1 = ttl / 2
				t2 = ttl * 7 / 8
			}
			now := time.Now()
			expires = now.Add(ttl)
			if observe != nil {
				observe("bound", expires)
			}
			rebind = now.Add(t2)
			if !send(next) {
				return
			}
			delay = time.Until(now.Add(t1))
		}
	}()
	return out, nil
}
func doDHCP(ctx context.Context, iface string, old *nclient4.Lease, rebind bool) (*nclient4.Lease, error) {
	client, err := nclient4.New(iface)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	if old == nil {
		return client.Request(ctx)
	}
	if !rebind {
		return client.Renew(ctx, old)
	}
	req, err := dhcpv4.NewRenewFromAck(old.ACK)
	if err != nil {
		return nil, err
	}
	reply, err := client.SendAndRead(ctx, &net.UDPAddr{IP: net.IPv4bcast, Port: 67}, req, nclient4.IsMessageType(dhcpv4.MessageTypeAck, dhcpv4.MessageTypeNak))
	if err != nil {
		return nil, err
	}
	if reply.MessageType() == dhcpv4.MessageTypeNak {
		return nil, &nclient4.ErrNak{Offer: old.Offer, Nak: reply}
	}
	return &nclient4.Lease{Offer: reply, ACK: reply, CreationTime: time.Now()}, nil
}
