package transcript

import (
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
)

// Feed turns committed messages and live stream deltas into display blocks.
type Feed struct {
	blocks  []Block
	tools   map[string]*Tool
	live    map[int]Block
	pending []*User
}

func NewFeed() *Feed { return &Feed{tools: map[string]*Tool{}, live: map[int]Block{}} }

// Blocks lists committed and live blocks, then queued input, which always renders last.
func (f *Feed) Blocks() []Block {
	if len(f.pending) == 0 {
		return f.blocks
	}
	all := make([]Block, 0, len(f.blocks)+len(f.pending))
	all = append(all, f.blocks...)
	for _, user := range f.pending {
		all = append(all, user)
	}
	return all
}

func (f *Feed) Empty() bool { return len(f.blocks) == 0 && len(f.pending) == 0 }

func (f *Feed) Reset(messages []llm.Message) {
	f.blocks, f.tools, f.live, f.pending = nil, map[string]*Tool{}, map[int]Block{}, nil
	for _, message := range messages {
		f.Commit(message)
	}
}

func (f *Feed) Commit(message llm.Message) {
	switch message.Role {
	case llm.RoleUser:
		f.commitUser(message)
	case llm.RoleAssistant:
		f.commitAssistant(message, f.dropLive())
	case llm.RoleTool:
		for _, part := range message.Parts {
			if tool, ok := f.tools[part.ID]; ok {
				tool.Finish(part.Text, part.Summary, part.IsError)
			}
		}
	}
}

// Append adds an already committed block at the end of the feed. Live
// streamed blocks and queued input are left untouched. The app uses it for
// blocks it builds itself, such as direct shell commands.
func (f *Feed) Append(block Block) {
	if block == nil {
		return
	}
	f.blocks = append(f.blocks, block)
}

// AppendTool appends a finished tool block for output the app produced
// outside the agent loop, such as a direct "!command" shell run, and returns
// it. The tool is never running and can be toggled/opened like any other.
func (f *Feed) AppendTool(name, label, output, summary string, failed bool) *Tool {
	tool := &Tool{Name: name, Label: label, Output: output, Summary: summary, Failed: failed}
	f.Append(tool)
	return tool
}

func (f *Feed) commitUser(message llm.Message) {
	text := message.Text()
	attachments := attachmentsOf(message)
	switch message.Origin {
	case llm.OriginIdentity:
	case llm.OriginTyped, llm.OriginUser:
		f.unqueue(text)
		f.blocks = append(f.blocks, &User{Text: text, Attachments: attachments})
	case llm.OriginTask:
		f.blocks = append(f.blocks, &User{Text: protocol.TaskBody(text), Attachments: attachments})
	case llm.OriginSystem:
		f.blocks = append(f.blocks, &Notice{Text: text, Quiet: true})
	default:
		f.blocks = append(f.blocks, &Notice{Sender: senderOf(message), Text: text})
	}
}

// attachmentsOf collects images and other named non-text parts of a user
// message for display. The URL (which may be a data URL) stays out of the
// rendered transcript. Assistant images are ignored by commitAssistant.
func attachmentsOf(message llm.Message) []Attachment {
	var out []Attachment
	for _, part := range message.Parts {
		switch part.Kind {
		case llm.PartImage:
			out = append(out, Attachment{
				Name: part.Name, MIMEType: part.MIMEType, URL: part.Text,
				Size: dataURLSize(part.Text), IsImage: true,
			})
		case llm.PartText, llm.PartThinking, llm.PartToolCall, llm.PartToolResult:
		default:
			if part.Name != "" {
				out = append(out, Attachment{
					Name: part.Name, MIMEType: part.MIMEType, URL: part.Text,
					IsImage: strings.HasPrefix(strings.ToLower(part.MIMEType), "image/"),
				})
			}
		}
	}
	return out
}

// dataURLSize approximates the decoded byte size of a base64 data URL.
func dataURLSize(url string) int64 {
	if !strings.HasPrefix(url, "data:") {
		return 0
	}
	comma := strings.IndexByte(url, ',')
	if comma < 0 || !strings.HasSuffix(url[:comma], ";base64") {
		return 0
	}
	payload := len(url) - comma - 1
	return int64(payload * 3 / 4)
}

func senderOf(message llm.Message) string {
	if message.Sender != "" {
		return message.Sender
	}
	return string(message.Origin)
}

func (f *Feed) commitAssistant(message llm.Message, live liveState) {
	for _, part := range message.Parts {
		switch part.Kind {
		case llm.PartText:
			if strings.TrimSpace(part.Text) != "" {
				f.blocks = append(f.blocks, &Prose{Text: part.Text})
			}
		case llm.PartThinking:
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			thinking := &Thinking{Text: part.Text}
			if len(live.thinking) > 0 {
				streamed := live.thinking[0]
				live.thinking = live.thinking[1:]
				thinking.Took = streamed.took
				thinking.Open = copyOpen(streamed.open)
			}
			f.blocks = append(f.blocks, thinking)
		case llm.PartToolCall:
			tool := &Tool{
				ID: part.ID, Name: part.Name, Label: part.Label, Running: true,
				Started: time.Now(), Open: live.toolOpen(part.ID),
			}
			f.tools[part.ID] = tool
			f.blocks = append(f.blocks, tool)
		case llm.PartToolResult:
		case llm.PartImage:
			// Images are input-only; an assistant image adds no transcript block.
		}
	}
	switch message.StopReason {
	case llm.StopError:
		f.blocks = append(f.blocks, &Failure{Text: message.Error})
	case llm.StopAborted:
		f.blocks = append(f.blocks, &Marker{Text: "interrupted"})
	case llm.StopLength:
		f.blocks = append(f.blocks, &Marker{Text: "reply cut off at the output limit"})
	case llm.StopEnd, llm.StopToolUse:
	}
}

// Settle stops spinners left behind by an interrupted turn.
func (f *Feed) Settle() {
	f.dropLive()
	for _, tool := range f.tools {
		if tool.Running {
			tool.Finish(tool.Output, "aborted", true)
		}
	}
}

func (f *Feed) Text(index int, delta string) {
	if prose, ok := f.live[index].(*Prose); ok {
		prose.Append(delta)
		return
	}
	prose := &Prose{Text: delta, Streaming: true}
	f.addLive(index, prose)
}

func (f *Feed) Thinking(index int, delta string) {
	if thinking, ok := f.live[index].(*Thinking); ok {
		thinking.Append(delta)
		return
	}
	f.addLive(index, &Thinking{Text: delta, Streaming: true, Started: time.Now()})
}

func (f *Feed) ToolCall(index int, part llm.Part) {
	if _, ok := f.live[index]; ok {
		return
	}
	f.addLive(index, &Tool{ID: part.ID, Name: part.Name, Running: true, Started: time.Now()})
}

func (f *Feed) addLive(index int, block Block) {
	for _, existing := range f.live {
		if thinking, ok := existing.(*Thinking); ok && thinking.Streaming {
			thinking.Streaming, thinking.Took = false, time.Since(thinking.Started)
			thinking.bump()
		}
	}
	f.live[index] = block
	f.blocks = append(f.blocks, block)
}

// liveThinking is the state of one streamed thinking block that survives the
// swap to its committed counterpart: how long it streamed and the user's
// per-block expand override.
type liveThinking struct {
	took time.Duration
	open *bool
}

// liveState is the per-block state streamed blocks hand over to their committed
// counterparts.
type liveState struct {
	thinking  []liveThinking
	tools     map[string]*bool
	anonymous []*bool
}

// toolOpen returns the expand override streamed for the tool call with id. A
// call ID match wins; streamed calls without an ID fall back to stream order.
// The override is copied so the committed block does not alias the discarded
// live block. A live tool with no committed counterpart is simply left behind.
func (l *liveState) toolOpen(id string) *bool {
	if id != "" {
		if open, ok := l.tools[id]; ok {
			return copyOpen(open)
		}
	}
	if len(l.anonymous) > 0 {
		open := l.anonymous[0]
		l.anonymous = l.anonymous[1:]
		return copyOpen(open)
	}
	return nil
}

func copyOpen(open *bool) *bool {
	if open == nil {
		return nil
	}
	copied := *open
	return &copied
}

// dropLive removes streamed blocks before their committed message replaces
// them. It returns the streamed thinking blocks in display order (the same
// order their committed counterparts appear in), keeping durations and expand
// overrides aligned with the blocks that replace them, plus the expand
// overrides of streamed tool calls by call ID (or stream order when unnamed).
func (f *Feed) dropLive() liveState {
	if len(f.live) == 0 {
		return liveState{}
	}
	state := liveState{tools: map[string]*bool{}}
	kept := f.blocks[:0]
	for _, block := range f.blocks {
		if !f.isLive(block) {
			kept = append(kept, block)
			continue
		}
		switch streamed := block.(type) {
		case *Thinking:
			state.thinking = append(state.thinking, liveThinking{took: streamed.duration(time.Now()), open: streamed.Open})
		case *Tool:
			if streamed.ID == "" {
				state.anonymous = append(state.anonymous, streamed.Open)
			} else {
				// Duplicate IDs should not happen; last one wins, matching f.tools.
				state.tools[streamed.ID] = streamed.Open
			}
		}
	}
	f.blocks = kept
	f.live = map[int]Block{}
	return state
}

func (f *Feed) isLive(block Block) bool {
	for _, live := range f.live {
		if live == block {
			return true
		}
	}
	return false
}

func (f *Feed) Queue(text string) { f.pending = append(f.pending, &User{Text: text, Pending: true}) }

func (f *Feed) unqueue(text string) {
	for i, user := range f.pending {
		if user.Text == text {
			f.pending = append(f.pending[:i], f.pending[i+1:]...)
			return
		}
	}
}

// Unqueue drops pending input that the agent handed back, such as after an abort.
func (f *Feed) Unqueue(texts []string) {
	for _, text := range texts {
		f.unqueue(text)
	}
}
