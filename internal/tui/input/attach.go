package input

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	xansi "github.com/charmbracelet/x/ansi"
)

const attachmentPreviewBytes = 512

// Attachment is a file staged with the prompt. Preview holds a short text
// snippet for text-like files; images use the MIME type and the "image" chip
// label instead.
type Attachment struct {
	Path    string
	Name    string
	MIME    string
	Size    int64
	Preview string
}

// AddAttachment stages path. Only regular files are accepted; duplicates are
// ignored. Large files are read for at most a small preview prefix.
func (m *Model) AddAttachment(path string) error {
	clean, info, head, err := inspectAttachment(path)
	if err != nil {
		return err
	}
	for _, existing := range m.attachments {
		if existing.Path == clean {
			return nil
		}
	}
	mediaType := attachmentMIME(clean, head)
	preview := ""
	if !isImageFile(clean) {
		preview = textPreview(head)
	}
	m.attachments = append(m.attachments, Attachment{
		Path: clean, Name: filepath.Base(clean), MIME: mediaType,
		Size: info.Size(), Preview: preview,
	})
	return nil
}

// Attachments returns a copy of the staged files.
func (m *Model) Attachments() []Attachment {
	out := make([]Attachment, len(m.attachments))
	copy(out, m.attachments)
	return out
}

// RemoveAttachment drops the attachment at index. Out-of-range indexes are a
// no-op.
func (m *Model) RemoveAttachment(index int) {
	if index < 0 || index >= len(m.attachments) {
		return
	}
	m.attachments = append(m.attachments[:index], m.attachments[index+1:]...)
}

// ClearAttachments drops every staged file without touching the text value.
func (m *Model) ClearAttachments() { m.attachments = nil }

// attachmentLines lays out compact chips above the text, wrapping to width.
func (m *Model) attachmentLines(width int) []string {
	if len(m.attachments) == 0 {
		return nil
	}
	width = max(width, 1)
	chips := make([]string, 0, len(m.attachments))
	for _, attachment := range m.attachments {
		label := "file"
		if isImageFile(attachment.Path) || strings.HasPrefix(attachment.MIME, "image/") {
			label = "image"
		}
		chip := m.theme.Warning.Render("["+label+"]") + " " +
			m.theme.Text.Render(attachment.Name) + " " +
			m.theme.Faint.Render(formatSize(attachment.Size))
		chips = append(chips, xansi.Truncate(chip, width, "…"))
	}

	var lines []string
	current := ""
	for _, chip := range chips {
		switch {
		case current == "":
			current = chip
		case xansi.StringWidth(current)+2+xansi.StringWidth(chip) <= width:
			current += "  " + chip
		default:
			lines = append(lines, current)
			current = chip
		}
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func inspectAttachment(path string) (string, os.FileInfo, []byte, error) {
	expanded, err := expandHome(path)
	if err != nil {
		return "", nil, nil, err
	}
	clean := filepath.Clean(expanded)
	info, err := os.Stat(clean)
	if err != nil {
		return "", nil, nil, err
	}
	if info.IsDir() {
		return "", nil, nil, fmt.Errorf("input: attachment %q is a directory", clean)
	}
	head := make([]byte, attachmentPreviewBytes)
	file, err := os.Open(clean)
	if err != nil {
		return "", nil, nil, err
	}
	defer file.Close()
	n, _ := file.Read(head)
	return clean, info, head[:n], nil
}

func attachmentMIME(path string, head []byte) string {
	if mediaType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); mediaType != "" {
		if parsed, _, err := mime.ParseMediaType(mediaType); err == nil {
			return parsed
		}
		return mediaType
	}
	if len(head) > 0 {
		if parsed, _, err := mime.ParseMediaType(http.DetectContentType(head)); err == nil {
			return parsed
		}
	}
	return "application/octet-stream"
}

func isImageFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// textPreview keeps the first printable line-ish snippet of head.
func textPreview(head []byte) string {
	if len(head) == 0 {
		return ""
	}
	text := strings.ToValidUTF8(string(head), " ")
	var b strings.Builder
	lastSpace := false
	for _, r := range text {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case unicode.IsControl(r):
			// skip
		case unicode.IsSpace(r):
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		default:
			b.WriteRune(r)
			lastSpace = false
		}
		if b.Len() >= 160 {
			break
		}
	}
	preview := strings.TrimSpace(b.String())
	runes := []rune(preview)
	if len(runes) > 80 {
		preview = string(runes[:80]) + "…"
	}
	return preview
}

func formatSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		value /= unit
		if value < unit {
			if value >= 10 {
				return fmt.Sprintf("%.0f %s", value, suffix)
			}
			formatted := fmt.Sprintf("%.1f", value)
			return strings.TrimSuffix(formatted, ".0") + " " + suffix
		}
	}
	return fmt.Sprintf("%.0f PB", value)
}

func expandHome(path string) (string, error) {
	if path == "~" {
		return os.UserHomeDir()
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}
