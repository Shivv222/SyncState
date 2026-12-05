package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"statesync/internal/api"
	"statesync/internal/auth"
	"statesync/internal/engine"
	"statesync/internal/ledger"
	"statesync/internal/store"
	"statesync/internal/syncer"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var st store.Store = store.NewMemory()
	// DATABASE_URL, or the standard PGHOST/PGUSER/PGPASSWORD/PGDATABASE/PGSSLMODE
	// variables (how ECS passes the RDS password from Secrets Manager).
	if url := os.Getenv("DATABASE_URL"); url != "" || os.Getenv("PGHOST") != "" {
		pg, err := store.NewPostgres(ctx, url)
		if err != nil {
			slog.Error("postgres", "err", err)
			os.Exit(1)
		}
		st = pg
		slog.Info("using postgres store")
	} else {
		slog.Warn("DATABASE_URL/PGHOST not set: using in-memory store (data is lost on restart)")
	}
	defer st.Close()
	// Everyone is a dispatcher: the demo has no role switching.
	st = store.FixedRole(st, engine.RoleDispatcher)

	latencyMS, _ := strconv.Atoi(env("ACTION_LATENCY_MS", "1500"))
	failRate, _ := strconv.ParseFloat(env("NOTIFY_FAIL_RATE", "0"), 64)
	hub := syncer.NewHub(st)
	authn, err := authenticator()
	if err != nil {
		slog.Error("auth config", "err", err)
		os.Exit(1)
	}
	srv := &api.Server{
		Hub:            hub,
		Ledger:         &ledger.Service{Hub: hub, Latency: time.Duration(latencyMS) * time.Millisecond, NotifyFailRate: failRate},
		AllowedOrigins: strings.Split(env("ALLOWED_ORIGINS", "localhost:*,127.0.0.1:*"), ","),
		Auth:           authn,
		LANDiscovery:   env("LAN_DISCOVERY", "on") == "on",
	}
	if env("METRICS_EMF", "off") == "on" {
		go publishMetrics(ctx, srv, env("METRICS_NAMESPACE", "StateSync"), env("METRICS_SERVICE", "statesync"))
	}
	mux := srv.Routes()
	if dir := os.Getenv("STATIC_DIR"); dir != "" {
		mux.Handle("/", spa(dir))
	}

	httpSrv := &http.Server{Addr: env("ADDR", ":8080"), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(sctx)
	}()
	slog.Info("listening", "addr", httpSrv.Addr)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server", "err", err)
		os.Exit(1)
	}
}

// authenticator picks the sign-in mode from AUTH_MODE (demo | cognito).
func authenticator() (auth.Authenticator, error) {
	switch mode := env("AUTH_MODE", "demo"); mode {
	case "demo":
		slog.Warn("AUTH_MODE=demo: no sign-in; anyone with a ?user= link can open that session")
		return auth.Demo{}, nil
	case "cognito":
		c := &auth.Cognito{
			Region:     os.Getenv("COGNITO_REGION"),
			UserPoolID: os.Getenv("COGNITO_USER_POOL_ID"),
			ClientID:   os.Getenv("COGNITO_CLIENT_ID"),
			Domain:     os.Getenv("COGNITO_DOMAIN"),
		}
		if c.Region == "" || c.UserPoolID == "" || c.ClientID == "" || c.Domain == "" {
			return nil, errors.New("AUTH_MODE=cognito needs COGNITO_REGION, COGNITO_USER_POOL_ID, COGNITO_CLIENT_ID and COGNITO_DOMAIN")
		}
		slog.Info("sign-in with Amazon Cognito", "pool", c.UserPoolID)
		return c, nil
	default:
		return nil, errors.New("AUTH_MODE must be demo or cognito, got " + mode)
	}
}

// publishMetrics writes one CloudWatch Embedded Metric Format line a minute
// to stdout; the awslogs driver ships it and CloudWatch extracts the metrics.
func publishMetrics(ctx context.Context, srv *api.Server, namespace, service string) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	dims := map[string]string{"Service": service}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := srv.PublishMetrics(os.Stdout, namespace, dims, now); err != nil {
				slog.Error("publish metrics", "err", err)
			}
		}
	}
}

// spa serves the built React app, falling back to index.html for routes.
func spa(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if fi, err := os.Stat(p); err != nil || fi.IsDir() {
			if r.URL.Path != "/" {
				r.URL.Path = "/"
			}
		}
		if strings.HasSuffix(r.URL.Path, ".wasm") {
			w.Header().Set("Content-Type", "application/wasm")
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Content-hashed by Vite: a new build gets a new name.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// Fixed names (index.html, engine.wasm, wasm_exec.js, sw.js):
			// always check for a newer copy, so no device runs stale rules.
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})
}
