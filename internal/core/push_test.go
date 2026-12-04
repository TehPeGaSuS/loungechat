package core

import (
	"strings"
	"testing"
)

func TestPushClientRefusesInternal(t *testing.T) {
	for _, u := range []string{"https://127.0.0.1/x", "https://10.0.0.1/x", "https://169.254.169.254/x", "https://[::1]/x", "https://localhost/x", "http://8.8.8.8:80/x"} {
		resp, err := pushClient.Post(u, "text/plain", strings.NewReader("x"))
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s: reached", u)
		} else if !strings.Contains(err.Error(), "refusing") {
			t.Errorf("%s: unexpected error %v", u, err)
		}
	}
}
