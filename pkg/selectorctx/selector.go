package selectorctx

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultMinConfidence — ниже этого порога ответ Decider не принимается.
	// 0.3 означает вероятность победителя 65% для двух кандидатов, 53% для трёх.
	DefaultMinConfidence = 0.3
	// failureCooldown — пауза после отказа всей цепочки, чтобы недоступный
	// Decider не задерживал каждый ход на таймаут.
	failureCooldown = 30 * time.Second
)

var (
	// ErrUncertain — все decider-модели ответили, но без уверенности.
	ErrUncertain = errors.New("decider is not confident")
	// ErrCoolingDown — недавно отказала вся цепочка, вызов пропущен.
	ErrCoolingDown = errors.New("decider is cooling down after a failure")
	// ErrQuotaExhausted — исчерпан дневной лимит вызовов.
	ErrQuotaExhausted = errors.New("daily decider quota is exhausted")
)

// Decision — принятый выбор.
type Decision struct {
	Choice     string
	Confidence float64
	Decider    string // какая decider-модель ответила
}

// Selector — клиент, дневной лимит и цепочка decider-моделей. Потокобезопасен.
type Selector struct {
	mu            sync.Mutex
	client        *Client
	path          string // путь к state/selector_usage.json
	dailyFree     int    // дневной лимит вызовов (0 = без лимита)
	models        []string
	minConfidence float64
	blockedUntil  time.Time
}

// Config — настройки Selector. Нулевые значения = значения по умолчанию.
type Config struct {
	APIKey        string
	APIBase       string // полный адрес decisions-эндпоинта
	StatePath     string
	DailyFree     int
	Models        []string
	Timeout       time.Duration
	MinConfidence float64
}

// NewSelector создаёт селектор.
func NewSelector(cfg Config) *Selector {
	if len(cfg.Models) == 0 {
		cfg.Models = DefaultModels
	}
	if cfg.MinConfidence <= 0 {
		cfg.MinConfidence = DefaultMinConfidence
	}
	return &Selector{
		client:        &Client{APIKey: cfg.APIKey, BaseURL: cfg.APIBase, Timeout: cfg.Timeout},
		path:          cfg.StatePath,
		dailyFree:     cfg.DailyFree,
		models:        cfg.Models,
		minConfidence: cfg.MinConfidence,
	}
}

// Choose спрашивает decider-модели по порядку до первого уверенного ответа.
// Ошибка или неуверенность одной → следующая; каждая вызывается один раз.
func (s *Selector) Choose(ctx context.Context, in Input, options []Option) (*Decision, error) {
	if s.coolingDown() {
		return nil, ErrCoolingDown
	}
	var failures error
	answered := false
	for _, model := range s.models {
		if s.quotaExhausted() {
			return nil, ErrQuotaExhausted
		}
		res, err := s.client.Choose(ctx, model, in, options)
		if ctx.Err() != nil {
			return nil, ctx.Err() // ход отменён, Decider ни при чём
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("%s: %w", model, err))
			continue
		}
		answered = true
		s.recordUsage(res)
		if res.Confidence >= s.minConfidence {
			return &Decision{Choice: res.Choice, Confidence: res.Confidence, Decider: model}, nil
		}
	}
	if answered {
		return nil, ErrUncertain
	}
	s.mu.Lock()
	s.blockedUntil = time.Now().Add(failureCooldown)
	s.mu.Unlock()
	return nil, failures
}

// CheckModels — пробный вызов каждой decider-модели цепочки.
func (s *Selector) CheckModels(ctx context.Context) (string, error) {
	return s.client.CheckModels(ctx, s.models)
}

func (s *Selector) coolingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.blockedUntil)
}

func (s *Selector) quotaExhausted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exhausted, err := isQuotaExhausted(s.path, s.dailyFree)
	return err == nil && exhausted // счётчик не читается — не блокируем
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
