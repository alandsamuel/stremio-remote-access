package cdp

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// loopbackHostPort rejects any debug address that is not a loopback host:port.
func loopbackHostPort(debugAddr string) (string, error) {
	host, port, err := net.SplitHostPort(debugAddr)
	if err != nil {
		return "", fmt.Errorf("cdp: debug address %q: %w", debugAddr, err)
	}
	if port == "" {
		return "", fmt.Errorf("cdp: debug address %q: missing port", debugAddr)
	}
	if !isLoopbackHost(host) {
		return "", fmt.Errorf("cdp: debug address %q is not loopback", debugAddr)
	}
	return net.JoinHostPort(host, port), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func jsonListURL(debugAddr string) string {
	return "http://" + debugAddr + "/json"
}

func loopbackWSURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("cdp: websocket url: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return fmt.Errorf("cdp: websocket url %q: unsupported scheme", raw)
	}
	host := u.Hostname()
	if !isLoopbackHost(host) {
		return fmt.Errorf("cdp: websocket url %q is not loopback", raw)
	}
	return nil
}
