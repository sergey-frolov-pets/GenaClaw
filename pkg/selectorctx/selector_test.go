package selectorctx

import (
	"context"

	"testing"
)

func TestSelectorFailOpenOnBadKey(t *testing.T) {
	srv := badServer()
	defer srv.Close()
	s := NewSelector("k", "", 0, nil, 500)
	s.client.BaseURL = srv.URL
	if d := s.DecideForQuestion(context.Background(), "вопрос"); d != nil {
		t.Errorf("fail-open: want nil, got %+v", d)
	}
}

func TestSelectorQuotaExhausted(t *testing.T) {
	dir := t.TempDir()
	s := NewSelector("k", dir+"/usage.json", 1, nil, 500)
	// записать 1 вызов = лимит
	b, _ := loadBudget(s.path)
	b.Record(1, 1)
	_ = b.SaveTo(s.path)

	d := s.DecideForQuestion(context.Background(), "какая погода")
	if d == nil || !d.UsePaid || d.Category != CatComplex {
		t.Errorf("quota exhausted: %+v", d)
	}
	if !d.NotifyQuota {
		t.Error("want NotifyQuota")
	}
	if !s.QuotaExceededNow() {
		t.Error("QuotaExceededNow want true")
	}
}

func TestSelectorHappyPath(t *testing.T) {
	srv := okServer()
	defer srv.Close()
	dir := t.TempDir()
	s := NewSelector("k", dir+"/usage.json", 100, nil, 500)
	s.client.BaseURL = srv.URL

	d := s.DecideForQuestion(context.Background(), "какая погода в Москве")
	if d == nil {
		t.Fatal("want decision")
	}
	if d.Category != CatSimple {
		t.Errorf("category = %v, want simple", d.Category)
	}
	b, _ := loadBudget(s.path)
	if b.Calls != 1 {
		t.Errorf("calls = %d, want 1 recorded", b.Calls)
	}
}

func TestSelectorNilSafe(t *testing.T) {
	var s *Selector
	if d := s.DecideForQuestion(context.Background(), "x"); d != nil {
		t.Errorf("nil selector must be nil-safe, got %+v", d)
	}
}
