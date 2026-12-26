package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression: adding a "selector" section (context-selector / Decider) to
// agents.defaults must load cleanly. A binary built before the SelectorConfig
// struct existed rejects the config with "unknown field(s): agents.defaults.selector",
// which used to take the whole gateway down. These tests pin the contract on the
// current schema: any selector payload must parse, not crash LoadConfig.
func TestLoadConfig_SelectorSectionLoads(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	raw := `{
  "version": 3,
  "agents": {
    "defaults": {
      "model_name": "ds-pro",
      "selector": {
        "enabled": true,
        "models": ["deepseek/deepseek-chat-v4-free", "qwen/qwen3-coder:free"],
        "timeout_ms": 8000,
        "daily_free_calls": 900,
        "api_key_env": "OPENROUTER_API_KEY",
        "min_confidence": 0.4,
        "candidates": [
          {"model": "light", "use_for": "simple questions", "fallbacks": ["ds-pro"]},
          {"model": "ds-pro", "use_for": "programming"}
        ]
      }
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error: %v", err)
	}
	sc := cfg.Agents.Defaults.Selector
	if sc == nil {
		t.Fatal("agents.defaults.selector is nil, expected parsed SelectorConfig")
	}
	if !sc.Enabled {
		t.Fatal("selector.enabled should be true")
	}
	if sc.DailyFreeCalls != 900 {
		t.Fatalf("selector.daily_free_calls = %d, want 900", sc.DailyFreeCalls)
	}
	if sc.TimeoutMS != 8000 {
		t.Fatalf("selector.timeout_ms = %d, want 8000", sc.TimeoutMS)
	}
	if sc.APIKeyEnv != "OPENROUTER_API_KEY" {
		t.Fatalf("selector.api_key_env = %q, want OPENROUTER_API_KEY", sc.APIKeyEnv)
	}
	if sc.MinConfidence != 0.4 {
		t.Fatalf("selector.min_confidence = %v, want 0.4", sc.MinConfidence)
	}
	if len(sc.Candidates) != 2 || sc.Candidates[0].Model != "light" ||
		sc.Candidates[0].UseFor != "simple questions" || len(sc.Candidates[0].Fallbacks) != 1 {
		t.Fatalf("selector.candidates = %+v", sc.Candidates)
	}
	if len(sc.Models) != 2 || sc.Models[0] != "deepseek/deepseek-chat-v4-free" {
		t.Fatalf("selector.models = %v, want 2 models", sc.Models)
	}
}

// Minimal payload: an empty/disabled selector object must also parse (someone
// toggling the section off should not need to delete every field).
func TestLoadConfig_SelectorEmptyObjectLoads(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	raw := `{
  "version": 3,
  "agents": {
    "defaults": {
      "selector": {"enabled": false}
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig() error: %v", err)
	}
	if cfg.Agents.Defaults.Selector == nil {
		t.Fatal("agents.defaults.selector is nil, expected non-nil SelectorConfig")
	}
	if cfg.Agents.Defaults.Selector.Enabled {
		t.Fatal("selector.enabled should be false")
	}
}

// Typo inside the selector section must still be reported with a precise path
// (strict diagnostics stay on — we only want known fields accepted).
func TestLoadConfig_SelectorUnknownFieldReports(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	raw := `{
  "version": 3,
  "agents": {
    "defaults": {
      "selector": {"enabeled": true}
    }
  }
}`
	if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	_, err := LoadConfig(configPath)
	if err == nil {
		t.Fatal("expected unknown field error, got nil")
	}
	if !strings.Contains(err.Error(), "agents.defaults.selector.enabeled") {
		t.Fatalf("expected exact unknown field path, got %q", err.Error())
	}
}
