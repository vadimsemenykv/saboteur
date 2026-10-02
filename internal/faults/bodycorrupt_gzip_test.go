package faults_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/faults"
)

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(s))
	zw.Close()
	return buf.Bytes()
}

func gunzipped(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("response is not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(out)
}

func gzipResp(body []byte) *http.Response {
	h := http.Header{}
	h.Set("Content-Encoding", "gzip")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	return &http.Response{Header: h, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

// checkLength asserts Content-Length (header and field) matches the new body.
func checkLength(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	if resp.ContentLength != int64(len(b)) {
		t.Errorf("ContentLength %d != body %d", resp.ContentLength, len(b))
	}
	if h := resp.Header.Get("Content-Length"); h != strconv.Itoa(len(b)) {
		t.Errorf("Content-Length header %q != body %d", h, len(b))
	}
	return b
}

const original = `{"items":[{"id":1},{"id":2}],"total":2}`

func TestBodyCorrupt_DecodedGzipRoundTrip(t *testing.T) {
	cases := []struct {
		mode, want string
		n          int
	}{
		{"truncate", original[:10], 10},
		{"json_invalid", `{invalid json`, 0},
		{"empty", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			resp := gzipResp(gzipped(t, original))
			faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: tc.mode, TruncateBytes: tc.n, Compressed: "decoded"})
			b := checkLength(t, resp)
			if got := gunzipped(t, b); got != tc.want {
				t.Errorf("decoded body: want %q, got %q", tc.want, got)
			}
			if resp.Header.Get("Content-Encoding") != "gzip" {
				t.Error("Content-Encoding must stay gzip")
			}
		})
	}
	t.Run("random_bytes", func(t *testing.T) {
		resp := gzipResp(gzipped(t, original))
		faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "random_bytes", Compressed: "decoded"})
		if got := gunzipped(t, checkLength(t, resp)); len(got) != 512 {
			t.Errorf("want 512 random decoded bytes, got %d", len(got))
		}
	})
}

func TestBodyCorrupt_RawGzipCorruptsCompressedBytes(t *testing.T) {
	compressed := gzipped(t, original)
	resp := gzipResp(compressed)
	faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "truncate", TruncateBytes: 10}) // compressed: "" = raw
	b := checkLength(t, resp)
	if !bytes.Equal(b, compressed[:10]) {
		t.Error("raw mode must truncate the compressed bytes")
	}
	if isValidGzip(b) {
		t.Error("raw truncation of gzip should leave broken gzip")
	}
}

func isValidGzip(b []byte) bool {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return false
	}
	_, err = io.ReadAll(zr)
	return err == nil
}

func TestBodyCorrupt_DecodedOnPlainOrBrokenBodyActsRaw(t *testing.T) {
	plain := makeResp("hello world")
	faults.ApplyBodyCorrupt(plain, config.FaultConfig{Mode: "truncate", TruncateBytes: 5, Compressed: "decoded"})
	if b := checkLength(t, plain); string(b) != "hello" {
		t.Errorf("plain body: want hello, got %q", b)
	}

	broken := gzipResp([]byte("not really gzip"))
	faults.ApplyBodyCorrupt(broken, config.FaultConfig{Mode: "truncate", TruncateBytes: 3, Compressed: "decoded"})
	if b := checkLength(t, broken); string(b) != "not" {
		t.Errorf("broken gzip: want raw truncation, got %q", b)
	}
}

func TestBodyCorrupt_ContentLengthAllModes(t *testing.T) {
	for _, compressed := range []string{"", "raw", "decoded"} {
		for _, mode := range []string{"empty", "random_bytes", "json_invalid", "truncate"} {
			resp := gzipResp(gzipped(t, original))
			faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: mode, TruncateBytes: 7, Compressed: compressed})
			t.Run(compressed+"/"+mode, func(t *testing.T) { checkLength(t, resp) })
		}
	}
}

func TestValidateFault_Compressed(t *testing.T) {
	for _, v := range []string{"", "raw", "decoded"} {
		if err := config.ValidateFault(config.FaultConfig{Type: "body_corrupt", Compressed: v}); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	if err := config.ValidateFault(config.FaultConfig{Type: "body_corrupt", Compressed: "zip"}); err == nil {
		t.Error("unknown compressed value must be rejected")
	}
}
