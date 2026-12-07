# Example: Saboteur in Go tests with Testcontainers

`checkout.go` is a tiny service that charges orders through a payment provider. It retries
`5xx` errors and, if the provider stays down, accepts the order and queues the payment.

`checkout_test.go` checks that behaviour with Saboteur between the service and a fake
payment provider:

```
checkout.Service ──> Saboteur container (8080) ──> fake provider (httptest.Server on the host)
                          ▲
                 test adds rules via the control API (8081)
```

- **retries transient 503**: a `503` rule on `POST /api/payment` with `expiry.after_faults: 2`
  fails the first two attempts; the third one is paid.
- **falls back when the provider is down**: a permanent `503` rule; the service gives up after
  three attempts and queues the payment. The provider is never reached.

Run (needs Docker):

```bash
go test -tags integration ./...
```

To test against an image built from this repository:

```bash
docker build -f ../../docker/Dockerfile -t saboteur:dev ../..
SABOTEUR_IMAGE=saboteur:dev go test -tags integration ./...
```
