// Package database manages one client's authenticated, resource-scoped listeners.
package database

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-proxy/internal/config"
)

type Manager struct {
	mu                sync.Mutex
	policy            *config.Postgres
	listen            netip.AddrPort
	control, password string
	log               *slog.Logger
	active            map[string]*binding
	closed            bool
	wg                sync.WaitGroup
}
type binding struct {
	net.Listener
	sessions map[net.Conn]context.CancelFunc
	idle     *time.Timer
}

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func New(c config.Config, l *slog.Logger) (*Manager, error) {
	p := c.Postgres
	m := &Manager{policy: p, listen: c.Listen, control: read(p.Control), password: read(p.Password), log: l, active: make(map[string]*binding)}
	if len(m.control) < 32 || len(m.password) < 32 || m.control == m.password {
		return nil, errors.New("require distinct local secrets of at least 32 bytes")
	}
	for name, r := range p.Resources {
		if r.Always {
			m.mu.Lock()
			b := m.open(name)
			m.mu.Unlock()
			if b == nil {
				m.Close()
				return nil, errors.New("always-on bind failed")
			}
		}
	}
	return m, nil
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || r.Host != m.listen.String() || r.Method != "POST" || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+m.control)) != 1 {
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
	case "connect":
		b := m.open(name)
		if b == nil {
			w.WriteHeader(503)
			return
		}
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
	lo, hi := int(m.policy.First), int(m.policy.Last)
	reserved := map[int]bool{int(m.listen.Port()): true}
	for _, other := range m.policy.Resources {
		reserved[int(other.Port)] = true
	}
	if r.Port != 0 {
		lo, hi = int(r.Port), int(r.Port)
	}
	for port := lo; port <= hi; port++ {
		if r.Port == 0 && reserved[port] {
			continue
		}
		ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			continue
		}
		b := &binding{Listener: ln, sessions: make(map[net.Conn]context.CancelFunc)}
		m.active[name] = b
		m.schedule(name, b)
		m.log.Info("open", "resource", name)
		m.wg.Go(func() { m.accept(name, b) })
		return b
	}
	return nil
}

func (m *Manager) schedule(name string, b *binding) {
	if m.policy.Resources[name].Always || len(b.sessions) > 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(m.policy.Idle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active[name] == b && b.idle == timer && len(b.sessions) == 0 {
			m.drop(name)
		}
	})
	b.idle = timer
}

func (m *Manager) accept(name string, b *binding) {
	for {
		conn, err := b.Accept()
		if err != nil {
			return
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
