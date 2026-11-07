package app

// Phase C: attachments and image conversion.
//
// Staged files live in the composer. On submit they become llm parts for the
// root agent: a text part first, then each attachment in order. Images within
// the size limit are embedded as data URLs; larger images are reported and
// dropped. Non-image files become capped text parts, and binary files become a
// short metadata note instead of raw bytes. Child agents only accept text, so
// their messages carry a metadata note that never pretends the bytes arrived.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/input"
)

const (
	maxImageBytes      = 12 << 20
	maxAttachmentText  = 64 << 10
	attachmentHeadRead = 512
	attachmentQueueTag = "(attachments)"
)

// AddAttachment stages path in the composer, rejecting directories and
// duplicate files.
func (m *Model) AddAttachment(path string) error {
	if err := regularAttachment(path); err != nil {
		return err
	}
	return m.input.AddAttachment(path)
}

// regularAttachment rejects FIFOs, devices and other non-regular files before
// the composer or a submission goroutine opens them.
func regularAttachment(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	return nil
}

// Attachments returns a copy of the staged files.
func (m *Model) Attachments() []input.Attachment { return m.input.Attachments() }

// ClearAttachments drops every staged file.
func (m *Model) ClearAttachments() { m.input.ClearAttachments() }

// RemoveAttachment drops one staged file by index.
func (m *Model) RemoveAttachment(index int) { m.input.RemoveAttachment(index) }

// ReadAttachmentParts builds the ordered llm parts for text and attachments.
// It reads at most maxAttachmentText bytes per non-image file and embeds
// images up to maxImageBytes. Problems are user-facing sentences for files
// that were dropped; callers surface them as issues.
func ReadAttachmentParts(text string, attachments []input.Attachment) ([]llm.Part, []string) {
	parts := make([]llm.Part, 0, len(attachments)+1)
	if strings.TrimSpace(text) != "" {
		parts = append(parts, llm.Part{Kind: llm.PartText, Text: text})
	}
	var problems []string
	for _, attachment := range attachments {
		if isImageAttachment(attachment) {
			if attachment.Size > maxImageBytes {
				problems = append(problems, fmt.Sprintf("%s is %s; images over %s were not sent",
					attachment.Name, humanBytes(attachment.Size), humanBytes(maxImageBytes)))
				continue
			}
			if err := regularAttachment(attachment.Path); err != nil {
				problems = append(problems, fmt.Sprintf("%s could not be read: %v", attachment.Name, err))
				continue
			}
			data, err := os.ReadFile(attachment.Path)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s could not be read: %v", attachment.Name, err))
				continue
			}
			if int64(len(data)) > maxImageBytes {
				problems = append(problems, fmt.Sprintf("%s grew past %s while sending and was not attached",
					attachment.Name, humanBytes(maxImageBytes)))
				continue
			}
			mimeType := attachment.MIME
			if mimeType == "" {
				mimeType = imageMIME(attachment.Path)
			}
			parts = append(parts, llm.ImagePart(attachment.Name, mimeType, data))
			continue
		}
		part, problem := readFilePart(attachment)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		parts = append(parts, part)
	}
	return parts, problems
}

func readFilePart(attachment input.Attachment) (llm.Part, string) {
	if err := regularAttachment(attachment.Path); err != nil {
		return llm.Part{}, fmt.Sprintf("%s could not be read: %v", attachment.Name, err)
	}
	file, err := os.Open(attachment.Path)
	if err != nil {
		return llm.Part{}, fmt.Sprintf("%s could not be read: %v", attachment.Name, err)
	}
	defer func() { _ = file.Close() }()

	head := make([]byte, attachmentHeadRead)
	n, _ := io.ReadFull(file, head)
	head = head[:n]
	if attachmentBinary(attachment, head) {
		return llm.Part{
			Kind: llm.PartText,
			Text: fmt.Sprintf("Attached file: %s\n[binary file, %s; contents not included]",
				attachment.Path, humanBytes(attachment.Size)),
		}, ""
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return llm.Part{}, fmt.Sprintf("%s could not be read: %v", attachment.Name, err)
	}
	limited := io.LimitReader(file, maxAttachmentText+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return llm.Part{}, fmt.Sprintf("%s could not be read: %v", attachment.Name, err)
	}
	body := string(data)
	truncated := len(data) > maxAttachmentText
	if truncated {
		body = string(data[:maxAttachmentText])
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Attached file: %s\n%s", attachment.Path, body)
	if truncated {
		fmt.Fprintf(&text, "\n\n[truncated: showing the first %s of %s]",
			humanBytes(maxAttachmentText), humanBytes(attachment.Size))
	}
	return llm.Part{Kind: llm.PartText, Text: text.String()}, ""
}

// attachmentBinary reports whether bytes should be represented by a metadata
// note instead of being pasted into a text part.
func attachmentBinary(attachment input.Attachment, head []byte) bool {
	if bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(head) {
		return true
	}
	mimeType := strings.ToLower(strings.TrimSpace(attachment.MIME))
	switch {
	case mimeType == "", mimeType == "application/octet-stream":
		return false
	case strings.HasPrefix(mimeType, "text/"):
		return false
	case mimeType == "application/json", mimeType == "application/xml",
		mimeType == "application/javascript", mimeType == "application/x-javascript",
		mimeType == "application/yaml", mimeType == "application/x-yaml",
		mimeType == "application/toml", mimeType == "application/sql",
		strings.HasSuffix(mimeType, "+json"), strings.HasSuffix(mimeType, "+xml"):
		return false
	default:
		return true
	}
}

// ChildAttachmentNote describes staged files for a subagent, which only
// accepts text. It never includes file contents or image bytes.
func ChildAttachmentNote(attachments []input.Attachment) string {
	if len(attachments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Attachments (metadata only; subagents cannot receive file or image contents):")
	for _, attachment := range attachments {
		kind := "file"
		if isImageAttachment(attachment) {
			kind = "image"
		}
		fmt.Fprintf(&b, "\n- %s (%s, %s)", attachment.Name, kind, humanBytes(attachment.Size))
	}
	return b.String()
}

func isImageAttachment(attachment input.Attachment) bool {
	if strings.HasPrefix(strings.ToLower(attachment.MIME), "image/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(attachment.Name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

func imageMIME(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return "application/octet-stream"
}

func humanBytes(size int64) string {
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
			return strings.TrimSuffix(fmt.Sprintf("%.1f", value), ".0") + " " + suffix
		}
	}
	return fmt.Sprintf("%.0f PB", value)
}

// attachmentQueueDisplay is the pending-feed label for a message whose only
// payload is attachments. Agent queue messages keep empty text; the display
// label is removed when the agent commits the message.
func attachmentQueueDisplay(attachments []input.Attachment) string {
	names := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		names = append(names, attachment.Name)
	}
	return attachmentQueueTag + " " + strings.Join(names, ", ")
}

// dequeueAttachment removes the oldest pending attachment-only message once
// the agent commits it.
func (m *Model) dequeueAttachment() {
	for i, queued := range m.queued {
		if strings.HasPrefix(queued, attachmentQueueTag) {
			m.queued = append(m.queued[:i], m.queued[i+1:]...)
			m.feed.Unqueue([]string{queued})
			return
		}
	}
}

// rootSendMsg carries the result of reading attachment files from a tea.Cmd.
type rootSendMsg struct {
	gen         int
	recipient   string
	text        string
	display     string
	attachments []input.Attachment
	parts       []llm.Part
	problems    []string
}

func init() {
	registerMessage(func(m *Model, msg rootSendMsg) tea.Cmd { return m.onRootSend(msg) })
}

func (m *Model) rootSendCommand(text string, attachments []input.Attachment) tea.Cmd {
	gen, recipient := m.gen, m.Recipient()
	return func() tea.Msg {
		parts, problems := ReadAttachmentParts(text, attachments)
		return rootSendMsg{
			gen: gen, recipient: recipient, text: text, attachments: attachments,
			parts: parts, problems: problems,
			display: firstNonEmpty(text, attachmentQueueDisplay(attachments)),
		}
	}
}

func (m *Model) onRootSend(msg rootSendMsg) tea.Cmd {
	if msg.gen != m.gen {
		return nil
	}
	for _, problem := range msg.problems {
		m.addIssue(IssueWarn, "attachment not sent", problem, true, nil)
	}
	if len(msg.parts) == 0 {
		if strings.TrimSpace(msg.text) != "" {
			m.attachmentSendFailed(msg.recipient, msg.text, "")
		}
		return m.animate()
	}
	if m.session == nil || m.session.Agent == nil {
		m.attachmentSendFailed(msg.recipient, msg.text, "no session")
		return nil
	}
	return m.deliverRoot(msg.text, msg.parts, msg.display)
}

// deliverRoot hands ordered parts to the root agent, updates the pending feed
// and clears the submitted draft and staged files.
func (m *Model) deliverRoot(text string, parts []llm.Part, display string) tea.Cmd {
	if m.session == nil || m.session.Agent == nil {
		m.attachmentSendFailed(m.Recipient(), text, "no session")
		return nil
	}
	recipient := m.Recipient()
	if display == "" {
		display = text
	}
	m.enqueueDisplay(display)
	m.session.Agent.Submit(llm.UserContent(llm.OriginTyped, "", parts...))
	if m.viewingAgent(domainRoot) {
		m.view.Bottom()
	}
	m.receivedDraft(recipient)
	m.recordTimeline("send", recipient, display, "")
	return tea.Batch(m.rememberPrompt(text), m.animate())
}

// attachmentSendFailed restores text to the composer (or the recipient's
// draft) without touching staged attachments, so nothing is silently lost.
func (m *Model) attachmentSendFailed(recipient, text, detail string) {
	if state := cStateFor(m); state.keepDraft == recipient {
		state.keepDraft = ""
	}
	if detail != "" {
		m.addIssue(IssueWarn, "message could not be sent", detail, true, nil)
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	if m.Recipient() == recipient {
		m.restoreComposer(text)
		m.saveDraft()
		return
	}
	existing := m.drafts[recipient]
	if existing == "" {
		m.persistDraft(recipient, text)
		return
	}
	m.persistDraft(recipient, text+"\n\n"+existing)
}

// receivedDraft clears the persisted draft and staged files for a message that
// reached its recipient.
func (m *Model) receivedDraft(recipient string) {
	state := cStateFor(m)
	if state.keepDraft == recipient {
		// The composer still holds the text that was present before a queued
		// message was pulled in; it must stay a draft after the edited send.
		state.keepDraft = ""
	} else {
		m.clearDraftFor(recipient)
	}
	if m.Recipient() == recipient {
		m.input.ClearAttachments()
	}
}
