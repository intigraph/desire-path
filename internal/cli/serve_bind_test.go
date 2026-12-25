package cli

import (
	"net"
	"testing"
)

func TestServeDefaultsToLoopback(t *testing.T) {
	host, _, err := net.SplitHostPort(DefaultServeAddr)
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("default serve address %q is not loopback", DefaultServeAddr)
	}
	if f := serveCmd.Flags().Lookup("addr"); f == nil || f.DefValue != DefaultServeAddr {
		t.Fatalf("--addr default = %v", f)
	}
}

func TestIsLoopback(t *testing.T) {
	cases := map[string]bool{"127.0.0.1:1": true, "[::1]:1": true, "0.0.0.0:1": false, "192.0.2.7:1": false}
	for addr, want := range cases {
		tcp, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := isLoopback(tcp); got != want {
			t.Errorf("isLoopback(%s) = %v, want %v", addr, got, want)
		}
	}
}
