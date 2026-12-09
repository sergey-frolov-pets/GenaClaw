package providers

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"
)

// BalanceGate blocks providers whose last known balance is below a threshold.
//
// The balance file is written by the external model_balance_watch script
// (state/model_balance.json) and refreshed every few hours. Reading it here
// stops the gateway from burning turns (and retrying) on a provider that has
// already run out of money, before it answers with 402/429.
type BalanceGate struct {
	path      string
	threshold float64
	ttl       time.Duration

	mu      sync.Mutex
	loaded  time.Time
	blocked map[string]bool
	seen    bool
}

// NewBalanceGate creates a gate reading the given balance file.
// An empty path or a non-positive threshold disables the gate.
func NewBalanceGate(path string, threshold float64) *BalanceGate {
	if strings.TrimSpace(path) == "" || threshold <= 0 {
		return nil
	}
	return &BalanceGate{
		path:      path,
		threshold: threshold,
		ttl:       5 * time.Minute,
	}
}

// balanceFile is the subset of state/model_balance.json we care about.
type balanceFile struct {
	Providers map[string]struct {
		Below          bool    `json:"below"`
		LastBalanceUSD float64 `json:"last_balance_usd"`
	} `json:"providers"`
}

// Blocked reports whether the provider is marked as out of money.
// Unreadable or stale data never blocks: a missing file must not take the
// whole fallback chain down.
func (g *BalanceGate) Blocked(provider string) bool {
	if g == nil {
		return false
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return false
	}
	g.refresh()
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blocked[provider]
}

func (g *BalanceGate) refresh() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seen && time.Since(g.loaded) < g.ttl {
		return
	}
	g.seen = true
	g.loaded = time.Now()

	data, err := os.ReadFile(g.path)
	if err != nil {
		g.blocked = nil
		return
	}
	var f balanceFile
	if err := json.Unmarshal(data, &f); err != nil {
		g.blocked = nil
		return
	}
	blocked := make(map[string]bool, len(f.Providers))
	for name, entry := range f.Providers {
		if entry.Below || entry.LastBalanceUSD < g.threshold {
			blocked[strings.ToLower(name)] = true
		}
	}
	g.blocked = blocked
}
