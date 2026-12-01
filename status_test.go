package main

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestRequestStatusCheckCoalesces(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	check := func() bool {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return true
	}

	requestStatusCheckWith(check)
	<-started
	requestStatusCheckWith(check)
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for statusCheckPending.Load() {
		if time.Now().After(deadline) {
			t.Fatal("status check did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("check ran %d times, want 1", got)
	}
}

func resetRouteLatencyForTest() {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	passiveSuccessCfg = upstreamConfig{}
	passiveSuccessLabel = ""
	passiveSuccessIdx = 0
	passiveSuccessAt = time.Time{}
	routeLatencySamples = [3]int64{}
	routeLatencyCount = 0
	routeLatencyNext = 0
	routeLatencyAt = time.Time{}
	lastSyntheticPingAt = time.Time{}
	lastPingTextAt = time.Time{}
	lastPingTextMs = 0
	lastStatusTargetIdx = 0
	udpProbeMu.Lock()
	udpProbeCfg = upstreamConfig{}
	udpProbeLabel = ""
	udpProbeIdx = 0
	udpProbeRunning = false
	udpProbeDone = false
	udpAvailable = false
	udpProbeMu.Unlock()
}

func TestRouteLatencyMedian(t *testing.T) {
	resetRouteLatencyForTest()
	defer resetRouteLatencyForTest()

	passiveSuccessMu.Lock()
	routeLatencySamples = [3]int64{30, 10, 20}
	routeLatencyCount = 3
	routeLatencyAt = time.Now()
	ms, ok := routeLatencyMedianLocked()
	passiveSuccessMu.Unlock()

	if !ok || ms != 20 {
		t.Fatalf("median = %d, %v; want 20, true", ms, ok)
	}
}

func TestSyntheticPingDueThrottle(t *testing.T) {
	resetRouteLatencyForTest()
	defer resetRouteLatencyForTest()

	cfg := upstreamConfig{label: "test", proxyAddr: "127.0.0.1:1080"}
	passiveSuccessMu.Lock()
	passiveSuccessCfg = cfg
	passiveSuccessLabel = "Wi-Fi"
	passiveSuccessIdx = 7
	lastSyntheticPingAt = time.Now()
	passiveSuccessMu.Unlock()

	if syntheticPingDue(cfg, "Wi-Fi", 7) {
		t.Fatal("synthetic ping is due immediately after an attempt")
	}

	passiveSuccessMu.Lock()
	lastSyntheticPingAt = time.Now().Add(-syntheticPingPeriod - time.Second)
	passiveSuccessMu.Unlock()

	if !syntheticPingDue(cfg, "Wi-Fi", 7) {
		t.Fatal("synthetic ping is not due after syntheticPingPeriod")
	}
}

func TestRoutePingTextIncludesUDPIndicator(t *testing.T) {
	resetRouteLatencyForTest()
	defer resetRouteLatencyForTest()

	cfg := upstreamConfig{label: "proxy"}
	passiveSuccessMu.Lock()
	routeLatencySamples = [3]int64{20, 0, 0}
	routeLatencyCount = 1
	routeLatencyAt = time.Now()
	text := routePingTextLocked(cfg, "en0 Wi-Fi")
	passiveSuccessMu.Unlock()

	if text != "🟢 proxy (en0 Wi-Fi, udp): доступен (CONNECT 20 мс)" {
		t.Fatalf("route text = %q", text)
	}
}

func TestUDPAvailableForRoute(t *testing.T) {
	resetRouteLatencyForTest()
	defer resetRouteLatencyForTest()

	cfg := upstreamConfig{label: "proxy", proxyAddr: "127.0.0.1:1080"}
	if udpAvailableForRoute(cfg, "Wi-Fi", 7) {
		t.Fatal("UDP is available before probe")
	}

	udpProbeMu.Lock()
	udpProbeCfg = cfg
	udpProbeLabel = "Wi-Fi"
	udpProbeIdx = 7
	udpProbeDone = true
	udpAvailable = true
	udpProbeMu.Unlock()

	if !udpAvailableForRoute(cfg, "Wi-Fi", 7) {
		t.Fatal("UDP is not available after successful probe")
	}
	if udpAvailableForRoute(cfg, "Ethernet", 7) {
		t.Fatal("UDP state leaked to another route")
	}
}

func TestOrderedStatusTargetsStartsFromLastSuccess(t *testing.T) {
	resetRouteLatencyForTest()
	defer resetRouteLatencyForTest()

	passiveSuccessMu.Lock()
	lastStatusTargetIdx = 1
	passiveSuccessMu.Unlock()

	targets := orderedStatusTargets()
	if len(targets) != len(statusCheckTargets) || targets[0] != statusCheckTargets[1] {
		t.Fatalf("ordered targets = %+v, want first %+v", targets, statusCheckTargets[1])
	}
}
