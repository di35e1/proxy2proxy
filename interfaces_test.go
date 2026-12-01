package main

import (
	"net"
	"testing"
)

func TestAddrsReadyRequiresIPv4(t *testing.T) {
	tests := []struct {
		name  string
		addrs []net.Addr
		want  bool
	}{
		{name: "ipv4", addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.10")}}, want: true},
		{name: "ipv6 only", addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("2001:db8::1")}}, want: false},
		{name: "loopback", addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("127.0.0.1")}}, want: false},
		{name: "link local", addrs: []net.Addr{&net.IPNet{IP: net.ParseIP("169.254.1.10")}}, want: false},
	}
	for _, tc := range tests {
		if got := addrsReady(tc.addrs); got != tc.want {
			t.Errorf("%s: addrsReady = %v, want %v", tc.name, got, tc.want)
		}
	}
}
