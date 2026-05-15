package faults

import "context"

// ApplyTimeout blocks until the context is cancelled, simulating a hung response.
// The caller is responsible for ensuring the context has a deadline.
func ApplyTimeout(ctx context.Context) {
	<-ctx.Done()
}
