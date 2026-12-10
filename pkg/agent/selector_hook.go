package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/selectorctx"
)

// selectorHolder — ленивая инициализация селектора для AgentLoop.
type selectorHolder struct {
	mu   sync.Mutex
	once sync.Once
	sel  *selectorctx.Selector
}

var selectorOnce selectorHolder

// selectorEnabledForTurn — включён ли селектор: глобально или для сессии.
func (al *AgentLoop) selectorEnabledForTurn() bool {
	sc := al.selectorConfig()
	if sc == nil {
		return false
	}
	return sc.Enabled
}

// selectorConfig — конфиг селектора или nil.
func (al *AgentLoop) selectorConfig() *config.SelectorConfig {
	cfg := al.GetConfig()
	if cfg == nil || cfg.Agents.Defaults.Selector == nil {
		return nil
	}
	return cfg.Agents.Defaults.Selector
}

// getSelector лениво создаёт Selector из конфига. nil = селектор выключен.
func (al *AgentLoop) getSelector() *selectorctx.Selector {
	sc := al.selectorConfig()
	if sc == nil {
		return nil
	}
	selectorOnce.once.Do(func() {
		envName := sc.APIKeyEnv
		if envName == "" {
			envName = "OPENROUTER_API_KEY"
		}
		apiKey := strings.TrimSpace(os.Getenv(envName))
		if apiKey == "" {
			return // нет ключа — селектор молча выключен
		}
		statePath := filepath.Join(al.GetConfig().Agents.Defaults.Workspace, "state", "selector_usage.json")
		selectorOnce.sel = selectorctx.NewSelector(
			apiKey, statePath, sc.DailyFreeCalls, sc.Models, sc.TimeoutMS,
		)
	})
	return selectorOnce.sel
}

// selectWithSelector — per-turn классификация через Decider.
// Возвращает (decision, notified); nil = fail-open (ведём ход как раньше).
// Решение кэшируется на ход (turnState), чтобы SetupTurn и поздние точки
// использовали один результат — Decider не вызывается дважды.
func (al *AgentLoop) selectWithSelector(ts *turnState, userMsg string) *selectorDecision {
	if ts.selDecisionSet {
		return ts.selDecision
	}
	ts.selDecisionSet = true
	ts.selDecision = al.selectWithSelectorUncached(userMsg)
	return ts.selDecision
}

// selectWithSelectorUncached — собственно вызов Decider.
func (al *AgentLoop) selectWithSelectorUncached(userMsg string) *selectorDecision {
	if !al.selectorEnabledForTurn() {
		return nil
	}
	sel := al.getSelector()
	if sel == nil {
		return nil
	}
	d := sel.DecideForQuestion(context.Background(), userMsg)
	if d == nil {
		return nil
	}
	if d.NotifyQuota {
		logger.WarnCF("agent", "selector: бесплатные decider-вызовы на сутки исчерпаны, ход ведётся платной моделью", map[string]any{
			"model":    d.ModelName,
			"category": string(d.Category),
		})
	}
	if d.RetryWithBackup {
		logger.InfoCF("agent", "selector: низкая уверенность на сложном вопросе — основной кандидат может быть заменён при ретрае", map[string]any{
			"model": d.ModelName,
		})
	}
	return &selectorDecision{Decision: d, quotaJustHit: sel.QuotaExceededNow() && d.UsePaid}
}

// selectorDecision — обёртка для встраивания.
type selectorDecision struct {
	*selectorctx.Decision
	quotaJustHit bool
}

// applySelectorCandidates — подмена кандидатов модели по решению селектора.
// Возвращает false если селектор не дал решения (fail-open).
func (al *AgentLoop) applySelectorCandidates(
	cfg *config.Config,
	d *selectorDecision,
) ([]providers.FallbackCandidate, string, bool, int) {
	if d == nil || d.ModelName == "" {
		return nil, "", false, 0
	}
	resolved := resolveModelCandidates(cfg, cfg.Agents.Defaults.Provider, d.ModelName, d.Fallbacks)
	if len(resolved) == 0 {
		return nil, "", false, 0
	}
	return resolved, d.ModelName, true, d.WindowTokens
}

// execContextWindow — окно для CallLLM: переопределение от context-selector
// или окно агента.
func (exec *turnExecution) execContextWindow(agent *AgentInstance) int {
	if exec != nil && exec.turnWindow > 0 {
		return exec.turnWindow
	}
	return agent.ContextWindow
}
