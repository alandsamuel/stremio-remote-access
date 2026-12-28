package launcher

import (
	"fmt"
	"net"
	"strings"
)

func loopbackHostPort(debugAddr string) (hostport, port string, err error) {
	host, port, err := net.SplitHostPort(debugAddr)
	if err != nil {
		return "", "", fmt.Errorf("launcher: debug address %q: %w", debugAddr, err)
	}
	if port == "" {
		return "", "", fmt.Errorf("launcher: debug address %q: missing port", debugAddr)
	}
	if !isLoopbackHost(host) {
		return "", "", fmt.Errorf("launcher: debug address %q is not loopback", debugAddr)
	}
	return net.JoinHostPort(host, port), port, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
