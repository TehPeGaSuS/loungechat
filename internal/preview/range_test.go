package preview

import "testing"

func TestChunkRange(t *testing.T) {
	for in, want := range map[string]string{
		"bytes=0-":            "bytes=0-8388607",
		"bytes=1000-":         "bytes=1000-8389607",
		"bytes=0-99":          "bytes=0-99",
		"bytes=0-99999999999": "bytes=0-8388607",
		"bytes=-500":          "bytes=-500",
		"junk":                "bytes=0-8388607",
	} {
		if got := chunkRange(in); got != want {
			t.Errorf("chunkRange(%q) = %q, want %q", in, got, want)
		}
	}
}
