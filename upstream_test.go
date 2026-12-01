package main

import (
	"bytes"
	"io"
	"net"
	"testing"
)

func TestHandshakeSOCKS5OffersOnlyPasswordAuthWhenCredentialsSet(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		conn, _, err := handshakeSOCKS5(client, upstreamConfig{user: "u", pass: "p"}, 0x03, "example.com", 443)
		if conn != nil {
			conn.Close()
		}
		errCh <- err
	}()

	greeting := make([]byte, 3)
	if _, err := io.ReadFull(server, greeting); err != nil {
		t.Fatalf("read greeting: %v", err)
	}
	if !bytes.Equal(greeting, []byte{0x05, 0x01, 0x02}) {
		t.Fatalf("greeting = %v, want [5 1 2]", greeting)
	}
	if _, err := server.Write([]byte{0x05, 0x02}); err != nil {
		t.Fatalf("write auth choice: %v", err)
	}

	auth := make([]byte, 5)
	if _, err := io.ReadFull(server, auth); err != nil {
		t.Fatalf("read auth: %v", err)
	}
	if !bytes.Equal(auth, []byte{0x01, 0x01, 'u', 0x01, 'p'}) {
		t.Fatalf("auth = %v", auth)
	}
	if _, err := server.Write([]byte{0x01, 0x00}); err != nil {
		t.Fatalf("write auth ok: %v", err)
	}

	req := make([]byte, 18)
	if _, err := io.ReadFull(server, req); err != nil {
		t.Fatalf("read connect request: %v", err)
	}
	if _, err := server.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("write connect reply: %v", err)
	}

	if err := <-errCh; err != nil {
		t.Fatalf("handshake error: %v", err)
	}
}

func TestSendSOCKS5RequestUDPAssociateReturnsRelay(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	type result struct {
		host string
		port uint16
		err  error
	}
	resCh := make(chan result, 1)
	go func() {
		host, port, err := sendSOCKS5Request(client, 0x03, 0x01, "0.0.0.0", 0)
		resCh <- result{host: host, port: port, err: err}
	}()

	req := make([]byte, 10)
	if _, err := io.ReadFull(server, req); err != nil {
		t.Fatalf("read UDP ASSOCIATE request: %v", err)
	}
	if !bytes.Equal(req, []byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("request = %v", req)
	}
	if _, err := server.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x1f, 0x90}); err != nil {
		t.Fatalf("write UDP ASSOCIATE reply: %v", err)
	}

	res := <-resCh
	if res.err != nil {
		t.Fatalf("sendSOCKS5Request error: %v", res.err)
	}
	if res.host != "127.0.0.1" || res.port != 8080 {
		t.Fatalf("relay = %s:%d, want 127.0.0.1:8080", res.host, res.port)
	}
}

func TestHandshakeSOCKS5RejectsNoAuthWhenCredentialsSet(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		conn, _, err := handshakeSOCKS5(client, upstreamConfig{user: "u", pass: "p"}, 0x03, "example.com", 443)
		if conn != nil {
			conn.Close()
		}
		errCh <- err
	}()

	greeting := make([]byte, 3)
	if _, err := io.ReadFull(server, greeting); err != nil {
		t.Fatalf("read greeting: %v", err)
	}
	if _, err := server.Write([]byte{0x05, 0x00}); err != nil {
		t.Fatalf("write no-auth choice: %v", err)
	}

	if err := <-errCh; err == nil {
		t.Fatal("handshake accepted no-auth although credentials are set")
	}
}
