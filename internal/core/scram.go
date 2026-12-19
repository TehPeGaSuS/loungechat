package core

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

// scram is one SCRAM-SHA-256 login (RFC 5802, 7677): the password is proven,
// never sent, and the server has to prove it knows it too.
type scram struct {
	user, pass string
	nonce      string
	step       int
	verify     string // what the server has to answer
}

// errScramServer: the server doesn't know the password it accepted.
var errScramServer = errors.New("wrong server signature")

const scramMaxIter = 1_000_000 // a server asking for more would keep us busy for seconds

func newScram(user, pass string) *scram {
	b := make([]byte, 18)
	rand.Read(b)
	return &scram{user: user, pass: pass, nonce: base64.StdEncoding.EncodeToString(b)}
}

func (s *scram) first() string {
	return "n=" + strings.NewReplacer("=", "=3D", ",", "=2C").Replace(s.user) + ",r=" + s.nonce
}

// next answers the server's message in.
func (s *scram) next(in string) (string, error) {
	s.step++
	f := map[string]string{}
	for _, kv := range strings.Split(in, ",") {
		k, v, _ := strings.Cut(kv, "=")
		f[k] = v
	}
	switch s.step {
	case 1:
		return "n,," + s.first(), nil
	case 2:
		salt, err := base64.StdEncoding.DecodeString(f["s"])
		iter, err2 := strconv.Atoi(f["i"])
		if err != nil || err2 != nil || len(salt) == 0 || iter < 1 || iter > scramMaxIter || len(f["r"]) <= len(s.nonce) || !strings.HasPrefix(f["r"], s.nonce) || f["m"] != "" {
			return "", errors.New("invalid SCRAM challenge")
		}
		salted, err := pbkdf2.Key(sha256.New, s.pass, salt, iter, sha256.Size)
		if err != nil {
			return "", err
		}
		mac := func(key []byte, msg string) []byte {
			h := hmac.New(sha256.New, key)
			h.Write([]byte(msg))
			return h.Sum(nil)
		}
		final := "c=biws,r=" + f["r"]
		auth := s.first() + "," + in + "," + final
		proof := mac(salted, "Client Key")
		stored := sha256.Sum256(proof)
		for i, b := range mac(stored[:], auth) {
			proof[i] ^= b
		}
		s.verify = base64.StdEncoding.EncodeToString(mac(mac(salted, "Server Key"), auth))
		return final + ",p=" + base64.StdEncoding.EncodeToString(proof), nil
	case 3:
		if f["v"] != s.verify || s.verify == "" {
			return "", errScramServer
		}
		return "", nil
	}
	return "", errors.New("unexpected SCRAM message")
}

// startSASL begins the login with the next mechanism of pickSASL; false =
// none left. Caller holds n.mu.
func (n *NetConn) startSASL() bool {
	if len(n.saslNext) == 0 {
		return false
	}
	n.saslMech, n.saslNext = n.saslNext[0], n.saslNext[1:]
	n.saslIn, n.scram, n.saslAbort = "", nil, false
	if n.saslMech == "SCRAM-SHA-256" {
		n.scram = newScram(n.cfg.SASLUser, n.cfg.SASLPass)
	}
	n.conn.Write("AUTHENTICATE " + n.saslMech)
	return true
}

// saslStep answers an AUTHENTICATE from the server. Caller holds n.mu.
func (n *NetConn) saslStep(part string) {
	reply := func(s string) {
		for _, p := range saslParts(base64.StdEncoding.EncodeToString([]byte(s))) {
			n.conn.Write("AUTHENTICATE " + p)
		}
	}
	switch {
	case n.saslMech == "EXTERNAL":
		if part == "+" {
			n.conn.Write("AUTHENTICATE +")
		}
	case n.scram != nil:
		if part != "+" {
			n.saslIn += part
		}
		if len(part) == 400 && len(n.saslIn) < 8000 {
			return // more to come
		}
		in, err := base64.StdEncoding.DecodeString(n.saslIn)
		n.saslIn = ""
		out := ""
		if err == nil {
			out, err = n.scram.next(string(in))
		}
		if err != nil {
			if errors.Is(err, errScramServer) { // an impostor: don't hand it the password either
				n.saslNext, n.nsAlias = nil, "none"
				n.addMsg(n.buffers["*"], msgL("error", "SASL: the server couldn't prove that it knows your password, so the login was stopped."))
			}
			n.scram, n.saslAbort = nil, true
			n.conn.Write("AUTHENTICATE *")
			return
		}
		reply(out)
	case n.saslMech == "PLAIN" && part == "+":
		reply(n.cfg.SASLUser + "\x00" + n.cfg.SASLUser + "\x00" + n.cfg.SASLPass)
	}
}
