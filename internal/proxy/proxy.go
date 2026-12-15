// Package proxy implements an explicit HTTP forward proxy for a single worker.
package proxy

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"agent-proxy/internal/config"
)

type Handler struct {
	cfg    config.Config
	log    *slog.Logger
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
}

func New(cfg config.Config, logger *slog.Logger) *Handler {
	d := &net.Dialer{Timeout: 10 * time.Second}
	return &Handler{cfg: cfg, log: logger, lookup: net.DefaultResolver.LookupNetIP, dial: d.DialContext}
}

func target(r *http.Request) (string, uint16, bool) {
	u := r.URL
	if u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Host == "" || strings.HasSuffix(u.Host, ":") || r.Header.Get("Upgrade") != "" {
		return "", 0, false
	}
	port := u.Port()
	if r.Method == http.MethodConnect {
		if r.RequestURI != u.Host || u.Scheme != "" || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			return "", 0, false
		}
	} else {
		if u.Scheme != "http" {
			return "", 0, false
		}
		if port == "" {
			port = "80"
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return name, uint16(n), err == nil && n > 0 && config.ValidHost(name)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || peer.Addr() != h.cfg.Peer {
		h.log.Warn("deny", "reason", "peer")
		http.Error(w, "forbidden", 403)
		return
	}
	name, port, ok := target(r)
	if !ok {
		h.log.Warn("deny", "reason", "invalid request")
		http.Error(w, "invalid proxy request", 400)
		return
	}
	audit := h.log.With("host", name, "port", port, "tunnel", r.Method == http.MethodConnect)
	if !h.cfg.HTTP.Allows(name, port) {
		audit.Warn("deny", "reason", "policy")
		http.Error(w, "forbidden", 403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(name); err == nil {
		ips = []netip.Addr{ip}
	} else {
		// Use an absolute DNS name so resolver search paths cannot change the target.
		ips, err = h.lookup(ctx, "ip4", name+".")
		if err != nil || len(ips) == 0 {
			audit.Warn("failed", "reason", "dns")
			http.Error(w, "resolution failed", 502)
			return
		}
	}
	for _, ip := range ips {
		if !h.cfg.HTTP.Public(ip.Unmap()) {
			audit.Warn("deny", "reason", "address")
			http.Error(w, "forbidden", 403)
			return
		}
	}
	cancel()
	audit.Info("allow")
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return h.dial(ctx, "tcp4", netip.AddrPortFrom(ips[0].Unmap(), port).String())
	}
	if r.Method == http.MethodConnect {
		upstream, err := dial(r.Context(), "", "")
		if err != nil {
			audit.Warn("failed", "reason", "dial")
			http.Error(w, "upstream unavailable", 502)
			return
		}
		defer upstream.Close()
		stop := context.AfterFunc(r.Context(), func() { upstream.Close() })
		defer stop()
		tunnel(w, upstream)
		return
	}
	// A request-local transport avoids reusing a connection across DNS decisions.
	transport := &http.Transport{DialContext: dial, DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 30 * time.Second}
	reverse := httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.Out.Host = req.In.URL.Host
			req.Out.Header.Del("Proxy-Authorization")
			req.Out.Header.Del("Proxy-Connection")
			req.Out.Header.Del("X-Real-IP")
			// Never forward proxy credentials in trailers either.
			req.Out.Trailer = nil
		},
		ErrorLog: log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			audit.Warn("failed", "reason", "http")
			http.Error(w, "upstream unavailable", 502)
		},
	}
	reverse.ServeHTTP(w, r)
}

func tunnel(w http.ResponseWriter, upstream net.Conn) {
	client, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	deadline := time.Now().Add(time.Hour)
	client.SetDeadline(deadline)
	upstream.SetDeadline(deadline)
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The HTTP parser may already have buffered the start of the TLS handshake.
		io.Copy(upstream, rw.Reader)
		upstream.Close()
	}()
	io.Copy(client, upstream)
	client.Close()
	<-done
}
