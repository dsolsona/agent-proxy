package githubapp

import (
	"agent-proxy/internal/config"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(t *testing.T) (config.GitHub, *rsa.PublicKey) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/app"
	if err = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}), 0600); err != nil {
		t.Fatal(err)
	}
	return config.GitHub{AppID: 12, InstallationID: 34, PrivateKey: config.KeySource{File: path}, Repositories: []string{"demo/project"}, Permissions: map[string]string{"contents": "write", "issues": "read", "pull_requests": "write"}}, &k.PublicKey
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func checkJWT(t *testing.T, r *http.Request, key *rsa.PublicKey, now time.Time) {
	t.Helper()
	p := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
	if len(p) != 3 {
		t.Fatal("missing JWT")
	}
	dec := base64.RawURLEncoding.DecodeString
	header, _ := dec(p[0])
	claims, _ := dec(p[1])
	signature, _ := dec(p[2])
	hash := sha256.Sum256([]byte(p[0] + "." + p[1]))
	var v struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
	}
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, hash[:], signature) != nil || string(header) != `{"alg":"RS256","typ":"JWT"}` || json.Unmarshal(claims, &v) != nil || v.Iss != "12" || v.Iat != now.Unix()-60 || v.Exp != now.Unix()+540 {
		t.Error("invalid App JWT")
	}
}
func TestTokens(t *testing.T) {
	cfg, key := fixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	var count atomic.Int32
	mode := ""
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.github.com" {
			t.Error("origin")
		}
		w := httptest.NewRecorder()
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /app/installations/34/access_tokens":
			count.Add(1)
			checkJWT(t, r, key, now)
			var body struct {
				Repositories []string          `json:"repositories"`
				Permissions  map[string]string `json:"permissions"`
			}
			if json.UnmarshalRead(r.Body, &body, json.RejectUnknownMembers(true)) != nil || strings.Join(body.Repositories, ",") != "project" || len(body.Permissions) != 3 || body.Permissions["contents"] != "write" {
				t.Error("grant scope")
			}
			expiry := now.Add(time.Hour)
			if mode == "expired" {
				expiry = now
			}
			perms := `"contents":"write","issues":"read","pull_requests":"write","metadata":"read"`
			if mode == "extra" {
				perms += `,"actions":"read"`
			}
			if mode == "less" {
				perms = `"contents":"read"`
			}
			if mode == "refused" {
				w.WriteHeader(403)
				fmt.Fprint(w, "sensitive")
				break
			}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"token":"test%d","expires_at":%q,"permissions":{%s}}`, count.Load(), expiry.Format(time.RFC3339), perms)
		case "GET /installation/repositories?per_page=100&page=1":
			if r.Header.Get("Authorization") != fmt.Sprintf("Bearer test%d", count.Load()) {
				t.Error("candidate")
			}
			id := 1
			name := "Demo/Project"
			if mode == "remap" {
				id = 2
			}
			if mode == "owner" {
				name = "other/project"
			}
			if mode == "missing" {
				fmt.Fprint(w, `{"total_count":0,"repositories":[]}`)
				break
			}
			fmt.Fprintf(w, `{"total_count":1,"repositories":[{"full_name":%q,"id":%d,"node_id":"R_1"}]}`, name, id)
		default:
			t.Error("unexpected route")
		}
		return w.Result(), nil
	})
	s := &tokens{cfg: cfg, tr: tr, now: func() time.Time { return now }}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if v, err := s.Token(t.Context()); err != nil || v != "test1" {
				t.Error("first token")
			}
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("concurrent mint")
	}
	now = now.Add(55 * time.Minute)
	if v, err := s.Token(t.Context()); err != nil || v != "test2" {
		t.Fatal("renewal")
	}
	s.invalidate("test1")
	if v, _ := s.Token(t.Context()); v != "test2" {
		t.Fatal("stale rejection")
	}
	s.invalidate("test2")
	for _, mode = range []string{"remap", "owner", "missing", "extra", "less", "refused", "expired"} {
		now = now.Add(time.Minute)
		if v, err := s.Token(t.Context()); err == nil || v != "" || strings.Contains(err.Error(), "sensitive") {
			t.Error(mode)
		}
		n := count.Load()
		s.Token(t.Context())
		if count.Load() != n {
			t.Error("retry storm")
		}
	}
}
