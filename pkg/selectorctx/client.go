// Package selectorctx выбирает per-turn: категорию вопроса, основную
// модель (с фоллбеками «лучшая бесплатная → вторая бесплатная → платная»),
// reasoning и размер контекстного окна — через Perplexity Decider API
// (нативный эндпоинт https://api.perplexity.ai/v1/decisions, схема
// идентична OpenRouter alpha/decisions — проверено 2026-12-11).
// Любая ошибка → fail-open: поведение как без селектора.
package selectorctx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.perplexity.ai/v1/decisions"

// DefaultModels — приоритетная цепочка decider-моделей Perplexity
// (протестировано 2026-12-11: flash 140 мс, noul и score работают).
// При ошибке/исчерпании квоты вызывающий код переходит на платную
// основную модель.
var DefaultModels = []string{
	"pplx-decider-flash-v1.3", // 4.5B, ~140 мс напрямую
	"pplx-decider-v1.3",       // 26B, общий ключ/квота
}

// Client — HTTP-клиент Decider API.
type Client struct {
	APIKey  string
	BaseURL string
	Timeout time.Duration
	HTTP    *http.Client
}

// Question — вход селектора.
type Question struct {
	Text   string
	Levels []int // уровни контекста для критериев score
}

// Result — распарсенный ответ decider.
type Result struct {
	Model         string  `json:"model"`
	ContextScore  float64 `json:"context_score"`
	Confidence    float64 `json:"confidence"`
	ReasoningNoul float64 `json:"reasoning_noul"` // >0.5 → reasoning нужен
	InputTokens   int     `json:"input_tokens"`
	OutputTokens  int     `json:"output_tokens"`
}

type rawResponse struct {
	Model   string `json:"model"`
	Answers struct {
		NeedsReasoning struct {
			Noul float64 `json:"noul"`
		} `json:"needs_reasoning"`
		ContextSize struct {
			Score      float64 `json:"score"`
			Confidence float64 `json:"confidence"`
		} `json:"context_size"`
	} `json:"answers"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func parseResponse(data []byte) (*Result, error) {
	var raw rawResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decider: bad json: %w", err)
	}
	// context_size обязателен — без него решение бессмысленно
	if raw.Answers.ContextSize.Score == 0 && raw.Answers.ContextSize.Confidence == 0 {
		return nil, fmt.Errorf("decider: missing context_size answer")
	}
	return &Result{
		Model:         raw.Model,
		ContextScore:  raw.Answers.ContextSize.Score,
		Confidence:    raw.Answers.ContextSize.Confidence,
		ReasoningNoul: raw.Answers.NeedsReasoning.Noul,
		InputTokens:   raw.Usage.InputTokens,
		OutputTokens:  raw.Usage.OutputTokens,
	}, nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 8 * time.Second
}

// buildPayload — тот же промпт, что в skills/context-selector/scripts/select.py.
func buildPayload(model string, q Question) map[string]any {
	levels := q.Levels
	if len(levels) == 0 {
		levels = []int{4096, 16384, 32768, 65536}
	}
	return map[string]any{
		"model": model,
		"questions": map[string]any{
			"needs_reasoning": map[string]any{
				"type": "noul",
				"instructions": "Требуется ли chain-of-thought reasoning для качественного ответа? " +
					"Reasoning нужен для: математики, программирования, отладки, сложной логики, планирования, " +
					"сравнения альтернатив, архитектуры, финансовых расчётов. " +
					"Не нужен для: простых фактов, погоды, новостей, приветствий, однозначных команд.",
				"criteria": map[string]any{
					"true":  "Для ответа нужен reasoning.",
					"false": "Достаточно прямого ответа.",
				},
			},
			"context_size": map[string]any{
				"type": "score",
				"instructions": "Оцени, сколько контекста нужно: 0 = тривиальный вопрос (погода, время, простой факт), " +
					"0.25 = короткий диалог, 0.5 = умеренно сложный вопрос с несколькими шагами, " +
					"0.75 = сложный вопрос с длинной историей или большим кодом, 1.0 = максимально сложный.",
				"criteria": []map[string]any{
					{"score": 0.0, "description": "Запрос элементарный."},
					{"score": 1.0, "description": "Запрос максимально сложный — нужен полный контекст."},
				},
			},
		},
		"state": map[string]any{"user_question": q.Text},
	}
}

// Select — один вызов к одной модели. Ошибка HTTP или таймаут → (nil, nil):
// вызывающий трактует как fail-open. Отличать реальные ошибки не нужно.
func (c *Client) Select(ctx context.Context, q Question) (*Result, error) {
	return c.SelectChain(ctx, DefaultModels[:1], q)
}

// SelectChain — перебор моделей по порядку до первого валидного ответа.
// 429/5xx/таймаут → следующая модель; все упали → (nil, nil).
func (c *Client) SelectChain(ctx context.Context, models []string, q Question) (*Result, error) {
	if len(models) == 0 {
		models = DefaultModels
	}
	for _, model := range models {
		payload, err := json.Marshal(buildPayload(model, q))
		if err != nil {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, c.timeout())
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL(), bytes.NewReader(payload))
		if err != nil {
			cancel()
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.http().Do(req)
		if err != nil {
			cancel()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel()
			continue
		}
		var buf bytes.Buffer
		_, readErr := buf.ReadFrom(resp.Body)
		resp.Body.Close()
		cancel()
		if readErr != nil {
			continue
		}
		res, err := parseResponse(buf.Bytes())
		if err != nil {
			continue
		}
		return res, nil
	}
	return nil, nil
}

func (c *Client) baseURL() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return defaultBaseURL
}

// CheckModels — пинг каждой decider-модели коротким запросом.
// Возвращает человекочитаемый отчёт для /selector check.
func (c *Client) CheckModels(ctx context.Context, models []string) (string, error) {
	if len(models) == 0 {
		models = DefaultModels
	}
	var b strings.Builder
	q := Question{Text: "ping"}
	for _, model := range models {
		payload, err := json.Marshal(buildPayload(model, q))
		if err != nil {
			return "", fmt.Errorf("%s: %w", model, err)
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, c.timeout())
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL(), bytes.NewReader(payload))
		if err != nil {
			cancel()
			fmt.Fprintf(&b, "%s: ERROR %v\n", model, err)
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.http().Do(req)
		cancel()
		if err != nil {
			fmt.Fprintf(&b, "%s: DOWN (%v)\n", model, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			fmt.Fprintf(&b, "%s: OK\n", model)
		} else {
			fmt.Fprintf(&b, "%s: HTTP %d\n", model, resp.StatusCode)
		}
	}
	return strings.TrimSpace(b.String()), nil
}
