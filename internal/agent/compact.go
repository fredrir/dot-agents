package agent

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fredrir/dot-agents/internal/llm"
)

const (
	defaultContextWindow int64 = 128_000
	minReserveTokens int64 = 16_000
	reserveDivisor int64 = 10
	defaultKeepTokens int64 = 20_000
	minCompactMessages = 4
	maxKeepTurns = 3
	summaryMaxTokens int64 = 2_048
	summaryMaxChars = 8 * 1024
	minSummaryInputTokens int64 = 8_000
	summaryInstructionTokens int64 = 1_000
	perMessageTokens int64 = 4
	perPartTokens    int64 = 2
	imageTokens int64 = 1_600
)

var ErrNothingToCompact = errors.New("nothing to compact")

type ContextSource string

const (
	ContextSourceChars ContextSource = "chars"
	ContextSourceUsage ContextSource = "usage+chars"
)

type ContextEstimate struct {
	Tokens        int64
	Source        ContextSource
	System        int64
	Tools         int64
	Messages      int64
	Window        int64
	Reserve       int64
	Limit         int64
	Compacted     bool
	FirstKept     int
	Summarized    int
	SummaryTokens int64
}

func (e ContextEstimate) Triggered() bool {
	return e.Window > 0 && e.Tokens > e.Limit
}

type CompactionInfo struct {
	Summary      string
	Marker       string
	FirstKeptSeq int64
	FirstKept    int
	Summarized   int
	TokensBefore int64
	TokensAfter  int64
	Messages     int
	CreatedAt    int64
}

type CompactionRecord struct {
	Summary       string
	Marker        string
	FirstKeptSeq  int64
	FirstKeptTime int64
	TokensBefore  int64
	Messages      int64
	CreatedAt     int64
}

type CompactionStore interface {
	SaveCompaction(ctx context.Context, session string, record CompactionRecord) error
	LoadCompaction(ctx context.Context, session string) (CompactionRecord, bool, error)
	UndoCompaction(ctx context.Context, session string) (CompactionRecord, bool, error)
	ClearCompactions(ctx context.Context, session string) error
}

type CompactionRecorder interface {
	RecordCompaction(ctx context.Context, tokensBefore int64, summary, firstKeptEntryID string) (string, error)
}

type compactionState struct {
	summary       string
	marker        string
	at            int
	summarized    int
	tokensBefore  int64
	messageCount  int
	createdAt     int64
	firstKeptTime int64
	summaryTokens int64
}

func (c *compactionState) text() string {
	summary := strings.TrimSpace(c.summary)
	marker := strings.TrimSpace(c.marker)
	switch {
	case marker == "":
		return summary
	case summary == "":
		return marker
	default:
		return marker + "\n\n" + summary
	}
}

func (a *Agent) ContextEstimate() ContextEstimate {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.estimateLocked(a.model)
}

func (a *Agent) Compaction() (CompactionInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	info := a.compactionInfoLocked()
	if info.FirstKept <= 0 {
		return CompactionInfo{}, false
	}
	info.TokensAfter = a.estimateLocked(a.model).Tokens
	return info, true
}

func (a *Agent) Compact(ctx context.Context) (CompactionInfo, error) {
	a.mu.Lock()
	running := a.running
	a.mu.Unlock()
	if running {
		return CompactionInfo{}, errors.New("agent is running; abort or wait before compacting")
	}
	info, compacted, err := a.compact(ctx, true)
	if err != nil {
		return info, err
	}
	if !compacted {
		return CompactionInfo{}, ErrNothingToCompact
	}
	return info, nil
}

func (a *Agent) UndoCompaction(ctx context.Context) (bool, error) {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return false, errors.New("agent is running; abort or wait before undoing compaction")
	}
	if a.compaction == nil {
		a.mu.Unlock()
		return false, nil
	}
	previous := a.compactionInfoLocked()
	a.dropCompactionLocked()
	a.mu.Unlock()

	if store, ok := a.host.(CompactionStore); ok {
		record, found, err := store.UndoCompaction(ctx, a.session)
		if err != nil {
			return true, fmt.Errorf("undo compaction: %w", err)
		}
		if found {
			a.mu.Lock()
			descended, valid := compactionStateFromRecord(a.messages, record)
			if valid {
				a.compaction = descended
				a.usageIndex = -1
				a.contextGen++
			}
			a.mu.Unlock()
		}
	}
	a.observe(Event{Kind: EventCompactionUndone, Before: previous.TokensBefore, Summary: previous.Summary})
	return true, nil
}

func (a *Agent) loadCompaction(ctx context.Context) {
	store, ok := a.host.(CompactionStore)
	if !ok {
		return
	}
	record, found, err := store.LoadCompaction(ctx, a.session)
	if err != nil {
		a.log.Warn("load compaction", "err", err)
		return
	}
	if !found {
		return
	}
	state, valid := compactionStateFromRecord(a.messages, record)
	if !valid {
		a.log.Warn("ignore stale compaction boundary", "session", a.session, "first_kept_seq", record.FirstKeptSeq)
		return
	}
	a.compaction = state
	if a.usageIndex < state.at {
		a.usageIndex = -1
	}
	a.contextGen++
}

func compactionStateFromRecord(history []llm.Message, record CompactionRecord) (*compactionState, bool) {
	summary := strings.TrimSpace(record.Summary)
	if summary == "" {
		return nil, false
	}
	if record.FirstKeptSeq <= 1 {
		return nil, false
	}
	at := int(record.FirstKeptSeq - 1)
	if at < 0 || at >= len(history) {
		return nil, false
	}
	if history[at].Role == llm.RoleTool {
		return nil, false
	}
	if record.FirstKeptTime != 0 && history[at].Time != record.FirstKeptTime {
		return nil, false
	}
	state := &compactionState{
		summary: summary, marker: strings.TrimSpace(record.Marker), at: at, summarized: at,
		tokensBefore: record.TokensBefore, messageCount: int(record.Messages),
		createdAt: record.CreatedAt, firstKeptTime: history[at].Time,
	}
	state.summaryTokens = textTokens(state.text())
	return state, true
}

func (a *Agent) maybeCompact(ctx context.Context, force bool) (bool, error) {
	_, compacted, err := a.compact(ctx, force)
	return compacted, err
}

func (a *Agent) compact(ctx context.Context, force bool) (CompactionInfo, bool, error) {
	a.mu.Lock()
	model := a.model
	thinking := a.thinking
	identity := a.identity
	history := a.messages
	generation := a.contextGen
	start, hasSummary := a.compactionStartLocked()
	if !hasSummary {
		start = 0
	}
	estimate := a.estimateLocked(model)
	lastCount := 0
	lastAt := 0
	if a.compaction != nil {
		lastCount = a.compaction.messageCount
		lastAt = a.compaction.at
	}
	switch {
	case !force && !estimate.Triggered():
		a.mu.Unlock()
		return CompactionInfo{}, false, nil
	case !force && a.compaction != nil && lastCount == len(history) && lastAt == start:
		a.mu.Unlock()
		return CompactionInfo{}, false, nil
	case len(history) < minCompactMessages:
		a.mu.Unlock()
		return CompactionInfo{}, false, nil
	}
	keepStart, ok := a.planCompactionLocked(history, model.Ref)
	if !ok || keepStart <= start {
		a.mu.Unlock()
		return CompactionInfo{}, false, nil
	}
	trimStart := a.summaryInputStartLocked(history, model, start, keepStart)
	if trimStart >= keepStart {
		a.mu.Unlock()
		return CompactionInfo{}, false, nil
	}
	priorText := ""
	if hasSummary {
		priorText = a.compaction.text()
	}
	before := estimate.Tokens
	firstKeptTime := history[keepStart].Time
	prefixView := requestMessages(history[trimStart:keepStart], model.Ref)
	omitted := trimStart > start
	a.mu.Unlock()

	messages := make([]llm.Message, 0, len(prefixView)+3)
	if priorText != "" {
		messages = append(messages, llm.UserText(llm.OriginCompaction, "", priorText))
	}
	if omitted {
		messages = append(messages, llm.UserText(llm.OriginSystem, "", omittedPrefixNote))
	}
	messages = append(messages, prefixView...)
	messages = append(messages, llm.UserText(llm.OriginSystem, "", summaryInstruction))

	summary, err := a.summarize(ctx, model, thinking, messages)
	if err != nil {
		return CompactionInfo{}, false, err
	}
	summary = capSummary(summary)
	if summary == "" {
		return CompactionInfo{}, false, errors.New("compaction produced an empty summary")
	}

	firstKeptSeq := int64(keepStart + 1)
	marker := a.compactionMarker(ctx, before, summary, firstKeptSeq, identity)
	if ctx.Err() != nil {
		return CompactionInfo{}, false, ctx.Err()
	}

	a.mu.Lock()
	if a.contextGen != generation || len(a.messages) != len(history) {
		a.mu.Unlock()
		return CompactionInfo{}, false, errors.New("conversation changed during compaction")
	}
	state := &compactionState{
		summary: summary, marker: marker, at: keepStart, summarized: keepStart,
		tokensBefore: before, messageCount: len(history), createdAt: time.Now().UnixMilli(),
		firstKeptTime: firstKeptTime,
	}
	state.summaryTokens = textTokens(state.text())
	a.compaction = state
	a.usageIndex = -1
	a.contextGen++
	after := a.estimateLocked(model).Tokens
	info := a.compactionInfoLocked()
	info.TokensAfter = after
	a.mu.Unlock()

	a.persistCompaction(ctx, CompactionRecord{
		Summary: summary, Marker: marker, FirstKeptSeq: firstKeptSeq, FirstKeptTime: firstKeptTime,
		TokensBefore: before, Messages: int64(len(history)), CreatedAt: state.createdAt,
	})
	a.observe(Event{
		Kind: EventCompacted, Before: before, After: after, Summary: summary, Messages: state.summarized,
		Compaction: &info,
	})
	return info, true, nil
}

func (a *Agent) persistCompaction(ctx context.Context, record CompactionRecord) {
	store, ok := a.host.(CompactionStore)
	if !ok {
		return
	}
	if err := store.SaveCompaction(context.WithoutCancel(ctx), a.session, record); err != nil {
		if errors.Is(err, ErrLost) {
			a.fail(err)
			return
		}
		a.log.Warn("persist compaction", "err", err)
	}
}

func (a *Agent) compactionMarker(ctx context.Context, tokensBefore int64, summary string, firstKeptSeq int64, identity string) string {
	if recorder, ok := a.host.(CompactionRecorder); ok {
		marker, err := recorder.RecordCompaction(ctx, tokensBefore, summary, strconv.FormatInt(firstKeptSeq, 10))
		if err == nil && strings.TrimSpace(marker) != "" {
			return marker
		}
		if errors.Is(err, ErrLost) {
			a.fail(err)
		} else if err != nil && ctx.Err() == nil {
			a.log.Warn("record compaction", "err", err)
		}
	}
	marker := fmt.Sprintf("Your context was compacted (%d tokens summarized). The full transcript is preserved.", tokensBefore)
	if a.root && strings.TrimSpace(identity) != "" {
		return identity + "\n\n" + marker
	}
	return marker
}

func (a *Agent) compactionInfoLocked() CompactionInfo {
	state := a.compaction
	if state == nil || state.at <= 0 {
		return CompactionInfo{}
	}
	return CompactionInfo{
		Summary: state.summary, Marker: state.marker, FirstKeptSeq: int64(state.at + 1),
		FirstKept: state.at, Summarized: state.summarized, TokensBefore: state.tokensBefore,
		Messages: state.messageCount, CreatedAt: state.createdAt,
	}
}

func (a *Agent) dropCompactionLocked() bool {
	if a.compaction == nil {
		return false
	}
	a.compaction = nil
	a.usageIndex = -1
	a.contextGen++
	return true
}

func (a *Agent) clearPersistedCompaction(ctx context.Context) error {
	store, ok := a.host.(CompactionStore)
	if !ok {
		return nil
	}
	if err := store.ClearCompactions(ctx, a.session); err != nil {
		return fmt.Errorf("clear compactions: %w", err)
	}
	return nil
}

func (a *Agent) planCompactionLocked(history []llm.Message, ref string) (int, bool) {
	start, _ := a.compactionStartLocked()
	prefix := a.tokenPrefixLocked(ref)
	keepBudget := a.effectiveKeepTokens()
	turns := make([]int, 0, 8)
	if start >= 0 && start < len(history) {
		turns = append(turns, start)
	}
	for i := start + 1; i < len(history); i++ {
		if isTurnBoundary(history[i]) {
			turns = append(turns, i)
		}
	}
	if len(turns) == 0 {
		return 0, false
	}

	firstAllowed := max(1, len(turns)-maxKeepTurns)
	if len(turns) == 1 {
		firstAllowed = 0
	}
	candidate := turns[len(turns)-1]
	split := true
	for i := firstAllowed; i < len(turns); i++ {
		if i == 0 && turns[0] == start {
			continue
		}
		if prefix[len(history)]-prefix[turns[i]] <= keepBudget {
			candidate, split = turns[i], false
			break
		}
	}

	if !split {
		if candidate <= start || candidate >= len(history) {
			return 0, false
		}
		return candidate, true
	}

	for i := candidate + 1; i < len(history); i++ {
		if safeCut(history, i, ref) && prefix[len(history)]-prefix[i] <= keepBudget {
			if i > start && i < len(history) {
				return i, true
			}
		}
	}
	for i := len(history) - 1; i > candidate; i-- {
		if safeCut(history, i, ref) && i > start {
			return i, true
		}
	}
	return 0, false
}

func (a *Agent) summaryInputStartLocked(history []llm.Message, model llm.Model, start, keepStart int) int {
	prefix := a.tokenPrefixLocked(model.Ref)
	window := a.effectiveWindow(model)
	budget := window - a.effectiveReserve(window) - summaryMaxTokens - summaryInstructionTokens - a.systemTokens - a.toolTokens
	budget = max(budget, minSummaryInputTokens)
	if a.compaction != nil {
		budget -= textTokens(a.compaction.text())
	}
	budget = max(budget, textTokens(summaryInstruction))
	if prefix[keepStart]-prefix[start] <= budget {
		return start
	}
	trim := start
	for trim < keepStart {
		if prefix[keepStart]-prefix[trim] <= budget {
			break
		}
		trim++
	}
	for trim < keepStart && history[trim].Role == llm.RoleTool {
		trim++
	}
	return trim
}

func isTurnBoundary(message llm.Message) bool {
	if message.Role != llm.RoleUser {
		return false
	}
	switch message.Origin {
	case llm.OriginIdentity, llm.OriginSystem, llm.OriginCompaction:
		return false
	default:
		return true
	}
}

func safeCut(history []llm.Message, i int, ref string) bool {
	for ; i < len(history); i++ {
		if messageTokens(history[i], ref) == 0 {
			continue
		}
		return history[i].Role != llm.RoleTool
	}
	return false
}

func (a *Agent) summarize(ctx context.Context, model llm.Model, thinking string, messages []llm.Message) (string, error) {
	maxTokens := summaryMaxTokens
	if model.MaxTokens > 0 && model.MaxTokens < maxTokens {
		maxTokens = model.MaxTokens
	}
	req := llm.Request{
		Model: model.ID, System: a.prompt.System, Messages: messages, Tools: a.toolbox.specs,
		Effort: effort(model, thinking), MaxTokens: maxTokens,
	}
	var text strings.Builder
	var final llm.Message
	for event := range model.Provider.Stream(ctx, req) {
		switch event.Kind {
		case llm.EventText:
			text.WriteString(event.Delta)
		case llm.EventDone:
			final = event.Message
		case llm.EventPayload, llm.EventThinking, llm.EventToolCall, llm.EventToolArguments:
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if final.StopReason == llm.StopError {
		return "", fmt.Errorf("summary request failed: %s", final.Error)
	}
	if final.StopReason == llm.StopAborted {
		return "", errors.New("summary request aborted")
	}
	summary := strings.TrimSpace(text.String())
	if summary == "" {
		summary = final.Text()
	}
	return summary, nil
}

func capSummary(summary string) string {
	summary = strings.TrimSpace(summary)
	if len(summary) <= summaryMaxChars {
		return summary
	}
	cut := summaryMaxChars
	for cut > 0 && !utf8.RuneStart(summary[cut]) {
		cut--
	}
	body := summary[:cut]
	if newline := strings.LastIndex(body, "\n"); newline > cut/2 {
		body = body[:newline]
	} else if space := strings.LastIndex(body, " "); space > cut/2 {
		body = body[:space]
	}
	return strings.TrimSpace(body) + "\n\n[summary truncated to fit the context budget]"
}

func (a *Agent) effectiveWindow(model llm.Model) int64 {
	if model.ContextWindow > 0 {
		return model.ContextWindow
	}
	if a.contextWindow > 0 {
		return a.contextWindow
	}
	return defaultContextWindow
}

func (a *Agent) effectiveReserve(window int64) int64 {
	reserve := a.reserveTokens
	if reserve <= 0 {
		reserve = max(minReserveTokens, window/reserveDivisor)
	}
	if reserve >= window && window > 1 {
		reserve = window / 2
	}
	return max(reserve, 1)
}

func (a *Agent) effectiveKeepTokens() int64 {
	if a.keepTokens > 0 {
		return a.keepTokens
	}
	return defaultKeepTokens
}

func (a *Agent) estimateLocked(model llm.Model) ContextEstimate {
	window := a.effectiveWindow(model)
	reserve := a.effectiveReserve(window)
	limit := max(window-reserve, 1)
	prefix := a.tokenPrefixLocked(model.Ref)
	start, hasSummary := a.compactionStartLocked()
	summaryTokens := int64(0)
	summarized := 0
	if hasSummary {
		summaryTokens = a.compaction.summaryTokens
		summarized = a.compaction.at
	}
	estimate := ContextEstimate{
		Source: ContextSourceChars, System: a.systemTokens, Tools: a.toolTokens,
		Window: window, Reserve: reserve, Limit: limit, Compacted: hasSummary, FirstKept: start,
		Summarized: summarized, SummaryTokens: summaryTokens,
	}
	if a.usageIndex >= 0 && a.usageModel == model.Ref && a.usageIndex < len(a.messages) && (!hasSummary || a.usageIndex >= start) {
		estimate.Source = ContextSourceUsage
		estimate.Tokens = a.usage.Context() + prefix[len(a.messages)] - prefix[a.usageIndex+1]
		estimate.Messages = max(estimate.Tokens-estimate.System-estimate.Tools, 0)
		return estimate
	}
	estimate.Messages = summaryTokens + prefix[len(a.messages)] - prefix[start]
	estimate.Tokens = estimate.System + estimate.Tools + estimate.Messages
	return estimate
}

func (a *Agent) tokenPrefixLocked(ref string) []int64 {
	if a.tokenRef != ref || len(a.tokenTokens) > len(a.messages) {
		a.rebuildTokensLocked(ref)
		return a.tokenPrefix
	}
	if len(a.tokenTokens) == len(a.messages) {
		return a.tokenPrefix
	}
	for i := len(a.tokenTokens); i < len(a.messages); i++ {
		tokens := messageTokens(a.messages[i], ref)
		a.tokenTokens = append(a.tokenTokens, tokens)
		a.tokenPrefix = append(a.tokenPrefix, a.tokenPrefix[len(a.tokenPrefix)-1]+tokens)
	}
	return a.tokenPrefix
}

func (a *Agent) rebuildTokensLocked(ref string) {
	a.tokenRef = ref
	a.tokenTokens = make([]int64, len(a.messages))
	a.tokenPrefix = make([]int64, len(a.messages)+1)
	for i, message := range a.messages {
		tokens := messageTokens(message, ref)
		a.tokenTokens[i] = tokens
		a.tokenPrefix[i+1] = a.tokenPrefix[i] + tokens
	}
}

func (a *Agent) compactionStartLocked() (int, bool) {
	if a.compaction == nil || a.compaction.at <= 0 || a.compaction.at >= len(a.messages) {
		return 0, false
	}
	return a.compaction.at, true
}

func messageTokens(message llm.Message, ref string) int64 {
	total := perMessageTokens
	included := 0
	for _, part := range message.Parts {
		if message.Role == llm.RoleAssistant {
			failed := message.StopReason == llm.StopAborted || message.StopReason == llm.StopError
			if failed && part.Kind != llm.PartText {
				continue
			}
			if message.Model != ref && part.Kind == llm.PartThinking {
				continue
			}
		}
		if part.Kind == llm.PartImage {
			total += imageTokens + perPartTokens
			included++
			continue
		}
		var chars int
		switch part.Kind {
		case llm.PartText:
			chars = len(part.Text)
		case llm.PartThinking:
			chars = len(part.Text) + len(part.Signature)
		case llm.PartToolCall:
			chars = len(part.Name) + len(part.Arguments)
		case llm.PartToolResult:
			chars = len(part.Text)
		case llm.PartImage:
		}
		if chars == 0 {
			continue
		}
		total += textTokens(part.Text) + textTokens(part.Name) + textTokens(part.Arguments) + textTokens(part.Signature) + perPartTokens
		included++
	}
	if included == 0 {
		return 0
	}
	return total
}

func textTokens(text string) int64 {
	return int64((len(text) + 3) / 4)
}

func toolTokens(specs []llm.ToolSpec) int64 {
	total := int64(0)
	for _, spec := range specs {
		total += textTokens(spec.Name) + textTokens(spec.Description) + textTokens(string(spec.Parameters)) + 8
	}
	return total
}

func isContextLengthError(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"context_length_exceeded",
		"context length",
		"context window",
		"maximum context",
		"max context",
		"too many tokens",
		"maximum number of tokens",
		"prompt is too long",
		"input is too long",
		"input too long",
		"request too large",
		"reduce the length",
		"exceeds the context",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

const (
	summaryInstruction = `You are compacting this conversation so the same agent can continue in a smaller context window. The summary below replaces the earlier messages; the agent keeps the most recent messages exactly.

Write a self-contained handoff using exactly these sections:

## Goal
## Constraints
## Progress
### Done
### In progress
### Blocked
## Key Decisions
## Next Steps
## Critical Context
## Files
### Read
### Modified

Preserve exact paths, identifiers, commands, error messages, user preferences, pinned constraints and decisions. State what was verified and what remains uncertain. Do not call tools. Output only the summary.`

	omittedPrefixNote = "Some older messages were omitted from this summary request because they exceeded its context budget; use any earlier summary above and state what is still known."
)
