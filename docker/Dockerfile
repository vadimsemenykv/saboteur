# ===== Build stage =====
FROM golang:1.26-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Version baked into the binary (saboteur --version, GET /health).
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /saboteur ./cmd/saboteur

# ===== Final stage =====
FROM scratch

# Copy CA certificates for TLS upstream connections.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Copy binary.
COPY --from=build /saboteur /saboteur

# Non-root UID (nobody).
USER 65534

EXPOSE 8080 8081

ENTRYPOINT ["/saboteur"]
