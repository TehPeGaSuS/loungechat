package core

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// An app that opens 40 networks at once: all get in, at most 8 at a time.
func TestPreAuthWait(t *testing.T) {
	const ip = "203.0.113.77"
	var in, most, ok atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if !preAuthWait(ip, 20*time.Second) {
				return
			}
			ok.Add(1)
			for n := in.Add(1); ; {
				m := most.Load()
				if n <= m || most.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			in.Add(-1)
			preAuthDone(ip)
		})
	}
	wg.Wait()
	if ok.Load() != 40 || most.Load() > 8 {
		t.Errorf("%d got in, %d at a time", ok.Load(), most.Load())
	}

	// nobody logs in: refused in the end, and no more than 64 may wait
	for range 8 {
		preAuthTake(ip)
	}
	var refused atomic.Int32
	start := time.Now()
	for range 64 {
		wg.Go(func() {
			if !preAuthWait(ip, time.Second) {
				refused.Add(1)
			}
		})
	}
	time.Sleep(300 * time.Millisecond)
	now := time.Now()
	if preAuthWait(ip, time.Second) || time.Since(now) > 200*time.Millisecond {
		t.Error("the 65th had to wait")
	}
	if !preAuthWait("203.0.113.78", time.Second) {
		t.Error("another address was refused")
	}
	preAuthDone("203.0.113.78")
	wg.Wait()
	if refused.Load() != 64 || time.Since(start) < time.Second {
		t.Errorf("%d refused after %v", refused.Load(), time.Since(start))
	}
	for range 8 {
		preAuthDone(ip)
	}
	preAuthMu.Lock()
	defer preAuthMu.Unlock()
	if len(preAuth) != 0 || len(preWait) != 0 || preAuthAll != 0 || preWaitAll != 0 {
		t.Errorf("left over: %v %v %d %d", preAuth, preWait, preAuthAll, preWaitAll)
	}
}
