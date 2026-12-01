package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"
)

func dialBound(addr string, ifaceIndex int) (net.Conn, error) {
	if ifaceIndex <= 0 {
		return nil, fmt.Errorf("некорректный индекс интерфейса")
	}
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(fd uintptr) {
				sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipBoundIf, ifaceIndex)
			})
			if err != nil {
				return err
			}
			return sockErr
		},
	}
	// Upstream intentionally uses IPv4 only: IP_BOUND_IF is the IPv4
	// interface-binding option, and IPv6 upstream support is out of scope.
	return dialer.Dial("tcp4", addr)
}

func connectUpstream(cfg upstreamConfig, ifaceIdx int, addrType byte, targetHost string, targetPort uint16) (net.Conn, []byte, time.Duration, error) {
	start := time.Now()
	rawConn, err := dialBound(cfg.proxyAddr, ifaceIdx)
	if err != nil {
		log.Printf("upstream %s dial failed: %v", cfg.label, err)
		requestStatusCheck()
		return nil, nil, 0, err
	}

	_ = rawConn.SetDeadline(time.Now().Add(handshakeTimeout))

	var conn net.Conn
	var preBuffered []byte
	switch cfg.proxyType {
	case "http":
		conn, preBuffered, err = handshakeHTTP(rawConn, cfg, targetHost, targetPort)

	case "socks5":
		conn, preBuffered, err = handshakeSOCKS5(rawConn, cfg, addrType, targetHost, targetPort)

	default:
		rawConn.Close()
		return nil, nil, 0, fmt.Errorf("неподдерживаемый тип прокси: %s", cfg.proxyType)
	}
	if err != nil {
		log.Printf("upstream %s handshake failed: %v", cfg.label, err)
		requestStatusCheck()
		return nil, nil, 0, err
	}
	return conn, preBuffered, time.Since(start), nil
}

func handshakeHTTP(conn net.Conn, cfg upstreamConfig, targetHost string, targetPort uint16) (net.Conn, []byte, error) {
	targetAddr := net.JoinHostPort(targetHost, strconv.Itoa(int(targetPort)))
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
	if cfg.user != "" || cfg.pass != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(cfg.user + ":" + cfg.pass))
		req += fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", auth)
	}
	req += "\r\n"

	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		conn.Close()
		return nil, nil, fmt.Errorf("HTTP статус %d", resp.StatusCode)
	}

	var leftover []byte
	if n := br.Buffered(); n > 0 {
		leftover, _ = br.Peek(n)
	}
	return conn, leftover, nil
}

func authenticateSOCKS5(conn net.Conn, cfg upstreamConfig) error {
	hasAuth := cfg.user != "" || cfg.pass != ""
	if hasAuth {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x02}); err != nil {
			return err
		}
	} else {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return err
		}
	}

	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return err
	}
	if resp[0] != 0x05 {
		return fmt.Errorf("неверная версия SOCKS ответа: %d", resp[0])
	}

	switch resp[1] {
	case 0x00:
		if hasAuth {
			return fmt.Errorf("удалённый SOCKS5 выбрал no-auth при заданных логине и пароле")
		}
	case 0x02:
		if !hasAuth {
			return fmt.Errorf("удалённый SOCKS5 требует логин и пароль")
		}
		if len(cfg.user) > 255 || len(cfg.pass) > 255 {
			return fmt.Errorf("логин или пароль длиннее 255 байт")
		}
		authReq := make([]byte, 0, 3+len(cfg.user)+len(cfg.pass))
		authReq = append(authReq, 0x01, byte(len(cfg.user)))
		authReq = append(authReq, cfg.user...)
		authReq = append(authReq, byte(len(cfg.pass)))
		authReq = append(authReq, cfg.pass...)

		if _, err := conn.Write(authReq); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, resp); err != nil {
			return err
		}
		if resp[0] != 0x01 || resp[1] != 0x00 {
			return fmt.Errorf("ошибка авторизации на SOCKS5 (код %d)", resp[1])
		}
	default:
		return fmt.Errorf("удалённый SOCKS5 отклонил методы авторизации (код %d)", resp[1])
	}
	return nil
}

func readSOCKSAddress(r io.Reader, addrType byte) (string, error) {
	switch addrType {
	case 0x01:
		buf := make([]byte, 4)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return "", err
		}
		buf := make([]byte, int(l[0]))
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf), nil
	case 0x04:
		buf := make([]byte, 16)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return net.IP(buf).String(), nil
	default:
		return "", fmt.Errorf("неизвестный тип адреса SOCKS5: %d", addrType)
	}
}

func sendSOCKS5Request(conn net.Conn, cmd byte, addrType byte, targetHost string, targetPort uint16) (string, uint16, error) {
	req := []byte{0x05, cmd, 0x00, addrType}
	switch addrType {
	case 0x01:
		ip := net.ParseIP(targetHost).To4()
		if ip == nil {
			return "", 0, fmt.Errorf("некорректный IPv4-адрес назначения")
		}
		req = append(req, ip...)
	case 0x03:
		if len(targetHost) > 255 {
			return "", 0, fmt.Errorf("доменное имя слишком длинное")
		}
		req = append(req, byte(len(targetHost)))
		req = append(req, targetHost...)
	case 0x04:
		ip := net.ParseIP(targetHost).To16()
		if ip == nil {
			return "", 0, fmt.Errorf("некорректный IPv6-адрес назначения")
		}
		req = append(req, ip...)
	default:
		return "", 0, fmt.Errorf("неподдерживаемый тип адреса назначения: %d", addrType)
	}

	portBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(portBytes, targetPort)
	req = append(req, portBytes...)

	if _, err := conn.Write(req); err != nil {
		return "", 0, err
	}

	replyHeader := make([]byte, 4)
	if _, err := io.ReadFull(conn, replyHeader); err != nil {
		return "", 0, err
	}
	if replyHeader[0] != 0x05 || replyHeader[2] != 0x00 {
		return "", 0, fmt.Errorf("некорректный ответ SOCKS5")
	}
	bndHost, err := readSOCKSAddress(conn, replyHeader[3])
	if err != nil {
		return "", 0, err
	}
	if _, err := io.ReadFull(conn, portBytes); err != nil {
		return "", 0, err
	}
	if replyHeader[1] != 0x00 {
		return "", 0, fmt.Errorf("удалённый SOCKS5 отклонил запрос (код %d)", replyHeader[1])
	}
	return bndHost, binary.BigEndian.Uint16(portBytes), nil
}

func handshakeSOCKS5(conn net.Conn, cfg upstreamConfig, addrType byte, targetHost string, targetPort uint16) (net.Conn, []byte, error) {
	if err := authenticateSOCKS5(conn, cfg); err != nil {
		conn.Close()
		return nil, nil, err
	}
	if _, _, err := sendSOCKS5Request(conn, 0x01, addrType, targetHost, targetPort); err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, nil, nil
}

func associateUpstreamUDP(cfg upstreamConfig, ifaceIdx int) (net.Conn, *net.UDPAddr, error) {
	if cfg.proxyType != "socks5" {
		return nil, nil, fmt.Errorf("UDP ASSOCIATE поддерживается только для SOCKS5 upstream")
	}
	control, err := dialBound(cfg.proxyAddr, ifaceIdx)
	if err != nil {
		log.Printf("upstream %s dial failed: %v", cfg.label, err)
		requestStatusCheck()
		return nil, nil, err
	}
	_ = control.SetDeadline(time.Now().Add(handshakeTimeout))
	if err := authenticateSOCKS5(control, cfg); err != nil {
		control.Close()
		log.Printf("upstream %s UDP ASSOCIATE auth failed: %v", cfg.label, err)
		requestStatusCheck()
		return nil, nil, err
	}
	bndHost, bndPort, err := sendSOCKS5Request(control, 0x03, 0x01, "0.0.0.0", 0)
	if err != nil {
		control.Close()
		log.Printf("upstream %s UDP ASSOCIATE failed: %v", cfg.label, err)
		requestStatusCheck()
		return nil, nil, err
	}
	if ip := net.ParseIP(bndHost); ip != nil && ip.IsUnspecified() {
		if remote, ok := control.RemoteAddr().(*net.TCPAddr); ok {
			bndHost = remote.IP.String()
		}
	}
	relayAddr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(bndHost, strconv.Itoa(int(bndPort))))
	if err != nil {
		control.Close()
		return nil, nil, err
	}
	_ = control.SetDeadline(time.Time{})
	return control, relayAddr, nil
}

func listenBoundUDP(ifaceIndex int) (*net.UDPConn, error) {
	if ifaceIndex <= 0 {
		return nil, fmt.Errorf("некорректный индекс интерфейса")
	}
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(fd uintptr) {
				sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, ipBoundIf, ifaceIndex)
			})
			if err != nil {
				return err
			}
			return sockErr
		},
	}
	packetConn, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:0")
	if err != nil {
		return nil, err
	}
	udpConn, ok := packetConn.(*net.UDPConn)
	if !ok {
		packetConn.Close()
		return nil, fmt.Errorf("не удалось открыть UDP-сокет")
	}
	return udpConn, nil
}
