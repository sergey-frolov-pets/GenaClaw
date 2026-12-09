package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestMeter(t *testing.T, limit int64) (*Meter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage_daily.json")
	m := New(path, limit)
	if m == nil {
		t.Fatalf("New вернул nil при валидных path/limit")
	}
	return m, path
}

func TestNewDisabled(t *testing.T) {
	if New("", 100) != nil {
		t.Fatal("пустой path должен выключать счётчик")
	}
	if New("/tmp/x.json", 0) != nil {
		t.Fatal("limit<=0 должен выключать счётчик")
	}
	if New("/tmp/x.json", -5) != nil {
		t.Fatal("отрицательный limit должен выключать счётчик")
	}
}

func TestAddAccumulates(t *testing.T) {
	m, _ := newTestMeter(t, 1000)

	if total, exceeded := m.Add(100, 20); total != 120 || exceeded {
		t.Fatalf("первый Add: total=%d exceeded=%v, ждали 120 false", total, exceeded)
	}
	if total, _ := m.Add(50, 10); total != 180 {
		t.Fatalf("второй Add: total=%d, ждали 180", total)
	}
	s := m.Snapshot()
	if s.PromptTokens != 150 || s.CompletionTokens != 30 || s.TotalTokens != 180 {
		t.Fatalf("Snapshot не совпал: %+v", s)
	}
}

func TestExceedThreshold(t *testing.T) {
	m, _ := newTestMeter(t, 100)

	if _, exceeded := m.Add(60, 10); exceeded {
		t.Fatal("70/100 — порог ещё не пройден")
	}
	// Ровно на пороге — уже предупреждаем.
	if total, exceeded := m.Add(30, 0); !exceeded || total != 100 {
		t.Fatalf("ровно 100 при limit=100: total=%d exceeded=%v, ждали true", total, exceeded)
	}
	// Повторное превышение тоже сообщает true (нужен для алерта после сброса флага).
	if _, exceeded := m.Add(1, 0); !exceeded {
		t.Fatal("сверх порога должно возвращать true")
	}
}

func TestPersistsAcrossRestart(t *testing.T) {
	m, path := newTestMeter(t, 500)
	m.Add(200, 50)

	m2 := New(path, 500)
	if s := m2.Snapshot(); s.TotalTokens != 250 {
		t.Fatalf("после перезапуска total=%d, ждали 250", s.TotalTokens)
	}
}

func TestDayRolloverResets(t *testing.T) {
	m, _ := newTestMeter(t, 500)
	base := time.Date(2026, 12, 9, 20, 0, 0, 0, time.Local)
	m.now = func() time.Time { return base }
	m.Add(300, 0)
	if _, exceeded := m.Add(0, 0); exceeded {
		t.Fatal("300/500 — порог не пройден")
	}

	m.now = func() time.Time { return base.Add(24 * time.Hour) }
	// Первый Add новых суток: день сменился, счёт с нуля.
	if total, exceeded := m.Add(10, 5); total != 15 || exceeded {
		t.Fatalf("новые сутки: total=%d exceeded=%v, ждали 15 false", total, exceeded)
	}
	if s := m.Snapshot(); s.Date != "2026-12-10" {
		t.Fatalf("дата не сменилась: %s", s.Date)
	}
}

func TestCorruptFileStartsFromZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_daily.json")
	if err := os.WriteFile(path, []byte("{битый json"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(path, 100)
	if total, _ := m.Add(5, 0); total != 5 {
		t.Fatalf("битый файл: total=%d, ждали 5", total)
	}
}

func TestMarkAlertedPersists(t *testing.T) {
	m, path := newTestMeter(t, 100)
	m.Add(200, 0)
	m.MarkAlerted()
	m2 := New(path, 100)
	if !m2.Snapshot().Exceeded {
		t.Fatal("exceeded не сохранился")
	}
	if m2.Snapshot().AlertedAt == "" {
		t.Fatal("alerted_at не сохранился")
	}
}
