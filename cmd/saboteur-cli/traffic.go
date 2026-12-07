package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vadimsemenykv/saboteur/client"
)

func runTraffic(e *env, cmd string, args []string) error {
	if cmd != "tail" {
		return usagef("unknown traffic command %q", cmd)
	}
	fs := newFlagSet("traffic tail")
	var faultsOnly bool
	fs.BoolVar(&faultsOnly, "faults-only", false, "show only requests that got a fault")
	if _, err := parseCommand(e, fs, args, 0, ""); err != nil {
		return err
	}

	enc := json.NewEncoder(e.stdout)
	err := e.client().StreamTraffic(e.ctx, func(t client.TrafficEntry) error {
		if faultsOnly && t.FaultApplied == nil {
			return nil
		}
		if e.json() {
			return enc.Encode(t) // one JSON object per line
		}
		_, err := fmt.Fprintln(e.stdout, trafficLine(t))
		return err
	})
	if errors.Is(err, context.Canceled) {
		return nil // Ctrl-C
	}
	return err
}
