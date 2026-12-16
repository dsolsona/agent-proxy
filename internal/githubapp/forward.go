package githubapp

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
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
	if v := r.Header.Get("Git-Protocol"); v != "" && v != "version=2" && v != "version=1" && v != "version=0" {
		return false
	}
	if r.Method == "GET" && (r.ContentLength != 0 || len(r.TransferEncoding) > 0) {
		return false
	}
	for _, k := range []string{"Upgrade", "X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method", "Trailer"} {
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
	// Only stock Git upload-pack negotiation uses compressed requests.
	// Stream the bytes intact, keeping JSON validation on unencoded bodies.
	if enc := r.Header.Values("Content-Encoding"); len(enc) > 0 && (host != "github.com" || op.kind != "git-upload-pack" || r.Method != "POST" || len(enc) != 1 || enc[0] != "gzip") {
		http.Error(w, "unsupported request encoding", 403)
		return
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
	// Metadata responses carry their own IDs. Check other personal
	// operations against a fresh, daemon-controlled lookup after authorization.
	personal := g.source.cfg.Auth != nil
	if personal && op.kind != "metadata" && !g.source.verifyRepo(r.Context(), op.repo, token) {
		status, reason = 502, "repository"
		http.Error(w, "GitHub repository unavailable", status)
		return
	}
	u := url.URL{Scheme: "https", Host: host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	out, err := http.NewRequestWithContext(r.Context(), r.Method, u.String(), r.Body)
	if err != nil {
		w.WriteHeader(403)
		return
	}
	out.ContentLength = r.ContentLength
	for _, key := range []string{"Content-Type", "Content-Encoding", "Accept", "User-Agent", "If-None-Match", "If-Modified-Since", "X-GitHub-Api-Version", "Git-Protocol"} {
		if v := r.Header.Get(key); v != "" {
			out.Header.Set(key, v)
		}
	}
	var basic string
	if host == "github.com" {
		out.SetBasicAuth("x-access-token", token)
		basic = strings.TrimPrefix(out.Header.Get("Authorization"), "Basic ")
	} else {
		// The reviewed API contract covers JSON, never a PR diff or patch.
		out.Header.Set("Accept", "application/vnd.github+json")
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
		if v := resp.Header.Get(key); v != "" && !strings.Contains(v, token) && (basic == "" || !strings.Contains(v, basic)) {
			w.Header().Set(key, v)
		}
	}
	if status >= 400 {
		reason = "upstream"
		w.Header().Set("Content-Type", "text/plain")
		http.Error(w, "GitHub rejected request", status)
		return
	}
	var body io.Reader = resp.Body
	if host == "api.github.com" && status != 304 {
		// GraphQL may return diagnostics with HTTP 200. Check the entire bounded
		// API response before committing any client-visible bytes.
		const maxResult = 16 << 20
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxResult+1))
		var envelope struct {
			Errors jsontext.Value `json:"errors"`
			Data   jsontext.Value `json:"data"`
		}
		badGraph := r.URL.Path == "/graphql" && (json.Unmarshal(b, &envelope) != nil || len(envelope.Errors) != 0 || envelope.Data.Kind() != '{')
		var id identity
		badRepo := personal && op.kind == "metadata" && (json.Unmarshal(b, &id) != nil || !g.source.matchesRepo(op.repo, id))
		if err != nil || len(b) > maxResult || badRepo || badGraph || !safeJSON(b, token) {
			status, reason = 502, "api_response"
			http.Error(w, "GitHub API response unavailable", status)
			return
		}
		body = bytes.NewReader(b)
		w.Header().Set("Content-Type", "application/json")
		if links := g.source.safeLinks(r, op, resp.Header.Get("Link")); links != "" {
			w.Header().Set("Link", links)
		}
	}
	decision, reason = "allow", "ok"
	w.WriteHeader(status)
	if basic != "" {
		err = copyGit(w, body, token, basic)
	} else {
		_, err = io.Copy(w, body)
	}
	if err != nil {
		reason = "stream"
		panic(http.ErrAbortHandler)
	}
}

// Keep enough trailing bytes to detect literal credential echoes across
// reads without buffering a whole pack or sending part of an echoed token.
func copyGit(w io.Writer, r io.Reader, token, basic string) error {
	keep := max(len(token), len(basic)) - 1
	buf := make([]byte, 32<<10+keep)
	pending := 0
	for {
		n, err := r.Read(buf[pending:])
		data := buf[:pending+n]
		if bytes.Contains(data, []byte(token)) || bytes.Contains(data, []byte(basic)) {
			return errors.New("github credential in response")
		}
		send := max(0, len(data)-keep)
		if err == io.EOF {
			send = len(data)
		}
		if send > 0 {
			if _, e := w.Write(data[:send]); e != nil {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		pending = copy(buf, data[send:])
	}
}

// Scan decoded strings (including member names) so JSON escapes cannot
// conceal a reflected credential. Require exactly one complete JSON value.
func safeJSON(b []byte, token string) bool {
	if bytes.Contains(b, []byte(token)) {
		return false
	}
	if !bytes.ContainsRune(b, '\\') {
		return jsontext.Value(b).IsValid()
	}
	d := jsontext.NewDecoder(bytes.NewBuffer(b))
	for {
		v, err := d.ReadToken()
		if err == io.EOF {
			_, count := d.StackIndex(0)
			return count == 1 && d.StackDepth() == 0
		}
		if err != nil || v.Kind() == '"' && strings.Contains(v.String(), token) {
			return false
		}
	}
}
