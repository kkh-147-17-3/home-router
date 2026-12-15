//go:build !linux

package api

import (
	"context"
	"errors"
	"net"
)

func listenAdmin(context.Context, string, string) (net.Listener, error) {
	return nil, errors.New("LAN binding requires Linux")
}
