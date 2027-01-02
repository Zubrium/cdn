package composition

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"sync"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
)

// healthComponent exposes only deployment health on the private HTTP address.
// Application readiness is installed after composition completes.
type healthComponent struct {
	config      appconfig.HTTPServerConfig
	core        *coreComponent
	mu          sync.RWMutex
	application interface{ Ready() bool }
	server      *http.Server
	listener    net.Listener
	failures    chan error
	serving     bool
}

func (c *healthComponent) Start(context.Context) error {
	listener, err := net.Listen("tcp", c.config.ListenAddress)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if id := os.Getenv("ZUBRIUM_BUILD_IDENTITY"); id != "" {
			w.Header().Set("X-Zubrium-Build-Identity", id)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		c.mu.RLock()
		app, serving := c.application, c.serving
		c.mu.RUnlock()
		if !serving || c.core == nil || !c.core.IsReady() || app == nil || !app.Ready() {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: c.config.ReadHeaderTimeout, ReadTimeout: c.config.ReadTimeout,
		WriteTimeout: c.config.WriteTimeout, IdleTimeout: c.config.IdleTimeout, MaxHeaderBytes: c.config.MaxHeaderBytes}
	c.mu.Lock()
	c.server, c.listener, c.serving, c.failures = server, listener, true, make(chan error, 1)
	c.mu.Unlock()
	go func() {
		err := server.Serve(listener)
		c.mu.Lock()
		c.serving = false
		c.mu.Unlock()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			c.failures <- err
		}
	}()
	return nil
}

func (c *healthComponent) setApplicationReadiness(app interface{ Ready() bool }) {
	c.mu.Lock()
	c.application = app
	c.mu.Unlock()
}
func (c *healthComponent) Ready(context.Context) error {
	if !c.IsReady() {
		return errors.New("health listener is unavailable")
	}
	return nil
}
func (c *healthComponent) IsReady() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.serving
}
func (c *healthComponent) Stop(ctx context.Context) error {
	c.mu.RLock()
	server := c.server
	c.mu.RUnlock()
	if server == nil {
		return nil
	}
	return server.Shutdown(ctx)
}
func (c *healthComponent) Errors() <-chan error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.failures == nil {
		return idleFailureStream()
	}
	return c.failures
}
func (c *healthComponent) Address() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.listener == nil {
		return ""
	}
	return c.listener.Addr().String()
}
