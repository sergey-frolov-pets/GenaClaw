package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
)

// Minimal newline-delimited JSON-RPC MCP server used to verify process lifetime.
const fakeMCPServerPy = `
import json, sys

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        msg = json.loads(line)
    except Exception:
        continue
    method = msg.get("method")
    mid = msg.get("id")
    if mid is None:
        continue  # notification
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "protocolVersion": "2024-11-05",
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "fake", "version": "0.1"},
        }})
    elif method == "tools/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"tools": [{
            "name": "echo",
            "description": "echo",
            "inputSchema": {"type": "object", "properties": {}},
        }]}})
    elif method == "tools/call":
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "content": [{"type": "text", "text": "ok"}],
            "isError": False,
        }})
    else:
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
`

// TestStdioServerSurvivesInitContextCancel guards the fix in connectServer:
// the MCP child process must outlive the context that was used to create it.
// Before the fix exec.CommandContext(ctx) killed the server as soon as the
// reload handler returned and cancelled its request context.
func TestStdioServerSurvivesInitContextCancel(t *testing.T) {
	py := filepath.Join(t.TempDir(), "fake_mcp.py")
	if err := os.WriteFile(py, []byte(fakeMCPServerPy), 0o644); err != nil {
		t.Fatalf("write fake server: %v", err)
	}

	m := NewManager()
	defer func() { _ = m.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	if err := m.ConnectServer(ctx, "fake", config.MCPServerConfig{
		Enabled: true,
		Command: "python3",
		Args:    []string{py},
		Type:    "stdio",
	}); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Simulate the /reload handler returning: its request context is cancelled.
	cancel()
	time.Sleep(2 * time.Second)

	for i := 0; i < 3; i++ {
		if _, err := m.CallTool(context.Background(), "fake", "echo", map[string]any{}); err != nil {
			t.Fatalf("call #%d after init context cancel failed: %v", i+1, err)
		}
	}
}
