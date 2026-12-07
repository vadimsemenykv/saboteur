package rules

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/jsonpath"
)

// bodyMatcher is the compiled form of config.BodyMatch, built when the rule is stored.
type bodyMatcher struct {
	contains string
	re       *regexp.Regexp
	path     *jsonpath.Path
	equals   string
	invalid  bool // could not be compiled; never matches
}

func compileBody(b *config.BodyMatch) (*bodyMatcher, error) {
	if b == nil {
		return nil, nil
	}
	m := &bodyMatcher{contains: b.Contains}
	if b.Regex != "" {
		re, err := regexp.Compile(b.Regex)
		if err != nil {
			return nil, err
		}
		m.re = re
	}
	if b.JSON != nil {
		p, err := jsonpath.Parse(b.JSON.Path)
		if err != nil {
			return nil, err
		}
		m.path = &p
		m.equals = string(b.JSON.Equals)
	}
	return m, nil
}

// match reports whether the request body satisfies every condition.
func (m *bodyMatcher) match(b *requestBody) bool {
	if m.invalid {
		return false
	}
	data, ok := b.bytes()
	if !ok {
		return false
	}
	if m.contains != "" && !bytes.Contains(data, []byte(m.contains)) {
		return false
	}
	if m.re != nil && !m.re.Match(data) {
		return false
	}
	if m.path != nil {
		doc, ok := b.json()
		if !ok {
			return false
		}
		v, ok := m.path.Lookup(doc)
		if !ok {
			return false
		}
		s, ok := jsonpath.ScalarString(v)
		if !ok || s != m.equals {
			return false
		}
	}
	return true
}

// requestBody reads a request body at most once per request for body matching and puts
// the bytes back in front of the unread rest, so the upstream receives the body byte for
// byte.
type requestBody struct {
	req   *http.Request
	limit int64

	loaded bool
	data   []byte // decoded body used for matching
	ok     bool   // false if the body is over the limit or could not be read/decoded

	jsonLoaded bool
	doc        any
	jsonOK     bool
}

func newRequestBody(req *http.Request, limit int64) *requestBody {
	if limit <= 0 {
		limit = config.DefaultMaxMatchBodyBytes
	}
	return &requestBody{req: req, limit: limit}
}

// replayBody serves the already read prefix and then the rest of the original body.
type replayBody struct {
	io.Reader
	io.Closer
}

func (b *requestBody) bytes() ([]byte, bool) {
	if b.loaded {
		return b.data, b.ok
	}
	b.loaded = true
	r := b.req
	if r.Body == nil || r.Body == http.NoBody {
		b.ok = true
		return nil, true
	}
	if r.ContentLength > b.limit {
		return nil, false // too large: leave the body untouched
	}
	orig := r.Body
	prefix, err := io.ReadAll(io.LimitReader(orig, b.limit+1))
	r.Body = &replayBody{Reader: io.MultiReader(bytes.NewReader(prefix), orig), Closer: orig}
	if err != nil || int64(len(prefix)) > b.limit {
		return nil, false
	}
	data := prefix
	if isGzip(r.Header.Get("Content-Encoding")) {
		zr, err := gzip.NewReader(bytes.NewReader(prefix))
		if err != nil {
			return nil, false
		}
		dec, err := io.ReadAll(io.LimitReader(zr, b.limit+1))
		if err != nil || int64(len(dec)) > b.limit {
			return nil, false
		}
		data = dec
	}
	b.data, b.ok = data, true
	return data, true
}

// json decodes the body once. Only bodies with a JSON Content-Type (or none) count.
func (b *requestBody) json() (any, bool) {
	if b.jsonLoaded {
		return b.doc, b.jsonOK
	}
	b.jsonLoaded = true
	data, ok := b.bytes()
	if !ok || !isJSONContentType(b.req.Header.Get("Content-Type")) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF { // trailing data: not a single JSON value
		return nil, false
	}
	b.doc, b.jsonOK = v, true
	return v, true
}

func isGzip(contentEncoding string) bool {
	ce := strings.TrimSpace(contentEncoding)
	return strings.EqualFold(ce, "gzip") || strings.EqualFold(ce, "x-gzip")
}

func isJSONContentType(ct string) bool {
	if ct == "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mt == "application/json" || strings.HasSuffix(mt, "+json")
}
