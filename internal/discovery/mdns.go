package discovery

import (
	"context"
	"strings"
	"time"

	"github.com/Memova-ai/memova-lan-bridge/internal/keystore"
	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
	"github.com/grandcat/zeroconf"
)

// ResolveEndpoint returns an explicit host/port if provided, otherwise tries mDNS
// to track ephemeral listener ports across app restarts, falling back to last known address.
func ResolveEndpoint(explicitHost string, explicitPort int, cred keystore.Credential) (host string, port int, updated bool) {
	if explicitHost != "" && explicitPort > 0 {
		return explicitHost, explicitPort, false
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
				changed := h != cred.LastHost || p != cred.LastPort
				return h, p, changed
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
	return h, p, false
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
			key := entry.Instance + ":" + entry.HostName
			if seen[key] {
				continue
			}
			seen[key] = true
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
