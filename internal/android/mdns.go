package android

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
)

// mDNS services Android announces while wireless debugging is on.
const (
	ServiceConnect = "_adb-tls-connect._tcp"
	ServicePairing = "_adb-tls-pairing._tcp"
)

// Service is an announced adb endpoint.
type Service struct {
	Instance string
	Addr     string // ip:port
	SeenAt   time.Time
}

// Browser keeps the adb services announced on the local network. It needs the
// server on the LAN itself (host networking in Docker): multicast does not cross NAT.
type Browser struct {
	log    *slog.Logger
	keep   time.Duration
	mu     sync.Mutex
	found  map[string]map[string]Service // service type -> instance -> service
	browse func(ctx context.Context, service string, found func(Service)) error
}

func NewBrowser(log *slog.Logger) *Browser {
	return &Browser{log: log, keep: 30 * time.Second, found: map[string]map[string]Service{}, browse: zeroconfBrowse}
}

func zeroconfBrowse(ctx context.Context, service string, found func(Service)) error {
	r, err := zeroconf.NewResolver(nil)
	if err != nil {
		return err
	}
	entries := make(chan *zeroconf.ServiceEntry)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range entries {
			if len(e.AddrIPv4) == 0 || e.Port == 0 {
				continue
			}
			found(Service{Instance: e.Instance, Addr: fmt.Sprintf("%s:%d", e.AddrIPv4[0], e.Port), SeenAt: time.Now()})
		}
	}()
	if err := r.Browse(ctx, service, "local.", entries); err != nil {
		return err
	}
	<-ctx.Done()
	<-done
	return nil
}

// Run browses both services in rounds until ctx ends.
func (b *Browser) Run(ctx context.Context) {
	for ctx.Err() == nil {
		var wg sync.WaitGroup
		for _, svc := range []string{ServiceConnect, ServicePairing} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				round, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				if err := b.browse(round, svc, func(s Service) { b.add(svc, s) }); err != nil && ctx.Err() == nil {
					b.log.Warn("mdns browse failed", "service", svc, "err", err)
				}
			}()
		}
		wg.Wait()
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (b *Browser) add(svc string, s Service) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.found[svc] == nil {
		b.found[svc] = map[string]Service{}
	}
	b.found[svc][s.Instance] = s
}

// Services returns the instances of a service seen recently.
func (b *Browser) Services(svc string) []Service {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Service
	for name, s := range b.found[svc] {
		if time.Since(s.SeenAt) > b.keep {
			delete(b.found[svc], name)
			continue
		}
		out = append(out, s)
	}
	return out
}
