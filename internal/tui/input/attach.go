package input

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	xansi "github.com/charmbracelet/x/ansi"
)

const (
	attachmentPreviewBytes = 512
	attachmentNameRunes    = 64
)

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

// AddAttachment stages path. Only regular files are accepted; duplicates
// (including hard links and symlinks to the same file) are ignored. Large
// files are read for at most a small preview prefix.
func (m *Model) AddAttachment(path string) error {
	clean, info, head, err := inspectAttachment(path)
	if err != nil {
		return err
	}
	for _, existing := range m.attachments {
		if existing.Path == clean || sameAttachment(existing.Path, info) {
			return nil
		}
	}
	mediaType := attachmentMIME(clean, head)
	preview := ""
	if !isImageFile(clean) {
		preview = textPreview(head)
	}
	m.attachments = append(m.attachments, Attachment{
		Path: clean, Name: sanitizeAttachmentName(filepath.Base(clean)), MIME: mediaType,
		Size: info.Size(), Preview: preview,
	})
	return nil
}

// sameAttachment reports whether path names the same file as info. It lets
// hard links and differently spelled symlink paths dedupe by identity instead
// of by string equality.
func sameAttachment(path string, info os.FileInfo) bool {
	other, err := os.Stat(path)
	return err == nil && os.SameFile(other, info)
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

// inspectAttachment validates path and reads a bounded preview. Non-regular
// files (directories, FIFOs, sockets, devices) are rejected from Stat before
// any open, so /dev/null and a writer-less FIFO can never block or be staged.
// The opened file is checked again to narrow the Stat/open race, and
// O_NONBLOCK keeps a quickly swapped FIFO from hanging the open itself.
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
	if !info.Mode().IsRegular() {
		return "", nil, nil, nonRegularAttachmentError(clean, info)
	}
	file, err := os.OpenFile(clean, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", nil, nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", nil, nil, err
	}
	if !opened.Mode().IsRegular() {
		return "", nil, nil, nonRegularAttachmentError(clean, opened)
	}
	head := make([]byte, attachmentPreviewBytes)
	n, readErr := io.ReadFull(file, head)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return "", nil, nil, readErr
	}
	return clean, opened, head[:n], nil
}

func nonRegularAttachmentError(path string, info os.FileInfo) error {
	kind := "is not a regular file"
	switch {
	case info.IsDir():
		kind = "is a directory"
	case info.Mode()&os.ModeNamedPipe != 0:
		kind = "is a named pipe"
	case info.Mode()&os.ModeSocket != 0:
		kind = "is a socket"
	case info.Mode()&os.ModeDevice != 0:
		kind = "is a device"
	}
	return fmt.Errorf("input: attachment %q %s", path, kind)
}

// sanitizeAttachmentName makes a display name safe for a single rendered row:
// ANSI escapes are stripped, control characters (newline, tab, ESC) become a
// single space, runs of whitespace collapse, and the result is truncated. This
// keeps View line count, Height and Cursor offsets in agreement.
func sanitizeAttachmentName(name string) string {
	name = xansi.Strip(name)
	var b strings.Builder
	space := false
	for _, r := range name {
		switch {
		case unicode.IsControl(r) || unicode.IsSpace(r):
			if !space {
				b.WriteByte(' ')
				space = true
			}
		default:
			b.WriteRune(r)
			space = false
		}
	}
	clean := strings.TrimSpace(b.String())
	runes := []rune(clean)
	if len(runes) > attachmentNameRunes {
		clean = strings.TrimSpace(string(runes[:attachmentNameRunes])) + "…"
	}
	if clean == "" {
		return "file"
	}
	return clean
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
