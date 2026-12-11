package providers

import "testing"

// Нативный провайдер perplexity (с 2026-12-11): NormalizeProvider не должен
// заворачивать его в openrouter — селектор ходит напрямую в
// api.perplexity.ai/v1/decisions. Старые openrouter-строки
// ("perplexity/pplx-*:free") остались в истории конфигов: SplitModelProviderAndID
// по-прежнему отдаёт vendor-префикс в model, но провайдер = perplexity.
func TestNormalizeProviderPerplexityNative(t *testing.T) {
	if got := NormalizeProvider("perplexity"); got != "perplexity" {
		t.Fatalf("NormalizeProvider(perplexity) = %q, want perplexity", got)
	}
	if got := NormalizeProvider("openrouter"); got != "openrouter" {
		t.Fatalf("NormalizeProvider(openrouter) = %q, want openrouter", got)
	}
}

func TestPerplexityProviderInCatalog(t *testing.T) {
	opt, ok := modelProviderOptionForName("perplexity")
	if !ok {
		t.Fatal("perplexity provider not found in catalog")
	}
	if opt.DefaultAPIBase != "https://api.perplexity.ai" {
		t.Fatalf("DefaultAPIBase = %q", opt.DefaultAPIBase)
	}
}
