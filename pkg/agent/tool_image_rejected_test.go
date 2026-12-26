package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// textOnlyProvider calls the diagram tool twice and rejects any image.
type textOnlyProvider struct {
	refusal  string
	replies  int
	rejected int
}

func (p *textOnlyProvider) Chat(
	_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	if hasMediaRefs(messages) {
		p.rejected++
		return nil, errors.New(p.refusal)
	}
	p.replies++
	if p.replies <= 2 {
		return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: "call", Type: "function", Name: "create_diagram", Arguments: map[string]any{},
		}}}, nil
	}
	return &providers.LLMResponse{Content: "Here is the diagram."}, nil
}

func (p *textOnlyProvider) GetDefaultModel() string { return "text-only" }

func TestProcessMessage_ToolImageRejectedByModelKeepsTurnAlive(t *testing.T) {
	for _, refusal := range []string{
		"API request failed:\n  Status: 400\n  Body: unknown variant `image_url`, expected `text`",
		"API request failed:\n  Status: 422\n  Body: content must be a string",
		"model does not support image input",
	} {
		t.Run(refusal, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
				Workspace: dir, ModelName: "test-model", MaxTokens: 4096, MaxToolIterations: 10,
			}}}
			provider := &textOnlyProvider{refusal: refusal}
			al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
			store := media.NewFileMediaStore()
			al.SetMediaStore(store)
			path := filepath.Join(dir, "d.png")
			if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			ref, err := store.Store(path, media.MediaMeta{Filename: "d.png", ContentType: "image/png"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			al.RegisterTool(&diagramTool{png: ref, svg: ref})

			response, err := al.processMessage(context.Background(), testInboundMessage(bus.InboundMessage{
				Channel: "telegram", ChatID: "chat1", SenderID: "user1", Content: "draw a diagram",
			}))
			if err != nil || response != "Here is the diagram." {
				t.Fatalf("response = %q, error = %v", response, err)
			}
			if provider.rejected != 1 {
				t.Fatalf("model was offered images %d times, want 1", provider.rejected)
			}
		})
	}
}
