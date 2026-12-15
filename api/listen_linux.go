package api

import (
	"context"
	"golang.org/x/sys/unix"
	"net"
	"syscall"
)

func listenAdmin(ctx context.Context, device, addr string) (net.Listener, error) {
	cfg := net.ListenConfig{Control: func(network, address string, c syscall.RawConn) error {
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			bindErr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, device)
		}); err != nil {
			return err
		}
		return bindErr
	}}
	return cfg.Listen(ctx, "tcp4", addr)
}
