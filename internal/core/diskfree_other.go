//go:build !linux

package core

func diskFree(string) (uint64, bool) { return 0, false }
