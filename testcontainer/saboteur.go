// Package testcontainer starts Saboteur in a Docker container for Go tests, using
// testcontainers-go.
//
//	ctr, err := testcontainer.Run(ctx, testcontainer.WithUpstream(upstream.URL))
//	if err != nil { t.Fatal(err) }
//	defer ctr.Terminate(ctx)
//
//	proxyURL, _ := ctr.ProxyURL(ctx)   // point the service under test here
//	ctr.Client().CreateRule(ctx, client.Rule{...})
//
// The module has its own go.mod so that testcontainers-go is not a dependency of the
// main Saboteur module.
package testcontainer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/vadimsemenykv/saboteur/client"
)

// DefaultImage is the image Run starts unless WithImage is given.
const DefaultImage = "vadymsemeniuk/saboteur:latest"

const (
	proxyPort   = "8080/tcp"
	controlPort = "8081/tcp"
	// ConfigPath is where WithConfigFile puts the config file inside the container.
	ConfigPath = "/etc/saboteur/config.yaml"
)

// Option configures Run.
type Option func(*options)

type options struct {
	image      string
	upstream   string
	configFile string
	apiKey     string
}

// WithImage sets the Docker image, e.g. "vadymsemeniuk/saboteur:v1.2.0".
func WithImage(image string) Option {
	return func(o *options) { o.image = image }
}

// WithUpstream sets the upstream URL (UPSTREAM_URL). If the URL points to this machine
// (localhost, 127.0.0.1, ::1, 0.0.0.0), for example an httptest.Server, its port is
// exposed to the container with testcontainers-go host port access and the URL is
// rewritten to host.testcontainers.internal. The server must already be listening
// when Run is called.
func WithUpstream(upstreamURL string) Option {
	return func(o *options) { o.upstream = upstreamURL }
}

// WithConfigFile copies a YAML config file into the container (ConfigPath) and points
// CONFIG_PATH at it. The config must keep the default ports 8080 and 8081 and bind the
// control API to 0.0.0.0. WithUpstream, if also given, overrides proxy.upstream_url.
func WithConfigFile(path string) Option {
	return func(o *options) { o.configFile = path }
}

// WithAPIKey protects the control API with key (API_KEY); Client sends it.
func WithAPIKey(key string) Option {
	return func(o *options) { o.apiKey = key }
}

// Container is a running Saboteur container.
type Container struct {
	ctr        *testcontainers.DockerContainer
	controlURL string
	client     *client.Client
}

// Run starts Saboteur and waits until GET /health on port 8081 answers 200.
// Either WithUpstream or WithConfigFile is required.
func Run(ctx context.Context, opts ...Option) (*Container, error) {
	o := options{image: DefaultImage}
	for _, opt := range opts {
		opt(&o)
	}
	if o.upstream == "" && o.configFile == "" {
		return nil, errors.New("testcontainer: WithUpstream or WithConfigFile is required")
	}

	env := map[string]string{}
	customizers := []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(proxyPort, controlPort),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health").WithPort(controlPort).WithStartupTimeout(60 * time.Second),
		),
	}
	if o.upstream != "" {
		upstream, hostPort, err := containerUpstream(o.upstream)
		if err != nil {
			return nil, err
		}
		env["UPSTREAM_URL"] = upstream
		if hostPort > 0 {
			customizers = append(customizers, testcontainers.WithHostPortAccess(hostPort))
		}
	}
	if o.configFile != "" {
		customizers = append(customizers, testcontainers.WithFiles(testcontainers.ContainerFile{
			HostFilePath:      o.configFile,
			ContainerFilePath: ConfigPath,
			FileMode:          0o644,
		}))
		env["CONFIG_PATH"] = ConfigPath
	}
	if o.apiKey != "" {
		env["API_KEY"] = o.apiKey
	}
	customizers = append(customizers, testcontainers.WithEnv(env))

	ctr, err := testcontainers.Run(ctx, o.image, customizers...)
	if err != nil {
		if ctr != nil {
			_ = ctr.Terminate(context.Background())
		}
		return nil, fmt.Errorf("testcontainer: start %s: %w", o.image, err)
	}

	controlURL, err := ctr.PortEndpoint(ctx, controlPort, "http")
	if err != nil {
		_ = ctr.Terminate(context.Background())
		return nil, fmt.Errorf("testcontainer: control endpoint: %w", err)
	}
	var clientOpts []client.Option
	if o.apiKey != "" {
		clientOpts = append(clientOpts, client.WithAPIKey(o.apiKey))
	}
	return &Container{
		ctr:        ctr,
		controlURL: controlURL,
		client:     client.New(controlURL, clientOpts...),
	}, nil
}

// ProxyURL returns the address of the proxy port (8080) on the test host, e.g.
// "http://localhost:55001". Send the traffic of the service under test here.
func (c *Container) ProxyURL(ctx context.Context) (string, error) {
	return c.ctr.PortEndpoint(ctx, proxyPort, "http")
}

// ControlURL returns the address of the control API and web UI (8081) on the test host.
func (c *Container) ControlURL(ctx context.Context) (string, error) {
	return c.ctr.PortEndpoint(ctx, controlPort, "http")
}

// Client returns a control API client for this container (with the API key, if set).
func (c *Container) Client() *client.Client {
	return c.client
}

// Terminate stops and removes the container.
func (c *Container) Terminate(ctx context.Context) error {
	return c.ctr.Terminate(ctx)
}

// Testcontainer returns the underlying testcontainers-go container, for logs, exec and
// other advanced use.
func (c *Container) Testcontainer() *testcontainers.DockerContainer {
	return c.ctr
}

// containerUpstream rewrites an upstream URL on this machine to the address the
// container can reach through host port access and returns the host port to expose.
// Other URLs are returned unchanged with port 0.
func containerUpstream(raw string) (string, int, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", 0, fmt.Errorf("testcontainer: invalid upstream URL %q: %w", raw, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", 0, fmt.Errorf("testcontainer: upstream URL %q needs a scheme and host", raw)
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
	default:
		return raw, 0, nil
	}
	portStr := u.Port()
	if portStr == "" {
		if u.Scheme == "https" {
			portStr = "443"
		} else {
			portStr = "80"
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("testcontainer: invalid port in upstream URL %q", raw)
	}
	u.Host = net.JoinHostPort(testcontainers.HostInternal, portStr)
	return u.String(), port, nil
}
