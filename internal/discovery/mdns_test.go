package discovery

import (
	"net"
	"testing"
	"time"
)

func TestPickReachableEndpointSkipsDeadPort(t *testing.T) {
	// Grab an ephemeral port and close it immediately to simulate a stale mDNS entry.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := deadLn.Addr().(*net.TCPAddr).Port
	_ = deadLn.Close()

	// Keep a live listener on another ephemeral port.
	liveLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer liveLn.Close()
	livePort := liveLn.Addr().(*net.TCPAddr).Port

	start := time.Now()
	chosen, ok := PickReachableEndpoint([]Endpoint{
		{Host: "127.0.0.1", Port: deadPort},
		{Host: "127.0.0.1", Port: livePort},
	}, 800*time.Millisecond)
	elapsed := time.Since(start)

	if !ok {
		t.Fatal("expected reachable endpoint")
	}
	if chosen.Port != livePort {
		t.Fatalf("expected live port %d, got %d", livePort, chosen.Port)
	}
	if elapsed > time.Second {
		t.Fatalf("expected fast failover < 1s, took %s", elapsed)
	}
}
