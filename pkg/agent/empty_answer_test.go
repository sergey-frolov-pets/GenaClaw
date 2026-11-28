// PicoClaw - Ultra-lightweight personal AI agent

package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// emptySequenceProvider replays a fixed list of answers and counts calls.
// The last answer is repeated once the list is exhausted.
type emptySequenceProvider struct {
	answers []string
	calls   int
}

func (p *emptySequenceProvider) Chat(
	ctx context.Context,
	messages []providers.Message,
	tools []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	content := ""
	if len(p.answers) > 0 {
		idx := p.calls
		if idx >= len(p.answers) {
			idx = len(p.answers) - 1
		}
		content = p.answers[idx]
	}
	p.calls++
	return &providers.LLMResponse{
		Content:   content,
		ToolCalls: []providers.ToolCall{},
	}, nil
}

func (p *emptySequenceProvider) GetDefaultModel() string {
	return "empty-sequence-model"
}

func newEmptyAnswerTestLoop(t *testing.T, provider providers.LLMProvider) *AgentLoop {
	t.Helper()
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Workspace:         t.TempDir(),
				ModelName:         "test-model",
				MaxTokens:         4096,
				MaxToolIterations: 3,
			},
		},
	}
	return NewAgentLoop(cfg, bus.NewMessageBus(), provider)
}

func TestEmptyAnswerRetryRecoversText(t *testing.T) {
	provider := &emptySequenceProvider{answers: []string{"", "", "итог: всё сделано"}}
	al := newEmptyAnswerTestLoop(t, provider)

	response, err := al.processMessage(context.Background(), bus.InboundMessage{
		Channel:  "telegram",
		SenderID: "telegram:123",
		ChatID:   "chat-1",
		Content:  "проверь статус",
	})
	if err != nil {
		t.Fatalf("processMessage() error = %v", err)
	}
	if response != "итог: всё сделано" {
		t.Fatalf("response = %q, want recovered text", response)
	}
	if provider.calls != 3 {
		t.Fatalf("provider calls = %d, want 3 (1 turn + 2 retries)", provider.calls)
	}
}

func TestEmptyAnswerFallbackForLiveChat(t *testing.T) {
	provider := &emptySequenceProvider{answers: []string{""}}
	al := newEmptyAnswerTestLoop(t, provider)

	response, err := al.processMessage(context.Background(), bus.InboundMessage{
		Channel:  "telegram",
		SenderID: "telegram:123",
		ChatID:   "chat-1",
		Content:  "проверь статус",
	})
	if err != nil {
		t.Fatalf("processMessage() error = %v", err)
	}
	if !strings.Contains(response, "Не смог сформулировать ответ") {
		t.Fatalf("response = %q, want service fallback", response)
	}
	if provider.calls != 1+emptyAnswerMaxRetries {
		t.Fatalf("provider calls = %d, want %d", provider.calls, 1+emptyAnswerMaxRetries)
	}
}

func TestEmptyAnswerScheduledTurnStaysSilent(t *testing.T) {
	provider := &emptySequenceProvider{answers: []string{""}}
	al := newEmptyAnswerTestLoop(t, provider)

	response, err := al.ProcessDirectWithChannel(context.Background(), "checkin", "cron-silent", "vk", "chat1")
	if err != nil {
		t.Fatalf("ProcessDirectWithChannel error = %v", err)
	}
	if response != "" {
		t.Fatalf("cron response = %q, want empty", response)
	}
}
