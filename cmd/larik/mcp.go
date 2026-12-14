package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"larik/internal/config"
	"larik/internal/headless"
	"larik/internal/mcp"
)

const mcpUsage = `usage:
  larik mcp list [SERVER]               servers and their tools
  larik mcp describe SERVER TOOL        a tool's description and input schema
  larik mcp call SERVER TOOL [JSON|-]   call a tool (JSON arguments, or - to read them from stdin)
  larik mcp resources [SERVER]          resources the servers offer
  larik mcp read SERVER URI             read a resource`

// runMCP reaches MCP servers from a shell. Inside a Larik session it asks
// the session (see mcp.CallBridge); elsewhere it connects the approved
// servers itself.
func runMCP(args []string, stdin io.Reader, stdout io.Writer) error {
	req, err := parseMCPArgs(args, stdin)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	resp, viaBridge, err := mcp.CallBridge(ctx, req)
	if err != nil {
		return err
	}
	if !viaBridge {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		cfg, err := config.Load(cwd)
		if err != nil {
			return err
		}
		m := mcp.NewManager(cfg, version)
		defer m.Close()
		resp = m.Exec(ctx, req, filepath.Join(os.TempDir(), "larik-mcp-images"))
	}
	fmt.Fprintln(stdout, resp.Output)
	if resp.IsError {
		return headless.ErrReported{Msg: resp.Output}
	}
	return nil
}

func parseMCPArgs(args []string, stdin io.Reader) (mcp.Request, error) {
	if len(args) == 0 {
		return mcp.Request{}, fmt.Errorf("%s", mcpUsage)
	}
	req := mcp.Request{Action: args[0]}
	rest := args[1:]
	switch req.Action {
	case "list", "resources":
		if len(rest) > 1 {
			return req, fmt.Errorf("%s", mcpUsage)
		}
		if len(rest) == 1 {
			req.Server = rest[0]
		}
	case "describe", "read":
		if len(rest) != 2 {
			return req, fmt.Errorf("%s", mcpUsage)
		}
		req.Server, req.Tool = rest[0], rest[1]
	case "call":
		if len(rest) < 2 || len(rest) > 3 {
			return req, fmt.Errorf("%s", mcpUsage)
		}
		req.Server, req.Tool = rest[0], rest[1]
		raw := "{}"
		if len(rest) == 3 {
			raw = rest[2]
			if raw == "-" {
				b, err := io.ReadAll(io.LimitReader(stdin, 8<<20))
				if err != nil {
					return req, err
				}
				raw = string(b)
			}
		}
		raw = strings.TrimSpace(raw)
		if raw == "" {
			raw = "{}"
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return req, fmt.Errorf("arguments must be a JSON object: %v", err)
		}
		req.Arguments = json.RawMessage(raw)
	case "help", "-h", "--help":
		return req, fmt.Errorf("%s", mcpUsage)
	default:
		return req, fmt.Errorf("unknown mcp action %q\n%s", req.Action, mcpUsage)
	}
	return req, nil
}
