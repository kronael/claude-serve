package mcp

import (
	"context"
	"io"
	"log"
	"net"
	"os"
	"sync"

	"github.com/mark3labs/mcp-go/server"
)

// ServeUnixSocket accepts MCP clients on a unix-domain socket. Each accepted
// connection runs its own line-delimited JSON-RPC session.
func ServeUnixSocket(ctx context.Context, srv *server.MCPServer, path string) error {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ln.Close()
	defer os.Remove(path)

	var wg sync.WaitGroup
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				wg.Wait()
				return nil
			}
			return err
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			defer c.Close()
			stdio := server.NewStdioServer(srv)
			stdio.SetErrorLogger(log.New(io.Discard, "", 0))
			if err := stdio.Listen(ctx, c, c); err != nil && ctx.Err() == nil {
				log.Printf("mcp connection: %v", err)
			}
		}(conn)
	}
}
