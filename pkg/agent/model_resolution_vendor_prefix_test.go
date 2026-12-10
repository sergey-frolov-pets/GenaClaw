package agent

import (
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
)

// Селекторные модели openrouter (perplexity/pplx-*) идут мимо model_list:
// кандидат должен сохранить полный vendor-prefixed id и провайдер openrouter.
func TestResolveModelCandidateOpenRouterVendorPrefix(t *testing.T) {
	cfg := &config.Config{} // пустой model_list — путь через ParseModelRef

	cand, ok := resolveModelCandidate(cfg, "zhipu", "perplexity/pplx-decider-flash-v1.3:free")
	if !ok {
		t.Fatal("expected candidate, got false")
	}
	if cand.Provider != "openrouter" {
		t.Fatalf("provider = %q, want openrouter", cand.Provider)
	}
	if cand.Model != "perplexity/pplx-decider-flash-v1.3:free" {
		t.Fatalf("model = %q, want full vendor-prefixed id", cand.Model)
	}
}
