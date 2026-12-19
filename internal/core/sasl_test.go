package core

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/irc.v4"
)

func TestSASLWhenServicesReturn(t *testing.T) {
	n, _, _, feed, _ := multiRig(t)
	var out bytes.Buffer
	n.conn = irc.NewConn(&out)
	n.downs = map[*Down]bool{}
	sent := func() []string {
		s := strings.Fields(strings.ReplaceAll(out.String(), " ", "_"))
		out.Reset()
		return s
	}
	want := func(what string, w ...string) {
		t.Helper()
		if got := sent(); !reflect.DeepEqual(got, w) && len(got)+len(w) > 0 {
			t.Errorf("%s: %q, want %q", what, got, w)
		}
	}
	feed(":s CAP me NEW :sasl=PLAIN")
	want("no account set")
	n.cfg.SASLUser, n.cfg.SASLPass = "acct", "pw"
	feed(":s CAP me NEW :sasl=SCRAM-SHA-512")
	want("no mechanism of ours")
	feed(":s CAP me NEW :sasl=EXTERNAL,PLAIN")
	want("back", "CAP_REQ_:sasl")
	feed(":s CAP me ACK :sasl")
	want("ack", "AUTHENTICATE_PLAIN")
	feed("AUTHENTICATE +")
	want("payload", "AUTHENTICATE_YWNjdABhY2N0AHB3")
	feed(":s 900 me me!m@h acct :You are now logged in as acct", ":s 903 me :ok")
	want("done")
	feed(":s CAP me DEL :sasl", ":s CAP me NEW :sasl=PLAIN")
	want("still logged in")
	feed(":s 901 me me!m@h :You are now logged out", ":s CAP me NEW :sasl")
	want("logged out", "CAP_REQ_:sasl")
	n.hasCert = true
	feed(":s CAP me NEW :sasl=EXTERNAL,PLAIN", ":s CAP me ACK :sasl", "AUTHENTICATE +", ":s 904 me :failed")
	want("certificate, then password", "CAP_REQ_:sasl", "AUTHENTICATE_EXTERNAL", "AUTHENTICATE_+", "AUTHENTICATE_PLAIN")
}

func TestSASLParts(t *testing.T) {
	for size, want := range map[int][]int{0: {1}, 10: {10}, 399: {399}, 400: {400, 1}, 401: {400, 1}, 1000: {400, 400, 200}} {
		p := saslParts(strings.Repeat("x", size))
		var got []int
		for _, x := range p {
			got = append(got, len(x))
		}
		if !reflect.DeepEqual(got, want) || strings.TrimSuffix(strings.Join(p, ""), "+") != strings.Repeat("x", size) {
			t.Errorf("%d: %v", size, got)
		}
	}
}
