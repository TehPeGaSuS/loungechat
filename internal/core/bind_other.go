//go:build !linux

package core

// setFreebind: IP_FREEBIND is Linux-only; elsewhere route the prefix locally.
func setFreebind(fd uintptr, v4 bool) {}
