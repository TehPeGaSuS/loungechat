package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// CheckGuestNetwork finds out why a /public guest's browser couldn't open a
// direct ws:// or wss:// connection: browsers only say "failed". It connects
// the same way, with the guest page's origin, and returns
//
//	cert-expired, cert-name, cert-untrusted  the certificate isn't valid
//	origin       the network doesn't accept this site
//	unreachable  no answer, or not an IRC WebSocket
//	ok           works from here: the cause is on the guest's side
func CheckGuestNetwork(ctx context.Context, url, origin string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		Subprotocols: []string{"text.ircv3.net"},
		HTTPHeader:   http.Header{"Origin": {origin}},
		HTTPClient:   &http.Client{Transport: tr},
	})
	if err == nil {
		c.CloseNow()
		return "ok"
	}
	var inv x509.CertificateInvalidError
	var name x509.HostnameError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &inv) && inv.Reason == x509.Expired:
		return "cert-expired"
	case errors.As(err, &name) && !bytes.Equal(name.Certificate.RawIssuer, name.Certificate.RawSubject): // not self-signed
		return "cert-name"
	case errors.As(err, &cert):
		return "cert-untrusted"
	case resp != nil && resp.StatusCode == http.StatusForbidden:
		return "origin"
	}
	return "unreachable"
}
