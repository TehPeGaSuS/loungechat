package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"loungechat/internal/i18n"
	"math/big"
	"strings"
	"time"
)

// Client certificates for CertFP / SASL EXTERNAL. Stored as one PEM blob
// (certificate + private key), the same file ZNC users already have.

// parseClientCert accepts a PEM bundle with a certificate and an
// unencrypted private key (PKCS#1, PKCS#8 or EC), in any order.
func parseClientCert(bundle string) (*tls.Certificate, error) {
	var certPEM, keyPEM []byte
	rest := []byte(bundle)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		enc := pem.EncodeToMemory(b)
		switch {
		case b.Type == "CERTIFICATE":
			certPEM = append(certPEM, enc...)
		case strings.HasSuffix(b.Type, "PRIVATE KEY"):
			if strings.Contains(b.Type, "ENCRYPTED") || b.Headers["Proc-Type"] != "" {
				return nil, errors.New(i18n.T("the private key is encrypted; export it without a passphrase"))
			}
			keyPEM = enc
		}
	}
	if certPEM == nil || keyPEM == nil {
		return nil, errors.New(i18n.T("the file needs both a CERTIFICATE and a PRIVATE KEY block (like ZNC's .pem)"))
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// certFingerprints returns the SHA-256 and SHA-512 CertFP of a bundle.
func certFingerprints(bundle string) (string, string) {
	c, err := parseClientCert(bundle)
	if err != nil || len(c.Certificate) == 0 {
		return "", ""
	}
	s256 := sha256.Sum256(c.Certificate[0])
	s512 := sha512.Sum512(c.Certificate[0])
	return hex.EncodeToString(s256[:]), hex.EncodeToString(s512[:])
}

// generateClientCert makes a self-signed ECDSA P-256 certificate (10 years).
func generateClientCert(cn string) (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) +
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder})), nil
}

// SetClientCert uploads (pem != ""), generates (generate) or removes the
// network's client certificate, then reconnects so it takes effect.
func (u *UserState) SetClientCert(networkID int64, bundle string, generate bool) error {
	n := u.net(networkID)
	if n == nil {
		return errors.New(i18n.T("no such network"))
	}
	switch {
	case generate:
		var err error
		if bundle, err = generateClientCert(u.user().Username); err != nil {
			return err
		}
	case bundle != "":
		if len(bundle) > 64*1024 {
			return errors.New(i18n.T("that file is too large for a certificate"))
		}
		if _, err := parseClientCert(bundle); err != nil {
			return err
		}
	}
	if err := u.m.store.SetClientCert(ctxBG(), u.user().ID, networkID, bundle); err != nil {
		return err
	}
	n.mu.Lock()
	n.cfg.ClientCert = bundle
	running := n.cancel != nil
	n.mu.Unlock()
	if running {
		n.stop("Reconnecting (client certificate changed)")
		n.start()
	}
	info := n.info()
	u.broadcast(Event{Type: "network_update", Network: &info})
	return nil
}
