package providers

import "testing"

// Алиас: префикс perplexity/ должен резолвиться в провайдер openrouter,
// чтобы селекторные модели (perplexity/pplx-*) не падали в defaultProvider.
// Разделение vendor/model остаётся контрактом SplitModelProviderAndID;
// полный ID для запроса восстанавливается в resolveModelCandidate (pkg/agent).
func TestNormalizeProviderPerplexityAlias(t *testing.T) {
	if got := NormalizeProvider("perplexity"); got != "openrouter" {
		t.Fatalf("NormalizeProvider(perplexity) = %q, want openrouter", got)
	}
	provider, model := SplitModelProviderAndID("perplexity/pplx-decider-flash-v1.3:free", "zhipu")
	if provider != "openrouter" {
		t.Fatalf("provider = %q, want openrouter", provider)
	}
	// vendor-алиас: полный raw id сохраняется (OpenRouter ждёт vendor/model).
	if model != "perplexity/pplx-decider-flash-v1.3:free" {
		t.Fatalf("model = %q, want full vendor-prefixed id", model)
	}
	// штатный случай: provider/model без алиаса — остаток после первого "/".
	_, m2 := SplitModelProviderAndID("openrouter/deepseek/deepseek-v3.2", "zhipu")
	if m2 != "deepseek/deepseek-v3.2" {
		t.Fatalf("model = %q, want deepseek/deepseek-v3.2", m2)
	}
}
