package githubapp

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func validRequest(r *http.Request, host string) bool {
	if r.Host != host && r.Host != host+":443" || r.Proto != "HTTP/1.1" || !strings.HasPrefix(r.RequestURI, "/") || r.URL.IsAbs() || r.URL.Host != "" || r.URL.User != nil || r.URL.RawPath != "" || r.URL.Path != r.URL.EscapedPath() || r.URL.ForceQuery || len(r.Trailer) != 0 {
		return false
	}
	if r.Method == "GET" && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
		return false
	}
	for _, k := range []string{"Upgrade", "X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method", "Content-Encoding", "Trailer"} {
		if len(r.Header.Values(k)) > 0 {
			return false
		}
	}
	for _, k := range []string{"Content-Type", "Git-Protocol", "Accept", "X-GitHub-Api-Version", "If-None-Match", "If-Modified-Since", "User-Agent"} {
		if len(r.Header.Values(k)) > 1 {
			return false
		}
	}
	return true
}

func (g *gateway) forward(w http.ResponseWriter, r *http.Request, host string) {
	start := time.Now()
	var op operation
	status, decision, reason := 403, "deny", "unsupported"
	defer func() {
		g.log.Info(decision, "repository", op.repo, "operation", op.kind, "status", status, "duration", time.Since(start), "reason", reason)
	}()
	if validRequest(r, host) {
		if host == "github.com" {
			op = gitRoute(g.source.cfg, r)
		} else {
			op = g.source.apiRoute(r)
		}
	}
	if op.kind == "" {
		http.Error(w, "unsupported GitHub operation or repository", 403)
		return
	}
	token, err := g.source.Token(r.Context())
	if err != nil {
		status, reason = 502, "grant"
		http.Error(w, "GitHub grant unavailable", status)
		return
	}
	u := url.URL{Scheme: "https", Host: host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	out, err := http.NewRequestWithContext(r.Context(), r.Method, u.String(), r.Body)
	if err != nil {
		w.WriteHeader(403)
		return
	}
	out.ContentLength = r.ContentLength
	for _, key := range []string{"Content-Type", "Accept", "User-Agent", "If-None-Match", "If-Modified-Since", "X-GitHub-Api-Version", "Git-Protocol"} {
		if v := r.Header.Get(key); v != "" {
			out.Header.Set(key, v)
		}
	}
	if host == "github.com" {
		out.SetBasicAuth("x-access-token", token)
	} else {
		out.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := g.source.tr.RoundTrip(out)
	if err != nil {
		status, reason = 502, "transport"
		http.Error(w, "GitHub unavailable", status)
		return
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	if status >= 300 && status < 400 && status != 304 {
		status, reason = 403, "redirect"
		http.Error(w, "GitHub redirect denied", status)
		return
	}
	if status == 401 {
		g.source.invalidate(token)
	}
	for _, key := range []string{"X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset", "Retry-After", "ETag", "Last-Modified", "Content-Type", "Cache-Control"} {
		if v := resp.Header.Get(key); v != "" && !strings.Contains(v, token) {
			w.Header().Set(key, v)
		}
	}
	if status >= 400 {
		reason = "upstream"
		w.Header().Set("Content-Type", "text/plain")
		http.Error(w, "GitHub rejected request", status)
		return
	}
	if host == "api.github.com" {
		if links := safeLinks(r, resp.Header.Get("Link")); links != "" {
			w.Header().Set("Link", links)
		}
	}
	decision, reason = "allow", "ok"
	w.WriteHeader(status)
	if _, err = io.Copy(w, resp.Body); err != nil {
		reason = "stream"
		panic(http.ErrAbortHandler)
	}
}
