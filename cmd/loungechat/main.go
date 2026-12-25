package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // users' time zones, where the system has none

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"loungechat/internal/config"
	"loungechat/internal/core"
	"loungechat/internal/store"
	"loungechat/internal/uploads"
	"loungechat/internal/web"
)

func usage() {
	fmt.Fprintf(os.Stderr, `usage: loungechat [-config file] <command>
       loungechat -v | -version | version

commands:
  serve                 run the server
  version               print the version (also -v, -version)
  adduser <name> [-admin]  create a user (password prompted, or read from stdin)
  passwd <name>         change a user's password
  deluser <name> [-yes] delete a user with their networks and history, for
                        good. Asks for the name again; -yes skips that.
  admin <name> on|off   grant or revoke admin rights
  setip <name> <addr|-> [network]
                        pin a user's (or one of their networks') outgoing
                        address; "-" clears it. Admin only: users can't change it.
  purge <age> [db|text|both] [-yes]
                        delete history older than age (e.g. 90d, 12h) from the
                        database (default), the text logs, or both. Without
                        -yes it only shows what would go.
`)
	os.Exit(2)
}

func main() {
	cfgPath := flag.String("config", "config.toml", "path to the config file (missing file = defaults)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.BoolVar(showVersion, "v", false, "print the version and exit")
	flag.Usage = usage
	flag.Parse()
	if *showVersion || flag.Arg(0) == "version" {
		fmt.Println("LoungeChat", core.Version)
		return
	}
	if flag.NArg() < 1 {
		usage()
	}
	path := *cfgPath
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && path == "config.toml" {
		path = ""
	}
	cfg, err := config.Load(path)
	if err != nil {
		log.Fatal(err)
	}
	configPath = path
	st, err := store.Open(cfg.Database.Driver, cfg.Database.DSN)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer st.Close()

	args := flag.Args()
	switch args[0] {
	case "serve":
		serve(cfg, st)
	case "adduser":
		if len(args) < 2 {
			usage()
		}
		admin := len(args) > 2 && args[2] == "-admin"
		hash := readPasswordHash()
		if _, err := st.CreateUser(context.Background(), args[1], hash, admin); err != nil {
			log.Fatalf("adduser: %v", err)
		}
		fmt.Printf("user %s created\n", strings.ToLower(args[1]))
	case "passwd":
		if len(args) < 2 {
			usage()
		}
		if err := st.SetPassword(context.Background(), args[1], readPasswordHash()); err != nil {
			log.Fatalf("passwd: %v", err)
		}
		fmt.Println("password changed (existing sessions stay valid)")
	case "deluser":
		deluser(cfg, st, args[1:])
	case "admin":
		// admin <name> on|off
		if len(args) < 3 || (args[2] != "on" && args[2] != "off") {
			usage()
		}
		ctx := context.Background()
		u, err := st.UserByName(ctx, args[1])
		if err != nil {
			log.Fatalf("admin: %v", err)
		}
		if args[2] == "off" && u.Admin && u.SuspendedAt == 0 {
			if n, _ := st.CountAdmins(ctx); n <= 1 {
				log.Fatal("admin: can't remove the last admin")
			}
		}
		if err := st.SetAdmin(ctx, u.ID, args[2] == "on"); err != nil {
			log.Fatalf("admin: %v", err)
		}
		fmt.Printf("%s is %san admin\n", u.Username, map[bool]string{true: "", false: "no longer "}[args[2] == "on"])
	case "setip":
		// setip <user> <address|-> [network]: admin-only outgoing address.
		if len(args) < 3 {
			usage()
		}
		ip := args[2]
		if ip == "-" {
			ip = ""
		} else if _, err := netip.ParseAddr(ip); err != nil {
			log.Fatalf("setip: %v", err)
		}
		ctx := context.Background()
		if len(args) > 3 {
			err = st.SetNetworkBindIP(ctx, args[1], args[3], ip)
		} else {
			err = st.SetUserBindIP(ctx, args[1], ip)
		}
		if err != nil {
			log.Fatalf("setip: %v", err)
		}
		fmt.Println("saved; takes effect on the next (re)connect after restarting loungechat")
	case "purge":
		purge(cfg, st, args[1:])
	default:
		usage()
	}
}

// deluser <name> [-yes]: a running server notices within seconds and
// disconnects them.
func deluser(cfg *config.Config, st *store.Store, args []string) {
	if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "-yes" {
		usage()
	}
	ctx := context.Background()
	u, err := st.UserByName(ctx, args[0])
	if err != nil {
		log.Fatalf("deluser: %v", err)
	}
	if u.Admin && u.SuspendedAt == 0 {
		if n, err := st.CountAdmins(ctx); err != nil || n <= 1 {
			log.Fatal("deluser: can't delete the last admin")
		}
	}
	users, err := st.Users(ctx)
	if err != nil {
		log.Fatalf("deluser: %v", err)
	}
	dir, err := filepath.Abs(cfg.Logs.Dir)
	if err != nil {
		log.Fatalf("deluser: %v", err)
	}
	files, err := core.UserTextLogs(dir, u.ID, u.Username, "", users)
	if err != nil {
		log.Fatalf("deluser: text logs: %v", err)
	}
	if len(args) < 2 {
		nets, err := st.Networks(ctx, u.ID)
		if err != nil {
			log.Fatalf("deluser: %v", err)
		}
		logs := ""
		if len(files) > 0 {
			logs = fmt.Sprintf(", and %d text log file(s) in %s", len(files), dir)
		}
		fmt.Fprintf(os.Stderr, "This deletes %s with %d network(s) and all their history%s. It can't be undone.\nType the username to confirm: ", u.Username, len(nets), logs)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != u.Username {
			log.Fatal("deluser: the name doesn't match, nothing was deleted")
		}
	}
	if err := st.DeleteUser(ctx, u.ID); err != nil {
		log.Fatalf("deluser: %v", err)
	}
	n, err := core.DeleteTextLogs(dir, files)
	if err != nil {
		log.Printf("deluser: text logs: %v", err)
	}
	if n > 0 {
		fmt.Printf("%d text log file(s) deleted\n", n)
	}
	fmt.Printf("user %s deleted\n", u.Username)
}

func readPasswordHash() string {
	var pw string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			log.Fatal(err)
		}
		pw = string(b)
	} else {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		pw = strings.TrimRight(line, "\r\n")
	}
	if len(pw) < 8 {
		log.Fatal("password must be at least 8 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		log.Fatal(err)
	}
	return string(h)
}

var configPath string // for reload

// reload re-reads the config file (SIGHUP). A file with errors is
// reported and the running config is kept.
func reload(mgr *core.Manager) {
	nc, err := config.Load(configPath)
	if err != nil {
		log.Printf("reload: %v (keeping the running config)", err)
		return
	}
	applied, restart, err := mgr.Reload(nc)
	if err != nil {
		log.Printf("reload: %v (keeping the running config)", err)
		return
	}
	switch {
	case len(applied) == 0 && len(restart) == 0:
		log.Print("reload: no changes")
	case len(applied) > 0:
		log.Printf("reload: applied %s", strings.Join(applied, ", "))
	}
	if len(restart) > 0 {
		log.Printf("reload: restart needed for %s", strings.Join(restart, ", "))
	}
}

// loopbackListen: listen only on this machine (behind a reverse proxy).
func loopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func serve(cfg *config.Config, st *store.Store) {
	mgr, err := core.NewManager(cfg, st)
	if err != nil {
		log.Fatal(err)
	}
	mgr.StartListener()
	if cfg.Identd.Enabled {
		identCtx, stopIdent := context.WithCancel(context.Background())
		defer stopIdent()
		go func() {
			if err := mgr.RunIdentd(identCtx); err != nil {
				log.Printf("identd: %v", err)
			}
		}()
	}
	if err := mgr.Start(); err != nil {
		log.Fatalf("start: %v", err)
	}
	retCtx, stopRet := context.WithCancel(context.Background())
	defer stopRet()
	mgr.StartExports(retCtx)
	go mgr.WatchUsers(retCtx, 5*time.Second) // loungechat deluser
	go mgr.RunRetention(retCtx, time.Hour, filepath.Join(cfg.Uploads.Dir, "avatars"))
	var up *uploads.Service
	if cfg.Uploads.Enabled {
		var err error
		if up, err = uploads.New(cfg, st); err != nil {
			log.Fatalf("uploads: %v", err)
		}
		janitorCtx, stopJanitor := context.WithCancel(context.Background())
		defer stopJanitor()
		go up.RunJanitor(janitorCtx, time.Hour)
	}
	if up != nil {
		up.PrefsFor = func(userID int64) uploads.Prefs {
			usr, err := st.UserByID(context.Background(), userID)
			if err != nil {
				return uploads.Prefs{}
			}
			us, err := mgr.User(usr)
			if err != nil {
				return uploads.Prefs{}
			}
			p, e, o := us.UploadPrefs()
			return uploads.Prefs{Provider: p, Expiry: e, Options: o}
		}
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: web.New(cfg, st, mgr, up).Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		log.Printf("LoungeChat %s listening on http://%s (%s)", core.Version, cfg.Listen, cfg.Database.Driver)
		if !loopbackListen(cfg.Listen) && !strings.HasPrefix(cfg.Uploads.PublicURL, "https://") {
			log.Printf("warning: the web UI is reachable over plain HTTP on %s. Browsers turn off notifications, push and installing as an app without HTTPS: put LoungeChat behind an HTTPS reverse proxy (docs/webservers) and set listen to 127.0.0.1", cfg.Listen)
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	// SIGHUP (systemctl reload) re-reads config.toml; INT/TERM shut down
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			reload(mgr)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	log.Print("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	mgr.Shutdown()
}
