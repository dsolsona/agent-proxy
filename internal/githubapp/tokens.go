// Package githubapp mediates Git and gh using verified host credentials.
package githubapp

import (
	"bytes"
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-proxy/internal/config"
	"agent-proxy/internal/secrets"
)

type identity struct {
	ID   int64  `json:"id"`
	Node string `json:"node_id"`
	Name string `json:"full_name"`
}

type tokens struct {
	lifetime     context.Context
	wg           sync.WaitGroup
	cfg          config.GitHub
	tr           http.RoundTripper
	now          func() time.Time
	mu           sync.Mutex
	pinned       map[string]identity
	account      int64
	value        string
	verifying    string // Personal candidate awaiting identity checks.
	renew, retry time.Time
	lastErr      error
	refreshing   chan struct{}
}

func (s *tokens) Token(ctx context.Context) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if s.lifetime != nil && s.lifetime.Err() != nil {
			return "", s.lifetime.Err()
		}
		s.mu.Lock()
		now := s.now()
		if now.Before(s.retry) {
			err := s.lastErr
			s.mu.Unlock()
			return "", err
		}
		if s.value != "" && now.Before(s.renew) {
			value := s.value
			s.mu.Unlock()
			return value, nil
		}
		if s.refreshing == nil {
			s.value = ""
			s.refreshing = make(chan struct{})
			s.wg.Go(func() { s.runRefresh(now) })
		}
		done := s.refreshing
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-done:
		}
	}
}

// A client owns its wait, while the gateway owns the bounded refresh.
// Only a failed grant lookup should start a cooldown for all clients.
func (s *tokens) runRefresh(now time.Time) {
	ctx, cancel := context.WithTimeout(cmp.Or(s.lifetime, context.Background()), 30*time.Second)
	defer cancel()
	err := s.refresh(ctx, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifying = ""
	if err != nil {
		s.lastErr = err
		s.retry = s.now().Add(30 * time.Second)
	}
	close(s.refreshing)
	s.refreshing = nil
}

func (s *tokens) invalidate(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A late 401 can arrive after /user succeeds but before the last
	// repository check. Never publish the rejected candidate in that case.
	if s.verifying == v {
		s.verifying = ""
	}
	if s.value == v {
		s.value = ""
		s.lastErr = errors.New("github token rejected")
		s.retry = s.now().Add(5 * time.Second)
	}
}

func sign(key *rsa.PrivateKey, id int64, now time.Time) (string, error) {
	enc := base64.RawURLEncoding.EncodeToString
	claims := fmt.Sprintf(`{"iss":"%d","iat":%d,"exp":%d}`, id, now.Unix()-60, now.Unix()+540)
	data := enc([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc([]byte(claims))
	hash := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		return "", errors.New("github.private_key signing failed")
	}
	return data + "." + enc(sig), nil
}

const apiOrigin = "https://api.github.com"

func (s *tokens) request(ctx context.Context, path, auth string, body []byte, result any) error {
	method, status, field := "GET", 200, "repositories"
	if path == "/user" {
		field = "account"
	}
	if body != nil {
		method, status, field = "POST", 201, "installation_id, permissions or repositories"
	}
	r, err := http.NewRequestWithContext(ctx, method, apiOrigin+path, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid github request")
	}
	r.Header.Set("Authorization", "Bearer "+auth)
	r.Header.Set("Accept", "application/vnd.github+json")
	r.Header.Set("Content-Type", "application/json")
	resp, err := s.tr.RoundTrip(r)
	if err != nil {
		return fmt.Errorf("github %s verification unavailable", field)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized && s.cfg.Auth != nil {
		s.invalidate(auth)
	}
	if resp.StatusCode != status {
		return fmt.Errorf("github %s verification failed (HTTP %d)", field, resp.StatusCode)
	}
	const maxResponse = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(b) > maxResponse || json.Unmarshal(b, result) != nil {
		return fmt.Errorf("invalid github %s response", field)
	}
	return nil
}

func (s *tokens) refresh(ctx context.Context, now time.Time) error {
	if s.cfg.Auth != nil {
		return s.personal(ctx)
	}
	key, err := secrets.Key(ctx, s.cfg.PrivateKey)
	if err != nil {
		return err
	}
	jwt, err := sign(key, s.cfg.AppID, now)
	if err != nil {
		return err
	}
	var names []string
	wanted := map[string]bool{}
	for _, repo := range s.cfg.Repositories {
		_, name, _ := strings.Cut(repo, "/")
		names = append(names, name)
		wanted[repo] = true
	}
	body, err := json.Marshal(map[string]any{"repositories": names, "permissions": s.cfg.Permissions})
	if err != nil {
		return errors.New("invalid github grant")
	}
	var grant struct {
		Selection   string            `json:"repository_selection"`
		Token       string            `json:"token"`
		Expires     time.Time         `json:"expires_at"`
		Permissions map[string]string `json:"permissions"`
	}
	path := "/app/installations/" + strconv.FormatInt(s.cfg.InstallationID, 10) + "/access_tokens"
	if err := s.request(ctx, path, jwt, body, &grant); err != nil {
		return err
	}
	if grant.Selection != "" && grant.Selection != "selected" {
		return errors.New("github.repositories requires a selected repository grant")
	}
	if grant.Permissions["metadata"] == "read" {
		delete(grant.Permissions, "metadata")
	}
	if !maps.Equal(grant.Permissions, s.cfg.Permissions) {
		return errors.New("github.permissions grant mismatch")
	}
	renew := grant.Expires.Add(-5 * time.Minute)
	if !secrets.ValidBearer(grant.Token) || !renew.After(now) {
		return errors.New("invalid github installation token or expiry")
	}
	ids := map[string]identity{}
	numbers := map[int64]bool{}
	mismatch := errors.New("github.repositories grant or identity mismatch")
	for page := 1; page <= 5 && len(wanted) > 0; page++ {
		var list struct {
			Total int        `json:"total_count"`
			Repos []identity `json:"repositories"`
		}
		if err := s.request(ctx, "/installation/repositories?per_page=100&page="+strconv.Itoa(page), grant.Token, nil, &list); err != nil {
			return err
		}
		if list.Total != len(names) || len(list.Repos) != min(100, len(wanted)) {
			return mismatch
		}
		for _, id := range list.Repos {
			id.Name = strings.ToLower(id.Name)
			if !wanted[id.Name] || id.ID <= 0 || numbers[id.ID] || id.Node == "" || ids[id.Node].ID != 0 {
				return mismatch
			}
			delete(wanted, id.Name)
			numbers[id.ID] = true
			ids[id.Node] = id
		}
	}
	if len(wanted) != 0 || !renew.After(s.now()) {
		return mismatch
	}
	return s.adopt(ctx, grant.Token, renew, 0, ids)
}

// A refresh never changes the original identity map. Route authorization
// can read it without locking after successful startup.
func (s *tokens) adopt(ctx context.Context, token string, renew time.Time, account int64, ids map[string]identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if account != 0 && s.verifying != token {
		return errors.New("github token rejected during verification")
	}
	if s.pinned != nil && (account != s.account || !maps.Equal(ids, s.pinned)) {
		return errors.New("github account or repository identity changed")
	}
	if s.pinned == nil {
		s.account = account
		s.pinned = ids
	}
	s.value = token
	s.renew = renew
	return nil
}
