package main

import (
	"fmt"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type statusTarget struct {
	host     string
	port     uint16
	addrType byte
}

func defaultStatusCheckTargets() []statusTarget {
	return []statusTarget{
		{host: "example.com", port: 443, addrType: 0x03},
		{host: "example.org", port: 443, addrType: 0x03},
		{host: "one.one.one.one", port: 443, addrType: 0x03},
	}
}

func parseStatusCheckTargets(raw []string) []statusTarget {
	targets := make([]statusTarget, 0, len(raw))
	for _, item := range raw {
		host, portText, err := net.SplitHostPort(strings.TrimSpace(item))
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		addrType := byte(0x03)
		if ip := net.ParseIP(host); ip != nil {
			if ip.To4() != nil {
				addrType = 0x01
			} else {
				addrType = 0x04
			}
		}
		if err := validateTarget(addrType, host, uint16(port)); err != nil {
			continue
		}
		targets = append(targets, statusTarget{host: host, port: uint16(port), addrType: addrType})
	}
	if len(targets) == 0 {
		return defaultStatusCheckTargets()
	}
	return targets
}

func setRemoteCheckingStatus(text string) {
	remoteChecking.Store(true)
	remoteState.Store(dockStatusNone)
	remoteTextMu.Lock()
	lastRemoteText = text
	remoteTextMu.Unlock()
	setWindowStatus(getLocalStatusLine(), text)
}

func setRemoteFinalStatus(text string, state int) {
	remoteChecking.Store(false)
	remoteState.Store(int32(state))
	remoteTextMu.Lock()
	lastRemoteText = text
	remoteTextMu.Unlock()
	setWindowStatus(getLocalStatusLine(), text)
	setDockBadgeStatus(state)
}

func displayRouteLabel(label string) string {
	return label + ", udp"
}

func udpAvailableForRoute(cfg upstreamConfig, label string, idx int) bool {
	udpProbeMu.Lock()
	defer udpProbeMu.Unlock()
	return udpProbeCfg == cfg && udpProbeLabel == label && udpProbeIdx == idx && udpProbeDone && udpAvailable
}

func currentUDPAvailable() bool {
	cfg, label := getCurrentConfigAndIface()
	idx := int(atomic.LoadInt64(&currentIfaceIndex))
	return udpAvailableForRoute(cfg, label, idx)
}

func refreshRemoteText() {
	remoteTextMu.Lock()
	text := lastRemoteText
	remoteTextMu.Unlock()
	if text != "" {
		setWindowStatus(getLocalStatusLine(), text)
	}
}

func ensureUDPProbe(cfg upstreamConfig, label string, idx int) {
	if idx <= 0 || cfg.proxyAddr == "" {
		return
	}
	udpProbeMu.Lock()
	if udpProbeCfg == cfg && udpProbeLabel == label && udpProbeIdx == idx && (udpProbeRunning || udpProbeDone) {
		udpProbeMu.Unlock()
		return
	}
	udpProbeCfg = cfg
	udpProbeLabel = label
	udpProbeIdx = idx
	udpProbeRunning = true
	udpProbeDone = false
	udpAvailable = false
	udpProbeMu.Unlock()

	go func() {
		available := probeUpstreamUDP(cfg, idx)
		udpProbeMu.Lock()
		if udpProbeCfg == cfg && udpProbeLabel == label && udpProbeIdx == idx {
			udpProbeRunning = false
			udpProbeDone = true
			udpAvailable = available
		}
		udpProbeMu.Unlock()
		if routeStillCurrent(cfg, label, idx) {
			refreshRemoteText()
		}
	}()
}

func probeUpstreamUDP(cfg upstreamConfig, idx int) bool {
	if cfg.proxyType != "socks5" {
		return false
	}
	control, relayAddr, err := associateUpstreamUDP(cfg, idx)
	if err != nil {
		return false
	}
	defer control.Close()

	udpConn, err := listenBoundUDP(idx)
	if err != nil {
		return false
	}
	defer udpConn.Close()

	packet := []byte{0x00, 0x00, 0x00, 0x01, 1, 1, 1, 1, 0x00, 0x35}
	packet = append(packet, 0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	packet = append(packet, 7)
	packet = append(packet, "example"...)
	packet = append(packet, 3)
	packet = append(packet, "com"...)
	packet = append(packet, 0x00, 0x00, 0x01, 0x00, 0x01)

	_ = udpConn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := udpConn.WriteToUDP(packet, relayAddr); err != nil {
		return false
	}
	buf := make([]byte, 2048)
	n, _, err := udpConn.ReadFromUDP(buf)
	if err != nil {
		return false
	}
	headerLen, _, _, _, err := parseUDPHeader(buf[:n])
	if err != nil || headerLen+4 > n {
		return false
	}
	payload := buf[headerLen:n]
	return payload[0] == 0x12 && payload[1] == 0x34 && payload[2]&0x80 != 0
}

func passiveSuccessFreshWithin(cfg upstreamConfig, label string, idx int, window time.Duration) bool {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	return passiveSuccessCfg == cfg && passiveSuccessLabel == label && passiveSuccessIdx == idx && !passiveSuccessAt.IsZero() && time.Since(passiveSuccessAt) < window
}

func passiveSuccessFresh(cfg upstreamConfig, label string, idx int) bool {
	return passiveSuccessFreshWithin(cfg, label, idx, passiveFreshWindow)
}

func routeLatencyMedianLocked() (int64, bool) {
	if routeLatencyCount == 0 || routeLatencyAt.IsZero() || time.Since(routeLatencyAt) >= latencyFreshWindow {
		return 0, false
	}
	values := make([]int64, 0, routeLatencyCount)
	for i := 0; i < routeLatencyCount; i++ {
		values = append(values, routeLatencySamples[i])
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values[len(values)/2], true
}

func routePingTextLocked(cfg upstreamConfig, label string) string {
	if ms, ok := routeLatencyMedianLocked(); ok {
		return fmt.Sprintf("🟢 %s (%s): доступен (CONNECT %d мс)", cfg.label, displayRouteLabel(label), ms)
	}
	return fmt.Sprintf("🟢 %s (%s): доступен", cfg.label, displayRouteLabel(label))
}

func routeIdentityMatchesLocked(cfg upstreamConfig, label string, idx int) bool {
	return passiveSuccessCfg == cfg && passiveSuccessLabel == label && passiveSuccessIdx == idx
}

func routeLatencyFresh(cfg upstreamConfig, label string, idx int) bool {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	if !routeIdentityMatchesLocked(cfg, label, idx) {
		return false
	}
	_, ok := routeLatencyMedianLocked()
	return ok
}

func syntheticPingDue(cfg upstreamConfig, label string, idx int) bool {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	if !routeIdentityMatchesLocked(cfg, label, idx) {
		return true
	}
	if _, ok := routeLatencyMedianLocked(); ok {
		return false
	}
	return lastSyntheticPingAt.IsZero() || time.Since(lastSyntheticPingAt) >= syntheticPingPeriod
}

func markSyntheticPingAttempt(cfg upstreamConfig, label string, idx int) {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	if !routeIdentityMatchesLocked(cfg, label, idx) {
		passiveSuccessCfg = cfg
		passiveSuccessLabel = label
		passiveSuccessIdx = idx
		routeLatencyCount = 0
		routeLatencyNext = 0
		routeLatencyAt = time.Time{}
		lastPingTextAt = time.Time{}
		lastPingTextMs = 0
		lastStatusTargetIdx = 0
	}
	lastSyntheticPingAt = time.Now()
}

func updatePingStatus(cfg upstreamConfig, label string, idx int, forceText bool) {
	if !routeStillCurrent(cfg, label, idx) {
		return
	}
	// Переход в зелёный статус и замена "проверка связи" не ждут
	// минутного троттлинга: троттлится только обновление цифры пинга,
	// когда статус уже зелёный.
	forceText = forceText || remoteChecking.Load() || remoteState.Load() != dockStatusGreen

	passiveSuccessMu.Lock()
	ms, hasMs := routeLatencyMedianLocked()
	now := time.Now()
	if !forceText && !lastPingTextAt.IsZero() && now.Sub(lastPingTextAt) < pingTextPeriod {
		passiveSuccessMu.Unlock()
		setDockBadgeStatus(dockStatusGreen)
		return
	}
	if !forceText && hasMs && ms == lastPingTextMs && !lastPingTextAt.IsZero() {
		passiveSuccessMu.Unlock()
		setDockBadgeStatus(dockStatusGreen)
		return
	}
	text := routePingTextLocked(cfg, label)
	lastPingTextAt = now
	if hasMs {
		lastPingTextMs = ms
	} else {
		lastPingTextMs = 0
	}
	passiveSuccessMu.Unlock()
	setRemoteFinalStatus(text, dockStatusGreen)
}

func markRouteSuccess(cfg upstreamConfig, label string, idx int, passive bool, latency time.Duration) {
	passiveSuccessMu.Lock()
	if !routeIdentityMatchesLocked(cfg, label, idx) {
		passiveSuccessCfg = cfg
		passiveSuccessLabel = label
		passiveSuccessIdx = idx
		routeLatencyCount = 0
		routeLatencyNext = 0
		routeLatencyAt = time.Time{}
		lastSyntheticPingAt = time.Time{}
		lastPingTextAt = time.Time{}
		lastPingTextMs = 0
		lastStatusTargetIdx = 0
	}
	if passive {
		passiveSuccessAt = time.Now()
	}
	if latency > 0 {
		routeLatencySamples[routeLatencyNext] = latency.Milliseconds()
		routeLatencyNext = (routeLatencyNext + 1) % len(routeLatencySamples)
		if routeLatencyCount < len(routeLatencySamples) {
			routeLatencyCount++
		}
		routeLatencyAt = time.Now()
	}
	passiveSuccessMu.Unlock()

	ensureUDPProbe(cfg, label, idx)
	if passive {
		updatePingStatus(cfg, label, idx, false)
	}
}

func orderedStatusTargets() []statusTarget {
	passiveSuccessMu.Lock()
	start := lastStatusTargetIdx
	passiveSuccessMu.Unlock()
	if start < 0 || start >= len(statusCheckTargets) {
		start = 0
	}
	targets := make([]statusTarget, 0, len(statusCheckTargets))
	for i := 0; i < len(statusCheckTargets); i++ {
		targets = append(targets, statusCheckTargets[(start+i)%len(statusCheckTargets)])
	}
	return targets
}

func rememberStatusTarget(target statusTarget) {
	passiveSuccessMu.Lock()
	defer passiveSuccessMu.Unlock()
	for i, candidate := range statusCheckTargets {
		if candidate == target {
			lastStatusTargetIdx = i
			return
		}
	}
}

func checkRemoteOnce() bool {
	return checkRemote(false)
}

// checkRemote выполняет проверку маршрута. При force=true синтетическая
// проверка запускается сразу: старт, смена маршрута и ошибка реального
// соединения не должны ждать пятиминутный период обновления пинга.
func checkRemote(force bool) bool {
	statusCheckMu.Lock()
	defer statusCheckMu.Unlock()

	idx := refreshSelectedInterface()
	cfg, label := getCurrentConfigAndIface()

	if idx == 0 {
		if routeStillCurrent(cfg, label, idx) {
			setRemoteFinalStatus(fmt.Sprintf("🔴 Интерфейс %s не активен", label), dockStatusRed)
		}
		return false
	}
	if cfg.proxyAddr == "" {
		if routeStillCurrent(cfg, label, idx) {
			setRemoteFinalStatus("🔴 Прокси не задан", dockStatusRed)
		}
		return false
	}

	// Свежий замер от реального трафика уже доказывает маршрут и даёт
	// пинг без синтетического CONNECT. Текст при этом обновляется не
	// чаще pingTextPeriod, но переход в зелёный статус не задерживается.
	if !force && routeLatencyFresh(cfg, label, idx) {
		updatePingStatus(cfg, label, idx, false)
		return true
	}

	// В зелёном состоянии синтетический пинг редкий. В красном состоянии
	// или без свежего доказательства маршрута проверка идёт по обычному
	// 30-секундному ритму, чтобы восстановление не ждало пять минут.
	if !force && remoteState.Load() == dockStatusGreen && passiveSuccessFresh(cfg, label, idx) && !syntheticPingDue(cfg, label, idx) {
		updatePingStatus(cfg, label, idx, false)
		return true
	}

	markSyntheticPingAttempt(cfg, label, idx)
	var lastErr error
	for _, target := range orderedStatusTargets() {
		start := time.Now()
		conn, err := dialBound(cfg.proxyAddr, idx)
		if err != nil {
			lastErr = err
			continue
		}
		if err := checkUpstreamHandshake(cfg, conn, target); err != nil {
			conn.Close()
			lastErr = err
			continue
		}
		conn.Close()
		if !routeStillCurrent(cfg, label, idx) {
			return false
		}
		rememberStatusTarget(target)
		markRouteSuccess(cfg, label, idx, false, time.Since(start))
		updatePingStatus(cfg, label, idx, true)
		return true
	}

	if lastErr != nil {
		log.Printf("status check via %s failed: %v", cfg.label, lastErr)
	}
	if !force && passiveSuccessFresh(cfg, label, idx) {
		updatePingStatus(cfg, label, idx, false)
		return true
	}
	if routeStillCurrent(cfg, label, idx) {
		setRemoteFinalStatus(fmt.Sprintf("🔴 %s (%s): нет связи", cfg.label, displayRouteLabel(label)), dockStatusRed)
	}
	return false
}

func requestStatusCheck() {
	requestStatusCheckWith(func() bool { return checkRemote(true) })
}

func requestStatusCheckWith(check func() bool) {
	if !statusCheckPending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer statusCheckPending.Store(false)
		if !check() {
			ensureRetryLoop()
		}
	}()
}

func checkUpstreamHandshake(cfg upstreamConfig, conn net.Conn, target statusTarget) error {
	_ = conn.SetDeadline(time.Now().Add(statusHandshakeTimeout))

	switch cfg.proxyType {
	case "http":
		_, _, err := handshakeHTTP(conn, cfg, target.host, target.port)
		return err
	case "socks5":
		_, _, err := handshakeSOCKS5(conn, cfg, target.addrType, target.host, target.port)
		return err
	default:
		return fmt.Errorf("неподдерживаемый тип прокси: %s", cfg.proxyType)
	}
}

func statusMonitorLoop() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Паника в мониторе статуса: %v", r)
		}
	}()

	ticker := time.NewTicker(statusCheckPeriod)
	defer ticker.Stop()
	for range ticker.C {
		if !checkRemoteOnce() {
			ensureRetryLoop()
		}
	}
}

func ensureRetryLoop() {
	if !retryingRemote.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() {
			retryingRemote.Store(false)
			if r := recover(); r != nil {
				alertError("Ошибка проверки связи", fmt.Sprintf("%v", r), false)
			}
		}()
		for {
			time.Sleep(retryInterval)
			if checkRemoteOnce() {
				return
			}
		}
	}()
}
