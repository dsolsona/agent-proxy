package githubapp

import (
	"context"
	"errors"
	"strings"
	"time"

	"agent-proxy/internal/secrets"
)

// Personal credentials have no installation grant. Verify identity and
// visibility only, leaving authorization to the local route checks.
func (s *tokens) personal(ctx context.Context) error {
	var raw []byte
	var err error
	if s.cfg.Auth.GH {
		raw, err = secrets.GitHubLogin(ctx)
	} else {
		raw, err = secrets.Resolve(ctx, s.cfg.Auth.Token)
	}
	if err != nil {
		return err
	}
	token := strings.TrimSuffix(string(raw), "\n")
	if !secrets.ValidBearer(token) {
		return errors.New("invalid github token")
	}
	s.mu.Lock()
	s.verifying = token
	s.mu.Unlock()
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := s.request(ctx, "/user", token, nil, &user); err != nil {
		return err
	}
	expected := s.cfg.ExpectedAccount
	if user.ID <= 0 || !secrets.ValidBearer(user.Login) || expected != nil && !strings.EqualFold(user.Login, *expected) || s.account != 0 && user.ID != s.account {
		return errors.New("github account identity mismatch")
	}
	ids := map[string]identity{}
	numbers := map[int64]bool{}
	for _, repo := range s.cfg.Repositories {
		var id identity
		if err := s.request(ctx, "/repos/"+repo, token, nil, &id); err != nil {
			return err
		}
		if !s.matchesRepo(repo, id) || numbers[id.ID] || ids[id.Node].ID != 0 {
			return errors.New("github repository identity mismatch")
		}
		id.Name = repo
		numbers[id.ID] = true
		ids[id.Node] = id
	}
	return s.adopt(ctx, token, s.now().Add(5*time.Minute), user.ID, ids)
}

// The initial grant fixes both IDs. A name can be reassigned while a
// personal token remains valid, including between discovery and a push.
func (s *tokens) matchesRepo(repo string, id identity) bool {
	// Reject non-ASCII case folds and bound the opaque node IDs retained
	// for the lifetime of the daemon, independently of the response limit.
	if id.ID <= 0 || len(id.Node) > 1024 || !secrets.ValidBearer(id.Node) || !secrets.ValidBearer(id.Name) || !strings.EqualFold(id.Name, repo) {
		return false
	}
	id.Name = repo
	return s.pinned == nil || s.pinned[id.Node] == id
}

func (s *tokens) verifyRepo(ctx context.Context, repo, token string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var id identity
	if err := s.request(ctx, "/repos/"+repo, token, nil, &id); err != nil {
		return false
	}
	if !s.matchesRepo(repo, id) {
		return false
	}
	// Another operation may have invalidated the token during this lookup.
	s.mu.Lock()
	defer s.mu.Unlock()
	return ctx.Err() == nil && s.value == token
}
