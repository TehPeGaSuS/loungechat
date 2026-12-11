// Package slap loads the phrases for the /slap command. The browser picks
// one and fills it in (web/src/slap.js), so it works for guests too.
package slap

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"loungechat/examples"

	"github.com/BurntSushi/toml"
)

// List is the content of a slaps file.
type List struct {
	Slaps []string            `toml:"slaps" json:"slaps"`
	Words map[string][]string `toml:"words" json:"words"`
}

// filled in by the browser; a [words] list can't take these names
var builtin = map[string]bool{"nick": true, "me": true, "channel": true, "network": true, "randnick": true}

var (
	varRE  = regexp.MustCompile(`\{([^{}]*)\}`)
	nameRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

func parse(s string) (*List, error) {
	l := &List{}
	if _, err := toml.Decode(s, l); err != nil {
		return nil, err
	}
	if len(l.Slaps) == 0 {
		return nil, fmt.Errorf(`no phrases: it needs slaps = ["slaps {nick} with a fish"] before [words]`)
	}
	if l.Words == nil {
		l.Words = map[string][]string{}
	}
	for name, w := range l.Words {
		switch {
		case !nameRE.MatchString(name):
			return nil, fmt.Errorf("[words] %q: use small letters, digits and _", name)
		case builtin[name]:
			return nil, fmt.Errorf("[words] %s: {%s} already has a meaning, pick another name", name, name)
		case len(w) == 0:
			return nil, fmt.Errorf("[words] %s is empty", name)
		}
	}
	for i, p := range l.Slaps {
		if strings.TrimSpace(p) == "" || strings.ContainsAny(p, "\r\n\x00") {
			return nil, fmt.Errorf("phrase %d must be one line of text", i+1)
		}
		for _, m := range varRE.FindAllStringSubmatch(p, -1) {
			if !builtin[m[1]] && l.Words[m[1]] == nil {
				return nil, fmt.Errorf("phrase %d: unknown {%s} (no such list in [words])", i+1, m[1])
			}
		}
	}
	return l, nil
}

// Source serves the built-in list or the admin's file, re-read when it
// changes.
type Source struct {
	path string
	mu   sync.Mutex
	mod  time.Time
	size int64
	bad  string // last problem logged
	cur  *List
}

// New returns the phrases from path, or the built-in ones when it's empty.
func New(path string) *Source {
	l, err := parse(examples.Slaps)
	if err != nil {
		panic("built-in slaps: " + err.Error())
	}
	s := &Source{path: path, cur: l}
	s.Get() // report mistakes at startup
	return s
}

// Get returns the current phrases. A missing or broken file is logged once
// and the last good version stays.
func (s *Source) Get() *List {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return s.cur
	}
	st, err := os.Stat(s.path)
	if err == nil && st.ModTime().Equal(s.mod) && st.Size() == s.size {
		return s.cur
	}
	var b []byte
	var l *List
	if err == nil {
		s.mod, s.size = st.ModTime(), st.Size()
		if b, err = os.ReadFile(s.path); err == nil {
			l, err = parse(string(b))
		}
	}
	if err != nil {
		if s.bad != err.Error() {
			s.bad = err.Error()
			log.Printf("slap: %s: %v (keeping the previous phrases)", s.path, err)
		}
		return s.cur
	}
	s.cur, s.bad = l, ""
	return l
}
