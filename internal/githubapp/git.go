package githubapp

import (
	"net/http"
	"slices"
	"strings"

	"agent-proxy/internal/config"
)

type operation struct{ repo, kind string }

func gitRoute(c config.GitHub, r *http.Request) operation {
	var deny operation
	path := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if len(path) < 3 || len(path) > 4 || r.URL.ForceQuery {
		return deny
	}
	repo := strings.TrimSuffix(strings.ToLower(path[0]+"/"+path[1]), ".git")
	if !slices.Contains(c.Repositories, repo) || c.Permissions["contents"] == "" {
		return deny
	}
	var service string
	switch {
	case r.Method == "GET" && len(path) == 4 && path[2] == "info" && path[3] == "refs":
		var ok bool
		service, ok = strings.CutPrefix(r.URL.RawQuery, "service=")
		if !ok {
			return deny
		}
	case r.Method == "POST" && len(path) == 3 && r.URL.RawQuery == "":
		service = path[2]
		if r.Header.Get("Content-Type") != "application/x-"+service+"-request" {
			return deny
		}
	default:
		return deny
	}
	if service != "git-upload-pack" && (service != "git-receive-pack" || c.Permissions["contents"] != "write") {
		return deny
	}
	return operation{repo, service}
}
