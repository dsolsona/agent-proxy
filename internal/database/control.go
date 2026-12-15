// Package database manages one client's authenticated, resource-scoped listeners.
package database

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

type Manager struct {
	mu                sync.Mutex
	policy            *config.Postgres
	listen            netip.AddrPort
	peer              netip.Addr
	control, password string
	log               *slog.Logger
	active            map[string]*binding
	closed, started   bool
	failed            func()
	wg                sync.WaitGroup
}
type binding struct {
	net.Listener
	sessions  map[net.Conn]context.CancelFunc
	idle      *time.Timer
	leases    map[net.Conn]struct{}
	temporary bool
}

func read(ctx context.Context, source config.SecretSource) string {
	b, err := secrets.Resolve(ctx, source)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func Prepare(ctx context.Context, c config.Config, l *slog.Logger, failed func()) (*Manager, error) {
	p := c.Postgres
	m := &Manager{failed: failed, policy: p, listen: c.Listen, peer: c.Peer, control: read(ctx, p.Control), password: read(ctx, p.Password), log: l, active: make(map[string]*binding)}
	if !secrets.ValidBearer(m.control) || len(m.control) < 32 || len(m.password) < 32 || m.control == m.password {
		return nil, errors.New("require distinct local secrets of at least 32 bytes")
	}
	return m, nil
}

// Reserve holds every always-on socket without accepting sessions.
func (m *Manager) Reserve() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(m.policy.Resources)) {
		if m.policy.Resources[name].Always && m.open(name) == nil {
			return errors.New("always-on bind failed")
		}
	}
	return nil
}

func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.started {
		return
	}
	m.started = true
	for name, b := range m.active {
		m.wg.Go(func() { m.accept(name, b) })
	}
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || r.Host != m.listen.String() || r.Method != "POST" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+m.control)) != 1 {
		m.log.Warn("deny")
		w.WriteHeader(403)
		return
	}
	op, name, _ := strings.Cut(strings.TrimPrefix(r.RequestURI, "/"), "/")
	if op == "connections" && name == "" {
		var lines []string
		for n, b := range m.active {
			lines = append(lines, n+" "+b.Addr().String())
		}
		slices.Sort(lines)
		for _, s := range lines {
			fmt.Fprintln(w, s)
		}
		return
	}
	if op == "disconnect" && name == "" {
		if len(m.active) != 1 {
			w.WriteHeader(409)
			return
		}
		for n := range m.active {
			name = n
		}
	}
	if _, ok := m.policy.Resources[name]; !ok {
		m.log.Warn("deny")
		w.WriteHeader(403)
		return
	}
	switch op {
	case "lease":
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			w.WriteHeader(400)
			return
		}
		m.lease(w, r, name)
	case "connect":
		b := m.open(name)
		if b == nil {
			w.WriteHeader(503)
			return
		}
		b.temporary = false
		fmt.Fprintln(w, b.Addr().(*net.TCPAddr).Port)
	case "disconnect":
		if m.active[name] == nil {
			w.WriteHeader(404)
			return
		}
		m.drop(name)
	default:
		w.WriteHeader(403)
	}
}

// All listener and timer transitions are serialized under mu.
func (m *Manager) open(name string) *binding {
	if b := m.active[name]; b != nil {
		return b
	}
	r := m.policy.Resources[name]
	if r.Port == 0 {
		return nil
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(int(r.Port)))
	if err != nil {
		return nil
	}
	b := &binding{Listener: ln, leases: make(map[net.Conn]struct{}), sessions: make(map[net.Conn]context.CancelFunc)}
	m.active[name] = b
	m.schedule(name, b)
	m.log.Info("open", "resource", name)
	if m.started {
		m.wg.Go(func() { m.accept(name, b) })
	}
	return b
}

func (m *Manager) schedule(name string, b *binding) {
	if m.policy.Resources[name].Always || len(b.sessions) > 0 || len(b.leases) > 0 {
		return
	}
	if b.temporary {
		m.drop(name)
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(m.policy.Idle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active[name] == b && b.idle == timer && len(b.sessions) == 0 && len(b.leases) == 0 {
			m.drop(name)
		}
	})
	b.idle = timer
}

func (m *Manager) accept(name string, b *binding) {
	for {
		conn, err := b.Accept()
		if err != nil {
			m.mu.Lock()
			if m.active[name] == b && m.failed != nil {
				m.failed()
			}
			m.mu.Unlock()
			return
		}
		peer, err := netip.ParseAddrPort(conn.RemoteAddr().String())
		if err != nil || peer.Addr() != m.peer {
			conn.Close()
			m.log.Warn("deny", "reason", "peer", "resource", name)
			continue
		}
		m.mu.Lock()
		if m.active[name] != b || len(b.sessions) >= 64 {
			m.mu.Unlock()
			conn.Close()
			continue
		}
		if b.idle != nil {
			b.idle.Stop()
			b.idle = nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		b.sessions[conn] = cancel
		m.mu.Unlock()
		m.wg.Go(func() {
			m.session(ctx, conn, name)
			cancel()
			conn.Close()
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(b.sessions, conn)
			if m.active[name] == b {
				m.schedule(name, b)
			}
		})
	}
}

func (m *Manager) drop(name string) {
	b := m.active[name]
	delete(m.active, name)
	for c := range b.leases {
		c.Close()
	}
	b.Close()
	if b.idle != nil {
		b.idle.Stop()
	}
	for conn, cancel := range b.sessions {
		cancel()
		conn.Close()
	}
	m.log.Info("close", "resource", name)
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for name := range m.active {
		m.drop(name)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

// A lease owns one control connection until EOF, disconnect or shutdown.
// Read the socket directly: net/http can stop detecting a closed client
// after buffering a byte of a pipelined request. No second request is valid.
func (m *Manager) lease(w http.ResponseWriter, r *http.Request, name string) {
	existing := m.active[name] != nil
	b := m.open(name)
	if b == nil || len(b.leases) >= 64 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	conn, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		if !existing {
			m.drop(name)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	policy := m.policy.Resources[name]
	if !existing && !policy.Always {
		b.temporary = true
	}
	if b.idle != nil {
		b.idle.Stop()
		b.idle = nil
	}
	b.leases[conn] = struct{}{}
	m.mu.Unlock()
	defer func() {
		conn.Close()
		m.mu.Lock()
		delete(b.leases, conn)
		if m.active[name] == b {
			m.schedule(name, b)
		}
	}()
	stop := context.AfterFunc(r.Context(), func() { conn.Close() })
	defer stop()
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	// Database and role have already passed config.Name. The response is
	// delimited by EOF, so the client's response body holds the lease open.
	if _, err := fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\nAp-Port: %d\r\nAp-Database: %s\r\nAp-User: %s\r\n\r\n", policy.Port, policy.Database, policy.Role); err == nil {
		buf.ReadByte()
	}
}
