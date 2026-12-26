package core

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"loungechat/internal/config"
)

// The table "Reload or restart?" in docs/CONFIG.md has every section, with
// what Reload does.
func TestReloadTable(t *testing.T) {
	b, err := os.ReadFile("../../docs/CONFIG.md")
	if err != nil {
		t.Fatal(err)
	}
	_, s, _ := strings.Cut(string(b), "## Reload or restart?")
	s, _, _ = strings.Cut(s, "\n## ")
	says := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		c := strings.Split(l, "|")
		if len(c) != 4 {
			continue
		}
		for _, m := range regexp.MustCompile("`\\[*([a-z_]+)\\]*`").FindAllStringSubmatch(c[1], -1) {
			says[m[1]] = strings.TrimSpace(c[2])
		}
	}
	typ := reflect.TypeOf(config.Config{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		want, key := "**restart**", tomlName(f)
		if liveSections[f.Name] {
			want = "reload"
		}
		if !strings.HasPrefix(says[key], want) {
			t.Errorf("%s: the table says %q, want %s", key, says[key], want)
		}
	}
}
