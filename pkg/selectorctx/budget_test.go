package selectorctx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBudgetCounter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")

	b, err := loadBudget(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if b.Calls != 0 {
		t.Errorf("fresh budget calls = %d, want 0", b.Calls)
	}

	b.Record(132, 2)
	b.Record(10, 1)
	if err := b.SaveTo(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	b2, _ := loadBudget(path)
	if b2.Calls != 2 || b2.InputTokens != 142 || b2.OutputTokens != 3 {
		t.Errorf("after 2 records: %+v", b2)
	}
	if b2.Date != b.Date {
		t.Errorf("date mismatch")
	}
}

func TestBudgetDayRollover(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")

	b, _ := loadBudget(path)
	b.Record(1, 1)
	b.Date = "2000-01-01" // искусственно «вчера»
	_ = b.SaveTo(path)
	// SaveTo ставит today — имитируем «вчера» прямой записью
	raw, _ := json.Marshal(map[string]any{"date": "2000-01-01", "calls": 1, "input_tokens": 1, "output_tokens": 1})
	_ = os.WriteFile(path, raw, 0o600)

	b2, _ := loadBudget(path)
	if b2.Calls != 0 {
		t.Errorf("stale day not reset: calls = %d", b2.Calls)
	}
}

func TestQuotaCheck(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")
	b, _ := loadBudget(path)
	b.Calls = 899
	_ = b.SaveTo(path)

	exhausted, err := isQuotaExhausted(path, 900)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if exhausted {
		t.Error("899 < 900 → not exhausted")
	}

	b.Record(0, 0)
	_ = b.SaveTo(path)
	exhausted, _ = isQuotaExhausted(path, 900)
	if !exhausted {
		t.Error("900 >= 900 → exhausted")
	}
}

func TestUsageFileFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")
	b, _ := loadBudget(path)
	b.Record(5, 5)
	_ = b.SaveTo(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("usage.json not valid json: %v", err)
	}
	for _, k := range []string{"date", "calls", "input_tokens", "output_tokens"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing key %q in usage.json", k)
		}
	}
}
