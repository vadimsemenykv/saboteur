package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/vadimsemenykv/saboteur/client"
)

// Exit codes.
const (
	exitOK    = 0
	exitAPI   = 1 // API or network error
	exitUsage = 2 // invalid arguments
)

const usage = `Usage: saboteur-cli [--addr URL] [--api-key KEY] [-o table|json] <command>

Rules:
  rules list
  rules get <id>
  rules add --fault TYPE [--id ID] [--path P | --path-prefix P] [--method M]...
            [--status N] [--body S] [--latency-ms N] [--pct N] [--priority N]
            [--expire-after DURATION] [--expire-faults N] [--expire-action disable|delete]
            [--description S] [--disabled]
  rules apply -f FILE        create or replace the rules (and scenarios) of a YAML/JSON file; - = stdin
  rules enable <id>
  rules disable <id>
  rules delete <id>
  rules reset                delete all runtime rules

Scenarios:
  scenarios list
  scenarios activate <id> [--exclusive]
  scenarios deactivate <id>

Traffic:
  traffic tail [--faults-only]   follow live traffic (Ctrl-C to stop)

Other:
  version

Global flags (anywhere on the command line):
  --addr URL       control API address (env SABOTEUR_ADDR, default http://localhost:8081)
  --api-key KEY    X-API-Key (env SABOTEUR_API_KEY, falls back to API_KEY)
  -o, --output     table (default) or json

Exit codes: 0 success, 1 API or network error, 2 invalid arguments.
`

// usageError marks invalid arguments (exit code 2).
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{fmt.Sprintf(format, a...)} }

// globals are the flags every command accepts.
type globals struct {
	addr   string
	apiKey string
	output string
}

func (g *globals) register(fs *flag.FlagSet) {
	fs.StringVar(&g.addr, "addr", g.addr, "control API address")
	fs.StringVar(&g.apiKey, "api-key", g.apiKey, "API key")
	fs.StringVar(&g.output, "o", g.output, "output: table or json")
	fs.StringVar(&g.output, "output", g.output, "output: table or json")
}

// env is the CLI's view of the process environment and streams.
type env struct {
	ctx    context.Context
	g      *globals
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func (e *env) json() bool { return e.g.output == "json" }

func (e *env) client() *client.Client {
	var opts []client.Option
	if e.g.apiKey != "" {
		opts = append(opts, client.WithAPIKey(e.g.apiKey))
	}
	// No overall timeout: traffic tail streams until cancelled.
	opts = append(opts, client.WithHTTPClient(&http.Client{}))
	return client.New(e.g.addr, opts...)
}

// run executes the CLI and returns the exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	g := &globals{
		addr:   getenv("SABOTEUR_ADDR"),
		apiKey: getenv("SABOTEUR_API_KEY"),
		output: "table",
	}
	if g.addr == "" {
		g.addr = "http://localhost:8081"
	}
	if g.apiKey == "" {
		g.apiKey = getenv("API_KEY") // convenient inside the Saboteur container (docker exec)
	}

	err := dispatch(&env{ctx: ctx, g: g, stdin: stdin, stdout: stdout, stderr: stderr}, args)
	var ue *usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, usage)
		return exitOK
	case errors.As(err, &ue):
		fmt.Fprintf(stderr, "saboteur-cli: %s\n\n%s", ue.msg, usage)
		return exitUsage
	default:
		fmt.Fprintf(stderr, "saboteur-cli: %v\n", err)
		return exitAPI
	}
}

func dispatch(e *env, args []string) error {
	// Leading global flags, then <group> <command>.
	fs := newFlagSet("saboteur-cli")
	e.g.register(fs)
	if err := fs.Parse(args); err != nil {
		return flagErr(err)
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return usagef("missing command")
	}
	group, rest := rest[0], rest[1:]
	if group == "help" {
		return flag.ErrHelp
	}
	if group == "version" {
		fmt.Fprintln(e.stdout, "saboteur-cli", version)
		return nil
	}
	if len(rest) == 0 {
		return usagef("missing %s command", group)
	}
	cmd, rest := rest[0], rest[1:]

	var err error
	switch group {
	case "rules":
		err = runRules(e, cmd, rest)
	case "scenarios":
		err = runScenarios(e, cmd, rest)
	case "traffic":
		err = runTraffic(e, cmd, rest)
	default:
		return usagef("unknown command %q", group)
	}
	return err
}

// validateGlobals is called after a command parsed its flags.
func (e *env) validateGlobals() error {
	if e.g.output != "table" && e.g.output != "json" {
		return usagef("-o must be table or json, got %q", e.g.output)
	}
	addr := e.g.addr
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	e.g.addr = strings.TrimRight(addr, "/")
	return nil
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func flagErr(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	return usagef("%v", err)
}

// parseCommand parses flags that may appear before, between or after positional
// arguments and checks the number of positional arguments.
func parseCommand(e *env, fs *flag.FlagSet, args []string, wantPos int, posName string) ([]string, error) {
	e.g.register(fs)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, flagErr(err)
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
	if len(pos) != wantPos {
		if wantPos == 0 {
			return nil, usagef("%s takes no arguments, got %q", fs.Name(), pos)
		}
		return nil, usagef("%s needs %s", fs.Name(), posName)
	}
	return pos, e.validateGlobals()
}
