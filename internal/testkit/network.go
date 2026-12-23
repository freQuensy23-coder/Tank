package testkit

import (
	"fmt"
	"net"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

func init() {
	httpx.GuardDial(checkAddress)
}

func checkAddress(network, address string) error {
	if strings.HasPrefix(network, "unix") {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if !loopbackHost(host) {
		return fmt.Errorf("test network policy blocked a connection to %s", address)
	}
	return nil
}

func loopbackHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" {
		return true
	}
	host, _, _ = strings.Cut(host, "%")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
