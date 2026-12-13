package web

import (
	"net/http/httptest"
	"testing"

	"loungechat/internal/config"
)

// One IPv6 /64 is one guest: new addresses in it share the limit.
func TestGuestOKPer64(t *testing.T) {
	cfg := &config.Config{}
	cfg.Public.Enabled = true
	s := &Server{cfg: cfg}
	req := func(addr string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return s.guestOK(r, 2)
	}
	if !req("[2001:db8::1]:1") || !req("[2001:db8::2]:1") {
		t.Fatal("first two requests refused")
	}
	if req("[2001:db8::3]:1") {
		t.Error("third address in the same /64 was not limited")
	}
	if !req("[2001:db8:0:1::1]:1") {
		t.Error("another /64 was limited")
	}
}
