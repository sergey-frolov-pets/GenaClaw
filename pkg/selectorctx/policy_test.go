package selectorctx

import "testing"

func TestClassifyCategories(t *testing.T) {
	cases := []struct {
		score float64
		want  Category
	}{
		{0.0, CatSimple},
		{0.24, CatSimple},
		{0.25, CatMedium},
		{0.5, CatMedium},
		{0.64, CatMedium},
		{0.65, CatComplex},
		{1.0, CatComplex},
	}
	for _, c := range cases {
		got := classifyScore(c.score)
		if got != c.want {
			t.Errorf("classifyScore(%v) = %v, want %v", c.score, got, c.want)
		}
	}
}

func TestSpecDetect(t *testing.T) {
	cases := []struct {
		q    string
		want Spec
	}{
		{"напиши функцию сортировки на Go", SpecCode},
		{"сгенерируй картинку кота в космосе", SpecImage},
		{"какая погода в Москве", SpecFact},
		{"refactor pipeline_llm.go and write tests", SpecCode},
		{"нарисуй логотип", SpecImage},
	}
	for _, c := range cases {
		got := detectSpec(c.q)
		if got != c.want {
			t.Errorf("detectSpec(%q) = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestPolicy(t *testing.T) {
	pol := defaultPolicy()
	cases := []struct {
		name         string
		score        float64
		conf         float64
		spec         Spec
		wantCat      Category
		wantReason   bool
		wantWindow int // токенов; 0 = полное окно агента
	}{
		{"trivial", 0.05, 0.9, SpecFact, CatSimple, false, 4096},
		{"medium", 0.4, 0.8, SpecFact, CatMedium, false, 16384},
		{"complex high conf", 0.8, 0.7, SpecCode, CatComplex, true, 0},
		{"image", 0.3, 0.9, SpecImage, CatMedium, false, 16384},
	}
	for _, c := range cases {
		d := pol.Decide(c.score, c.conf, c.spec, 0)
		if d.Category != c.wantCat || d.Reasoning != c.wantReason || d.WindowTokens != c.wantWindow {
			t.Errorf("%s: got cat=%v reason=%v win=%d, want %v/%v/%d",
				c.name, d.Category, d.Reasoning, d.WindowTokens, c.wantCat, c.wantReason, c.wantWindow)
		}
	}
}

// noul > 0.5 → reasoning включается независимо от категории, окно +1 шаг.
func TestNoulReasoning(t *testing.T) {
	pol := defaultPolicy()
	cases := []struct {
		name       string
		score      float64
		noul       float64
		wantReason bool
		wantWindow int
	}{
		{"simple high noul", 0.05, 0.9, true, 8192},
		{"medium high noul", 0.4, 0.8, true, 32768},
		{"complex high noul", 0.8, 0.9, true, 0},
		{"simple low noul", 0.05, 0.3, false, 4096},
		{"medium noul 0.5 exactly", 0.4, 0.5, false, 16384},
		{"medium noul just over", 0.4, 0.51, true, 32768},
	}
	for _, c := range cases {
		d := pol.Decide(c.score, 0.9, SpecFact, c.noul)
		if d.Reasoning != c.wantReason || d.WindowTokens != c.wantWindow {
			t.Errorf("%s: got reason=%v win=%d, want %v/%d",
				c.name, d.Reasoning, d.WindowTokens, c.wantReason, c.wantWindow)
		}
	}
}

func TestLowConfidenceRetry(t *testing.T) {
	pol := defaultPolicy()
	// flash не уверена на сложном → нужно переспросить второй моделью
	d := pol.Decide(0.8, 0.15, SpecCode, 0)
	if !d.RetryWithBackup {
		t.Error("conf 0.15 on complex → want RetryWithBackup")
	}
	d2 := pol.Decide(0.8, 0.7, SpecCode, 0)
	if d2.RetryWithBackup {
		t.Error("conf 0.7 → no retry")
	}
}

func TestQuotaExhausted(t *testing.T) {
	pol := defaultPolicy()
	pol.QuotaExhausted = true
	d := pol.Decide(0.05, 0.9, SpecFact, 0)
	// даже тривиальный при исчерпании квоты → платная модель, полное окно
	if d.Category != CatComplex || !d.UsePaid {
		t.Errorf("quota exhausted: cat=%v usePaid=%v, want complex/true", d.Category, d.UsePaid)
	}
	if !d.NotifyQuota {
		t.Error("want NotifyQuota flag")
	}
}
