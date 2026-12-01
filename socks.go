package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type countingConn struct {
	net.Conn
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		atomic.AddInt64(&bytesUp, int64(n))
	}
	return n, err
}

func (c *countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		atomic.AddInt64(&bytesDown, int64(n))
	}
	return n, err
}

func (c *countingConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func registerSession(conn net.Conn) {
	sessionMu.Lock()
	activeSessions[conn] = sessionGeneration
	sessionMu.Unlock()
}

func unregisterSession(conn net.Conn) {
	sessionMu.Lock()
	delete(activeSessions, conn)
	sessionMu.Unlock()
}

func closeActiveSessions() {
	sessionMu.Lock()
	sessionGeneration++
	currentGeneration := sessionGeneration
	var oldSessions []net.Conn
	for conn, generation := range activeSessions {
		if generation < currentGeneration {
			oldSessions = append(oldSessions, conn)
		}
	}
	sessionMu.Unlock()

	for _, conn := range oldSessions {
		conn.Close()
	}
}

func handleClient(clientConn net.Conn) {
	atomic.AddInt64(&activeConns, 1)
	registerSession(clientConn)
	notifySessionCountChanged()
	defer func() {
		unregisterSession(clientConn)
		atomic.AddInt64(&activeConns, -1)
		notifySessionCountChanged()
		clientConn.Close()
	}()

	_ = clientConn.SetDeadline(time.Now().Add(handshakeTimeout))

	buf := make([]byte, 258)
	if _, err := io.ReadFull(clientConn, buf[:2]); err != nil {
		return
	}
	if buf[0] != 0x05 {
		return
	}
	nMethods := int(buf[1])
	if _, err := io.ReadFull(clientConn, buf[:nMethods]); err != nil {
		return
	}
	noAuthOffered := false
	for _, method := range buf[:nMethods] {
		if method == 0x00 {
			noAuthOffered = true
			break
		}
	}
	if !noAuthOffered {
		_, _ = clientConn.Write([]byte{0x05, 0xff})
		return
	}
	if _, err := clientConn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}

	if _, err := io.ReadFull(clientConn, buf[:4]); err != nil {
		return
	}
	if buf[0] != 0x05 || buf[2] != 0x00 {
		return
	}
	cmd := buf[1]
	if cmd != 0x01 && cmd != 0x03 {
		_, _ = clientConn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	addrType := buf[3]
	targetHost, err := readSOCKSAddress(clientConn, addrType)
	if err != nil {
		_, _ = clientConn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	if _, err := io.ReadFull(clientConn, buf[:2]); err != nil {
		return
	}
	targetPort := binary.BigEndian.Uint16(buf[:2])
	if cmd == 0x03 {
		handleUDPAssociate(clientConn, addrType, targetHost, targetPort)
		return
	}
	if err := validateTarget(addrType, targetHost, targetPort); err != nil {
		_, _ = clientConn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	cfg, ifaceLabel := getCurrentConfigAndIface()
	ifaceIdx := refreshSelectedInterface()
	upstreamConn, preBuffered, latency, err := connectUpstream(cfg, ifaceIdx, addrType, targetHost, targetPort)
	if err != nil {
		// Ошибка одного реального соединения может быть проблемой конкретного
		// сайта, поэтому не красим статус сразу: активная проверка решит,
		// жив ли маршрут.
		ensureRetryLoop()
		_, _ = clientConn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstreamConn.Close()
	markRouteSuccess(cfg, ifaceLabel, ifaceIdx, true, latency)

	_ = clientConn.SetDeadline(time.Time{})
	_ = upstreamConn.SetDeadline(time.Time{})

	if _, err := clientConn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}

	if len(preBuffered) > 0 {
		if _, err := clientConn.Write(preBuffered); err != nil {
			return
		}
	}

	errCh := make(chan error, 2)
	go func() {
		_, err := io.Copy(upstreamConn, clientConn)
		if err == nil {
			closeWrite(upstreamConn)
		}
		errCh <- err
	}()
	go func() {
		_, err := io.Copy(clientConn, upstreamConn)
		if err == nil {
			closeWrite(clientConn)
		}
		errCh <- err
	}()
	if err := <-errCh; err == nil {
		<-errCh
	}
}

func writeSOCKSReply(conn net.Conn, rep byte, bnd *net.UDPAddr) error {
	if bnd == nil {
		_, err := conn.Write([]byte{0x05, rep, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return err
	}
	ip := bnd.IP.To4()
	if ip == nil {
		_, err := conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return err
	}
	reply := []byte{0x05, rep, 0x00, 0x01}
	reply = append(reply, ip...)
	portBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(portBytes, uint16(bnd.Port))
	reply = append(reply, portBytes...)
	_, err := conn.Write(reply)
	return err
}

func parseUDPHeader(packet []byte) (int, byte, string, uint16, error) {
	if len(packet) < 4 {
		return 0, 0, "", 0, fmt.Errorf("короткий UDP-пакет SOCKS5")
	}
	if packet[0] != 0x00 || packet[1] != 0x00 {
		return 0, 0, "", 0, fmt.Errorf("некорректный RSV в UDP-заголовке SOCKS5")
	}
	if packet[2] != 0x00 {
		return 0, 0, "", 0, fmt.Errorf("фрагментация UDP SOCKS5 не поддерживается")
	}
	addrType := packet[3]
	var host string
	var headerLen int
	switch addrType {
	case 0x01:
		if len(packet) < 10 {
			return 0, 0, "", 0, fmt.Errorf("короткий UDP-пакет SOCKS5")
		}
		host = net.IP(packet[4:8]).String()
		headerLen = 10
	case 0x03:
		if len(packet) < 5 {
			return 0, 0, "", 0, fmt.Errorf("короткий UDP-пакет SOCKS5")
		}
		domainLen := int(packet[4])
		headerLen = 5 + domainLen + 2
		if len(packet) < headerLen {
			return 0, 0, "", 0, fmt.Errorf("короткий UDP-пакет SOCKS5")
		}
		host = string(packet[5 : 5+domainLen])
	case 0x04:
		if len(packet) < 22 {
			return 0, 0, "", 0, fmt.Errorf("короткий UDP-пакет SOCKS5")
		}
		host = net.IP(packet[4:20]).String()
		headerLen = 22
	default:
		return 0, 0, "", 0, fmt.Errorf("неподдерживаемый тип адреса в UDP-заголовке SOCKS5: %d", addrType)
	}
	port := binary.BigEndian.Uint16(packet[headerLen-2 : headerLen])
	if err := validateTarget(addrType, host, port); err != nil {
		return 0, 0, "", 0, err
	}
	return headerLen, addrType, host, port, nil
}

func handleUDPAssociate(clientConn net.Conn, reqAddrType byte, reqHost string, reqPort uint16) {
	cfg, ifaceLabel := getCurrentConfigAndIface()
	if cfg.proxyType != "socks5" {
		_ = writeSOCKSReply(clientConn, 0x07, nil)
		return
	}
	remoteAddr, ok := clientConn.RemoteAddr().(*net.TCPAddr)
	if !ok || remoteAddr.IP.To4() == nil {
		_ = writeSOCKSReply(clientConn, 0x08, nil)
		return
	}
	clientIP := remoteAddr.IP.To4()

	var expectedIP net.IP
	if reqAddrType == 0x01 {
		if ip := net.ParseIP(reqHost).To4(); ip != nil && !ip.IsUnspecified() {
			expectedIP = ip
		}
	}

	localIP := net.IPv4zero
	if localAddr, ok := clientConn.LocalAddr().(*net.TCPAddr); ok && localAddr.IP.To4() != nil {
		localIP = localAddr.IP.To4()
	}
	localUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP, Port: 0})
	if err != nil {
		_ = writeSOCKSReply(clientConn, 0x01, nil)
		return
	}
	defer localUDP.Close()

	ifaceIdx := refreshSelectedInterface()
	control, relayAddr, err := associateUpstreamUDP(cfg, ifaceIdx)
	if err != nil {
		ensureRetryLoop()
		_ = writeSOCKSReply(clientConn, 0x05, nil)
		return
	}
	defer control.Close()

	upstreamUDP, err := listenBoundUDP(ifaceIdx)
	if err != nil {
		ensureRetryLoop()
		_ = writeSOCKSReply(clientConn, 0x01, nil)
		return
	}
	defer upstreamUDP.Close()

	localRelayAddr, ok := localUDP.LocalAddr().(*net.UDPAddr)
	if !ok {
		_ = writeSOCKSReply(clientConn, 0x01, nil)
		return
	}
	_ = clientConn.SetDeadline(time.Time{})
	if err := writeSOCKSReply(clientConn, 0x00, localRelayAddr); err != nil {
		return
	}

	runUDPAssociation(clientConn, control, localUDP, upstreamUDP, relayAddr, clientIP, expectedIP, reqPort, cfg, ifaceLabel, ifaceIdx)
}

func runUDPAssociation(clientConn net.Conn, control net.Conn, localUDP *net.UDPConn, upstreamUDP *net.UDPConn, relayAddr *net.UDPAddr, clientIP net.IP, expectedIP net.IP, expectedPort uint16, cfg upstreamConfig, ifaceLabel string, ifaceIdx int) {
	done := make(chan struct{})
	var closeOnce sync.Once
	closeAll := func() {
		closeOnce.Do(func() {
			close(done)
			_ = localUDP.Close()
			_ = upstreamUDP.Close()
			_ = control.Close()
			_ = clientConn.Close()
		})
	}
	defer closeAll()

	go func() {
		_, _ = io.Copy(io.Discard, clientConn)
		closeAll()
	}()
	go func() {
		_, _ = io.Copy(io.Discard, control)
		closeAll()
	}()

	var clientMu sync.Mutex
	var clientUDPAddr *net.UDPAddr
	acceptClient := func(addr *net.UDPAddr) bool {
		if addr == nil || addr.IP.To4() == nil || !addr.IP.To4().Equal(clientIP) {
			return false
		}
		if expectedIP != nil && !addr.IP.To4().Equal(expectedIP) {
			return false
		}
		if expectedPort != 0 && uint16(addr.Port) != expectedPort {
			return false
		}
		clientMu.Lock()
		defer clientMu.Unlock()
		if clientUDPAddr == nil {
			clientUDPAddr = &net.UDPAddr{IP: append(net.IP(nil), addr.IP...), Port: addr.Port, Zone: addr.Zone}
			return true
		}
		return addr.IP.Equal(clientUDPAddr.IP) && addr.Port == clientUDPAddr.Port
	}
	getClient := func() *net.UDPAddr {
		clientMu.Lock()
		defer clientMu.Unlock()
		if clientUDPAddr == nil {
			return nil
		}
		return &net.UDPAddr{IP: append(net.IP(nil), clientUDPAddr.IP...), Port: clientUDPAddr.Port, Zone: clientUDPAddr.Zone}
	}

	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := localUDP.ReadFromUDP(buf)
			if err != nil {
				closeAll()
				return
			}
			if !acceptClient(addr) {
				continue
			}
			headerLen, _, _, _, err := parseUDPHeader(buf[:n])
			if err != nil {
				continue
			}
			if _, err := upstreamUDP.WriteToUDP(buf[:n], relayAddr); err != nil {
				closeAll()
				return
			}
			atomic.AddInt64(&bytesUp, int64(n-headerLen))
		}
	}()

	go func() {
		buf := make([]byte, 65535)
		var markOnce sync.Once
		for {
			n, addr, err := upstreamUDP.ReadFromUDP(buf)
			if err != nil {
				closeAll()
				return
			}
			if addr == nil || !addr.IP.Equal(relayAddr.IP) || addr.Port != relayAddr.Port {
				continue
			}
			clientAddr := getClient()
			if clientAddr == nil {
				continue
			}
			headerLen, _, _, _, err := parseUDPHeader(buf[:n])
			if err != nil {
				continue
			}
			if _, err := localUDP.WriteToUDP(buf[:n], clientAddr); err != nil {
				closeAll()
				return
			}
			atomic.AddInt64(&bytesDown, int64(n-headerLen))
			markOnce.Do(func() {
				markRouteSuccess(cfg, ifaceLabel, ifaceIdx, true, 0)
			})
		}
	}()

	<-done
}

func closeWrite(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

func validateTarget(addrType byte, host string, port uint16) error {
	if port == 0 {
		return fmt.Errorf("некорректный порт назначения")
	}

	switch addrType {
	case 0x01:
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("некорректный IPv4-адрес назначения")
		}
	case 0x03:
		if host == "" || len(host) > 255 {
			return fmt.Errorf("некорректное доменное имя назначения")
		}
		for i := 0; i < len(host); i++ {
			c := host[i]
			if c < 0x21 || c > 0x7e || strings.ContainsRune(`:/?#@[]\`, rune(c)) {
				return fmt.Errorf("некорректное доменное имя назначения")
			}
		}
	case 0x04:
		ip := net.ParseIP(host)
		if ip == nil || ip.To16() == nil {
			return fmt.Errorf("некорректный IPv6-адрес назначения")
		}
	default:
		return fmt.Errorf("неподдерживаемый тип адреса назначения")
	}

	return nil
}
