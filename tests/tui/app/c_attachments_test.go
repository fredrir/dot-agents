package app_test

// Phase C attachment and image conversion tests.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/agent"
	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/tui/app"
	"github.com/fredrir/dot-agents/internal/tui/input"
)

func cStage(t *testing.T, path string) input.Attachment {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return input.Attachment{Path: path, Name: filepath.Base(path), Size: info.Size()}
}

func TestCReadAttachmentPartsTextImageAndBinary(t *testing.T) {
	dir := t.TempDir()
	textPath := filepath.Join(dir, "notes.txt")
	require.NoError(t, os.WriteFile(textPath, []byte("hello\nworld"), 0o600))
	imagePath := filepath.Join(dir, "shot.png")
	require.NoError(t, os.WriteFile(imagePath, []byte{0x89, 'P', 'N', 'G', 0, 1, 2}, 0o600))
	binaryPath := filepath.Join(dir, "blob.bin")
	require.NoError(t, os.WriteFile(binaryPath, []byte{0, 'S', 'E', 'C', 'R', 'E', 'T'}, 0o600))

	text := cStage(t, textPath)
	text.MIME = "text/plain"
	image := cStage(t, imagePath)
	image.MIME = "image/png"
	binary := cStage(t, binaryPath)
	binary.MIME = "application/octet-stream"

	parts, problems := app.ReadAttachmentParts("prompt first", []input.Attachment{image, text, binary})
	require.Empty(t, problems)
	require.Len(t, parts, 4, "text plus one part per attachment")
	require.Equal(t, llm.PartText, parts[0].Kind)
	require.Equal(t, "prompt first", parts[0].Text)
	require.Equal(t, llm.PartImage, parts[1].Kind)
	require.Equal(t, "shot.png", parts[1].Name)
	require.Equal(t, "image/png", parts[1].MIMEType)
	require.True(t, strings.HasPrefix(parts[1].Text, "data:image/png;base64,"))

	require.Equal(t, llm.PartText, parts[2].Kind)
	require.Contains(t, parts[2].Text, "Attached file: "+textPath)
	require.Contains(t, parts[2].Text, "hello\nworld")
	require.Equal(t, llm.PartText, parts[3].Kind)
	require.Contains(t, parts[3].Text, "binary file")
	require.NotContains(t, parts[3].Text, "\x00")
	require.NotContains(t, parts[3].Text, "SECRET")
}

func TestCReadAttachmentPartsCapsAndDropsOversize(t *testing.T) {
	dir := t.TempDir()
	largePath := filepath.Join(dir, "large.txt")
	require.NoError(t, os.WriteFile(largePath, bytes.Repeat([]byte("a"), 70<<10), 0o600))
	large := cStage(t, largePath)
	large.MIME = "text/plain"

	parts, problems := app.ReadAttachmentParts("", []input.Attachment{large})
	require.Empty(t, problems)
	require.Len(t, parts, 1)
	require.Contains(t, parts[0].Text, "[truncated:")
	require.Less(t, len(parts[0].Text), 70<<10, "the text part is capped below the file size")
	require.LessOrEqual(t, len(parts[0].Text), (64<<10)+500)

	hugeImage := input.Attachment{
		Path: filepath.Join(dir, "huge.png"), Name: "huge.png",
		MIME: "image/png", Size: 13 << 20,
	}
	parts, problems = app.ReadAttachmentParts("", []input.Attachment{hugeImage})
	require.Empty(t, parts, "oversize images are not submitted")
	require.Len(t, problems, 1)
	require.Contains(t, problems[0], "huge.png")
	require.Contains(t, problems[0], "not sent")
}

func TestCChildAttachmentNoteIsMetadataOnly(t *testing.T) {
	note := app.ChildAttachmentNote([]input.Attachment{
		{Path: "/tmp/a.png", Name: "a.png", MIME: "image/png", Size: 1200},
		{Path: "/tmp/b.txt", Name: "b.txt", MIME: "text/plain", Size: 12},
	})
	require.Contains(t, note, "a.png")
	require.Contains(t, note, "image")
	require.Contains(t, note, "1.2 KB")
	require.Contains(t, note, "b.txt")
	require.Contains(t, note, "file")
	require.Contains(t, note, "subagents cannot receive")
	require.NotContains(t, note, "data:")
}

func TestCAttachmentsClearedAfterSuccessfulRootSubmit(t *testing.T) {
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.txt")
	require.NoError(t, os.WriteFile(notes, []byte("attached body"), 0o600))

	model, fake := cBoundModel(t, app.Deps{})
	model.SetComposer("review this")
	require.NoError(t, model.AddAttachment(notes))
	require.Len(t, model.Attachments(), 1)

	cmd := cEnter(t, model)
	require.NotNil(t, cmd)
	cApply(t, model, cExecTree(cmd))

	queued := fake.Queued()
	require.Len(t, queued, 1)
	require.Len(t, queued[0].Parts, 2, "text part plus the attached file")
	require.Equal(t, llm.PartText, queued[0].Parts[0].Kind)
	require.Contains(t, queued[0].Parts[1].Text, "attached body")
	require.Empty(t, model.Attachments(), "staged files clear after a successful submit")
	require.Len(t, model.Queue(), 1, "the message is shown as pending until the agent commits it")
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventMessage, Message: queued[0]})
	require.Empty(t, model.Queue(), "the pending display is dequeued once committed")
}

func TestCImageAttachmentSubmit(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "pixel.png")
	require.NoError(t, os.WriteFile(image, []byte{0x89, 'P', 'N', 'G'}, 0o600))
	model, fake := cBoundModel(t, app.Deps{})
	require.NoError(t, model.AddAttachment(image))
	cmd := cEnter(t, model)
	cApply(t, model, cExecTree(cmd))
	queued := fake.Queued()
	require.Len(t, queued, 1)
	require.Len(t, queued[0].Parts, 1, "an attachment-only message has no empty text part")
	require.Equal(t, llm.PartImage, queued[0].Parts[0].Kind)
	require.Equal(t, "pixel.png", queued[0].Parts[0].Name)
	require.Len(t, model.Queue(), 1)
	model.ApplyAgentEvent(agent.Event{Kind: agent.EventMessage, Message: queued[0]})
	require.Empty(t, model.Queue(), "attachment-only pending label is retired")
}

func TestCNonRegularAttachmentRejectedWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	model := cNewModel(t, app.Deps{})
	require.Error(t, model.AddAttachment(fifo), "FIFOs are rejected before opening")
	require.Empty(t, model.Attachments())

	_, problems := app.ReadAttachmentParts("", []input.Attachment{
		{Path: fifo, Name: "pipe", MIME: "text/plain"},
	})
	require.NotEmpty(t, problems)
	require.Contains(t, problems[0], "not a regular file")
}
