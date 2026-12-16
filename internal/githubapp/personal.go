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
	if user.ID <= 0 || user.Login == "" || expected != nil && !strings.EqualFold(user.Login, *expected) || s.account != 0 && user.ID != s.account {
		return errors.New("github account identity mismatch")
	}
	ids := map[string]identity{}
	numbers := map[int64]bool{}
	for _, repo := range s.cfg.Repositories {
		var id identity
		if err := s.request(ctx, "/repos/"+repo, token, nil, &id); err != nil {
			return err
		}
		id.Name = strings.ToLower(id.Name)
		if id.Name != repo || id.ID <= 0 || numbers[id.ID] || id.Node == "" || ids[id.Node].ID != 0 {
			return errors.New("github repository identity mismatch")
		}
		numbers[id.ID] = true
		ids[id.Node] = id
	}
	return s.adopt(ctx, token, s.now().Add(5*time.Minute), user.ID, ids)
}
