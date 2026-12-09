package providers

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeBalanceFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "model_balance.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write balance file: %v", err)
	}
	return path
}

func TestBalanceGateBlocksLowBalance(t *testing.T) {
	path := writeBalanceFile(t, `{
		"version": 1,
		"providers": {
			"deepseek": {"below": false, "last_balance_usd": 0.10},
			"moonshot": {"below": false, "last_balance_usd": 5.00},
			"openrouter": {"below": true, "last_balance_usd": 3.00}
		}
	}`)

	gate := NewBalanceGate(path, 0.5)
	if gate == nil {
		t.Fatal("gate must be enabled for a valid path and threshold")
	}

	if !gate.Blocked("deepseek") {
		t.Error("deepseek with $0.10 must be blocked")
	}
	if !gate.Blocked("OpenRouter") {
		t.Error("provider flagged below=true must be blocked regardless of case")
	}
	if gate.Blocked("moonshot") {
		t.Error("moonshot with $5.00 must not be blocked")
	}
	if gate.Blocked("unknown") {
		t.Error("unknown provider must not be blocked")
	}
}

func TestBalanceGateDisabled(t *testing.T) {
	if NewBalanceGate("", 0.5) != nil {
		t.Error("empty path must disable the gate")
	}
	if NewBalanceGate("/tmp/x.json", 0) != nil {
		t.Error("non-positive threshold must disable the gate")
	}

	var nilGate *BalanceGate
	if nilGate.Blocked("deepseek") {
		t.Error("nil gate must never block")
	}
}

func TestBalanceGateMissingFileDoesNotBlock(t *testing.T) {
	gate := NewBalanceGate(filepath.Join(t.TempDir(), "absent.json"), 0.5)
	if gate.Blocked("deepseek") {
		t.Error("missing balance file must not block providers")
	}
}

func TestClassify429InsufficientBalanceIsBilling(t *testing.T) {
	err := errors.New(`moonshot/kimi-k2.6: HTTP 429: {"error":{"message":"Your account is suspended due to insufficient balance"}}`)
	fe := ClassifyError(err, "moonshot", "kimi-k2.6")
	if fe == nil {
		t.Fatal("expected classified error")
	}
	if fe.Reason != FailoverBilling {
		t.Fatalf("reason = %s, want %s", fe.Reason, FailoverBilling)
	}
}
