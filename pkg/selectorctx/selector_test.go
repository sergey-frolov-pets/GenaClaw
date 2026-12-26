package selectorctx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testOptions = []Option{
	{Key: "m1", Description: "simple"},
	{Key: "m2", Description: "complex"},
}

type deciderRequest struct {
	Model     string         `json:"model"`
	State     map[string]any `json:"state"`
	Questions map[string]struct {
		Type     string            `json:"type"`
		Criteria map[string]string `json:"criteria"`
	} `json:"questions"`
}

// newTestSelector поднимает заглушку Decider. reply получает имя
// decider-модели и отдаёт статус, выбор и уверенность.
func newTestSelector(
	t *testing.T,
	dailyFree int,
	reply func(model string) (int, string, float64),
) (*Selector, *[]deciderRequest) {
	t.Helper()
	requests := &[]deciderRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer key" {
			t.Errorf("Authorization = %q", got)
		}
		var req deciderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		*requests = append(*requests, req)
		status, choice, confidence := reply(req.Model)
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"model":%q,"answers":{"model":{"type":"choice","choice":%q,"confidence":%v,
			"probabilities":{"m1":0.5,"m2":0.5}}},"usage":{"input_tokens":100,"output_tokens":2}}`,
			req.Model, choice, confidence)
	}))
	t.Cleanup(srv.Close)
	s := NewSelector(Config{
		APIKey:    "key",
		APIBase:   srv.URL,
		StatePath: filepath.Join(t.TempDir(), "usage.json"),
		DailyFree: dailyFree,
		Models:    []string{"flash", "big"},
	})
	return s, requests
}

func TestChooseSendsCandidatesAndSignals(t *testing.T) {
	s, requests := newTestSelector(t, 0, func(string) (int, string, float64) { return 200, "m2", 0.9 })
	d, err := s.Choose(context.Background(), Input{
		Question: "почему падает тест?", HistoryMessages: 7, RecentToolCalls: 2, Previous: "m2",
	}, testOptions)
	if err != nil {
		t.Fatal(err)
	}
	if d.Choice != "m2" || d.Decider != "flash" || d.Confidence != 0.9 {
		t.Errorf("decision = %+v", d)
	}
	if len(*requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(*requests))
	}
	req := (*requests)[0]
	q := req.Questions["model"]
	if q.Type != "choice" || q.Criteria["m1"] != "simple" || q.Criteria["m2"] != "complex" {
		t.Errorf("question = %+v", q)
	}
	if req.State["user_question"] != "почему падает тест?" || req.State["previous_option"] != "m2" ||
		req.State["conversation_messages"] != 7.0 || req.State["recent_tool_calls"] != 2.0 {
		t.Errorf("state = %v", req.State)
	}
	b, _ := loadBudget(s.path)
	if b.Calls != 1 || b.InputTokens != 100 {
		t.Errorf("budget = %+v", b)
	}
}

func TestChooseAsksNextDecider(t *testing.T) {
	for name, first := range map[string]struct {
		status     int
		choice     string
		confidence float64
	}{
		"uncertain":      {200, "m1", 0.1},
		"http error":     {429, "m1", 0.9},
		"unknown choice": {200, "m9", 0.9},
	} {
		t.Run(name, func(t *testing.T) {
			s, requests := newTestSelector(t, 0, func(model string) (int, string, float64) {
				if model == "flash" {
					return first.status, first.choice, first.confidence
				}
				return 200, "m2", 0.8
			})
			d, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions)
			if err != nil || d.Choice != "m2" || d.Decider != "big" {
				t.Fatalf("decision = %+v, err = %v", d, err)
			}
			if len(*requests) != 2 {
				t.Errorf("requests = %d, want 2", len(*requests))
			}
		})
	}
}

func TestChooseUncertainEverywhere(t *testing.T) {
	s, requests := newTestSelector(t, 0, func(string) (int, string, float64) { return 200, "m1", 0.1 })
	for range 2 {
		if _, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions); !errors.Is(err, ErrUncertain) {
			t.Fatalf("err = %v, want ErrUncertain", err)
		}
	}
	// Неуверенность — не отказ: паузы нет, каждая модель спрошена оба раза.
	if len(*requests) != 4 {
		t.Errorf("requests = %d, want 4", len(*requests))
	}
}

func TestChooseCoolsDownAfterFailure(t *testing.T) {
	s, requests := newTestSelector(t, 0, func(string) (int, string, float64) { return 500, "", 0 })
	_, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions)
	if err == nil || !strings.Contains(err.Error(), "flash: HTTP 500") || !strings.Contains(err.Error(), "big: HTTP 500") {
		t.Fatalf("err = %v, want both failures", err)
	}
	if _, err = s.Choose(context.Background(), Input{Question: "x"}, testOptions); !errors.Is(err, ErrCoolingDown) {
		t.Fatalf("err = %v, want ErrCoolingDown", err)
	}
	if len(*requests) != 2 {
		t.Errorf("requests = %d, want 2", len(*requests))
	}
	s.blockedUntil = time.Now().Add(-time.Second)
	if _, err = s.Choose(context.Background(), Input{Question: "x"}, testOptions); errors.Is(err, ErrCoolingDown) {
		t.Error("cooldown did not expire")
	}
}

func TestChooseCanceledTurnDoesNotCoolDown(t *testing.T) {
	s, _ := newTestSelector(t, 0, func(string) (int, string, float64) { return 200, "m1", 0.9 })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Choose(ctx, Input{Question: "x"}, testOptions); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if s.coolingDown() {
		t.Error("canceled turn must not disable the selector")
	}
}

func TestChooseTimeout(t *testing.T) {
	s, _ := newTestSelector(t, 0, func(string) (int, string, float64) {
		time.Sleep(100 * time.Millisecond)
		return 200, "m1", 0.9
	})
	s.client.Timeout = 10 * time.Millisecond
	if _, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
}

func TestChooseQuota(t *testing.T) {
	s, requests := newTestSelector(t, 1, func(string) (int, string, float64) { return 200, "m1", 0.9 })
	if _, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Choose(context.Background(), Input{Question: "x"}, testOptions); !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("err = %v, want ErrQuotaExhausted", err)
	}
	if len(*requests) != 1 {
		t.Errorf("requests = %d, want 1", len(*requests))
	}
}

func TestClipQuestion(t *testing.T) {
	long := "начало" + strings.Repeat("ы", maxQuestionRunes*2) + "конец"
	got := clipQuestion(long)
	if !strings.HasPrefix(got, "начало") || !strings.HasSuffix(got, "конец") {
		t.Error("clip must keep both ends")
	}
	if n := len([]rune(got)); n > maxQuestionRunes+10 {
		t.Errorf("clipped length = %d", n)
	}
	if clipQuestion("коротко") != "коротко" {
		t.Error("short question must stay intact")
	}
}

func TestCheckModelsReport(t *testing.T) {
	s, _ := newTestSelector(t, 0, func(model string) (int, string, float64) {
		if model == "big" {
			return 401, "", 0
		}
		return 200, "simple", 0.9
	})
	got, err := s.CheckModels(context.Background())
	if err != nil || got != "flash: OK\nbig: HTTP 401" {
		t.Errorf("report = %q, err = %v", got, err)
	}
}
