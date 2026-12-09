# ===== Build stage =====
# Always run the build on the host platform (native speed); cross-compile for the target.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Version baked into the binaries (saboteur --version, GET /health, saboteur-cli version).
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /saboteur ./cmd/saboteur
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /saboteur-cli ./cmd/saboteur-cli

# ===== Final stage =====
FROM scratch

# Copy CA certificates for TLS upstream connections.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Copy binaries. saboteur-cli sits next to the server so `docker exec <container>
# saboteur-cli rules list` works ("/" is on PATH).
COPY --from=build /saboteur /saboteur
COPY --from=build /saboteur-cli /saboteur-cli
ENV PATH=/usr/local/bin:/usr/bin:/bin:/

# Non-root UID (nobody).
USER 65534

EXPOSE 8080 8081

ENTRYPOINT ["/saboteur"]
