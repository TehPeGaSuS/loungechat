package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRadio(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.toml")
	const st = "[[radio.station]]\nname = \"A\"\nstream = \"https://h/a\"\n"
	for conf, ok := range map[string]bool{
		"":                                true,
		"[radio]\nenabled = true\n":       false, // no station
		"[radio]\nenabled = true\n" + st:  true,
		"[radio]\nenabled = false\n" + st: true,
		"[radio]\nvolume = 1.5\n":         false,
		st + "now_playing = \"http://127.0.0.1:8000/7.html\"\n": true,
		st + "now_playing = \"ftp://h/a\"\n":                    false,
		st + "channels = [\"#radio\", \"#b\"]\n":                true,
		st + "channels = [\"radio\"]\n":                         false,
		st + "channels = [\"\"]\n":                              false,
		"[[radio.station]]\nname = \"A\"\n":                     false,
		"[[radio.station]]\nstream = \"https://h/a\"\n":         false,
	} {
		os.WriteFile(file, []byte(conf), 0o600)
		c, err := Load(file)
		if (err == nil) != ok {
			t.Errorf("%q: %v", conf, err)
		}
		if conf == "" && err == nil && (c.Radio.Enabled || c.Radio.Volume != 0.5) {
			t.Errorf("defaults: %+v", c.Radio)
		}
	}
}
