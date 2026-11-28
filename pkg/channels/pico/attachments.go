package pico

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/media"
)

// maxPicoFileAttachments bounds how many files one chat message may carry.
const maxPicoFileAttachments = 10

// picoFileAttachment is a non-image file uploaded from the web chat.
type picoFileAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// parseFileAttachments extracts non-image attachments from a message payload.
//
// Images keep using the legacy inline data URL path (parseInlineImageMedia) so
// vision models still receive base64 data. Everything else is stored in the
// media store and referenced as media://<id>: the session then keeps a short
// durable ref instead of megabytes of base64, and the agent gets a real file
// path through the usual [file:/path] tag.
func parseFileAttachments(raw any) ([]picoFileAttachment, error) {
	if raw == nil {
		return nil, nil
	}

	values, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("attachments must be an array")
	}
	if len(values) > maxPicoFileAttachments {
		return nil, fmt.Errorf(
			"too many attachments: %d (limit %d)",
			len(values),
			maxPicoFileAttachments,
		)
	}

	files := make([]picoFileAttachment, 0, len(values))
	for i, item := range values {
		attachment, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("attachments[%d]: attachment must be an object", i)
		}

		attachmentType, _ := attachment["type"].(string)
		switch strings.ToLower(strings.TrimSpace(attachmentType)) {
		case "image", "audio", "video":
			// Images come through the legacy inline path; audio/video are not
			// produced by the web composer yet.
			continue
		}

		dataURL, _ := attachment["data_url"].(string)
		if strings.TrimSpace(dataURL) == "" {
			dataURL, _ = attachment["url"].(string)
		}
		dataURL = strings.TrimSpace(dataURL)
		if dataURL == "" {
			continue
		}

		contentType, data, err := decodeAttachmentDataURL(dataURL)
		if err != nil {
			return nil, fmt.Errorf("attachments[%d]: %w", i, err)
		}

		if contentType == "" {
			if metaType, _ := attachment["content_type"].(string); strings.TrimSpace(metaType) != "" {
				contentType = strings.TrimSpace(metaType)
			}
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		filename, _ := attachment["filename"].(string)
		filename = sanitizeAttachmentFilename(filename)
		if filename == "" {
			filename = fmt.Sprintf("file-%d", i+1)
		}

		files = append(files, picoFileAttachment{
			Filename:    filename,
			ContentType: contentType,
			Data:        data,
		})
	}

	return files, nil
}

// decodeAttachmentDataURL decodes a base64 data URL and enforces the media size
// limit. The media type from the data URL header is returned when present.
func decodeAttachmentDataURL(dataURL string) (string, []byte, error) {
	header, data, found := strings.Cut(dataURL, ",")
	if !found || strings.TrimSpace(data) == "" {
		return "", nil, fmt.Errorf("file data URL is malformed")
	}
	if !strings.HasPrefix(header, "data:") || !strings.Contains(header, ";base64") {
		return "", nil, fmt.Errorf("file data URL must be base64 encoded")
	}

	contentType, _, _ := strings.Cut(strings.TrimPrefix(header, "data:"), ";")
	contentType = strings.ToLower(strings.TrimSpace(contentType))

	data = strings.TrimSpace(data)
	limit := config.DefaultMaxMediaSize
	if base64.StdEncoding.DecodedLen(len(data)) > limit {
		return "", nil, fmt.Errorf("file exceeds %d byte limit", limit)
	}

	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", nil, fmt.Errorf("invalid base64 file data")
	}
	if len(decoded) > limit {
		return "", nil, fmt.Errorf("file exceeds %d byte limit", limit)
	}

	return contentType, decoded, nil
}

// sanitizeAttachmentFilename keeps the readable part of an uploaded file name
// and drops anything that could escape the target directory.
func sanitizeAttachmentFilename(name string) string {
	name = strings.TrimSpace(name)
	if idx := strings.LastIndexAny(name, "/\\"); idx >= 0 {
		name = name[idx+1:]
	}

	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20, r == 0x7f:
			continue
		case strings.ContainsRune(`<>:"|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}

	cleaned := strings.Trim(b.String(), " .")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}

	const maxNameLen = 120
	runes := []rune(cleaned)
	if len(runes) <= maxNameLen {
		return cleaned
	}

	ext := filepath.Ext(cleaned)
	keep := maxNameLen - len([]rune(ext))
	if keep < 1 {
		return string(runes[:maxNameLen])
	}
	return string(runes[:keep]) + ext
}

// storeUploadedFiles writes parsed attachments into the media store and returns
// their refs together with hints that tell the agent the original file name,
// type and size. Files that fail to store are skipped (logged), so one bad file
// never drops the whole message.
func (c *PicoChannel) storeUploadedFiles(
	files []picoFileAttachment,
	scope string,
) (refs []string, hints []string, err error) {
	if len(files) == 0 {
		return nil, nil, nil
	}

	store := c.GetMediaStore()
	if store == nil {
		return nil, nil, fmt.Errorf("no media store available")
	}

	for _, file := range files {
		path, writeErr := writeUploadFile(file)
		if writeErr != nil {
			logger.WarnCF("pico", "Failed to write uploaded file", map[string]any{
				"filename": file.Filename,
				"error":    writeErr.Error(),
			})
			continue
		}

		ref, storeErr := store.Store(path, media.MediaMeta{
			Filename:      file.Filename,
			ContentType:   file.ContentType,
			Source:        "pico",
			CleanupPolicy: media.CleanupPolicyDeleteOnCleanup,
		}, scope)
		if storeErr != nil {
			logger.WarnCF("pico", "Failed to store uploaded file", map[string]any{
				"filename": file.Filename,
				"error":    storeErr.Error(),
			})
			continue
		}

		refs = append(refs, ref)
		hints = append(hints, uploadHint(file))
	}

	return refs, hints, nil
}

// writeUploadFile puts the payload on disk under the original (sanitized) name:
// the media store persists files by their base name, so the agent sees
// "report.pdf" instead of a random temp name.
func writeUploadFile(file picoFileAttachment) (string, error) {
	dir, err := os.MkdirTemp(media.TempDir(), "pico-upload-")
	if err != nil {
		return "", err
	}

	path := filepath.Join(dir, file.Filename)
	if err := os.WriteFile(path, file.Data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// uploadHint describes the upload for the agent. The following [file] tag is
// replaced with [file:/path] by the agent's path-tag injection.
func uploadHint(file picoFileAttachment) string {
	return fmt.Sprintf("[upload: %s (%s, %s)]\n[file]",
		file.Filename,
		file.ContentType,
		humanSize(len(file.Data)),
	)
}

func humanSize(size int) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}

	value := float64(size)
	for _, suffix := range []string{"KB", "MB", "GB"} {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.1f TB", value/unit)
}

// appendUploadHints appends upload descriptions to the message content so the
// agent knows the original names even though the path tags come later.
func appendUploadHints(content string, hints []string) string {
	if len(hints) == 0 {
		return content
	}

	base := strings.TrimSpace(content)
	if base == "" {
		return strings.Join(hints, "\n")
	}
	return base + "\n" + strings.Join(hints, "\n")
}
