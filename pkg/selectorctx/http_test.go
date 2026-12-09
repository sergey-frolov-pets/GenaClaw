package selectorctx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestClient(url string) *Client {
	return &Client{APIKey: "test-key", HTTP: http.DefaultClient, BaseURL: url}
}

func TestSelectOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing auth header")
		}
		_, _ = w.Write([]byte(sampleResponse))
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	res, err := c.Select(context.Background(), Question{
		Text:   "какая погода",
		Levels: []int{4096, 16384, 32768, 65536},
	})
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if res.ContextScore < 0.13 || res.ContextScore > 0.15 {
		t.Errorf("score = %v", res.ContextScore)
	}
}

func TestSelectFailOpen(t *testing.T) {
	// 500 → nil, nil (fail-open, не ошибка для вызывающего)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	c := newTestClient(srv.URL)
	res, err := c.Select(context.Background(), Question{Text: "x"})
	if err != nil || res != nil {
		t.Errorf("500: want (nil, nil), got (%v, %v)", res, err)
	}
}

func TestSelectTimeoutFailOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(sampleResponse))
	}))
	defer srv.Close()
	c := newTestClient(srv.URL)
	c.Timeout = 50 * time.Millisecond
	res, err := c.Select(context.Background(), Question{Text: "x"})
	if err != nil || res != nil {
		t.Errorf("timeout: want (nil, nil) fail-open, got (%v, %v)", res, err)
	}
}

func TestPriorityChain(t *testing.T) {
	// первая модель 429 → вторая отвечает
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(429)
			return
		}
		_, _ = w.Write([]byte(sampleResponse))
	}))
	defer srv.Close()
	c := newTestClient(srv.URL)
	res, err := c.SelectChain(context.Background(), []string{"m1", "m2"}, Question{Text: "x"})
	if err != nil || res == nil {
		t.Fatalf("chain: %v / %v", res, err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func TestChainAllFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
	}))
	defer srv.Close()
	c := newTestClient(srv.URL)
	res, err := c.SelectChain(context.Background(), []string{"m1", "m2"}, Question{Text: "x"})
	if res != nil || err != nil {
		t.Errorf("all 429: want (nil, nil), got (%v, %v)", res, err)
	}
}

var _ = json.Marshal // keep import

// badServer — всегда 500.
func badServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
}

// okServer — отдаёт sampleResponse.
func okServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleResponse))
	}))
}
