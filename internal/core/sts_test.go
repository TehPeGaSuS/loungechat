package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"loungechat/internal/config"
	"loungechat/internal/store"
)

func TestParseSTS(t *testing.T) {
	for v, want := range map[string][2]int64{
		"port=6697,duration=300,preload": {6697, 300}, "duration=0": {0, 0}, "port=70000": {0, -1},
		"": {0, -1}, "port=x,duration=-5": {0, -1}, "duration=999999999999": {0, 10 * 365 * 86400},
	} {
		if p, d := parseSTS(v); int64(p) != want[0] || d != want[1] {
			t.Errorf("%q: %d %d", v, p, d)
		}
	}
}

// A network with a plain and a TLS port announcing sts.
func TestSTS(t *testing.T) {
	ctx := context.Background()
	hs := httptest.NewTLSServer(nil) // for its certificate, valid for 127.0.0.1
	defer hs.Close()
	pool := x509.NewCertPool()
	pool.AddCert(hs.Certificate())
	rootCAs = pool
	defer func() { rootCAs = nil }()

	var plain, secure atomic.Int32
	var policy atomic.Value
	var up atomic.Bool
	up.Store(true)
	serve := func(ln net.Listener, count *atomic.Int32) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if count == &secure && !up.Load() {
				c.Close()
				continue
			}
			count.Add(1)
			go func() {
				defer c.Close()
				for sc := bufio.NewScanner(c); sc.Scan(); {
					switch l := sc.Text(); {
					case strings.HasPrefix(l, "CAP LS"):
						c.Write([]byte(":s CAP * LS :sts=" + policy.Load().(string) + "\r\n"))
					case strings.HasPrefix(l, "CAP REQ") && strings.Contains(l, "sts"):
						t.Error("asked for sts")
					case l == "CAP END":
						c.Write([]byte(":s 001 me :Welcome\r\n"))
					case strings.HasPrefix(l, "QUIT"):
						return
					}
				}
			}()
		}
	}
	pl, _ := net.Listen("tcp", "127.0.0.1:0")
	tl, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: hs.TLS.Certificates})
	defer pl.Close()
	defer tl.Close()
	tp := tl.Addr().(*net.TCPAddr).Port
	policy.Store("port=" + itoa(tp) + ",duration=1000")
	go serve(pl, &plain)
	go serve(tl, &secure)

	conf := &config.Config{}
	conf.Upstream.AllowPrivate = true
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	uid, _ := m.store.CreateUser(ctx, "tester", "x", false)
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.AddNetwork(&store.Network{Name: "N", Host: "127.0.0.1", Port: pl.Addr().(*net.TCPAddr).Port, Nick: "me", STSPort: 1, STSUntil: 1 << 60}, ""); err != nil {
		t.Fatal(err)
	}
	n := u.netList()[0]
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 500; i++ {
			n.mu.Lock()
			done := ok()
			n.mu.Unlock()
			if done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	online := func() bool { return n.connected }
	wait("not connected", online)
	if plain.Load() != 1 || secure.Load() != 1 {
		t.Fatalf("plain %d, secure %d", plain.Load(), secure.Load())
	}
	if in := n.info(); !in.Secure || n.cfg.TLS || n.cfg.STSPort != tp || n.cfg.STSDuration != 1000 {
		t.Errorf("secure %v, %+v", in.Secure, n.cfg)
	}
	// the policy's time counts from the end of the connection
	n.mu.Lock()
	n.cfg.STSUntil = 5
	n.mu.Unlock()
	n.stop("x")
	if left := time.Until(time.UnixMilli(n.cfg.STSUntil)); left < 900*time.Second || left > 1000*time.Second {
		t.Errorf("left: %v", left)
	}
	if nets, _ := m.store.Networks(ctx, uid); nets[0].STSUntil != n.cfg.STSUntil || nets[0].STSPort != tp {
		t.Errorf("stored: %+v", nets[0])
	}
	// straight to TLS, also with certificate checks turned off
	n.cfg.TLSInsecure = true
	n.start()
	wait("not connected again", online)
	if plain.Load() != 1 || secure.Load() != 2 || n.stsPort != tp {
		t.Errorf("plain %d, secure %d", plain.Load(), secure.Load())
	}
	n.stop("x")
	// TLS broken: no plain connection, and a word about why
	up.Store(false)
	n.start()
	wait("no hint", func() bool { return n.stsHinted })
	n.stop("x")
	if plain.Load() != 1 {
		t.Error("fell back to plain")
	}
	// cleared: plain again; a network that no longer asks stays there
	if err := u.ClearSTS(n.cfg.ID); err != nil {
		t.Fatal(err)
	}
	policy.Store("duration=1000") // no port: nothing to do on a plain connection
	n.cfg.TLSInsecure = false
	n.start()
	wait("not connected plainly", online)
	if plain.Load() != 2 || n.cfg.STSUntil != 0 || n.info().Secure {
		t.Errorf("plain %d, %+v", plain.Load(), n.cfg)
	}
	n.stop("x")
	// duration=0 takes the policy back
	up.Store(true)
	n.mu.Lock()
	n.setSTS(tp, 1000)
	n.mu.Unlock()
	policy.Store("duration=0")
	n.start()
	wait("not taken back", func() bool { return n.connected && n.cfg.STSUntil == 0 })
	// another server: the old one's policy doesn't follow
	n.mu.Lock()
	n.setSTS(tp, 1000)
	n.mu.Unlock()
	n.stop("x")
	upd := *n.cfg
	upd.Host = "localhost"
	if err := u.EditNetwork(&upd); err != nil || n.cfg.STSUntil != 0 {
		t.Errorf("%v %+v", err, n.cfg)
	}
}

func TestListenerSTS(t *testing.T) {
	conf := &config.Config{}
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	d := &Down{m: m, conn: a}
	l := &m.cfg.Now().Listener
	l.ListenTLS = ":6697"
	if got := d.stsValue(); got != "" {
		t.Error(got)
	}
	l.STS = &config.Duration{Duration: 24 * time.Hour}
	if got := d.stsValue(); got != "sts=port=6697,duration=86400" {
		t.Error(got)
	}
	l.STSPort = 7000
	if got := d.stsValue(); got != "sts=port=7000,duration=86400" {
		t.Error(got)
	}
	l.STS.Duration = 0 // taken back: said over TLS only
	if got := d.stsValue(); got != "" {
		t.Error(got)
	}
	for name, want := range map[string]string{"lounge.example.org": "sts=duration=0", "": ""} {
		hs := httptest.NewUnstartedServer(nil)
		hs.StartTLS()
		c, s := net.Pipe()
		sc := tls.Server(s, &tls.Config{Certificates: hs.TLS.Certificates})
		go tls.Client(c, &tls.Config{ServerName: name, InsecureSkipVerify: true}).Handshake()
		if err := sc.Handshake(); err != nil {
			t.Fatal(err)
		}
		d.conn = sc
		if got := d.stsValue(); got != want {
			t.Errorf("%q: %q", name, got)
		}
		c.Close()
		s.Close()
		hs.Close()
	}
}

// Sent to TLS by a network whose certificate isn't valid: told once how to
// connect anyway, and that way works.
func TestSTSBadCert(t *testing.T) {
	hs := httptest.NewTLSServer(nil) // not in rootCAs
	defer hs.Close()
	pl, _ := net.Listen("tcp", "127.0.0.1:0")
	tl, _ := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: hs.TLS.Certificates})
	defer pl.Close()
	defer tl.Close()
	tp := tl.Addr().(*net.TCPAddr).Port
	for _, ln := range []net.Listener{pl, tl} {
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					for sc := bufio.NewScanner(c); sc.Scan(); {
						if l := sc.Text(); strings.HasPrefix(l, "CAP LS") {
							c.Write([]byte(":s CAP * LS :sts=port=" + itoa(tp) + ",duration=1000\r\n"))
						} else if l == "CAP END" {
							c.Write([]byte(":s 001 me :Welcome\r\n"))
						}
					}
				}()
			}
		}()
	}
	conf := &config.Config{}
	conf.Upstream.AllowPrivate = true
	m := guestManager(t, filepath.Join(t.TempDir(), "t.db"), conf)
	uid, _ := m.store.CreateUser(t.Context(), "tester", "x", false)
	usr, _ := m.store.UserByID(t.Context(), uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.AddNetwork(&store.Network{Name: "N", Host: "127.0.0.1", Port: pl.Addr().(*net.TCPAddr).Port, Nick: "me"}, ""); err != nil {
		t.Fatal(err)
	}
	n := u.netList()[0]
	told := func() (c int) {
		l, _ := m.store.History(t.Context(), n.buffers["*"].ID, 0, 100)
		for _, x := range l {
			if strings.Contains(x.Text, "certificate isn't valid") && strings.Contains(x.Text, "port "+itoa(tp)) {
				c++
			}
		}
		return
	}
	for i := 0; told() == 0; i++ {
		if i == 500 {
			t.Fatal("not told")
		}
		time.Sleep(10 * time.Millisecond)
	}
	n.stop("x")
	if c := told(); c != 1 || n.cfg.STSUntil != 0 {
		t.Errorf("told %d times, policy %d", c, n.cfg.STSUntil)
	}
	n.cfg.TLS, n.cfg.TLSInsecure, n.cfg.Port = true, true, tp
	n.start()
	defer n.stop("x")
	for i := 0; ; i++ {
		n.mu.Lock()
		ok, until := n.connected, n.cfg.STSUntil
		n.mu.Unlock()
		if ok {
			if until != 0 {
				t.Error("policy saved without a verified certificate")
			}
			return
		}
		if i == 500 {
			t.Fatal("not connected with checks off")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
