// Package gateway owns the lifetime of a single trust boundary.
package gateway

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"agent-proxy/internal/cloud"
	"agent-proxy/internal/config"
	"agent-proxy/internal/database"
	"agent-proxy/internal/githubapp"
	"agent-proxy/internal/kube"
	"agent-proxy/internal/mcp"
	"agent-proxy/internal/proxy"
)

type endpoint struct {
	server   *http.Server
	log      *slog.Logger
	cleanup  func()
	listener net.Listener
	db       *database.Manager
}

// net/http drops hijacked sockets from Shutdown. Keep them until the
// owning handler returns, including CONNECT handshakes and kube upgrades.
type connections struct {
	mu       sync.Mutex
	stopping bool
	hijacked map[net.Conn]bool
	handlers sync.WaitGroup
}
type connKey struct{}

func (c *connections) state(conn net.Conn, state http.ConnState) {
	if state != http.StateHijacked {
		return
	}
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		abort(conn)
		return
	}
	c.hijacked[conn] = true
	c.mu.Unlock()
}

func (c *connections) guard(h http.Handler, peer netip.Addr, l *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		if c.stopping {
			c.mu.Unlock()
			w.WriteHeader(503)
			return
		}
		c.handlers.Add(1)
		c.mu.Unlock()
		defer c.handlers.Done()
		defer func() {
			conn := r.Context().Value(connKey{}).(net.Conn)
			c.mu.Lock()
			delete(c.hijacked, conn)
			c.mu.Unlock()
		}()
		addr, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || addr.Addr() != peer {
			l.Warn("deny", "reason", "peer")
			w.WriteHeader(403)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (c *connections) stop() {
	c.mu.Lock()
	c.stopping = true
	pending := c.hijacked
	c.hijacked = nil
	c.mu.Unlock()
	for conn := range pending {
		abort(conn)
	}
}

// Hijacked connections have no graceful HTTP shutdown. Avoid waiting for
// a stalled Kubernetes peer to read a TLS close notification.
func abort(conn net.Conn) {
	if secure, ok := conn.(*tls.Conn); ok {
		conn = secure.NetConn()
	}
	conn.Close()
}

func prepare(ctx context.Context, c config.Config, l *slog.Logger, failed func(), tr http.RoundTripper) (endpoint, error) {
	s := &http.Server{
		DisableGeneralOptionsHandler: true,
		Addr:                         c.Listen.String(),
		BaseContext:                  func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout:            10 * time.Second,
		ReadTimeout:                  2 * time.Minute,
		IdleTimeout:                  time.Minute,
		MaxHeaderBytes:               64 << 10,
		ErrorLog:                     log.New(io.Discard, "", 0),
	}
	e := endpoint{server: s}
	var err error
	switch {
	case c.GitHub != nil:
		l = l.With("mode", "github")
		s.Handler, err = githubapp.New(ctx, c, l, tr)
	case c.MCP != nil:
		l = l.With("mode", "mcp")
		s.Handler, err = mcp.New(ctx, c, l)
	case c.Cloud != nil:
		l = l.With("mode", "cloud")
		s.Handler, err = cloud.New(ctx, *c.Cloud, l)
	case c.Kube != nil:
		l = l.With("mode", "kube")
		s.TLSConfig, err = kube.ListenerTLS(ctx, *c.Kube)
		if err == nil {
			s.Handler, err = kube.New(c, l)
		}
	case c.Postgres != nil:
		l = l.With("mode", "postgres")
		e.db, err = database.Prepare(ctx, c, l, failed)
		s.Handler = e.db
	default:
		l = l.With("mode", "http")
		s.Handler = proxy.New(c, l)
	}
	if err != nil {
		return endpoint{}, err
	}
	e.log = l
	if closer, ok := s.Handler.(interface{ Close() }); ok && e.db == nil {
		e.cleanup = closer.Close
	}
	return e, nil
}

func Run(ctx context.Context, modes []config.Config, l *slog.Logger) error {
	return RunReady(ctx, modes, l, nil)
}

func RunReady(ctx context.Context, modes []config.Config, l *slog.Logger, ready func()) error {
	return supervise(ctx, modes, l, net.Listen, nil, ready)
}

func run(parent context.Context, modes []config.Config, l *slog.Logger, listen func(string, string) (net.Listener, error), tr http.RoundTripper) error {
	return supervise(parent, modes, l, listen, tr, nil)
}

func supervise(parent context.Context, modes []config.Config, l *slog.Logger, listen func(string, string) (net.Listener, error), tr http.RoundTripper, ready func()) error {
	if len(modes) == 0 {
		return errors.New("no listeners")
	}
	ctx, cancel := context.WithCancel(parent)
	l = l.With("worker", modes[0].Worker)
	var endpoints []endpoint
	var serving sync.WaitGroup
	conns := connections{hijacked: make(map[net.Conn]bool)}
	failed := make(chan struct{}, 1)
	failure := func() {
		select {
		case failed <- struct{}{}:
		default:
		}
	}
	defer func() {
		cancel()
		grace, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		conns.stop()
		var shutdown sync.WaitGroup
		for _, e := range endpoints {
			if e.listener != nil {
				e.listener.Close()
			}
			if e.db != nil {
				shutdown.Go(e.db.Close)
			}
			shutdown.Go(func() {
				if e.server.Shutdown(grace) != nil {
					e.server.Close()
				}
			})
		}
		serving.Wait()
		shutdown.Wait()
		conns.handlers.Wait()
		for _, e := range endpoints {
			if e.cleanup != nil {
				e.cleanup()
			}
		}
	}()
	for _, c := range modes {
		if ctx.Err() != nil {
			return nil
		}
		e, err := prepare(ctx, c, l, failure, tr)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		endpoints = append(endpoints, e)
	}
	for i := range endpoints {
		e := &endpoints[i]
		if ctx.Err() != nil {
			return nil
		}
		var err error
		e.listener, err = listen("tcp4", e.server.Addr)
		if err != nil {
			return errors.New("listener unavailable")
		}
		if e.db != nil {
			if err = e.db.Reserve(); err != nil {
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	for i, e := range endpoints {
		if e.db != nil {
			e.db.Start()
		}
		s := e.server
		s.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, conn)
		}
		s.ConnState = conns.state
		s.Handler = conns.guard(s.Handler, modes[i].Peer, e.log)
		serving.Go(func() {
			if s.TLSConfig != nil {
				s.ServeTLS(e.listener, "", "")
			} else {
				s.Serve(e.listener)
			}
			if ctx.Err() == nil {
				failure()
			}
		})
	}
	l.Info("ready", "listeners", len(endpoints))
	if ready != nil {
		ready()
	}
	select {
	case <-ctx.Done():
		return nil
	case <-failed:
		return errors.New("listener stopped unexpectedly")
	}
}
