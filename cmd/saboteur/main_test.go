package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestVersionFlag builds the binary with -ldflags "-X main.version=..." and checks that
// --version prints it without needing UPSTREAM_URL or a config file.
func TestVersionFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "saboteur")
	build := exec.Command("go", "build", "-ldflags", "-X main.version=9.9.9-test", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	cmd := exec.Command(bin, "--version")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "UPSTREAM_URL=") && !strings.HasPrefix(kv, "CONFIG_PATH=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--version: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "saboteur 9.9.9-test" {
		t.Errorf("want %q, got %q", "saboteur 9.9.9-test", got)
	}
}
