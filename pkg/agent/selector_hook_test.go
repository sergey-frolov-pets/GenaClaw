package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// selectorEnv — агент с тремя моделями у разных провайдеров и заглушка Decider.
type selectorEnv struct {
	al     *AgentLoop
	cfg    *config.Config
	mu     sync.Mutex
	choice string // что отвечает Decider: m1, m2
	conf   float64
	broken bool             // Decider отвечает 500
	down   map[string]bool  // какие модели отвечают 400
	calls  map[string]int   // вызовы по моделям; "decider" — сам Decider
	states []map[string]any // state запросов к Decider
}

func newSelectorEnv(t *testing.T, edit func(*config.Config)) *selectorEnv {
	t.Helper()
	env := &selectorEnv{conf: 0.9, choice: "m1", down: map[string]bool{}, calls: map[string]int{}}
	chat := func(name string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Model != name {
				t.Errorf("server %s got model %q", name, req.Model)
			}
			env.mu.Lock()
			env.calls[name]++
			down := env.down[name]
			env.mu.Unlock()
			if down {
				http.Error(w, `{"error":{"message":"unknown model"}}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"from %s"},"finish_reason":"stop"}]}`, name)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	decider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		env.mu.Lock()
		defer env.mu.Unlock()
		env.calls["decider"]++
		env.states = append(env.states, req.State)
		if env.broken {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"answers":{"model":{"choice":%q,"confidence":%v}},"usage":{"input_tokens":1}}`,
			env.choice, env.conf)
	}))
	t.Cleanup(decider.Close)

	t.Setenv("TEST_DECIDER_KEY", "key")
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	model := func(alias, provider, id string) *config.ModelConfig {
		return &config.ModelConfig{
			ModelName: alias, Model: provider + "/" + id, APIBase: chat(id),
			APIKeys: config.SimpleSecureStrings(alias + "-key"), Enabled: true,
		}
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Workspace: workspace, ModelName: "main", MaxTokens: 4096, MaxToolIterations: 3,
			Selector: &config.SelectorConfig{
				Enabled: true, APIKeyEnv: "TEST_DECIDER_KEY", APIBase: decider.URL,
				Models: []string{"flash"},
				Candidates: []config.SelectorCandidate{
					{Model: "cheap", UseFor: "simple"},
					{Model: "strong", UseFor: "complex"},
				},
			},
		}},
		ModelList: []*config.ModelConfig{
			model("main", "groq", "main-id"),
			model("cheap", "deepseek", "cheap-id"),
			model("strong", "ollama", "strong-id"),
		},
	}
	if edit != nil {
		edit(cfg)
	}
	provider, _, err := providers.CreateProvider(cfg)
	if err != nil {
		t.Fatal(err)
	}
	env.cfg = cfg
	env.al = NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	return env
}

func (e *selectorEnv) ask(t *testing.T, text, want string) {
	t.Helper()
	got := testHelper{al: e.al}.executeAndGetResponse(t, context.Background(), bus.InboundMessage{
		Channel: "telegram", SenderID: "user1", ChatID: "chat1", Content: text,
	})
	if got != want {
		t.Fatalf("ask(%q) = %q, want %q", text, got, want)
	}
}

func TestSelectorRoutesToChosenModelAndItsProvider(t *testing.T) {
	env := newSelectorEnv(t, nil)
	env.ask(t, "сколько планет в Солнечной системе?", "from cheap-id")
	env.choice = "m2"
	env.ask(t, "спроектируй распределённую очередь задач", "from strong-id")
	if env.calls["decider"] != 2 || env.calls["main-id"] != 0 {
		t.Errorf("calls = %v", env.calls)
	}
	if env.states[0]["previous_option"] != nil || env.states[1]["previous_option"] != "m1" {
		t.Errorf("states = %v", env.states)
	}
}

func TestSelectorShortFollowUpKeepsModel(t *testing.T) {
	env := newSelectorEnv(t, nil)
	env.choice = "m2"
	env.ask(t, "спроектируй распределённую очередь задач", "from strong-id")
	env.choice = "m1"
	env.ask(t, "а почему?", "from strong-id")
	if env.calls["decider"] != 1 {
		t.Errorf("decider calls = %d, want 1", env.calls["decider"])
	}
}

func TestSelectorFallsBackToAgentModel(t *testing.T) {
	t.Run("uncertain", func(t *testing.T) {
		env := newSelectorEnv(t, nil)
		env.conf = 0.1
		env.ask(t, "неоднозначный вопрос без контекста", "from main-id")
	})
	t.Run("decider down", func(t *testing.T) {
		env := newSelectorEnv(t, nil)
		env.broken = true
		env.ask(t, "сколько планет в Солнечной системе?", "from main-id")
	})
	t.Run("disabled", func(t *testing.T) {
		env := newSelectorEnv(t, func(c *config.Config) { c.Agents.Defaults.Selector.Enabled = false })
		env.ask(t, "сколько планет в Солнечной системе?", "from main-id")
		if env.calls["decider"] != 0 {
			t.Error("disabled selector must not call decider")
		}
	})
	t.Run("chosen model fails", func(t *testing.T) {
		env := newSelectorEnv(t, nil)
		env.down["cheap-id"] = true
		env.ask(t, "сколько планет в Солнечной системе?", "from main-id")
	})
	t.Run("one usable candidate", func(t *testing.T) {
		env := newSelectorEnv(t, func(c *config.Config) {
			c.Agents.Defaults.Selector.Candidates[1].Model = "missing"
		})
		env.ask(t, "сколько планет в Солнечной системе?", "from main-id")
		if env.calls["decider"] != 0 {
			t.Error("nothing to choose from, decider must not be called")
		}
	})
}

func TestSelectorQuotaUsesStrongestModel(t *testing.T) {
	env := newSelectorEnv(t, func(c *config.Config) { c.Agents.Defaults.Selector.DailyFreeCalls = 1 })
	env.ask(t, "сколько планет в Солнечной системе?", "from cheap-id")
	env.ask(t, "а сколько спутников у каждой из них?", "from strong-id")
}

func TestSelectorSettingsApplyWithoutRestart(t *testing.T) {
	env := newSelectorEnv(t, nil)
	first, err := env.al.getSelector()
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := env.al.getSelector(); again != first {
		t.Error("same settings must reuse the selector")
	}
	env.cfg.Agents.Defaults.Selector.MinConfidence = 0.5
	if changed, _ := env.al.getSelector(); changed == first {
		t.Error("changed settings must rebuild the selector")
	}
}

func TestResolveSelectorOptions(t *testing.T) {
	resolve := func(candidates []config.SelectorCandidate, modelNames ...string) []string {
		cfg := &config.Config{Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Selector: &config.SelectorConfig{Candidates: candidates},
		}}}
		for _, name := range modelNames {
			cfg.ModelList = append(cfg.ModelList, &config.ModelConfig{
				ModelName: name, Model: "openai/" + name, Enabled: true,
			})
		}
		var got []string
		for _, o := range resolveSelectorOptions(cfg) {
			chain := o.modelName + ":"
			for _, c := range o.candidates {
				chain += " " + c.Model
			}
			got = append(got, chain)
		}
		return got
	}
	for _, tc := range []struct {
		name       string
		candidates []config.SelectorCandidate
		models     []string
		want       []string
	}{
		{
			name:   "defaults",
			models: []string{"or-qwen-flash", "zai-glm-5.3", "zai-glm-5.4", "ds-pro"},
			want:   []string{"or-qwen-flash: or-qwen-flash", "zai-glm-5.3: zai-glm-5.3", "zai-glm-5.4: zai-glm-5.4 ds-pro"},
		},
		{
			name:   "missing primaries give way to fallbacks, equal ones merge",
			models: []string{"deepseek-flash", "ds-pro", "kimi-k2.6"},
			want:   []string{"deepseek-flash: deepseek-flash", "ds-pro: ds-pro kimi-k2.6"},
		},
		{
			name:       "decider cannot answer",
			candidates: []config.SelectorCandidate{{Model: "pplx-decider-flash-v1.3"}, {Model: "ds-pro"}},
			models:     []string{"pplx-decider-flash-v1.3", "ds-pro"},
			want:       []string{"ds-pro: ds-pro"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolve(tc.candidates, tc.models...); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
