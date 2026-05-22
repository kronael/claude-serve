// Command claude-serve fronts the local `claude` CLI with three usable
// surfaces (MCP on stdio or unix socket; OpenAI- and Anthropic-compatible
// HTTP API). All backed by the same session manager driving claude over
// its bidirectional NDJSON protocol. Mid-stream client disconnect →
// Interrupt on the underlying session.
//
//	claude-serve                         # MCP on stdio (default)
//	claude-serve --socket=/tmp/cs.sock   # MCP on unix socket
//	claude-serve --http=:11435           # OpenAI + Anthropic HTTP API
//	claude-serve --socket=... --http=... # both at once
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/onvos/claude-serve/internal/httpapi"
	"github.com/onvos/claude-serve/internal/mcp"
	"github.com/onvos/claude-serve/internal/session"
)

func main() {
	socket := flag.String("socket", "", "unix socket path for MCP server")
	httpAddr := flag.String("http", "", "HTTP listen addr (e.g. :11435) for OpenAI + Anthropic API")
	idleTimeout := flag.Duration("idle-timeout", 30*time.Minute, "close HTTP-API sessions idle for at least this long")
	apiKey := flag.String("api-key", "", "require Bearer <key> on all HTTP endpoints except /health; empty = no auth")
	verbose := flag.Bool("v", false, "verbose logging")
	flag.Parse()

	mgr := session.NewManager()
	mgr.StartIdleSweep(*idleTimeout, time.Minute)
	defer mgr.CloseAll()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	mcpSrv := mcp.NewServer(mgr)

	httpSrv := startHTTP(mgr, *httpAddr, *verbose, *apiKey)
	mcpDone := startMCP(ctx, mcpSrv, *socket, *httpAddr != "")

	select {
	case <-ctx.Done():
	case err := <-mcpDone:
		if err != nil {
			log.Printf("mcp: %v", err)
		}
	}

	if httpSrv != nil {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
	}
}

// startHTTP returns nil if no HTTP listen addr was configured.
func startHTTP(mgr *session.Manager, addr string, verbose bool, apiKey string) *httpapi.Server {
	if addr == "" {
		return nil
	}
	srv := httpapi.New(mgr, addr, verbose, apiKey)
	go func() {
		fmt.Fprintf(os.Stderr, "claude-serve: HTTP listening on %s\n", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http: %v", err)
		}
	}()
	return srv
}

// startMCP picks the MCP transport based on flags:
//   - --socket set: unix socket
//   - --http set with no --socket: HTTP-only mode, no MCP
//   - neither: stdio (the default)
func startMCP(ctx context.Context, srv *server.MCPServer, socket string, httpEnabled bool) <-chan error {
	done := make(chan error, 1)
	switch {
	case socket != "":
		fmt.Fprintf(os.Stderr, "claude-serve: MCP listening on unix:%s\n", socket)
		go func() { done <- mcp.ServeUnixSocket(ctx, srv, socket) }()
	case httpEnabled:
		// HTTP-only mode: no MCP transport active. Block forever; the
		// outer select will exit on ctx.Done (signal). Returning a
		// ready channel here would race-shut-down main immediately.
	default:
		go func() { done <- server.ServeStdio(srv) }()
	}
	return done
}
