// Command saboteur-cli manages a running Saboteur through its control API.
//
//	saboteur-cli rules list | get <id> | apply -f rules.yaml | enable <id> | disable <id> | delete <id> | reset
//	saboteur-cli rules add --path /api/pay --method POST --fault error --status 503 --pct 20
//	saboteur-cli scenarios list | activate <id> [--exclusive] | deactivate <id>
//	saboteur-cli traffic tail [--faults-only]
//
// The address and API key come from --addr/--api-key or SABOTEUR_ADDR/SABOTEUR_API_KEY.
// Exit codes: 0 success, 1 API or network error, 2 invalid arguments.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// version is set at build time: -ldflags "-X main.version=1.4.0".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
