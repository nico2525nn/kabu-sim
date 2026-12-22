package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"kabu-sim/internal/adapters/httpapi"
	"kabu-sim/internal/adapters/jpx"
	"kabu-sim/internal/adapters/marketprovider"
	"kabu-sim/internal/adapters/storage"
	"kabu-sim/internal/application"
	"kabu-sim/internal/domain/rules"
)

const version = "0.2.6"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: kabu-sim <serve|doctor|healthcheck|migrate|backup|refresh> [flags]")
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dbPath := fs.String("db", env("KABU_DB", "data/kabu-sim.db"), "SQLite database path")
	addr := fs.String("addr", env("KABU_ADDR", ":8080"), "listen address")
	collectorURL := fs.String("collector", env("KABU_COLLECTOR_URL", "http://127.0.0.1:8090"), "internal collector base URL")
	// The default stays empty: flag prints defaults in its usage text, and this one is a secret.
	tokenFlag := fs.String("collector-token", "", "internal collector token (default $KABU_COLLECTOR_TOKEN)")
	webDir := fs.String("web", env("KABU_WEB_DIR", "clients/web/dist"), "built web client directory")
	backupOut := fs.String("out", "", "backup output path (backup command)")
	_ = fs.Parse(os.Args[2:])
	if cmd == "healthcheck" {
		if err := healthcheck(*addr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	// Configuration is checked before the database is opened, so a bad value changes nothing.
	token := *tokenFlag
	if token == "" {
		token = env("KABU_COLLECTOR_TOKEN", "")
	}
	if cmd == "serve" || cmd == "doctor" || cmd == "refresh" {
		if err := checkCollectorToken(token); err != nil {
			logger.Error("configuration", "error", err)
			os.Exit(2)
		}
	}
	var secureCookies bool
	if cmd == "serve" {
		var err error
		if secureCookies, err = cookieSecure(os.Getenv("KABU_COOKIE_SECURE")); err != nil {
			logger.Error("configuration", "error", err)
			os.Exit(2)
		}
		if strings.TrimSpace(os.Getenv("KABU_COOKIE_SECURE")) == "" {
			logger.Warn("KABU_COOKIE_SECURE is not set: sign-in works over HTTPS only; set it to false to open the server over plain HTTP")
		}
		if !secureCookies {
			logger.Warn("session cookies are allowed over plain HTTP; use this only for local access")
		}
	}

	st, err := storage.Open(*dbPath)
	if err != nil {
		logger.Error("open database", "error", err)
		os.Exit(1)
	}
	defer st.Close()
	collector := marketprovider.New(*collectorURL, token)
	svc := application.New(st, collector)
	if listingURL := env("KABU_JPX_LISTING_URL", jpx.DefaultURL); listingURL != "off" {
		svc.JPListings = func(ctx context.Context) ([]storage.JPListing, error) { return jpx.Fetch(ctx, nil, listingURL) }
	}

	switch cmd {
	case "migrate":
		fmt.Println("migrations applied:", *dbPath)
		return
	case "backup":
		out := *backupOut
		if out == "" {
			out = filepath.Join("backups", "kabu-sim-"+time.Now().UTC().Format("20060102T150405Z")+".db")
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			logger.Error("backup dir", "error", err)
			os.Exit(1)
		}
		if _, err := os.Stat(out); err == nil {
			logger.Error("backup output already exists", "path", out)
			os.Exit(1)
		}
		if _, err := st.DB.Exec(`VACUUM INTO ?`, out); err != nil {
			logger.Error("backup", "error", err)
			os.Exit(1)
		}
		fmt.Println("backup written:", out)
		fmt.Println("restore: stop the server, move the backup to KABU_DB, remove -wal/-shm, run 'kabu-sim migrate' and 'kabu-sim doctor'")
		return
	case "doctor":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cap, err := collector.Health(ctx)
		collectorErr := err
		if err != nil {
			fmt.Println("collector: ERROR", err)
		} else {
			fmt.Printf("collector: ok provider=%s version=%s streamAvailable=%v quoteStreamRecent=%v deliveries=%d\n", cap.Provider, cap.ProviderVersion, cap.StreamAvailable, cap.QuoteStream, cap.StreamDeliveries)
		}
		var n int
		if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
			logger.Error("database check", "error", err)
			os.Exit(1)
		}
		fmt.Printf("database: ok path=%s users=%d\n", *dbPath, n)
		fmt.Printf("rules: %s@%s reference=%s\n", rules.RuleSetID, rules.RuleSetVersion, rules.Current().ReferenceAt)
		if collectorErr != nil {
			os.Exit(1)
		}
		return
	case "refresh":
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		n, err := svc.RefreshSubscriptions(ctx)
		if err != nil {
			fmt.Println("refresh error:", err)
			os.Exit(1)
		}
		fmt.Println("quotes refreshed:", n)
		return
	case "serve":
	default:
		fmt.Fprintln(os.Stderr, "unknown command", cmd)
		os.Exit(2)
	}

	server := httpapi.New(svc, httpapi.Config{WebDir: *webDir, CookieSecure: secureCookies, AllowedOrigin: env("KABU_ALLOWED_ORIGIN", ""),
		Version: version}, logger)
	httpSrv := &http.Server{Addr: *addr, Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	streamMode := env("KABU_QUOTE_STREAM", "auto")
	go func() {
		if svc.StartQuoteStream(ctx, streamMode) {
			logger.Info("provider quote stream enabled", "mode", streamMode)
		}
	}()
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("serving", "addr", *addr, "db", *dbPath, "collector", *collectorURL, "web", *webDir, "version", version)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErr <- err
		}
	}()
	go runScheduler(ctx, svc, logger)
	select {
	case err := <-serveErr:
		logger.Error("server", "error", err)
		stop()
		os.Exit(1)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("shutdown", "error", err)
	}
	logger.Info("stopped")
}

// cookieSecure reads KABU_COOKIE_SECURE. Unset means secure, and a value that
// cannot be read is an error: a typo must not turn the protection off.
func cookieSecure(raw string) (bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true, nil
	}
	secure, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("KABU_COOKIE_SECURE must be true or false, got %q", raw)
	}
	return secure, nil
}

// checkCollectorToken refuses a missing secret and the ones published in this
// repository: anyone can read those, so they protect nothing.
func checkCollectorToken(token string) error {
	switch token {
	case "":
		return errors.New("KABU_COLLECTOR_TOKEN is not set; generate one with: openssl rand -hex 32")
	case "dev-internal-token", "change-me-internal-token":
		return errors.New("KABU_COLLECTOR_TOKEN is a published example value; generate one with: openssl rand -hex 32")
	}
	return nil
}

// healthURL is where a server listening on addr answers from the same host.
func healthURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("listen address %q: %w", addr, err)
	}
	n, err := net.LookupPort("tcp", port)
	if err != nil {
		return "", fmt.Errorf("listen address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(n)) + "/api/v1/health", nil
}

func healthcheck(addr string) error {
	url, err := healthURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, res.Status)
	}
	return nil
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// runScheduler keeps provider latency as the dominant path rather than a slow
// batch. Quote polling is adaptive to either market being open; maintenance is
// local and cheap. Jobs never overlap themselves.
func runScheduler(ctx context.Context, svc *application.Service, logger *slog.Logger) {
	var quoteMu, maintMu, dailyMu, portfolioMu sync.Mutex
	recordPortfolio := func() {
		if !portfolioMu.TryLock() {
			return
		}
		defer portfolioMu.Unlock()
		job, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := svc.CapturePortfolioSnapshots(job); err != nil && ctx.Err() == nil {
			logger.Warn("portfolio history", "error", err)
		}
	}
	refreshListings := func() {
		job, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if n, err := svc.RefreshJPListings(job); err != nil && ctx.Err() == nil {
			logger.Warn("jp listings", "error", err)
		} else if n > 0 {
			logger.Info("jp listings", "applied", n)
		}
	}
	go func() {
		// Listings first so reworded notices use the Japanese names.
		refreshListings()
		job, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if n, err := svc.RewriteLegacyNotices(job); err != nil && ctx.Err() == nil {
			logger.Warn("legacy notices", "error", err)
		} else if n > 0 {
			logger.Info("legacy notices", "reworded", n)
		}
	}()
	go recordPortfolio()
	quoteTick := time.NewTicker(5 * time.Second)
	defer quoteTick.Stop()
	maintTick := time.NewTicker(30 * time.Second)
	defer maintTick.Stop()
	dailyTick := time.NewTicker(30 * time.Minute)
	defer dailyTick.Stop()
	corporateTick := time.NewTicker(time.Hour)
	defer corporateTick.Stop()
	lastQuote := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-quoteTick.C:
			if quoteMu.TryLock() {
				go func() {
					defer quoteMu.Unlock()
					openJP, _, _, _ := svc.Rules.SessionAt(rules.JP, time.Now())
					openUS, _, _, _ := svc.Rules.SessionAt(rules.US, time.Now())
					interval := 30 * time.Second
					if openJP || openUS {
						interval = 5 * time.Second
					}
					if time.Since(lastQuote) < interval {
						return
					}
					lastQuote = time.Now()
					jctx, cancel := context.WithTimeout(ctx, 60*time.Second)
					defer cancel()
					n, err := svc.RefreshSubscriptions(jctx)
					if err != nil {
						logger.Warn("quote refresh", "error", err)
					} else if n > 0 {
						logger.Debug("quote refresh", "quotes", n)
					}
				}()
			}
		case <-maintTick.C:
			if maintMu.TryLock() {
				go func() {
					defer maintMu.Unlock()
					jctx, cancel := context.WithTimeout(ctx, 60*time.Second)
					defer cancel()
					rep := svc.RunMaintenance(jctx)
					if rep.Forced > 0 || rep.CallsIssued > 0 {
						logger.Info("maintenance", "accounts", rep.AccountsChecked, "calls", rep.CallsIssued, "forced", rep.Forced,
							"expired", rep.Expired)
					}
					if len(rep.Errors) > 0 {
						logger.Warn("maintenance", "accounts", rep.AccountsChecked, "errors", rep.Errors)
					}
				}()
			}
		case <-corporateTick.C:
			go func() {
				jctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
				defer cancel()
				if err := svc.RefreshCorporateActions(jctx); err != nil {
					logger.Warn("corporate actions", "error", err)
				}
			}()
		case <-dailyTick.C:
			go recordPortfolio()
			go refreshListings()
			if dailyMu.TryLock() {
				go func() {
					defer dailyMu.Unlock()
					jctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
					defer cancel()
					if err := svc.RunDailyNotifications(jctx); err != nil {
						logger.Warn("daily summary", "error", err)
					}
					if err := svc.RunHeldEvents(jctx); err != nil {
						logger.Warn("held events", "error", err)
					}
				}()
			}
		}
	}
}
