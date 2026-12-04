package core

import "syscall"

const (
	ipFreebind   = 15 // IP_FREEBIND
	ipv6Freebind = 78 // IPV6_FREEBIND
)

// setFreebind lets the socket bind an address not configured on the host.
func setFreebind(fd uintptr, v4 bool) {
	if !v4 {
		syscall.SetsockoptInt(int(fd), syscall.SOL_IPV6, ipv6Freebind, 1)
	}
	syscall.SetsockoptInt(int(fd), syscall.SOL_IP, ipFreebind, 1)
}
