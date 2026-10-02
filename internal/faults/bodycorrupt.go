package faults

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// ApplyBodyCorrupt replaces resp.Body according to cfg.Mode
// (empty | random_bytes | json_invalid | truncate).
//
// cfg.Compressed controls gzip responses (Content-Encoding: gzip): "raw" (default)
// corrupts the bytes as sent, so a gzip body becomes broken gzip; "decoded" gunzips the
// body, corrupts the content and gzips it again. Content-Length always matches the new
// body.
func ApplyBodyCorrupt(resp *http.Response, cfg config.FaultConfig) {
	original := resp.Body
	defer original.Close()

	if cfg.Compressed == config.CompressedDecoded && isGzipEncoding(resp.Header.Get("Content-Encoding")) {
		raw, err := io.ReadAll(original)
		if err == nil {
			if decoded, err := gunzip(raw); err == nil {
				setBody(resp, gzipBytes(corrupt(decoded, cfg)))
				return
			}
		}
		// Not valid gzip: corrupt what was received.
		setBody(resp, corrupt(raw, cfg))
		return
	}

	var body []byte
	if cfg.Mode == "truncate" {
		body, _ = io.ReadAll(original)
	}
	setBody(resp, corrupt(body, cfg))
}

// corrupt returns the corrupted version of body. Only truncate looks at body.
func corrupt(body []byte, cfg config.FaultConfig) []byte {
	switch cfg.Mode {
	case "random_bytes":
		b := make([]byte, 512)
		rand.Read(b) //nolint:errcheck
		return b
	case "json_invalid":
		return []byte(`{invalid json`)
	case "truncate":
		if cfg.TruncateBytes > 0 && len(body) > cfg.TruncateBytes {
			return body[:cfg.TruncateBytes]
		}
		if cfg.TruncateBytes > 0 {
			return body
		}
		return []byte{}
	default: // empty
		return []byte{}
	}
}

// setBody replaces the response body and makes Content-Length match it.
func setBody(resp *http.Response, b []byte) {
	resp.Body = io.NopCloser(bytes.NewReader(b))
	resp.ContentLength = int64(len(b))
	resp.TransferEncoding = nil
	if resp.Header == nil {
		resp.Header = http.Header{}
	}
	resp.Header.Set("Content-Length", strconv.Itoa(len(b)))
}

func isGzipEncoding(ce string) bool {
	ce = strings.TrimSpace(ce)
	return strings.EqualFold(ce, "gzip") || strings.EqualFold(ce, "x-gzip")
}

func gunzip(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(b) //nolint:errcheck
	zw.Close()  //nolint:errcheck
	return buf.Bytes()
}
