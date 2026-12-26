package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/selectorctx"
)

const (
	// shortFollowUpRunes — реплика не длиннее («да», «продолжай», «а почему?»)
	// продолжает прошлый вопрос, Decider для неё не вызывается.
	shortFollowUpRunes = 20
	// followUpMaxAge — после такой паузы реплика считается новым вопросом.
	followUpMaxAge = 30 * time.Minute
	// maxSelectorSessions — предел памяти о прошлых выборах.
	maxSelectorSessions = 1000
	// selectorToolLookback — в скольких последних сообщениях считать вызовы.
	selectorToolLookback = 6
)

// defaultSelectorCandidates — кандидаты, если в конфиге нет selector.candidates.
// Имён, которых нет в model_list, может быть сколько угодно: они пропускаются.
var defaultSelectorCandidates = []config.SelectorCandidate{
	{
		Model: "or-qwen-flash",
		UseFor: "Trivial requests: greetings, simple facts, short translations, " +
			"unambiguous one-step commands.",
		Fallbacks: []string{"zai-glm-5.3-flash", "deepseek-flash", "ds-flash"},
	},
	{
		Model: "zai-glm-5.3",
		UseFor: "Everyday work that needs some thought: explanations, summaries, writing and editing " +
			"texts, comparing a few options, small code snippets.",
		Fallbacks: []string{"deepseek-flash", "ds-flash"},
	},
	{
		Model: "zai-glm-5.4",
		UseFor: "Demanding work: programming in a codebase, debugging, architecture, math, planning, " +
			"multi-step tool use, long analysis.",
		Fallbacks: []string{"ds-pro", "kimi-k2.7-code", "kimi-k2.6"},
	},
}

// selectorOption — кандидат с уже разобранной цепочкой моделей.
type selectorOption struct {
	modelName  string
	useFor     string
	candidates []providers.FallbackCandidate
}

type selectorPick struct {
	modelName string
	at        time.Time
}

// selectorHolder хранит Selector для текущих настроек и прошлые выборы сессий.
type selectorHolder struct {
	mu           sync.Mutex
	settings     selectorctx.Config
	sel          *selectorctx.Selector
	picks        map[string]selectorPick
	quotaWarning string // дата последнего предупреждения о лимите
}

// resolveSelectorOptions разбирает кандидатов из конфига при создании агента.
// Решающие модели и имена не из model_list пропускаются: ответить они не могут.
func resolveSelectorOptions(cfg *config.Config) []selectorOption {
	sc := cfg.Agents.Defaults.Selector
	if sc == nil {
		return nil
	}
	configured := sc.Candidates
	if len(configured) == 0 {
		configured = defaultSelectorCandidates
	}
	defaultProvider := cfg.Agents.Defaults.Provider
	usable := func(name string) bool {
		return !strings.Contains(strings.ToLower(name), "decider") &&
			lookupModelConfigByRef(cfg, name, defaultProvider) != nil
	}

	options := make([]selectorOption, 0, len(configured))
	for _, c := range configured {
		// Если основной модели нет в model_list, её место занимает запасная.
		names := slices.DeleteFunc(append([]string{c.Model}, c.Fallbacks...), func(name string) bool {
			return !usable(name)
		})
		if len(names) == 0 {
			logger.WarnCF("agent", "selector: кандидат пропущен, его моделей нет в model_list",
				map[string]any{"model": c.Model, "fallbacks": c.Fallbacks})
			continue
		}
		resolved := resolveModelCandidates(cfg, defaultProvider, names[0], names[1:])
		if len(resolved) == 0 {
			continue
		}
		useFor := strings.TrimSpace(c.UseFor)
		if useFor == "" {
			useFor = names[0]
		}
		// Две группы задач свелись к одной модели — это один кандидат.
		same := slices.IndexFunc(options, func(o selectorOption) bool { return o.modelName == names[0] })
		if same >= 0 {
			options[same].useFor += " " + useFor
			continue
		}
		options = append(options, selectorOption{modelName: names[0], useFor: useFor, candidates: resolved})
	}
	return options
}

func (a *AgentInstance) selectorCandidates() []providers.FallbackCandidate {
	var all []providers.FallbackCandidate
	for _, o := range a.SelectorOptions {
		all = append(all, o.candidates...)
	}
	return all
}

// selectorConfig — конфиг селектора или nil.
func (al *AgentLoop) selectorConfig() *config.SelectorConfig {
	cfg := al.GetConfig()
	if cfg == nil {
		return nil
	}
	return cfg.Agents.Defaults.Selector
}

// getSelector возвращает Selector для текущих настроек. Он пересоздаётся при
// их смене, поэтому /reload и новый ключ действуют без рестарта.
func (al *AgentLoop) getSelector() (*selectorctx.Selector, error) {
	sc := al.selectorConfig()
	if sc == nil {
		return nil, fmt.Errorf("selector is not configured")
	}
	envNames := []string{sc.APIKeyEnv}
	if sc.APIKeyEnv == "" {
		envNames = []string{"PERPLEXITY_API_KEY", "OPENROUTER_API_KEY"}
	}
	apiKey := ""
	for _, name := range envNames {
		if apiKey = strings.TrimSpace(os.Getenv(name)); apiKey != "" {
			break
		}
	}
	if apiKey == "" {
		return nil, fmt.Errorf("no API key in %s", strings.Join(envNames, ", "))
	}
	statePath := filepath.Join(al.GetConfig().Agents.Defaults.Workspace, "state", "selector_usage.json")
	settings := selectorctx.Config{
		APIKey:        apiKey,
		APIBase:       sc.APIBase,
		StatePath:     statePath,
		DailyFree:     sc.DailyFreeCalls,
		Models:        sc.Models,
		Timeout:       time.Duration(sc.TimeoutMS) * time.Millisecond,
		MinConfidence: sc.MinConfidence,
	}

	h := &al.selector
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sel == nil || !reflect.DeepEqual(h.settings, settings) {
		h.sel = selectorctx.NewSelector(settings)
		h.settings = settings
	}
	return h.sel, nil
}

// selectTurnModel выбирает кандидата для хода. nil = ход идёт на модели агента:
// селектор выключен, выбирать не из чего, Decider недоступен или не уверен.
func (al *AgentLoop) selectTurnModel(
	ctx context.Context,
	ts *turnState,
	history []providers.Message,
) *selectorOption {
	sc := al.selectorConfig()
	if sc == nil || !sc.Enabled || strings.TrimSpace(ts.userMessage) == "" {
		return nil
	}
	// Вложения ведёт routeMediaTurn: не каждый кандидат умеет читать картинки.
	if len(ts.media) > 0 {
		return nil
	}
	options := ts.agent.SelectorOptions
	if len(options) < 2 {
		logger.WarnCF("agent", "selector: нужно хотя бы два кандидата из model_list, выбор пропущен",
			map[string]any{"agent_id": ts.agent.ID, "candidates": len(options)})
		return nil
	}

	previous := -1
	if len(history) > 0 {
		previous = al.selector.previousPick(ts.sessionKey, options)
	}
	if previous >= 0 && utf8.RuneCountInString(strings.TrimSpace(ts.userMessage)) <= shortFollowUpRunes {
		al.selector.remember(ts.sessionKey, options[previous].modelName)
		return &options[previous]
	}

	sel, err := al.getSelector()
	if err != nil {
		logger.WarnCF("agent", "selector: выбор пропущен", map[string]any{"error": err.Error()})
		return nil
	}
	// Ключи без имён моделей: Decider судит по описанию, а не по названию.
	optionKey := func(i int) string { return fmt.Sprintf("m%d", i+1) }
	in := selectorctx.Input{
		Question:        ts.userMessage,
		HistoryMessages: len(history),
		RecentToolCalls: countRecentToolCalls(history),
	}
	if previous >= 0 {
		in.Previous = optionKey(previous)
	}
	asked := make([]selectorctx.Option, len(options))
	for i, o := range options {
		asked[i] = selectorctx.Option{Key: optionKey(i), Description: o.useFor}
	}

	decision, err := sel.Choose(ctx, in, asked)
	if errors.Is(err, selectorctx.ErrQuotaExhausted) {
		// Без Decider сложность неизвестна, поэтому берём самую сильную.
		strongest := &options[len(options)-1]
		al.selector.warnQuotaOnce(strongest.modelName)
		return strongest
	}
	if err != nil {
		logger.WarnCF("agent", "selector: ход идёт на модели агента",
			map[string]any{"model": ts.agent.Model, "error": err.Error()})
		return nil
	}
	index := slices.IndexFunc(asked, func(o selectorctx.Option) bool { return o.Key == decision.Choice })
	if index < 0 {
		return nil
	}
	chosen := &options[index]
	al.selector.remember(ts.sessionKey, chosen.modelName)
	logger.InfoCF("agent", "selector: модель выбрана", map[string]any{
		"model":      chosen.modelName,
		"confidence": decision.Confidence,
		"decider":    decision.Decider,
	})
	return chosen
}

func countRecentToolCalls(history []providers.Message) int {
	count := 0
	for _, m := range history[max(0, len(history)-selectorToolLookback):] {
		count += len(m.ToolCalls)
	}
	return count
}

// previousPick — индекс кандидата, выбранного для прошлого вопроса, или -1.
func (h *selectorHolder) previousPick(sessionKey string, options []selectorOption) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	pick, ok := h.picks[sessionKey]
	if !ok || time.Since(pick.at) > followUpMaxAge {
		return -1
	}
	return slices.IndexFunc(options, func(o selectorOption) bool { return o.modelName == pick.modelName })
}

func (h *selectorHolder) remember(sessionKey, modelName string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.picks == nil || len(h.picks) >= maxSelectorSessions {
		// Забытый выбор стоит одного лишнего вызова Decider.
		h.picks = make(map[string]selectorPick)
	}
	h.picks[sessionKey] = selectorPick{modelName: modelName, at: time.Now()}
}

func (h *selectorHolder) warnQuotaOnce(modelName string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	today := time.Now().Format(time.DateOnly)
	if h.quotaWarning == today {
		return
	}
	h.quotaWarning = today
	logger.WarnCF("agent", "selector: дневной лимит вызовов Decider исчерпан, ходы идут на самой сильной модели",
		map[string]any{"model": modelName})
}

// useAgentModel возвращает ход на модель агента после отказа цепочки селектора.
func (exec *turnExecution) useAgentModel(cfg *config.Config, agent *AgentInstance) {
	exec.activeCandidates = agent.Candidates
	exec.activeModel = resolvedCandidateModel(agent.Candidates, agent.Model)
	exec.activeProvider = agent.Provider
	exec.activeModelConfig = resolveActiveModelConfig(
		cfg, agent.Workspace, agent.Candidates, exec.activeModel, cfg.Agents.Defaults.Provider,
	)
	exec.usedLight = false
	exec.llmModel = exec.activeModel
	exec.llmModelName = resolvedCandidateModelName(agent.Candidates, agent.Model)
	applyTurnThinkingOptions(exec, agent, exec.activeProvider, true)
}

// selectorCheckModels — проверка доступности decider-моделей для /selector check.
func (al *AgentLoop) selectorCheckModels() (string, error) {
	sel, err := al.getSelector()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return sel.CheckModels(ctx)
}
