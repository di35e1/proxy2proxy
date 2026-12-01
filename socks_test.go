package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseUDPHeaderIPv4(t *testing.T) {
	packet := []byte{0x00, 0x00, 0x00, 0x01}
	packet = append(packet, net.ParseIP("1.1.1.1").To4()...)
	port := make([]byte, 2)
	binary.BigEndian.PutUint16(port, 53)
	packet = append(packet, port...)
	packet = append(packet, []byte("dns")...)

	headerLen, addrType, host, gotPort, err := parseUDPHeader(packet)
	if err != nil {
		t.Fatalf("parseUDPHeader error: %v", err)
	}
	if headerLen != 10 || addrType != 0x01 || host != "1.1.1.1" || gotPort != 53 {
		t.Fatalf("parsed headerLen=%d addrType=%d host=%q port=%d", headerLen, addrType, host, gotPort)
	}
}

func TestParseUDPHeaderRejectsFragmentation(t *testing.T) {
	packet := []byte{0x00, 0x00, 0x01, 0x01, 1, 1, 1, 1, 0, 53}
	if _, _, _, _, err := parseUDPHeader(packet); err == nil {
		t.Fatal("parseUDPHeader accepted fragmented UDP packet")
	}
}

func TestRunUDPAssociationRelaysPackets(t *testing.T) {
	localUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen local UDP: %v", err)
	}
	upstreamUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen upstream UDP: %v", err)
	}
	relay, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen relay UDP: %v", err)
	}
	defer relay.Close()
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := relay.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = relay.WriteToUDP(buf[:n], addr)
		}
	}()

	clientConn, clientPeer := net.Pipe()
	control, controlPeer := net.Pipe()
	defer controlPeer.Close()
	done := make(chan struct{})
	go func() {
		runUDPAssociation(clientConn, control, localUDP, upstreamUDP, relay.LocalAddr().(*net.UDPAddr), net.ParseIP("127.0.0.1"), nil, 0, upstreamConfig{}, "", 0)
		close(done)
	}()

	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen client UDP: %v", err)
	}
	defer clientUDP.Close()
	_ = clientUDP.SetDeadline(time.Now().Add(2 * time.Second))

	packet := []byte{0x00, 0x00, 0x00, 0x01}
	packet = append(packet, net.ParseIP("1.1.1.1").To4()...)
	port := make([]byte, 2)
	binary.BigEndian.PutUint16(port, 53)
	packet = append(packet, port...)
	packet = append(packet, []byte("dns")...)
	if _, err := clientUDP.WriteToUDP(packet, localUDP.LocalAddr().(*net.UDPAddr)); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skip("UDP is blocked in this test environment")
		}
		t.Fatalf("send client UDP: %v", err)
	}
	buf := make([]byte, 65535)
	n, _, err := clientUDP.ReadFromUDP(buf)
	if err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skip("UDP is blocked in this test environment")
		}
		t.Fatalf("read relayed UDP: %v", err)
	}
	if !bytes.Equal(buf[:n], packet) {
		t.Fatalf("relayed packet = %v, want %v", buf[:n], packet)
	}

	_ = clientPeer.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UDP association did not stop after TCP control closed")
	}
}

func TestParseUDPHeaderDomain(t *testing.T) {
	packet := []byte{0x00, 0x00, 0x00, 0x03, 11}
	packet = append(packet, []byte("example.com")...)
	port := make([]byte, 2)
	binary.BigEndian.PutUint16(port, 443)
	packet = append(packet, port...)

	headerLen, addrType, host, gotPort, err := parseUDPHeader(packet)
	if err != nil {
		t.Fatalf("parseUDPHeader error: %v", err)
	}
	if headerLen != 18 || addrType != 0x03 || host != "example.com" || gotPort != 443 {
		t.Fatalf("parsed headerLen=%d addrType=%d host=%q port=%d", headerLen, addrType, host, gotPort)
	}
}
