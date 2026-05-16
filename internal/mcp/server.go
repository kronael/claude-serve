// Package mcp wires the session manager into an MCP server with streaming
// progress notifications. Transports: stdio, unix socket (TCP/SSE deferred).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/onvos/claude-serve/internal/claude"
	"github.com/onvos/claude-serve/internal/session"
	"github.com/onvos/claude-serve/internal/steer"
)

// NewServer builds an MCP server backed by the given session manager.
func NewServer(mgr *session.Manager) *server.MCPServer {
	s := server.NewMCPServer(
		"claude-serve",
		"0.1.0",
		server.WithToolCapabilities(true),
		server.WithLogging(),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.create",
			mcpgo.WithDescription("Spawn a new claude subprocess. Returns session_id."),
			mcpgo.WithString("model", mcpgo.Required(), mcpgo.Description("sonnet | opus | haiku")),
			mcpgo.WithString("cwd", mcpgo.Description("working directory; default: current")),
			mcpgo.WithString("session_id", mcpgo.Description("stable session id (uuid); generated if omitted")),
			mcpgo.WithString("resume", mcpgo.Description("resume an existing claude session id")),
			mcpgo.WithString("permission_mode", mcpgo.Description("bypassPermissions | acceptEdits | plan | auto | default | dontAsk")),
			mcpgo.WithString("mcp_config", mcpgo.Description("path to --mcp-config JSON")),
		),
		handleCreate(mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.list",
			mcpgo.WithDescription("List active session IDs."),
		),
		handleList(mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.close",
			mcpgo.WithDescription("Terminate a session."),
			mcpgo.WithString("session_id", mcpgo.Required()),
		),
		handleClose(mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.send",
			mcpgo.WithDescription("Send a user message; streams reply via notifications/progress. Returns final result on completion."),
			mcpgo.WithString("session_id", mcpgo.Required()),
			mcpgo.WithString("text", mcpgo.Required()),
		),
		handleSend(s, mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.interrupt",
			mcpgo.WithDescription("Interrupt the in-flight turn for a session."),
			mcpgo.WithString("session_id", mcpgo.Required()),
		),
		handleInterrupt(mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.set_model",
			mcpgo.WithDescription("Change the model on an active session."),
			mcpgo.WithString("session_id", mcpgo.Required()),
			mcpgo.WithString("model", mcpgo.Required()),
		),
		handleSetModel(mgr),
	)

	s.AddTool(
		mcpgo.NewTool(
			"session.set_permission_mode",
			mcpgo.WithDescription("Change the permission mode on an active session."),
			mcpgo.WithString("session_id", mcpgo.Required()),
			mcpgo.WithString("mode", mcpgo.Required()),
		),
		handleSetPermissionMode(mgr),
	)

	return s
}

// jsonResult marshals v as the tool-call result payload.
func jsonResult(v any) *mcpgo.CallToolResult {
	body, _ := json.Marshal(v)
	return mcpgo.NewToolResultText(string(body))
}

// withSession looks up a session by the `session_id` argument and forwards
// it to fn. Returns a structured error result if the session doesn't exist.
func withSession(
	mgr *session.Manager, req mcpgo.CallToolRequest,
	fn func(*session.Session) (*mcpgo.CallToolResult, error),
) (*mcpgo.CallToolResult, error) {
	id, err := req.RequireString("session_id")
	if err != nil {
		return nil, err
	}
	s, ok := mgr.Get(id)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("session %s not found", id)), nil
	}
	return fn(s)
}

func handleCreate(mgr *session.Manager) server.ToolHandlerFunc {
	return func(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		model, err := req.RequireString("model")
		if err != nil {
			return nil, err
		}
		s, err := mgr.Create(context.Background(), session.CreateOptions{
			Model:          model,
			Cwd:            req.GetString("cwd", ""),
			SessionID:      req.GetString("session_id", ""),
			Resume:         req.GetString("resume", ""),
			MCPConfig:      req.GetString("mcp_config", ""),
			PermissionMode: req.GetString("permission_mode", ""),
		})
		if err != nil {
			return mcpgo.NewToolResultError(err.Error()), nil
		}
		return jsonResult(map[string]string{"session_id": s.ID}), nil
	}
}

func handleList(mgr *session.Manager) server.ToolHandlerFunc {
	return func(_ context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return jsonResult(map[string][]string{"sessions": mgr.List()}), nil
	}
}

func handleClose(mgr *session.Manager) server.ToolHandlerFunc {
	return func(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		id, err := req.RequireString("session_id")
		if err != nil {
			return nil, err
		}
		if err := mgr.Close(id); err != nil {
			return mcpgo.NewToolResultError(err.Error()), nil
		}
		return jsonResult(map[string]bool{"closed": true}), nil
	}
}

func handleSend(srv *server.MCPServer, mgr *session.Manager) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		text, err := req.RequireString("text")
		if err != nil {
			return nil, err
		}
		return withSession(mgr, req, func(s *session.Session) (*mcpgo.CallToolResult, error) {
			var progressToken mcpgo.ProgressToken
			if req.Params.Meta != nil {
				progressToken = req.Params.Meta.ProgressToken
			}

			// MCP `notifications/cancelled` fires ctx.Done — the steerer
			// translates that into an Interrupt on the underlying session.
			st := steer.New(s, ctx)
			defer st.Stop()

			onEvent := func(evt claude.Event) {
				if st.Done() || progressToken == nil {
					return
				}
				_ = srv.SendNotificationToClient(ctx, "notifications/progress", map[string]any{
					"progressToken": progressToken,
					"data":          evt.Raw,
				})
			}

			result, err := s.Send(ctx, text, onEvent)
			if err != nil {
				return mcpgo.NewToolResultError(err.Error()), nil
			}
			return jsonResult(result.Raw), nil
		})
	}
}

func handleInterrupt(mgr *session.Manager) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return withSession(mgr, req, func(s *session.Session) (*mcpgo.CallToolResult, error) {
			resp, err := s.Interrupt(ctx)
			if err != nil {
				return mcpgo.NewToolResultError(err.Error()), nil
			}
			return jsonResult(resp), nil
		})
	}
}

func handleSetModel(mgr *session.Manager) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		model, err := req.RequireString("model")
		if err != nil {
			return nil, err
		}
		return withSession(mgr, req, func(s *session.Session) (*mcpgo.CallToolResult, error) {
			resp, err := s.Driver.SetModel(ctx, model)
			if err != nil {
				return mcpgo.NewToolResultError(err.Error()), nil
			}
			return jsonResult(resp), nil
		})
	}
}

func handleSetPermissionMode(mgr *session.Manager) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		mode, err := req.RequireString("mode")
		if err != nil {
			return nil, err
		}
		return withSession(mgr, req, func(s *session.Session) (*mcpgo.CallToolResult, error) {
			resp, err := s.Driver.SetPermissionMode(ctx, mode)
			if err != nil {
				return mcpgo.NewToolResultError(err.Error()), nil
			}
			return jsonResult(resp), nil
		})
	}
}
