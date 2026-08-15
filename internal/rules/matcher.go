package rules

import (
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// compiledRegexes caches compiled path regexes to avoid recompiling on every request.
var regexCache sync.Map // map[string]*regexp.Regexp

func getRegex(pattern string) (*regexp.Regexp, error) {
	if v, ok := regexCache.Load(pattern); ok {
		return v.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	regexCache.Store(pattern, re)
	return re, nil
}

// Match returns true if req satisfies all conditions in rule.Match, including
// match.body (the body is read up to 64 KiB and put back for the upstream).
// An invalid path_regex or body regex causes the rule to not match.
func Match(rule Rule, req *http.Request) bool {
	if !matchRequest(rule.Match, req) {
		return false
	}
	if rule.Match.Body == nil {
		return true
	}
	body, err := compileBody(rule.Match.Body)
	if err != nil {
		return false
	}
	return body.match(newRequestBody(req, 0))
}

// matchRequest checks the cheap conditions: path, methods, headers and query params.
func matchRequest(m config.MatchConfig, req *http.Request) bool {
	// Path matching — at most one of path/path_prefix/path_regex.
	switch {
	case m.Path != "":
		if req.URL.Path != m.Path {
			return false
		}
	case m.PathPrefix != "":
		if !strings.HasPrefix(req.URL.Path, m.PathPrefix) {
			return false
		}
	case m.PathRegex != "":
		re, err := getRegex(m.PathRegex)
		if err != nil {
			return false
		}
		if !re.MatchString(req.URL.Path) {
			return false
		}
	}

	// Method matching.
	if len(m.Methods) > 0 {
		matched := false
		for _, method := range m.Methods {
			if strings.EqualFold(req.Method, method) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	// Header matching — all listed headers must match.
	for k, v := range m.Headers {
		if req.Header.Get(k) != v {
			return false
		}
	}

	// Query param matching — all listed params must match.
	if len(m.QueryParams) > 0 {
		q := req.URL.Query()
		for k, v := range m.QueryParams {
			if q.Get(k) != v {
				return false
			}
		}
	}

	return true
}
