package pico

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
)

// providerBudget is the last known balance of one provider behind the gateway.
type providerBudget struct {
	Provider   string  `json:"provider"`
	BalanceUSD float64 `json:"balance_usd"`
	Low        bool    `json:"low"`
}

// blockedModel is a model the gateway does not call until its quota resets.
type blockedModel struct {
	Model        string `json:"model"`
	Reason       string `json:"reason,omitempty"`
	BlockedUntil int64  `json:"blocked_until"`
}

// SetWorkspace tells the channel where the gateway keeps its state files.
// Without it budget.get answers with empty lists.
func (c *PicoChannel) SetWorkspace(workspace string) {
	c.workspace = strings.TrimSpace(workspace)
}

// handleBudgetGet replies with the provider balances and quota blocks the
// gateway already keeps on disk. It never calls a provider and never sends keys.
func (c *PicoChannel) handleBudgetGet(pc *picoConn, msg PicoMessage) {
	payload := map[string]any{
		"providers": []providerBudget{},
		"blocked":   []blockedModel{},
	}
	if c.workspace != "" {
		state := filepath.Join(c.workspace, "state")
		budgets, updatedAt := readProviderBudgets(filepath.Join(state, "model_balance.json"))
		payload["providers"] = budgets
		if updatedAt > 0 {
			payload["updated_at"] = updatedAt
		}
		payload["blocked"] = readBlockedModels(filepath.Join(state, "model_quota.json"))
	}
	resp := newMessage(TypeBudgetGet, payload)
	resp.ID = msg.ID
	pc.writeJSON(resp)
}

// readProviderBudgets reads the file written by the external
// model_balance_watch script. The file time is the time of the last check.
func readProviderBudgets(path string) ([]providerBudget, int64) {
	out := []providerBudget{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out, 0
	}
	var file struct {
		Providers map[string]struct {
			Below      bool     `json:"below"`
			BalanceUSD *float64 `json:"last_balance_usd"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		logger.WarnCF("pico", "Unreadable provider balance state", map[string]any{"error": err.Error()})
		return out, 0
	}
	for name, entry := range file.Providers {
		// No number means the balance was never read: do not report it as zero.
		if entry.BalanceUSD == nil {
			continue
		}
		out = append(out, providerBudget{Provider: name, BalanceUSD: *entry.BalanceUSD, Low: entry.Below})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	var updatedAt int64
	if info, err := os.Stat(path); err == nil {
		updatedAt = info.ModTime().UnixMilli()
	}
	return out, updatedAt
}

func readBlockedModels(path string) []blockedModel {
	out := []blockedModel{}
	now := time.Now()
	for _, entry := range providers.NewQuotaStore(path).Snapshot() {
		if entry.Model == "" || !entry.BlockedUntil.After(now) {
			continue
		}
		out = append(out, blockedModel{
			Model:        entry.Model,
			Reason:       entry.Reason,
			BlockedUntil: entry.BlockedUntil.UnixMilli(),
		})
	}
	return out
}
