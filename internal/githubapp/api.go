package githubapp

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxJSON = 1 << 20

func decode(b []byte, v any) bool {
	return json.Unmarshal(b, v, json.RejectUnknownMembers(true)) == nil
}

func jsonBody(r *http.Request) []byte {
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(params) > 1 || len(params) == 1 && !strings.EqualFold(params["charset"], "utf-8") || r.ContentLength > maxJSON {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxJSON+1))
	if err != nil || len(b) > maxJSON {
		return nil
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	return b
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$`)

func branch(name string) bool {
	if name == "HEAD" || !branchName.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".") || strings.HasPrefix(name, "refs/") {
		return false
	}
	for p := range strings.SplitSeq(name, "/") {
		if p == "" || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".lock") {
			return false
		}
	}
	return true
}

func positive(n string, max int) bool {
	i, err := strconv.Atoi(n)
	return err == nil && i > 0 && i <= max && strconv.Itoa(i) == n
}

func pagination(raw string) bool {
	q, err := url.ParseQuery(raw)
	if err != nil || strings.Contains(raw, "%") || strings.Count(raw, "&")+1 != len(q) {
		return false
	}
	for k, v := range q {
		if len(v) != 1 {
			return false
		}
		switch k {
		case "page":
			if !positive(v[0], 1_000_000) {
				return false
			}
		case "per_page":
			if !positive(v[0], 100) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (s *tokens) apiRoute(r *http.Request) operation {
	var deny operation
	if r.URL.Path == "/graphql" && r.Method == "POST" && r.URL.RawQuery == "" {
		return s.graphql(r)
	}
	p := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if len(p) < 3 || len(p) > 5 || p[0] != "repos" {
		return deny
	}
	repo := strings.ToLower(p[1] + "/" + p[2])
	if !slices.Contains(s.cfg.Repositories, repo) {
		return deny
	}
	if r.Method == "GET" && len(p) == 3 && r.URL.RawQuery == "" {
		return operation{repo, "metadata"}
	}
	if len(p) < 4 {
		return deny
	}
	perm := s.cfg.Permissions["pull_requests"]
	switch p[3] {
	case "issues":
		// Both REST issue endpoints can return PRs. A personal token
		// can see them even when the local policy omits pull_requests.
		if s.cfg.Auth != nil && perm == "" {
			return deny
		}
		perm = s.cfg.Permissions["issues"]
	case "pulls":
	default:
		return deny
	}
	if perm == "" {
		return deny
	}
	if r.Method == "GET" {
		if len(p) == 5 && (!positive(p[4], 2147483647) || r.URL.RawQuery != "") || r.URL.RawQuery != "" && !pagination(r.URL.RawQuery) {
			return deny
		}
		return operation{repo, p[3]}
	}
	if r.Method != "POST" || len(p) != 4 || p[3] != "pulls" || perm != "write" || r.URL.RawQuery != "" {
		return deny
	}
	var pr struct {
		Head  string `json:"head"`
		Base  string `json:"base"`
		Title string `json:"title"`
		Body  string `json:"body"`
		Draft bool   `json:"draft"`
	}
	if !decode(jsonBody(r), &pr) || !branch(pr.Head) || !branch(pr.Base) || pr.Title == "" {
		return deny
	}
	return operation{repo, "create"}
}

func (s *tokens) safeLinks(r *http.Request, op operation, header string) string {
	if header == "" || r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/issues") && !strings.HasSuffix(r.URL.Path, "/pulls") {
		return ""
	}
	// GitHub may canonicalize a named repository to its numeric ID.
	// Only rewrite links for this pinned repository and this collection.
	named := "<" + apiOrigin + r.URL.Path
	var numeric string
	for _, id := range s.pinned {
		if id.Name == op.repo {
			numeric = "<" + apiOrigin + "/repositories/" + strconv.FormatInt(id.ID, 10) + "/" + op.kind
			break
		}
	}
	if numeric == "" {
		return ""
	}
	var links []string
	for part := range strings.SplitSeq(header, ",") {
		raw, rel, ok := strings.Cut(strings.TrimSpace(part), ">; rel=")
		if !ok || !slices.Contains([]string{`"next"`, `"last"`, `"prev"`, `"first"`}, rel) {
			return ""
		}
		base, query, found := strings.Cut(raw, "?")
		if !found || (base != named && base != numeric) || !pagination(query) {
			return ""
		}
		links = append(links, named+"?"+query+">; rel="+rel)
	}
	return strings.Join(links, ", ")
}
