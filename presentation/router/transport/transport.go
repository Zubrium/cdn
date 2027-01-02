package transport

import (
	"context"
	"errors"
	"fmt"
	"github.com/Zubrium/cdn/pkg/observability"
	routerhttp "github.com/Zubrium/cdn/presentation/router"
	"net"
	"net/http"
	"sync"
	"time"
)

type ServerConfig struct {
	Address           string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
	MaxInFlight       int
	RequestTimeout    time.Duration
	ShutdownTimeout   time.Duration
}

type PublicConfig struct {
	Server   ServerConfig
	Router   routerhttp.Config
	Observer *observability.Observer
	// PerRoute is supplied by composition from router.concurrency.http.per_route.
	// Its keys are static startup configuration, never visitor input.
	PerRoute PerRouteAdmission
}

type PublicServer struct {
	config    PublicConfig
	api       routerhttp.API
	readyFn   func() bool
	ingress   *ingressLimiter
	contracts *concurrencyContractPublisher
	mu        sync.RWMutex
	server    *http.Server
	listener  net.Listener
	done      chan struct{}
	failures  chan error
	ready     bool
}

func NewPublicServer(config PublicConfig, api routerhttp.API, ready func() bool) (*PublicServer, error) {
	if config.Server.Address == "" || api == nil || ready == nil {
		return nil, errors.New("public Router transport dependencies are incomplete")
	}
	routes, err := buildRouteAdmission(config.PerRoute, config.Server.MaxInFlight)
	if err != nil {
		return nil, err
	}
	ingress, err := newIngressLimiterWithRoutes(config.Server, config.Observer, "public-router", routes)
	if err != nil {
		return nil, err
	}
	publisher := newConcurrencyContractPublisher()
	publisher.publish(config.Observer, "public-router")
	return &PublicServer{config: config, api: api, readyFn: ready, ingress: ingress, contracts: publisher}, nil
}

func (s *PublicServer) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	handler, err := routerhttp.NewHandler(s.api, s.config.Router)
	if err != nil {
		return err
	}
	publicHandler := handler.PublicHTTPHandler()
	guarded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.IsReady() || !s.readyFn() {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			http.Error(w, "service temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		publicHandler.ServeHTTP(w, r)
	})
	var observed http.Handler = guarded
	if s.config.Observer != nil {
		observed = s.config.Observer.Handler(observability.Identity{
			ModuleKind: observability.ModuleKindPresentation, ModuleID: "public-router", ComponentID: "http-server",
		}, guarded)
	}
	observed = s.ingress.Wrap(observed)
	server := &http.Server{Handler: observed, ReadHeaderTimeout: s.config.Server.ReadHeaderTimeout,
		ReadTimeout: s.config.Server.ReadTimeout, WriteTimeout: s.config.Server.WriteTimeout,
		IdleTimeout: s.config.Server.IdleTimeout, MaxHeaderBytes: s.config.Server.MaxHeaderBytes}
	listener, err := net.Listen("tcp", s.config.Server.Address)
	if err != nil {
		return fmt.Errorf("listen on internal Router address: %w", err)
	}
	s.mu.Lock()
	s.server, s.listener, s.done, s.failures, s.ready = server, listener, make(chan struct{}), make(chan error, 1), true
	s.mu.Unlock()
	go func() {
		defer close(s.done)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.mu.Lock()
			s.ready = false
			s.mu.Unlock()
			select {
			case s.failures <- errors.New("public Router listener stopped unexpectedly"):
			default:
			}
		}
	}()
	return nil
}

func (s *PublicServer) Ready(context.Context) error {
	if !s.IsReady() {
		return errors.New("public Router listener is not initialized")
	}
	return nil
}

func (s *PublicServer) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	server, done := s.server, s.done
	s.ready = false
	s.mu.Unlock()
	if server == nil {
		return nil
	}
	ingressErr := s.ingress.Close(ctx)
	err := server.Shutdown(ctx)
	if err != nil {
		_ = server.Close()
	}
	select {
	case <-done:
	case <-ctx.Done():
		err = errors.Join(err, ctx.Err())
	}
	if closeErr := server.Close(); closeErr != nil && !errors.Is(closeErr, http.ErrServerClosed) {
		err = errors.Join(err, closeErr)
	}
	err = errors.Join(ingressErr, err)
	s.mu.Lock()
	s.server, s.listener, s.done = nil, nil, nil
	s.mu.Unlock()
	return err
}

func (s *PublicServer) IsReady() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ready && s.listener != nil
}

func (s *PublicServer) Errors() <-chan error {
	if s == nil {
		return closedErrors()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.failures == nil {
		return closedErrors()
	}
	return s.failures
}

func (s *PublicServer) Address() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

func closedErrors() <-chan error {
	channel := make(chan error)
	close(channel)
	return channel
}
