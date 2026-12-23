//go:build !linux

package health

import (
	"context"
	"errors"
)

func platformStats(string) (int64, int64, string)              { return -1, -1, Unknown }
func (t *Tracker) watchLinks(ctx context.Context, src Sources) {}
func bindDevice(fd uintptr, name string) error                 { return errors.New("WAN binding requires Linux") }
