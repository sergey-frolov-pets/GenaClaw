package pico

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func askBudget(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	if err := conn.WriteJSON(PicoMessage{Type: TypeBudgetGet, ID: "b-1"}); err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}
	resp := readTestPicoMessage(t, conn)
	if resp.Type != TypeBudgetGet || resp.ID != "b-1" {
		t.Fatalf("resp = %q/%q, want %q/b-1", resp.Type, resp.ID, TypeBudgetGet)
	}
	return resp.Payload
}

func TestBudgetGet_ReturnsBalancesAndActiveBlocks(t *testing.T) {
	workspace := t.TempDir()
	state := filepath.Join(workspace, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	files := map[string]string{
		"model_balance.json": `{"providers":{
			"moonshot":{"below":false,"last_balance_usd":5.25},
			"deepseek":{"below":true,"last_balance_usd":0},
			"never-read":{"below":false}}}`,
		"model_quota.json": `{"version":1,"entries":{
			"secret-identity":{"key":"secret-identity","model":"a/b:free","reason":"free_rate_limit","blocked_until":"` + until + `"},
			"old":{"key":"old","model":"old:free","blocked_until":"` + past + `"}}}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(state, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ch := newTestPicoChannelWithQuery(t)
	ch.SetWorkspace(workspace)
	conn, cleanup := dialTestPicoWS(t, ch, "sess-budget")
	defer cleanup()

	payload := askBudget(t, conn)
	raw, _ := json.Marshal(payload["providers"])
	want := `[{"balance_usd":0,"low":true,"provider":"deepseek"},{"balance_usd":5.25,"low":false,"provider":"moonshot"}]`
	if string(raw) != want {
		t.Fatalf("providers = %s, want %s", raw, want)
	}
	if at, _ := payload["updated_at"].(float64); at <= 0 {
		t.Fatalf("updated_at = %v, want file time", payload["updated_at"])
	}
	blocked, _ := payload["blocked"].([]any)
	if len(blocked) != 1 {
		t.Fatalf("blocked = %#v, want only the active one", blocked)
	}
	all, _ := json.Marshal(payload)
	if strings.Contains(string(all), "secret-identity") {
		t.Fatal("candidate identity must not leave the gateway")
	}
}

func TestBudgetGet_EmptyWithoutState(t *testing.T) {
	ch := newTestPicoChannelWithQuery(t)
	ch.SetWorkspace(t.TempDir())
	conn, cleanup := dialTestPicoWS(t, ch, "sess-budget-empty")
	defer cleanup()

	payload := askBudget(t, conn)
	for _, key := range []string{"providers", "blocked"} {
		if list, ok := payload[key].([]any); !ok || len(list) != 0 {
			t.Fatalf("%s = %#v, want empty list", key, payload[key])
		}
	}
}
