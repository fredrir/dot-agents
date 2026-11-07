package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	sessionNameLimit    = 50
	sessionSummaryLimit = 120
	untitledSession     = "Untitled"
)

type TranscriptEntry struct {
	Seq     int64
	Message json.RawMessage
}

type messageHeader struct {
	Role   string          `json:"role"`
	Origin string          `json:"origin"`
	Parts  json.RawMessage `json:"parts"`
}

type messagePart struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// text returns the message's prose, excluding thinking, tool calls and results.
func (m messageHeader) text() string {
	if len(m.Parts) == 0 {
		return ""
	}
	var parts []messagePart
	if err := json.Unmarshal(m.Parts, &parts); err != nil {
		return ""
	}
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Kind == "text" && strings.TrimSpace(part.Text) != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// human reports whether the user-role message is something the human typed or
// attached, rather than an identity prompt, task, notice or other delivery.
func (m messageHeader) human() bool {
	return m.Role == "user" && (m.Origin == "" || m.Origin == "user")
}

type transcriptMetadata struct {
	name             string
	userSummary      string
	assistantSummary string
}

// AppendTranscript stores opaque messages for a native session; the kernel reads
// their role, origin and prose to name and preview the conversation.
func (k *Kernel) AppendTranscript(ctx context.Context, caller Caller, session string, messages []json.RawMessage) (int64, error) {
	session = strings.TrimSpace(session)
	if session == "" {
		return 0, domain.Errorf(domain.CodeInvalidArgument, "session required")
	}
	headers := make([]messageHeader, len(messages))
	for i, raw := range messages {
		if err := json.Unmarshal(raw, &headers[i]); err != nil || headers[i].Role == "" {
			return 0, domain.Errorf(domain.CodeInvalidArgument, "message %d: invalid", i)
		}
	}
	metadata := k.metadataOfTranscript(session, headers)
	var last int64
	err := k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		if err := k.authorizeTranscript(ctx, q, caller, session, true); err != nil {
			return err
		}
		seq, err := q.LastTranscriptSeq(ctx, session)
		if err != nil {
			return fmt.Errorf("transcript seq: %w", err)
		}
		now := k.nowMS()
		for i, raw := range messages {
			seq++
			if err := q.AppendTranscript(ctx, storedb.AppendTranscriptParams{
				SessionID: session, Seq: seq, TeamID: k.team, AgentID: caller.AgentID,
				Role: headers[i].Role, Origin: headers[i].Origin, Body: string(raw), Now: now,
			}); err != nil {
				return fmt.Errorf("append transcript: %w", err)
			}
		}
		last = seq
		if err := k.recordTranscriptMetadata(ctx, q, metadata); err != nil {
			return err
		}
		return q.TouchTeam(ctx, storedb.TouchTeamParams{ID: k.team, Now: now})
	})
	return last, err
}

// metadataOfTranscript derives the name and preview candidates from the first
// human opener and the first assistant prose in one append batch. Only the root
// session describes the conversation; child sessions share the team row.
func (k *Kernel) metadataOfTranscript(session string, messages []messageHeader) transcriptMetadata {
	if session != k.team {
		return transcriptMetadata{}
	}
	var metadata transcriptMetadata
	for _, message := range messages {
		if metadata.name == "" && message.human() {
			if text := message.text(); strings.TrimSpace(text) != "" {
				metadata.name = sessionName(text)
				metadata.userSummary = sessionSummary(text)
			}
		}
		if metadata.assistantSummary == "" && message.Role == "assistant" {
			if text := message.text(); strings.TrimSpace(text) != "" {
				metadata.assistantSummary = sessionSummary(text)
			}
		}
	}
	return metadata
}

// recordTranscriptMetadata fills the conversation name and preview without ever
// overwriting a manual name. The opener preview is later promoted to the first
// assistant reply; a preview the user changed no longer matches that opener.
func (k *Kernel) recordTranscriptMetadata(ctx context.Context, q *storedb.Queries, metadata transcriptMetadata) error {
	if metadata.name != "" {
		if err := q.SetTeamNameIfEmpty(ctx, storedb.SetTeamNameIfEmptyParams{ID: k.team, Name: metadata.name}); err != nil {
			return fmt.Errorf("name session: %w", err)
		}
	}
	switch {
	case metadata.assistantSummary != "":
		if err := q.SetTeamSummaryIfEmpty(ctx, storedb.SetTeamSummaryIfEmptyParams{ID: k.team, Summary: metadata.assistantSummary}); err != nil {
			return fmt.Errorf("preview session: %w", err)
		}
		opener, err := k.firstHumanText(ctx, q)
		if err != nil {
			return err
		}
		if previous := sessionSummary(opener); previous != "" && previous != metadata.assistantSummary {
			if err := q.PromoteTeamSummary(ctx, storedb.PromoteTeamSummaryParams{
				ID: k.team, Summary: metadata.assistantSummary, Previous: previous,
			}); err != nil {
				return fmt.Errorf("promote session preview: %w", err)
			}
		}
	case metadata.userSummary != "":
		if err := q.SetTeamSummaryIfEmpty(ctx, storedb.SetTeamSummaryIfEmptyParams{ID: k.team, Summary: metadata.userSummary}); err != nil {
			return fmt.Errorf("preview session: %w", err)
		}
	}
	return nil
}

// firstHumanText returns the opener the human wrote, or "" before they write one.
func (k *Kernel) firstHumanText(ctx context.Context, q *storedb.Queries) (string, error) {
	body, err := q.FirstHumanMessage(ctx, storedb.FirstHumanMessageParams{SessionID: k.team, TeamID: k.team})
	if store.NotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("first human message: %w", err)
	}
	var message messageHeader
	if err := json.Unmarshal([]byte(body), &message); err != nil {
		// A body written by an older build is not a reason to fail naming.
		return "", nil //nolint:nilerr // unparseable opener means no opener
	}
	return message.text(), nil
}

// backfillTranscriptMetadata names conversations that predate automatic naming.
// It only fills empty fields, so manual names and previews always win.
func (k *Kernel) backfillTranscriptMetadata(ctx context.Context, q *storedb.Queries) error {
	team, err := q.GetTeam(ctx, k.team)
	if err != nil {
		return fmt.Errorf("get team: %w", err)
	}
	if team.Name != "" && team.Summary != "" {
		return nil
	}
	opener, err := k.firstHumanText(ctx, q)
	if err != nil || strings.TrimSpace(opener) == "" {
		return err
	}
	if team.Name == "" {
		if err := q.SetTeamNameIfEmpty(ctx, storedb.SetTeamNameIfEmptyParams{ID: k.team, Name: sessionName(opener)}); err != nil {
			return fmt.Errorf("backfill session name: %w", err)
		}
	}
	if team.Summary == "" {
		if summary := sessionSummary(opener); summary != "" {
			if err := q.SetTeamSummaryIfEmpty(ctx, storedb.SetTeamSummaryIfEmptyParams{ID: k.team, Summary: summary}); err != nil {
				return fmt.Errorf("backfill session preview: %w", err)
			}
		}
	}
	return nil
}

var (
	markdownHeading  = regexp.MustCompile(`^#{1,6}(?:\s+|$)`)
	markdownQuote    = regexp.MustCompile(`^>\s?`)
	markdownList     = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)
	markdownLink     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	markdownCode     = regexp.MustCompile("`+([^`]*)`+")
	markdownEmphasis = []*regexp.Regexp{
		regexp.MustCompile(`\*\*\*([^*\n]+)\*\*\*`),
		regexp.MustCompile(`\*\*([^*\n]+)\*\*`),
		regexp.MustCompile(`\*([^*\n]+)\*`),
		regexp.MustCompile(`___([^_\n]+)___`),
		regexp.MustCompile(`__([^_\n]+)__`),
		regexp.MustCompile(`~~([^~\n]+)~~`),
	}
)

// sessionName is a concise one-line title: the first meaningful line, without
// markdown or code fences, collapsed and capped at a word boundary.
func sessionName(text string) string {
	for _, line := range strings.Split(plainMarkdown(text), "\n") {
		line = collapseSpaces(line)
		if line == "" {
			continue
		}
		return truncateAtWord(line, sessionNameLimit)
	}
	return untitledSession
}

// sessionSummary is a single-line preview capped at a word boundary.
func sessionSummary(text string) string {
	return truncateAtWord(collapseSpaces(plainMarkdown(text)), sessionSummaryLimit)
}

func plainMarkdown(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			continue
		}
		for range 2 {
			before := line
			line = strings.TrimSpace(markdownHeading.ReplaceAllString(line, ""))
			line = strings.TrimSpace(markdownQuote.ReplaceAllString(line, ""))
			line = strings.TrimSpace(markdownList.ReplaceAllString(line, ""))
			if line == before {
				break
			}
		}
		cleaned = append(cleaned, line)
	}
	text = strings.Join(cleaned, "\n")
	text = markdownLink.ReplaceAllString(text, "$1")
	text = markdownCode.ReplaceAllString(text, "$1")
	for _, rule := range markdownEmphasis {
		text = rule.ReplaceAllString(text, "$1")
	}
	return text
}

func collapseSpaces(text string) string { return strings.Join(strings.Fields(text), " ") }

func truncateAtWord(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := strings.TrimSpace(string(runes[:limit]))
	if space := strings.LastIndex(cut, " "); space > 0 {
		word := strings.TrimSpace(cut[:space])
		if len([]rune(word)) >= limit/2 {
			return word
		}
	}
	return cut
}

func (k *Kernel) ReadTranscript(ctx context.Context, caller Caller, session string, after int64) ([]TranscriptEntry, error) {
	var entries []TranscriptEntry
	err := k.leasedTx(ctx, caller, func(q *storedb.Queries) error {
		if err := k.authorizeTranscript(ctx, q, caller, session, false); err != nil {
			return err
		}
		rows, err := q.ReadTranscript(ctx, storedb.ReadTranscriptParams{SessionID: session, TeamID: k.team, AfterSeq: after})
		if err != nil {
			return fmt.Errorf("read transcript: %w", err)
		}
		entries = make([]TranscriptEntry, 0, len(rows))
		for _, row := range rows {
			entries = append(entries, TranscriptEntry{Seq: row.Seq, Message: json.RawMessage(row.Body)})
		}
		return nil
	})
	return entries, err
}

// authorizeTranscript binds each session to an owner. The root may see every
// session in its team. A child may use only the session recorded on its own
// agent row, plus brand-new unowned sessions created by an empty fork snapshot.
// Appending to another agent's session, above all the root's, is rejected.
func (k *Kernel) authorizeTranscript(ctx context.Context, q *storedb.Queries, caller Caller, session string, write bool) error {
	if err := k.ownSession(ctx, q, session); err != nil {
		return err
	}
	if caller.AgentID == k.rootID {
		return nil
	}
	callerRow, err := q.GetAgent(ctx, caller.AgentID)
	if err != nil {
		return fmt.Errorf("get agent: %w", err)
	}
	if session == k.team {
		return domain.Errorf(domain.CodeUnauthorized, "only the root may use the team session")
	}
	if callerRow.SessionFile != "" && session == callerRow.SessionFile {
		return nil
	}
	if !write {
		return domain.Errorf(domain.CodeUnauthorized, "session %s belongs to another agent", session)
	}
	// subagent_fork writes its snapshot into a new, not-yet-owned session. It
	// becomes owned when delegate inserts the child row pointing at it.
	rows, err := q.ListAgents(ctx, k.team)
	if err != nil {
		return fmt.Errorf("list agents: %w", err)
	}
	for _, row := range rows {
		if row.SessionFile != "" && row.SessionFile == session {
			return domain.Errorf(domain.CodeUnauthorized, "session %s belongs to another agent", session)
		}
	}
	last, err := q.LastTranscriptSeq(ctx, session)
	if err != nil {
		return fmt.Errorf("transcript seq: %w", err)
	}
	if last > 0 {
		return domain.Errorf(domain.CodeUnauthorized, "session %s already belongs to another agent", session)
	}
	return nil
}

func (k *Kernel) ownSession(ctx context.Context, q *storedb.Queries, session string) error {
	team, err := q.TranscriptTeam(ctx, session)
	switch {
	case store.NotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("transcript team: %w", err)
	case team != k.team:
		return domain.Errorf(domain.CodeUnauthorized, "session %s belongs to another team", session)
	default:
		return nil
	}
}
