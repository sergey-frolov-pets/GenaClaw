package selectorctx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Стаб decider: по тексту вопроса отдаёт заранее заданный (score, conf),
// имитируя классификацию разной сложности.
func stubDeciderServer(byScore func(q string) (float64, float64)) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			State struct {
				UserQuestion string `json:"user_question"`
			} `json:"state"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "bad payload", http.StatusBadRequest)
			return
		}
		q := payload.State.UserQuestion
		score, conf := byScore(q)
		resp := map[string]any{
			"model": "stub",
			"answers": map[string]any{
				"needs_reasoning": map[string]any{"noul": 0.0},
				"context_size":    map[string]any{"score": score, "confidence": conf},
			},
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func decideViaStub(t *testing.T, byScore func(q string) (float64, float64), question string) *Decision {
	t.Helper()
	srv := stubDeciderServer(byScore)
	defer srv.Close()
	s := &Selector{
		client: &Client{APIKey: "test", BaseURL: srv.URL, Timeout: 3 * time.Second},
		path:   filepath.Join(t.TempDir(), "usage.json"),
	}
	d := s.DecideForQuestion(context.Background(), question)
	if d == nil {
		t.Fatalf("DecideForQuestion(%q) = nil, want decision", question)
	}
	return d
}

// Тест: несколько запросов разной сложности → правильные категории,
// модели, окна и reasoning.
func TestDecideForQuestion_VariousComplexity(t *testing.T) {
	cases := []struct {
		name     string
		question string
		score    float64
		conf     float64
		wantCat  Category
		wantRet  bool
		wantWin  int
	}{
		{"simple-fact", "какая сейчас погода в Москве?", 0.10, 0.9, CatSimple, false, 4096},
		{"simple-frac-boundary", "сколько будет 2+2?", 0.249, 0.9, CatSimple, false, 4096},
		{"medium", "сравни вклады в двух банках и скажи, где выгоднее", 0.50, 0.85, CatMedium, false, 16384},
		{"complex", "спроектируй архитектуру распределённой системы с шардированием", 0.90, 0.8, CatComplex, false, 0},
		{"complex-lowconf", "разбери сложный инцидент в продакшене и предложи фикс", 0.85, 0.3, CatComplex, true, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := tc.question
			score, conf := tc.score, tc.conf
			d := decideViaStub(t, func(string) (float64, float64) { return score, conf }, q)

			if d.Category != tc.wantCat {
				t.Errorf("category = %q, want %q", d.Category, tc.wantCat)
			}
			if d.Reasoning != (tc.wantCat == CatComplex) {
				t.Errorf("reasoning = %v, want %v", d.Reasoning, tc.wantCat == CatComplex)
			}
			if d.WindowTokens != tc.wantWin {
				t.Errorf("window = %d, want %d", d.WindowTokens, tc.wantWin)
			}
			if d.RetryWithBackup != tc.wantRet {
				t.Errorf("retry = %v, want %v", d.RetryWithBackup, tc.wantRet)
			}
			// Сложное → платная модель из Complex-цепочки.
			if tc.wantCat == CatComplex && d.ModelName != "ds-pro" {
				t.Errorf("model = %q, want ds-pro", d.ModelName)
			}
			// Простое → light-модель.
			if tc.wantCat == CatSimple && d.ModelName != "perplexity/pplx-decider-flash-v1.3:free" {
				t.Errorf("model = %q, want pplx-decider-flash", d.ModelName)
			}
		})
	}
}

// Тест: spec детект по ключевым словам — код и картинка меняют политику.
func TestDecideForQuestion_SpecDetect(t *testing.T) {
	d := decideViaStub(t, func(string) (float64, float64) { return 0.3, 0.9 }, "напиши функцию на python для парсинга csv")
	if d.Spec != SpecCode {
		t.Errorf("spec = %q, want code", d.Spec)
	}

	d = decideViaStub(t, func(string) (float64, float64) { return 0.3, 0.9 }, "сгенерируй картинку кота")
	if d.Spec != SpecImage {
		t.Errorf("spec = %q, want image", d.Spec)
	}
	// image → image-модели даже при среднем score
	if got := d.ModelName; got != "perplexity/pplx-decider-flash-v1.3:free" {
		t.Errorf("image model = %q, want pplx-decider-flash", got)
	}
}

// Тест: fail-open — недоступный decider не должен ронять ход.
func TestDecideForQuestion_FailOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	s := &Selector{
		client: &Client{APIKey: "test", BaseURL: srv.URL, Timeout: 1 * time.Second},
		path:   filepath.Join(t.TempDir(), "usage.json"),
	}
	if d := s.DecideForQuestion(context.Background(), "вопрос?"); d != nil {
		t.Errorf("fail-open: got decision %+v, want nil", d)
	}
}

// Тест: исчерпанная квота → ход ведётся как complex (платная модель,
// полное окно, reasoning, NotifyQuota).
func TestDecideForQuestion_QuotaExhausted(t *testing.T) {
	srv := stubDeciderServer(func(string) (float64, float64) { return 0.1, 0.9 })
	defer srv.Close()
	// dailyFree = 1, первый вызов списывает квоту
	s := &Selector{
		client:    &Client{APIKey: "test", BaseURL: srv.URL, Timeout: 3 * time.Second},
		path:      filepath.Join(t.TempDir(), "usage.json"),
		dailyFree: 1,
	}
	// dailyFree = 1: первый вызов проходит и списывает квоту,
	// второй должен вестись как complex.
	d := s.DecideForQuestion(context.Background(), "простой вопрос?")
	d = s.DecideForQuestion(context.Background(), "ещё простой вопрос?")
	if d == nil {
		t.Fatal("nil decision")
	}
	if d.Category != CatComplex || !d.UsePaid || !d.NotifyQuota {
		t.Errorf("quota exhausted: cat=%s usePaid=%v notify=%v, want complex/true/true", d.Category, d.UsePaid, d.NotifyQuota)
	}
	if d.WindowTokens != 0 {
		t.Errorf("quota exhausted: window = %d, want 0 (full)", d.WindowTokens)
	}
	_ = strings.TrimSpace // keep import used if trimmed
}
