// Package usage tracks real LLM token spend per calendar day.
//
// Зачем. Стоимость LLM считалась «на глаз»: usage приходил от провайдера,
// уходил в события хода и терялся. Счётчик пишет фактические токены в
// state/usage_daily.json, чтобы дневной порог (agents.defaults.daily_token_limit)
// предупреждал о перерасходе до того, как провайдер ответит 402.
//
// Поведение сознательно мягкое: превышение только помечается (Exceeded) и
// пишется в лог вызывающим; ход не блокируется и не падает.
package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Snapshot is the on-disk daily state. Поля читает scripts/token_guard.py.
type Snapshot struct {
	Date             string `json:"date"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	// Cache accounting: sum of prompt_cache_hit_tokens / prompt_cache_miss_tokens
	// reported by the provider (DeepSeek, OpenAI). Zero when provider does not
	// report them; hit+miss should equal prompt_tokens in that case.
	PromptCacheHitTokens  int64 `json:"prompt_cache_hit_tokens,omitempty"`
	PromptCacheMissTokens int64 `json:"prompt_cache_miss_tokens,omitempty"`
	Limit            int64  `json:"limit"`
	Exceeded         bool   `json:"exceeded"`
	AlertedAt        string `json:"alerted_at,omitempty"`
}

// Meter accumulates token usage for one day and rotates at local midnight.
type Meter struct {
	path  string
	limit int64
	now   func() time.Time // заменяется в тестах

	mu     sync.Mutex
	snap   Snapshot
	loaded bool
}

// New returns a meter writing to path. Empty path or non-positive limit
// disables accounting: callers get nil and must check it.
func New(path string, limit int64) *Meter {
	if strings.TrimSpace(path) == "" || limit <= 0 {
		return nil
	}
	return &Meter{path: path, limit: limit, now: time.Now}
}

// Add records one LLM response. Returns the running daily total and whether
// the threshold is reached. Safe for concurrent use; nil receiver is a no-op.
func (m *Meter) Add(promptTokens, completionTokens int64) (int64, bool) {
	return m.AddDetailed(promptTokens, completionTokens, 0, 0)
}

// AddDetailed is Add with optional provider cache accounting
// (prompt_cache_hit_tokens / prompt_cache_miss_tokens from DeepSeek/OpenAI).
func (m *Meter) AddDetailed(promptTokens, completionTokens, cacheHitTokens, cacheMissTokens int64) (int64, bool) {
	if m == nil {
		return 0, false
	}
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	if cacheHitTokens < 0 {
		cacheHitTokens = 0
	}
	if cacheMissTokens < 0 {
		cacheMissTokens = 0
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()

	day := m.now().Format("2006-01-02")
	if m.snap.Date != day {
		// Новые сутки: счёт и флаг алерта начинаются с нуля.
		m.snap = Snapshot{Date: day}
	}
	m.snap.PromptTokens += promptTokens
	m.snap.CompletionTokens += completionTokens
	m.snap.TotalTokens += promptTokens + completionTokens
	m.snap.PromptCacheHitTokens += cacheHitTokens
	m.snap.PromptCacheMissTokens += cacheMissTokens
	m.snap.Limit = m.limit
	m.snap.Exceeded = m.snap.TotalTokens >= m.limit
	m.saveLocked()
	return m.snap.TotalTokens, m.snap.Exceeded
}

// Snapshot returns the current state, loading it from disk on first call.
func (m *Meter) Snapshot() Snapshot {
	if m == nil {
		return Snapshot{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	return m.snap
}

// MarkAlerted stamps the last alert time so the notifier can dedupe per day.
func (m *Meter) MarkAlerted() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	m.snap.AlertedAt = m.now().Format(time.RFC3339)
	m.saveLocked()
}

func (m *Meter) loadLocked() {
	if m.loaded {
		return
	}
	m.loaded = true
	m.snap = Snapshot{Date: m.now().Format("2006-01-02")}

	data, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return // битый файл не должен ломать ход: начинаем с нуля
	}
	m.snap = s
}

// saveLocked writes atomically (temp + rename), so a crash never leaves a
// half-written file. Ошибки записи намеренно проглатываются: учёт токенов
// не должен ломать ответ пользователю.
func (m *Meter) saveLocked() {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(m.snap, "", "  ")
	if err != nil {
		return
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, m.path)
}
