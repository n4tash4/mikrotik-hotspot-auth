package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// The image is FROM scratch and has no /etc/ssl/certs or /usr/share/zoneinfo,
	// so these imports embed the CA roots and the time zone database.
	_ "golang.org/x/crypto/x509roots/fallback"
	_ "time/tzdata"

	"mikrotik-hotspot-auth/internal/certs"
	"mikrotik-hotspot-auth/internal/config"
	"mikrotik-hotspot-auth/internal/idp"
	"mikrotik-hotspot-auth/internal/notify"
	"mikrotik-hotspot-auth/internal/server"
	"mikrotik-hotspot-auth/internal/um"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		log.Error("startup", "err", err)
		os.Exit(1)
	}
	log.Info("starting hotspot-auth", "version", version, "domain", cfg.Domain, "tls", !cfg.TLSDisabled)

	providers := []*idp.Provider{
		idp.NewOIDC("google", "Google", "https://accounts.google.com",
			cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.BaseURL+"/callback"),
	}

	srv, err := server.New(cfg, providers,
		um.New(cfg.RouterURL, cfg.RouterUser, cfg.RouterPassword),
		notify.NewHA(cfg.HAWebhookURL), log)
	if err != nil {
		log.Error("startup", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				srv.Sweep()
			}
		}
	}()

	httpsSrv := &http.Server{
		Addr:              cfg.HTTPSAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	redirect := http.NewServeMux()
	redirect.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	redirect.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cfg.BaseURL+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           redirect,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errc := make(chan error, 2)
	go func() { errc <- listen(httpSrv, "http", false) }()

	if cfg.TLSDisabled {
		go func() { errc <- listen(httpsSrv, "https(plain, TLS_DISABLED)", false) }()
	} else {
		mgr := certs.NewManager(cfg.Domain, cfg.LEEmail, cfg.Staging, cfg.ACMEResolvers, cfg.DataDir, log)
		go mgr.Run(ctx)
		httpsSrv.TLSConfig = &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: mgr.GetCertificate,
		}
		go func() { errc <- listen(httpsSrv, "https", true) }()
	}

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errc:
		log.Error("listener failed", "err", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpsSrv.Shutdown(shutdownCtx)
	_ = httpSrv.Shutdown(shutdownCtx)
}

func listen(s *http.Server, name string, tlsOn bool) error {
	var err error
	if tlsOn {
		err = s.ListenAndServeTLS("", "")
	} else {
		err = s.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return errors.New(name + ": " + err.Error())
}
