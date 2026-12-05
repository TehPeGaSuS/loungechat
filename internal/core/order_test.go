package core

import (
	"net"
	"reflect"
	"testing"
)

func TestOrderIPs(t *testing.T) {
	var ips []net.IPAddr
	for _, s := range []string{"2001:db8::1", "2001:db8::2", "192.0.2.1", "2001:db8::3"} {
		ips = append(ips, net.IPAddr{IP: net.ParseIP(s)})
	}
	for _, c := range []struct {
		try  int
		pref string
		want []string
	}{
		{0, "", []string{"2001:db8::1", "192.0.2.1", "2001:db8::2", "2001:db8::3"}},
		{1, "", []string{"2001:db8::2", "192.0.2.1", "2001:db8::3", "2001:db8::1"}},
		{2, "", []string{"192.0.2.1", "2001:db8::3", "2001:db8::1", "2001:db8::2"}},
		// the saved address goes first, every other address still follows once
		{0, "2001:db8::3", []string{"2001:db8::3", "2001:db8::1", "192.0.2.1", "2001:db8::2"}},
		{5, "192.0.2.1", []string{"192.0.2.1", "2001:db8::2", "2001:db8::3", "2001:db8::1"}},
		// a saved address the host no longer resolves to is ignored
		{0, "2001:db8::99", []string{"2001:db8::1", "192.0.2.1", "2001:db8::2", "2001:db8::3"}},
	} {
		if got := orderIPs(ips, c.try, c.pref); !reflect.DeepEqual(got, c.want) {
			t.Errorf("try=%d pref=%q: got %v, want %v", c.try, c.pref, got, c.want)
		}
	}
	if got := addrIP("irc.example.org:6697 (2001:db8::3)"); got != "2001:db8::3" {
		t.Errorf("addrIP: got %q", got)
	}
	if got := addrIP("192.0.2.1:6667"); got != "" {
		t.Errorf("addrIP of a literal: got %q", got)
	}
}
