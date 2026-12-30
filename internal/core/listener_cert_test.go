package core

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"loungechat/internal/config"
)

// A certificate that isn't there is reported with its full path.
func TestListenerCertFullPath(t *testing.T) {
	want, err := filepath.Abs("nope.crt")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Listener.ListenTLS = "127.0.0.1:0"
	cfg.Listener.TLSCert = "./nope.crt"
	cfg.Listener.TLSKey = "./nope.key"
	m := &Manager{cfg: cfg}
	err = m.RunListener(context.Background())
	if err == nil || !strings.Contains(err.Error(), want) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v, want a not-exist error naming %s", err, want)
	}
}
