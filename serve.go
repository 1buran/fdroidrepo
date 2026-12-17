package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// serveRepository serves the built repository over HTTP with the same read
// access the host enforces: Basic auth for a private repository, none for a
// public one. It is a pre-flight tool: the phone reaches it over
// `adb reverse tcp:8080 tcp:8080` and adds http://localhost:8080/repo before
// anything is published.
func serveRepository(ctx context.Context, addr, dir string, cfg *publishConfig, log *Logger) error {
	mux := http.NewServeMux()
	mux.Handle("/repo/", http.StripPrefix("/repo", http.FileServer(http.Dir(dir))))
	handler := http.Handler(mux)
	if !cfg.public() {
		handler = basicAuth(cfg, mux)
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	url := "http://localhost" + addr + "/repo"
	if cfg.public() {
		log.Success("serving the repository", "url", url, "access", "public")
	} else {
		log.Success("serving the repository", "url", url, "user", cfg.basicUser)
	}
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("failed to serve the repository: %w", err)
}

// basicAuth guards the local repository the way the host guards the published
// one, so the client is tested against the same behaviour.
func basicAuth(cfg *publishConfig, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(user), []byte(cfg.basicUser)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(cfg.basicPass)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+logComponent+`", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
