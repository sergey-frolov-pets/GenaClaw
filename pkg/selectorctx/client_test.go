package selectorctx

import "testing"

// Реальный JSON-образец ответа OpenRouter Decider (снят 2026-12-09).
const sampleResponse = `{
 "model": "perplexity/pplx-decider-flash-v1.3-20261112",
 "answers": {
  "needs_reasoning": {"type": "noul", "noul": 0.13315147657243956},
  "context_size": {
   "type": "score",
   "score": 0.1403761201497078,
   "legend": {"0": {"score": 0, "description": "тривиально"}, "1": {"score": 1, "description": "сложно"}},
   "probabilities": {"0": 0.8596238798502922, "1": 0.1403761201497078},
   "confidence": 0.7192477597005844
  }
 },
 "usage": {"input_tokens": 132, "output_tokens": 2, "cost": 0, "is_byok": false},
 "id": "gen-dec-1",
 "provider": "Perplexity"
}`

func TestParseResponse(t *testing.T) {
	resp, err := parseResponse([]byte(sampleResponse))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if resp.ContextScore < 0.13 || resp.ContextScore > 0.15 {
		t.Errorf("score = %v, want ~0.14", resp.ContextScore)
	}
	if resp.Confidence < 0.71 || resp.Confidence > 0.73 {
		t.Errorf("confidence = %v, want ~0.72", resp.Confidence)
	}
	if resp.ReasoningNoul < 0.12 || resp.ReasoningNoul > 0.14 {
		t.Errorf("noul = %v, want ~0.13", resp.ReasoningNoul)
	}
	if resp.InputTokens != 132 || resp.OutputTokens != 2 {
		t.Errorf("usage = %d/%d, want 132/2", resp.InputTokens, resp.OutputTokens)
	}
}

func TestParseResponseBad(t *testing.T) {
	if _, err := parseResponse([]byte("not json")); err == nil {
		t.Fatal("want error on garbage")
	}
	if _, err := parseResponse([]byte(`{"answers":{}}`)); err == nil {
		t.Fatal("want error on missing context_size")
	}
}

func TestParseConfidenceMissing(t *testing.T) {
	// 26B/другие модели могут не отдать confidence — не должно падать.
	b := []byte(`{"answers":{"needs_reasoning":{"noul":0.9},"context_size":{"score":0.8}},"usage":{"input_tokens":10,"output_tokens":1}}`)
	resp, err := parseResponse(b)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if resp.Confidence != 0 {
		t.Errorf("confidence = %v, want 0 when absent", resp.Confidence)
	}
}
