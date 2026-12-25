// Footfall records what people do on your sites, step by step, and shows it:
// trends, funnels, paths, retention and timelines. See README.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"footfall/internal/config"
	"footfall/internal/ingest"
	"footfall/internal/server"
	"footfall/internal/store"
	"footfall/web"
)

const usage = `Usage:
  footfall                      run the server
  footfall check                check footfall.json and stop
  footfall secret <site>        print a site's secret, for that site's own server
  footfall token                print the read token, for scripts and MCP
  footfall sign <site> <user>   print a user's signature, to test identify()

Settings (environment):
  FOOTFALL_DATABASE_URL   postgres://user:password@localhost:5432/footfall
  FOOTFALL_SECRET         at least 32 random characters: openssl rand -hex 32
  FOOTFALL_PASSWORD       the dashboard's password, at least 10 characters
  FOOTFALL_CONFIG         default footfall.json
  FOOTFALL_ADDR           default 127.0.0.1:8090
  FOOTFALL_TRUST_PROXY    1 when behind a reverse proxy such as Caddy
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "footfall:", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func run(args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Print(usage)
		return nil
	}
	cfg, err := config.Load(env("FOOTFALL_CONFIG", "footfall.json"))
	if err != nil {
		return err
	}
	if cmd == "check" {
		fmt.Println("ok:", len(cfg.Sites), "site(s)")
		return nil
	}
	secret := os.Getenv("FOOTFALL_SECRET")
	if len(secret) < 32 {
		return errors.New("set FOOTFALL_SECRET to at least 32 random characters (openssl rand -hex 32)")
	}
	switch {
	case cmd == "":
		return serve(cfg, secret)
	case cmd == "token" && len(args) == 1:
		fmt.Println(server.ReadToken(secret))
		return nil
	case cmd == "secret" && len(args) == 2, cmd == "sign" && len(args) == 3:
		if cfg.Sites[args[1]] == nil {
			return fmt.Errorf("no site %q in the config", args[1])
		}
		out := server.SiteSecret(secret, args[1])
		if cmd == "sign" {
			out = server.Sign(out, args[2])
		}
		fmt.Println(out)
		return nil
	}
	fmt.Fprint(os.Stderr, usage)
	return errors.New("unknown command")
}

func serve(cfg *config.Config, secret string) error {
	password := os.Getenv("FOOTFALL_PASSWORD")
	if len(password) < 10 {
		return errors.New("set FOOTFALL_PASSWORD to at least 10 characters")
	}
	dbURL := os.Getenv("FOOTFALL_DATABASE_URL")
	if dbURL == "" {
		return errors.New("set FOOTFALL_DATABASE_URL")
	}
	dist, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(dist, "t.js"); err != nil {
		return errors.New("built without the web files: run make, not go build")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer st.Close()

	rec := ingest.NewRecorder(st)
	written := make(chan struct{})
	recCtx, stopRec := context.WithCancel(context.Background())
	go func() { rec.Run(recCtx); close(written) }()
	if cfg.KeepDays > 0 {
		go purge(ctx, st, cfg.KeepDays)
	}

	srv := &http.Server{
		Addr: env("FOOTFALL_ADDR", "127.0.0.1:8090"),
		Handler: server.New(cfg, st, rec, dist, server.Options{
			Secret: secret, Password: password, TrustProxy: os.Getenv("FOOTFALL_TRUST_PROXY") == "1",
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("footfall is running", "addr", srv.Addr, "sites", len(cfg.Sites))

	select {
	case err = <-failed:
	case <-ctx.Done():
		// Finish open requests first, then write what they queued.
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = srv.Shutdown(sctx)
		cancel()
	}
	stopRec()
	<-written
	return err
}

func purge(ctx context.Context, st *store.Store, days int) {
	for {
		if n, err := st.Purge(ctx, days); err != nil && ctx.Err() == nil {
			slog.Warn("remove old events", "err", err)
		} else if n > 0 {
			slog.Info("removed old events", "count", n, "olderThanDays", days)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}
