package pico

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
)

func TestMediaDownloadCORS(t *testing.T) {
	const page = "https://chat.example"
	path := filepath.Join(t.TempDir(), "d.png")
	if err := os.WriteFile(path, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name       string
		allowed    []string
		method     string
		token      string
		wantStatus int
		wantOrigin string
	}{
		{"preflight without token", []string{page}, http.MethodOptions, "", http.StatusNoContent, page},
		{"download", []string{page}, http.MethodGet, "test-token", http.StatusOK, page},
		{"no allow_origins means any page", nil, http.MethodGet, "test-token", http.StatusOK, page},
		{"foreign page", []string{"https://other.example"}, http.MethodOptions, "", http.StatusNoContent, ""},
		{"token is still required", []string{page}, http.MethodGet, "", http.StatusUnauthorized, page},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.PicoSettings{AllowOrigins: tt.allowed}
			cfg.SetToken("test-token")
			ch, err := NewPicoChannel(&config.Channel{Type: config.ChannelPico, Enabled: true}, cfg, bus.NewMessageBus())
			if err != nil {
				t.Fatal(err)
			}
			store := media.NewFileMediaStore()
			ch.SetMediaStore(store)
			ch.SetRunning(true)
			ref, err := store.Store(path, media.MediaMeta{Filename: "d.png", ContentType: "image/png"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			mediaURL, err := picoDownloadURLForRef(ref)
			if err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest(tt.method, mediaURL, nil)
			req.Header.Set("Origin", page)
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			rec := httptest.NewRecorder()
			ch.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tt.wantOrigin {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, tt.wantOrigin)
			}
		})
	}
}
