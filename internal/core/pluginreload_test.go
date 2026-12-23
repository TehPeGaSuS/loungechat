package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"loungechat/internal/config"
)

// A plugin that starts a child (sleep) and writes both pids to $PIDS.
// With IGNORE_TERM it ignores SIGTERM, so only SIGKILL stops it.
const testPluginSh = `
[ -n "$IGNORE_TERM" ] && trap '' TERM
sleep 300 &
echo "$$ $!" > "$PIDS"
while read -r line; do
  case "$line" in *'"hello"'*)
    echo '{"type":"register","version":"'"$VER"'","scopes":["storage"],"settings":[{"key":"k","label":"K","type":"text"}]}';;
  esac
done
`

func pluginCfg(t *testing.T, dir, name, ver string, ignoreTerm bool) config.Plugin {
	env := map[string]string{"PIDS": filepath.Join(dir, name+".pids"), "VER": ver}
	if ignoreTerm {
		env["IGNORE_TERM"] = "1"
	}
	return config.Plugin{Name: name, Command: []string{"sh", "-c", testPluginSh}, Scopes: []string{"storage"}, Env: env}
}

// alive: running and not a zombie. A killed process can take a moment to
// go, so this waits up to 2 s for it to.
func alive(pid int) bool {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			if syscall.Kill(pid, 0) != nil {
				return false
			}
			continue // no /proc (FreeBSD): keep the signal check
		}
		if _, rest, ok := strings.Cut(string(b), ") "); ok && strings.HasPrefix(rest, "Z") {
			return false
		}
	}
	return true
}

// running: alive right now.
func running(pid int) bool { return syscall.Kill(pid, 0) == nil }

// waitFor polls cond for up to 30 s (CI machines can be slow).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// pids waits for a plugin run that wrote a pid file different from not.
func pids(t *testing.T, dir, name string, not [2]int) [2]int {
	t.Helper()
	var got [2]int
	waitFor(t, name+" pids", func() bool {
		b, err := os.ReadFile(filepath.Join(dir, name+".pids"))
		f := strings.Fields(string(b))
		if err != nil || len(f) != 2 {
			return false
		}
		got[0], _ = strconv.Atoi(f[0])
		got[1], _ = strconv.Atoi(f[1])
		return got != not
	})
	return got
}

func registered(m *Manager, name, ver string) func() bool {
	return func() bool {
		p := m.plugin(name)
		if p == nil {
			return false
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.running && p.reg.Version == ver
	}
}

func TestPluginReload(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Plugins = []config.Plugin{pluginCfg(t, dir, "keep", "1", false), pluginCfg(t, dir, "chg", "1", false), pluginCfg(t, dir, "gone", "1", true)}
	m := guestManager(t, filepath.Join(dir, "t.db"), cfg)
	t.Cleanup(m.StopPlugins)
	ctx := context.Background()

	uid, err := m.store.CreateUser(ctx, "tester", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	usr, _ := m.store.UserByID(ctx, uid)
	u, err := m.User(usr)
	if err != nil {
		t.Fatal(err)
	}

	m.startPlugins()
	for _, n := range []string{"keep", "chg", "gone"} {
		waitFor(t, n+" registered", registered(m, n, "1"))
	}
	keep, chg, gone := pids(t, dir, "keep", [2]int{}), pids(t, dir, "chg", [2]int{}), pids(t, dir, "gone", [2]int{})
	keepProc := m.plugin("keep")

	// the user's opt-in, settings and stored data
	if err := u.SetPlugin("chg", true, map[string]any{"k": "v"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := m.store.PluginKVSet(ctx, uid, "chg", "key", "val"); err != nil {
		t.Fatal(err)
	}

	// readers racing the reloads (go test -race)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				u.PluginList()
				u.activePlugins("storage")
				m.PluginHTTP("chg", u, "GET", "/", "", nil)
				u.SetPlugin("keep", true, nil, nil)
			}
		}
	}()

	next := *cfg.Now()
	next.Plugins = []config.Plugin{pluginCfg(t, dir, "keep", "1", false), pluginCfg(t, dir, "chg", "2", false), pluginCfg(t, dir, "new", "1", false)}
	start := time.Now()
	applied, restart, err := m.Reload(&next)
	if err != nil {
		t.Fatal(err)
	}
	if len(restart) != 0 || len(applied) != 1 || applied[0] != "plugin" {
		t.Errorf("applied %q, restart %q", applied, restart)
	}
	// "gone" ignores SIGTERM: killed after the grace time, with its child
	if d := time.Since(start); d < 2*time.Second {
		t.Errorf("reload took %s: SIGTERM-ignoring plugin wasn't given its grace time", d)
	}
	for name, p := range map[string][2]int{"gone": gone, "chg (old run)": chg} {
		if alive(p[0]) || alive(p[1]) {
			t.Errorf("%s: process %d or its child %d still running", name, p[0], p[1])
		}
	}
	if m.plugin("gone") != nil {
		t.Error("removed plugin still listed")
	}
	if m.plugin("keep") != keepProc || !running(keep[0]) || !running(keep[1]) {
		t.Error("unchanged plugin was restarted")
	}
	waitFor(t, "chg restarted with the new config", registered(m, "chg", "2"))
	waitFor(t, "new started", registered(m, "new", "1"))
	pids(t, dir, "chg", chg)

	close(stop)
	wg.Wait()

	// the user's data is still there for the new run
	on, vals := u.pluginState("chg")
	if !on || vals["k"] != "v" {
		t.Errorf("after restart: enabled=%v settings=%v", on, vals)
	}
	if v, ok, _ := m.store.PluginKVGet(ctx, uid, "chg", "key"); !ok || v != "val" {
		t.Errorf("stored data lost: %q %v", v, ok)
	}
	rows, _ := m.store.PluginUsers(ctx, uid)
	if _, ok := rows["chg"]; !ok {
		t.Error("opt-in row lost")
	}
	names := []string{}
	for _, p := range u.PluginList().Plugins {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "chg,keep,new" {
		t.Errorf("plugin list %v", names)
	}

	// a plugin removed and added back finds its users' data again
	next2 := next
	next2.Plugins = []config.Plugin{next.Plugins[0], next.Plugins[2]}
	m.Reload(&next2)
	if m.plugin("chg") != nil {
		t.Fatal("chg not removed")
	}
	next3 := next2
	next3.Plugins = append([]config.Plugin{}, next.Plugins...)
	m.Reload(&next3)
	waitFor(t, "chg back", registered(m, "chg", "2"))
	if on, vals := u.pluginState("chg"); !on || vals["k"] != "v" {
		t.Errorf("after remove + add: enabled=%v settings=%v", on, vals)
	}

	// shutdown stops everything, children included
	keep2, new2 := pids(t, dir, "keep", [2]int{}), pids(t, dir, "new", [2]int{})
	m.StopPlugins()
	for _, p := range [][2]int{keep2, new2} {
		if alive(p[0]) || alive(p[1]) {
			t.Errorf("after shutdown: %v still running", p)
		}
	}
}

// A crashed plugin is still restarted by itself.
func TestPluginCrashRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Plugins = []config.Plugin{pluginCfg(t, dir, "p", "1", false)}
	m := guestManager(t, filepath.Join(dir, "t.db"), cfg)
	t.Cleanup(m.StopPlugins)
	m.startPlugins()
	first := pids(t, dir, "p", [2]int{})
	syscall.Kill(first[0], syscall.SIGKILL)
	pids(t, dir, "p", first)
	waitFor(t, "registered again", registered(m, "p", "1"))
	if alive(first[1]) {
		t.Error("the crashed plugin's child is still running")
	}
}
