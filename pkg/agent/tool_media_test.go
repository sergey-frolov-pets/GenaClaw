package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/tools"
)

// diagramTool mimics an MCP diagram server: a PNG to show plus its SVG source.
type diagramTool struct {
	png, svg string
}

func (d *diagramTool) Name() string        { return "create_diagram" }
func (d *diagramTool) Description() string { return "renders a diagram" }
func (d *diagramTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func (d *diagramTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	return &tools.ToolResult{
		ForLLM:    "diagram source",
		Media:     []string{d.png, d.svg},
		UserMedia: []string{d.png},
	}
}

type diagramProvider struct {
	calls  int
	second []providers.Message
}

func (p *diagramProvider) Chat(
	_ context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	p.calls++
	if p.calls == 1 {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "call_1", Type: "function", Name: "create_diagram", Arguments: map[string]any{},
		}}}, nil
	}
	p.second = append([]providers.Message(nil), messages...)
	return &providers.LLMResponse{Content: "Here is the diagram."}, nil
}

func (p *diagramProvider) GetDefaultModel() string { return "diagram-model" }

func TestProcessMessage_ToolUserMediaShownWithoutEndingTurn(t *testing.T) {
	for _, tt := range []struct {
		channel   string
		wantMedia int
	}{
		{"pico", 1},
		{"telegram", 0},
	} {
		t.Run(tt.channel, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
				Workspace: dir, ModelName: "test-model", MaxTokens: 4096, MaxToolIterations: 10,
			}}}
			msgBus := bus.NewMessageBus()
			provider := &diagramProvider{}
			al := NewAgentLoop(cfg, msgBus, provider)
			store := media.NewFileMediaStore()
			al.SetMediaStore(store)
			ch := &fakeMediaChannel{fakeChannel: fakeChannel{id: "rid"}}
			al.SetChannelManager(newStartedTestChannelManager(t, msgBus, store, tt.channel, ch))

			save := func(name, mimeType string) string {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
					t.Fatal(err)
				}
				ref, err := store.Store(path, media.MediaMeta{Filename: name, ContentType: mimeType}, "test")
				if err != nil {
					t.Fatal(err)
				}
				return ref
			}
			png, svg := save("d.png", "image/png"), save("d.svg", "image/svg+xml")
			al.RegisterTool(&diagramTool{png: png, svg: svg})

			response, err := al.processMessage(context.Background(), testInboundMessage(bus.InboundMessage{
				Channel: tt.channel, ChatID: "chat1", SenderID: "user1", Content: "draw a diagram",
			}))
			if err != nil {
				t.Fatalf("processMessage() error = %v", err)
			}
			if response != "Here is the diagram." || provider.calls != 2 {
				t.Fatalf("turn must go on after the image: response %q, calls %d", response, provider.calls)
			}

			if len(ch.sentMedia) != tt.wantMedia {
				t.Fatalf("sent media = %d, want %d", len(ch.sentMedia), tt.wantMedia)
			}
			if tt.wantMedia > 0 {
				sent := ch.sentMedia[0]
				if len(sent.Parts) != 1 || sent.Parts[0].Ref != png || sent.Parts[0].Type != "image" {
					t.Fatalf("unexpected parts: %+v", sent.Parts)
				}
				if sent.Context.Raw["message_kind"] != "tool_media" {
					t.Fatalf("message_kind = %q", sent.Context.Raw["message_kind"])
				}
			}

			var toolText strings.Builder
			for _, msg := range provider.second {
				if msg.Role == "tool" {
					toolText.WriteString(msg.Content)
				}
				for _, item := range msg.Media {
					if strings.HasPrefix(item, "data:image/svg") {
						t.Fatal("SVG must not be sent to the model as an image")
					}
				}
			}
			if got := strings.Contains(toolText.String(), tools.ShownMediaLLMNote); got != (tt.wantMedia > 0) {
				t.Fatalf("shown note present = %v, tool text %q", got, toolText.String())
			}
		})
	}
}
