package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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

commands:
  serve                 run the server
  adduser <name> [-admin]  create a user (password prompted, or read from stdin)
  passwd <name>         change a user's password
`)
	os.Exit(2)
}

func main() {
	cfgPath := flag.String("config", "config.toml", "path to the config file (missing file = defaults)")
	flag.Usage = usage
	flag.Parse()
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
		fmt.Printf("user %s created\n", args[1])
	case "passwd":
		if len(args) < 2 {
			usage()
		}
		if err := st.SetPassword(context.Background(), args[1], readPasswordHash()); err != nil {
			log.Fatalf("passwd: %v", err)
		}
		fmt.Println("password changed (existing sessions stay valid)")
	default:
		usage()
	}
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
	if len(pw) < 6 {
		log.Fatal("password must be at least 6 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		log.Fatal(err)
	}
	return string(h)
}

func serve(cfg *config.Config, st *store.Store) {
	mgr := core.NewManager(cfg, st)
	if err := mgr.Start(); err != nil {
		log.Fatalf("start: %v", err)
	}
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
	srv := &http.Server{Addr: cfg.Listen, Handler: web.New(cfg, st, mgr, up).Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("LoungeChat listening on http://%s (%s)", cfg.Listen, cfg.Database.Driver)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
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
