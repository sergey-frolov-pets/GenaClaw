package selectorctx

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// Budget — дневной счётчик бесплатных decider-вызовов.
// Файл: state/selector_usage.json (вне git — в state).
type Budget struct {
	Date         string `json:"date"`
	Calls        int    `json:"calls"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
}

func today() string { return time.Now().Format("2006-01-02") }

// loadBudget читает счётчик; чужой день → свежий нулевой.
func loadBudget(path string) (*Budget, error) {
	b := &Budget{Date: today()}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return b, nil
		}
		return b, fmt.Errorf("selector budget read: %w", err)
	}
	var saved Budget
	if err := json.Unmarshal(raw, &saved); err != nil {
		// битый файл → начинаем с нуля, не блокируем работу
		return b, nil
	}
	if saved.Date != today() {
		return b, nil // новый день — сброс
	}
	return &saved, nil
}

// Record увеличивает счётчики (не сохраняет — Save отдельно).
func (b *Budget) Record(in, out int) {
	b.Date = today()
	b.Calls++
	b.InputTokens += in
	b.OutputTokens += out
}

// SaveTo атомарно пишет файл.
func (b *Budget) SaveTo(path string) error {
	b.Date = today()
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// isQuotaExhausted — исчерпан ли дневной лимит бесплатных вызовов.
func isQuotaExhausted(path string, dailyLimit int) (bool, error) {
	if dailyLimit <= 0 {
		return false, nil // лимит выключен
	}
	b, err := loadBudget(path)
	if err != nil {
		return false, err
	}
	return b.Calls >= dailyLimit, nil
}
