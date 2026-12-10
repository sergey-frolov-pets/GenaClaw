package selectorctx

// Decision — итоговое решение селектора на ход.
type Decision struct {
	Category    Category
	Spec        Spec
	ModelName   string // model_name из model_list конфига (основная модель хода)
	Fallbacks   []string
	Reasoning   bool
	WindowTokens int  // 0 = полное окно агента (без обрезки)
	UsePaid     bool // бесплатные decider-вызовы исчерпаны → платная модель
	NotifyQuota bool // раз в сутки уведомить в Telegram
	// RetryWithBackup — flash не уверена (conf < 0.5) на сложном →
	// переспросить второй моделью из цепочки.
	RetryWithBackup bool
}

// ModelPolicy — модель для категории из конфига (agents.defaults.selector).
type ModelPolicy struct {
	Simple  []string // light-модели, бесплатные первыми
	Medium  []string
	Complex []string // платные, с фоллбеками
	Image   []string
}

// Policy — правила выбора.
type Policy struct {
	Models         ModelPolicy
	QuotaExhausted bool
}

func defaultPolicy() Policy {
	return Policy{
		Models: ModelPolicy{
			Simple:  []string{"perplexity/pplx-decider-flash-v1.3:free", "antdigital/lingdt-decision-fast-1.0:free", "perplexity/pplx-decider-v1.3:free"},
			Medium:  []string{"perplexity/pplx-decider-flash-v1.3:free", "ds-flash"},
			Complex: []string{"ds-pro", "kimi-k2.7-code", "kimi-k2.6"},
			Image:   []string{"perplexity/pplx-decider-flash-v1.3:free", "ds-pro"},
		},
	}
}

// Decide — карта score/conf/spec → решение. noul — уверенность decider'а,
// что нужен reasoning (>0.5 → reasoning on, окно +1 шаг).
func (p Policy) Decide(score, conf float64, spec Spec, noul float64) Decision {
	cat := classifyScore(score)

	// Квота бесплатных decider-вызовов исчерпана: не блокируем ход —
	// ведём как сложный вопрос (платная модель, полное окно, reasoning).
	if p.QuotaExhausted {
		return Decision{
			Category:    CatComplex,
			Spec:        spec,
			ModelName:   firstOrDefault(p.Models.Complex),
			Fallbacks:   tailOrDefault(p.Models.Complex),
			Reasoning:   true,
			WindowTokens: 0,
			UsePaid:     true,
			NotifyQuota: true,
		}
	}

	models := p.Models.Complex
	switch {
	case spec == SpecImage:
		models = p.Models.Image
	case cat == CatSimple:
		models = p.Models.Simple
	case cat == CatMedium:
		models = p.Models.Medium
	}

	retry := false
	if cat == CatComplex && conf > 0 && conf < lowConfidenceThreshold {
		// flash не уверена на сложном — переспросить второй моделью.
		retry = true
	}

	var window int
	switch cat {
	case CatSimple:
		window = 4096
	case CatMedium:
		window = 16384
	default:
		window = 0 // полное окно
	}
	if window > 0 && noul > 0.5 {
		window *= 2 // окно +1 шаг
	}
	// noul > 0.5 → reasoning нужен независимо от категории.
	reasoning := cat == CatComplex || noul > 0.5

	return Decision{
		Category:        cat,
		Spec:            spec,
		ModelName:       firstOrDefault(models),
		Fallbacks:       tailOrDefault(models),
		Reasoning:       reasoning,
		WindowTokens:    window,
		RetryWithBackup: retry,
	}
}

func firstOrDefault(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func tailOrDefault(list []string) []string {
	if len(list) <= 1 {
		return nil
	}
	return append([]string(nil), list[1:]...)
}
