package discovery

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Memova-ai/memova-lan-bridge/internal/keystore"
	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
	"github.com/grandcat/zeroconf"
)

type Endpoint struct {
	Host string
	Port int
}

// ResolveCandidates returns explicit override if provided, otherwise matching mDNS endpoints
// (preserving stale vs new ports) followed by the last persisted endpoint.
func ResolveCandidates(explicitHost string, explicitPort int, cred keystore.Credential) []Endpoint {
	if explicitHost != "" && explicitPort > 0 {
		return []Endpoint{{Host: explicitHost, Port: explicitPort}}
	}
	var out []Endpoint
	seen := map[string]bool{}
	add := func(h string, p int) {
		if h == "" || p <= 0 {
			return
		}
		key := net.JoinHostPort(h, strconv.Itoa(p))
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Endpoint{Host: h, Port: p})
	}
	if svcs, err := Discover(2 * time.Second); err == nil {
		for _, svc := range svcs {
			idMatch := cred.DeviceID != "" && svc.DeviceID == cred.DeviceID
			fpMatch := svc.FPPrefix != "" && strings.HasPrefix(strings.ToLower(cred.CertFP), strings.ToLower(svc.FPPrefix))
			if idMatch || fpMatch {
				h := svc.Host
				if explicitHost != "" {
					h = explicitHost
				}
				p := svc.Port
				if explicitPort > 0 {
					p = explicitPort
				}
				add(h, p)
			}
		}
	}
	h := explicitHost
	if h == "" {
		h = cred.LastHost
	}
	p := explicitPort
	if p == 0 {
		p = cred.LastPort
	}
	add(h, p)
	return out
}

// PickReachableEndpoint probes candidates concurrently with a short TCP dial timeout
// and returns the highest-priority reachable endpoint.
func PickReachableEndpoint(candidates []Endpoint, timeout time.Duration) (Endpoint, bool) {
	if len(candidates) == 0 {
		return Endpoint{}, false
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	reachable := make([]bool, len(candidates))
	var wg sync.WaitGroup
	for i, ep := range candidates {
		wg.Add(1)
		go func(idx int, e Endpoint) {
			defer wg.Done()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(e.Host, strconv.Itoa(e.Port)), timeout)
			if err == nil {
				_ = conn.Close()
				reachable[idx] = true
			}
		}(i, ep)
	}
	wg.Wait()
	for i, ok := range reachable {
		if ok {
			return candidates[i], true
		}
	}
	return candidates[0], false
}

// ResolveEndpoint returns an explicit host/port if provided, otherwise tries mDNS
// candidates with a fast TCP reachability probe to skip stale ephemeral ports after restarts.
func ResolveEndpoint(explicitHost string, explicitPort int, cred keystore.Credential) (host string, port int, updated bool) {
	if explicitHost != "" && explicitPort > 0 {
		return explicitHost, explicitPort, false
	}
	candidates := ResolveCandidates(explicitHost, explicitPort, cred)
	if len(candidates) == 0 {
		return cred.LastHost, cred.LastPort, false
	}
	chosen, _ := PickReachableEndpoint(candidates, 1500*time.Millisecond)
	changed := chosen.Host != cred.LastHost || chosen.Port != cred.LastPort
	return chosen.Host, chosen.Port, changed
}

type Service struct {
	Instance   string `json:"instance"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Addresses  []string `json:"addresses"`
	DeviceID   string `json:"device_id,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	Scope      string `json:"scope,omitempty"`
	FPPrefix   string `json:"fp_prefix,omitempty"`
	Version    string `json:"version,omitempty"`
}

func Discover(timeout time.Duration) ([]Service, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}
	entries := make(chan *zeroconf.ServiceEntry)
	var results []Service
	done := make(chan struct{})

	go func() {
		defer close(done)
		seen := map[string]bool{}
		for entry := range entries {
			txt := parseTXT(entry.Text)
			var addrs []string
			for _, ip := range entry.AddrIPv4 {
				addrs = append(addrs, ip.String())
			}
			for _, ip := range entry.AddrIPv6 {
				addrs = append(addrs, ip.String())
			}
			host := strings.TrimSuffix(entry.HostName, ".")
			if len(entry.AddrIPv4) > 0 {
				host = entry.AddrIPv4[0].String()
			}
			key := fmt.Sprintf("%s:%d", host, entry.Port)
			if seen[key] {
				continue
			}
			seen[key] = true
			results = append(results, Service{
				Instance:   entry.Instance,
				Host:       host,
				Port:       entry.Port,
				Addresses:  addrs,
				DeviceID:   txt["did"],
				DeviceName: txt["name"],
				Scope:      txt["scope"],
				FPPrefix:   txt["fp"],
				Version:    txt["v"],
			})
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := resolver.Browse(ctx, protocol.ServiceType, "local.", entries); err != nil {
		return nil, err
	}
	<-ctx.Done()
	<-done
	return results, nil
}

func parseTXT(items []string) map[string]string {
	m := map[string]string{}
	for _, item := range items {
		k, v, ok := strings.Cut(item, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}
