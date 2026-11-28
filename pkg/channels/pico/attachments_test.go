package pico

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
)

func dataURLFor(contentType string, data []byte) string {
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func TestParseFileAttachmentsAcceptsAnyFile(t *testing.T) {
	payload := []any{
		map[string]any{
			"type":         "file",
			"filename":     "Отчёт 2026.pdf",
			"content_type": "application/pdf",
			"data_url":     dataURLFor("application/pdf", []byte("%PDF-1.4 test")),
		},
		map[string]any{
			"type":     "file",
			"filename": "archive.zip",
			"data_url": dataURLFor("application/zip", []byte("PK\x03\x04")),
		},
	}

	files, err := parseFileAttachments(payload)
	if err != nil {
		t.Fatalf("parseFileAttachments() error = %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(files))
	}
	if files[0].Filename != "Отчёт 2026.pdf" {
		t.Errorf("filename = %q, want %q", files[0].Filename, "Отчёт 2026.pdf")
	}
	if files[0].ContentType != "application/pdf" {
		t.Errorf("content type = %q, want application/pdf", files[0].ContentType)
	}
	if string(files[0].Data) != "%PDF-1.4 test" {
		t.Errorf("data = %q", string(files[0].Data))
	}
	if files[1].ContentType != "application/zip" {
		t.Errorf("content type = %q, want application/zip", files[1].ContentType)
	}
}

func TestParseFileAttachmentsSkipsImages(t *testing.T) {
	payload := []any{
		map[string]any{
			"type": "image",
			"url":  "data:image/png;base64,AAAA",
		},
		map[string]any{
			"type":     "file",
			"filename": "notes.txt",
			"data_url": dataURLFor("text/plain", []byte("hi")),
		},
	}

	files, err := parseFileAttachments(payload)
	if err != nil {
		t.Fatalf("parseFileAttachments() error = %v", err)
	}
	if len(files) != 1 || files[0].Filename != "notes.txt" {
		t.Fatalf("expected only the text file, got %+v", files)
	}
}

func TestParseFileAttachmentsRejectsOversizedFile(t *testing.T) {
	big := make([]byte, config.DefaultMaxMediaSize+1)
	payload := []any{
		map[string]any{
			"type":     "file",
			"filename": "big.bin",
			"data_url": dataURLFor("application/octet-stream", big),
		},
	}

	if _, err := parseFileAttachments(payload); err == nil {
		t.Fatal("expected an error for an oversized file")
	}
}

func TestParseFileAttachmentsRejectsTooMany(t *testing.T) {
	payload := make([]any, 0, maxPicoFileAttachments+1)
	for i := 0; i < maxPicoFileAttachments+1; i++ {
		payload = append(payload, map[string]any{
			"type":     "file",
			"filename": "f.txt",
			"data_url": dataURLFor("text/plain", []byte("x")),
		})
	}

	if _, err := parseFileAttachments(payload); err == nil {
		t.Fatal("expected an error for too many attachments")
	}
}

func TestSanitizeAttachmentFilenameStripsPaths(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd":     "passwd",
		`C:\windows\evil.exe`:  "evil.exe",
		"  report final.pdf  ": "report final.pdf",
		"bad\x00name.txt":      "badname.txt",
		"":                     "",
		"..":                   "",
	}
	for input, want := range cases {
		if got := sanitizeAttachmentFilename(input); got != want {
			t.Errorf("sanitizeAttachmentFilename(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAppendUploadHints(t *testing.T) {
	hints := []string{"[upload: a.pdf (application/pdf, 1.0 KB)]\n[file]"}

	if got := appendUploadHints("смотри", hints); got != "смотри\n"+hints[0] {
		t.Errorf("appendUploadHints() = %q", got)
	}
	if got := appendUploadHints("   ", hints); got != hints[0] {
		t.Errorf("appendUploadHints() with empty content = %q", got)
	}
	if got := appendUploadHints("текст", nil); got != "текст" {
		t.Errorf("appendUploadHints() without hints = %q", got)
	}
}

func TestStoreUploadedFilesWritesOriginalName(t *testing.T) {
	store := media.NewFileMediaStore()
	channel := newTestPicoChannel(t)
	channel.SetMediaStore(store)

	refs, hints, err := channel.storeUploadedFiles([]picoFileAttachment{
		{Filename: "report.pdf", ContentType: "application/pdf", Data: []byte("data")},
	}, "pico:chat:msg")
	if err != nil {
		t.Fatalf("storeUploadedFiles() error = %v", err)
	}
	if len(refs) != 1 || !strings.HasPrefix(refs[0], "media://") {
		t.Fatalf("unexpected refs: %+v", refs)
	}
	if len(hints) != 1 || !strings.Contains(hints[0], "report.pdf") {
		t.Fatalf("unexpected hints: %+v", hints)
	}

	path, meta, err := store.ResolveWithMeta(refs[0])
	if err != nil {
		t.Fatalf("resolve stored ref: %v", err)
	}
	if filepath.Base(path) != "report.pdf" {
		t.Errorf("stored base name = %q, want report.pdf", filepath.Base(path))
	}
	if meta.Filename != "report.pdf" {
		t.Errorf("meta filename = %q", meta.Filename)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data" {
		t.Errorf("stored content = %q, err = %v", string(data), err)
	}
}
