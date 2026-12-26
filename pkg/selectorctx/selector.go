package selectorctx

import (
	"context"
	"sync"
	"time"
)

// Selector — точка входа: клиент + бюджет + политика, потокобезопасно.
type Selector struct {
	mu        sync.Mutex
	client    *Client
	path      string // путь к state/selector_usage.json
	dailyFree int    // дневной лимит бесплатных вызовов (0 = без лимита)
	models    []string // цепочка decider-моделей из конфига
}

// NewSelector создаёт селектор. models — цепочка decider-моделей
// (nil = DefaultModels).
func NewSelector(apiKey, statePath string, dailyFree int, models []string, timeoutMS int) *Selector {
	if len(models) == 0 {
		models = DefaultModels
	}
	to := 8 * time.Second
	if timeoutMS > 0 {
		to = time.Duration(timeoutMS) * time.Millisecond
	}
	return &Selector{
		client:    &Client{APIKey: apiKey, Timeout: to},
		path:      statePath,
		dailyFree: dailyFree,
		models:    models,
	}
}

// DecideForQuestion — главный метод: классифицирует вопрос и возвращает
// решение (модель, reasoning, окно). Никогда не возвращает ошибку:
// любая проблема → nil (fail-open, вызывающий ведёт ход как раньше).
func (s *Selector) DecideForQuestion(ctx context.Context, question string) *Decision {
	if s == nil || question == "" {
		return nil
	}
	if s.quotaExhausted() {
		// Квота исчерпана: ход ведётся как complex → платная модель,
		// полное окно, reasoning. Уведомление шлёт вызывающий по NotifyQuota.
		pol := defaultPolicy()
		pol.QuotaExhausted = true
		d := pol.Decide(0, 0, SpecFact, 0)
		return &d
	}

	res, _ := s.client.SelectChain(ctx, s.models, Question{Text: question})
	if res == nil {
		return nil // fail-open
	}
	s.recordUsage(res)

	spec := detectSpec(question)
	pol := defaultPolicy()
	d := pol.Decide(res.ContextScore, res.Confidence, spec, res.ReasoningNoul)
	if d.RetryWithBackup {
		// flash не уверена на сложном — переспрос второй моделью цепочки
		var rest []string
		if len(s.models) > 1 {
			rest = s.models[1:2]
		} else {
			rest = DefaultModels[1:2]
		}
		if res2, _ := s.client.SelectChain(ctx, rest, Question{Text: question}); res2 != nil {
			s.recordUsage(res2)
			d = pol.Decide(res2.ContextScore, res2.Confidence, spec, res2.ReasoningNoul)
		}
	}
	return &d
}

func (s *Selector) quotaExhausted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dailyFree <= 0 {
		return false
	}
	b, err := loadBudget(s.path)
	if err != nil {
		return false // не смогли прочитать — считаем лимит не исчерпан
	}
	return b.Calls >= s.dailyFree
}

// recordUsage списывает вызов и токены после успешного ответа.
func (s *Selector) recordUsage(res *Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := loadBudget(s.path)
	if err != nil {
		b = &Budget{Date: today()}
	}
	b.Record(res.InputTokens, res.OutputTokens)
	_ = b.SaveTo(s.path)
}

// QuotaExceededNow — исчерпан ли лимит прямо сейчас (для уведомления).
func (s *Selector) QuotaExceededNow() bool {
	return s.quotaExhausted()
}

// Client — доступ к HTTP-клиенту (для /selector check).
func (s *Selector) Client() *Client {
	if s == nil {
		return nil
	}
	return s.client
}

// Models — цепочка decider-моделей из конфига.
func (s *Selector) Models() []string {
	if s == nil {
		return nil
	}
	return s.models
}
