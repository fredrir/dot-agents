package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	sqlite "modernc.org/sqlite"
)

// Snippet markers returned by SearchTranscripts and SearchSessions. They are
// control characters because prose almost never contains them, which keeps
// highlighting unambiguous without an HTML or ANSI dependency in the store.
// Use PlainSnippet for display that cannot style text.
const (
	SnippetOpen     = "\x02"
	SnippetClose    = "\x03"
	SnippetEllipsis = "…"
)

const (
	// DefaultSearchLimit is the page size when SearchQuery.Limit is zero.
	DefaultSearchLimit = 50
	// MaxSearchLimit caps SearchTranscripts page sizes.
	MaxSearchLimit = 500
	// DefaultSessionSearchLimit is the page size when SearchSessions limit is zero.
	DefaultSessionSearchLimit = 20
	// MaxSessionSearchLimit caps SearchSessions page sizes.
	MaxSessionSearchLimit = 200

	// MaxRankedMatches bounds the ranking work for a single query. FTS5 has to
	// score every match before it can order by bm25, so a query matching most
	// of a large ledger would otherwise take hundreds of milliseconds. When a
	// query matches more rows, only the newest MaxRankedMatches rows are
	// ranked; total stays exact and SearchHit.Truncated is set. This keeps the
	// interactive path under 50ms on a 100k-row ledger while preserving exact
	// results for every query below the cap.
	MaxRankedMatches = 10000

	maxSearchTerms   = 32
	maxSearchRunes   = 8192
	snippetTokens    = 12
	searchBodyColumn = 7 // zero-based body column in transcript_fts
)

var (
	// ErrSearchQueryEmpty means the query had no searchable term. Queries that
	// contain only exclusions also return it: there is nothing to search in.
	ErrSearchQueryEmpty = errors.New("search query is empty")
	// ErrSearchQueryTooComplex means the query exceeded the term or length cap.
	ErrSearchQueryTooComplex = errors.New("search query is too complex")
	// ErrSearchQueryInvalid means paging or another argument was out of range.
	ErrSearchQueryInvalid = errors.New("invalid search query")
)

// SearchHit is one matched transcript row. Rank is the 1-based position in the
// ranked result set (offset included); Score is negated bm25, so larger is more
// relevant. Seq is the jump target inside SessionID. Snippet contains
// SnippetOpen/SnippetClose around matched tokens. Truncated reports that the
// query matched more than MaxRankedMatches rows, so only the newest
// MaxRankedMatches were ranked.
type SearchHit struct {
	SessionID string
	TeamID    string
	AgentID   string
	Role      string
	Origin    string
	Seq       int64
	Snippet   string
	Score     float64
	CreatedAt int64
	Rank      int
	Truncated bool
}

// SearchQuery filters a transcript search. An empty Cwd, Session, Agent or Role
// disables that filter; After is inclusive and zero means no time filter. Cwd
// matches teams.cwd exactly. It is compiled into a cwd_key token inside the FTS
// match, so project filtering happens before ranking instead of as a join over
// every matched row.
type SearchQuery struct {
	Text    string
	Cwd     string
	Session string
	Agent   string
	Role    string
	After   time.Time
	Limit   int
	Offset  int
}

// ConversationHit is one conversation that contains transcript matches. Hits
// counts matching messages in the conversation, Snippet comes from the
// best-ranked match, and BestSessionID/BestSeq are its jump target. Truncated
// reports that only the newest MaxRankedMatches matches were grouped, so Hits
// is a count within that window rather than an all-time count.
type ConversationHit struct {
	SessionID     string // conversation (team) id
	TeamID        string
	Cwd           string
	Name          string
	Snippet       string
	Hits          int
	UpdatedAt     int64
	BestSessionID string
	BestSeq       int64
	Score         float64
	Truncated     bool
}

// PlainSnippet removes highlight markers for plain-text display.
func PlainSnippet(snippet string) string {
	return strings.NewReplacer(SnippetOpen, "", SnippetClose, "").Replace(snippet)
}

// SearchTranscripts searches prose, tool calls and tool results across all
// transcripts. It returns one page of hits and the total matching row count.
//
// Query syntax: whitespace-separated terms are ANDed; "a phrase" is a phrase;
// -term excludes; term* and "a phrase"* are prefix searches. Everything else,
// including FTS operators, is treated literally, so user input cannot change
// the query shape or inject FTS syntax.
//
// Results are ordered by bm25 relevance, then newest first, then session/seq.
// Queries that match more than MaxRankedMatches rows rank only the newest
// MaxRankedMatches and set SearchHit.Truncated; total remains exact.
func (s *Store) SearchTranscripts(ctx context.Context, query SearchQuery) ([]SearchHit, int, error) {
	match, err := buildMatch(query.Text, query.Cwd)
	if err != nil {
		return nil, 0, err
	}
	limit, offset, err := searchPage(query.Limit, query.Offset, DefaultSearchLimit, MaxSearchLimit)
	if err != nil {
		return nil, 0, err
	}
	hits, total, err := s.searchTranscripts(ctx, match, query, limit, offset)
	if err != nil && ftsSyntaxError(err) {
		// The builder escapes FTS metacharacters, so this is a last-resort path
		// for an unfamiliar tokenizer or FTS build. Search the literal phrase
		// instead of failing the caller.
		if literal, literalErr := literalMatch(query.Text, query.Cwd); literalErr == nil {
			return s.searchTranscripts(ctx, literal, query, limit, offset)
		}
	}
	return hits, total, err
}

func (s *Store) searchTranscripts(ctx context.Context, match string, query SearchQuery, limit, offset int) ([]SearchHit, int, error) {
	where, filterArgs := transcriptSearchWhere(match, query)

	// The exact total and the ranked window are independent reads, so run the
	// count concurrently. On a phrase query over a large ledger the count is
	// several milliseconds of FTS5 position work and would otherwise add to the
	// rank latency. A buffered channel means an early rank error cannot leak the
	// goroutine.
	countCh := make(chan error, 1)
	var total int64
	go func() {
		countCh <- s.db.QueryRowContext(ctx,
			`SELECT CAST(COUNT(*) AS INTEGER) FROM transcript_fts WHERE `+where, filterArgs...).Scan(&total)
	}()

	// The recent CTE bounds ranking work and computes bm25 only for the newest
	// MaxRankedMatches matches. Computing bm25 in the outer SELECT instead would
	// score every match, because FTS5 cannot join a rowid set back into a MATCH
	// scan cheaply. The snippet/page columns are fetched separately for the
	// final page so snippet() does not run for the whole ranked window.
	rankSQL := `WITH recent AS MATERIALIZED (
			SELECT transcript_fts.rowid AS rowid,
				bm25(transcript_fts) AS score,
				CAST(transcript_fts.created_at AS INTEGER) AS created_at,
				transcript_fts.session_id AS session_id,
				CAST(transcript_fts.seq AS INTEGER) AS seq
			FROM transcript_fts
			WHERE ` + where + `
			ORDER BY transcript_fts.rowid DESC
			LIMIT ?
		)
		SELECT rowid, score FROM recent
		ORDER BY score, created_at DESC, session_id, seq
		LIMIT ? OFFSET ?`
	args := make([]any, 0, len(filterArgs)+3)
	args = append(args, filterArgs...)
	args = append(args, MaxRankedMatches, limit, offset)
	rows, err := s.db.QueryContext(ctx, rankSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search transcripts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var rowids []int64
	var scores []float64
	for rows.Next() {
		var rowid int64
		var score float64
		if err := rows.Scan(&rowid, &score); err != nil {
			return nil, 0, fmt.Errorf("search transcript row: %w", err)
		}
		rowids = append(rowids, rowid)
		scores = append(scores, score)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("search transcripts rows: %w", err)
	}

	var pages map[int64]transcriptPage
	if len(rowids) > 0 {
		pages, err = s.transcriptPages(ctx, match, rowids)
		if err != nil {
			return nil, 0, err
		}
	}
	if err := <-countCh; err != nil {
		return nil, 0, fmt.Errorf("search transcripts count: %w", err)
	}
	truncated := total > MaxRankedMatches
	hits := make([]SearchHit, 0, len(rowids))
	for i, rowid := range rowids {
		page, ok := pages[rowid]
		if !ok {
			// A rewind between the rank and page queries removed the row.
			// Return the remaining hits rather than failing the search.
			continue
		}
		hit := SearchHit{
			SessionID: page.SessionID,
			TeamID:    page.TeamID,
			AgentID:   page.AgentID,
			Role:      page.Role,
			Origin:    page.Origin,
			Seq:       page.Seq,
			Snippet:   page.Snippet,
			CreatedAt: page.CreatedAt,
			Score:     -scores[i],
			Rank:      offset + len(hits) + 1,
			Truncated: truncated,
		}
		hits = append(hits, hit)
	}
	return hits, int(total), nil
}

// transcriptSearchWhere builds the non-text filters. Cwd is part of match: it
// becomes an exact cwd_key token, so it narrows the FTS candidate set before
// bm25 instead of joining teams after the match.
func transcriptSearchWhere(match string, query SearchQuery) (string, []any) {
	clauses := []string{"transcript_fts MATCH ?"}
	args := []any{match}
	if session := strings.TrimSpace(query.Session); session != "" {
		clauses = append(clauses, "transcript_fts.session_id = ?")
		args = append(args, session)
	}
	if agent := strings.TrimSpace(query.Agent); agent != "" {
		clauses = append(clauses, "transcript_fts.agent_id = ?")
		args = append(args, agent)
	}
	if role := strings.TrimSpace(query.Role); role != "" {
		clauses = append(clauses, "transcript_fts.role = ?")
		args = append(args, role)
	}
	if !query.After.IsZero() {
		clauses = append(clauses, "transcript_fts.created_at >= ?")
		args = append(args, query.After.UnixMilli())
	}
	return strings.Join(clauses, " AND "), args
}

// SearchSessions groups transcript matches by conversation. It returns at most
// limit conversations, best match first, with the number of matching messages
// and a snippet/jump target from the best-ranked message. Text uses the same
// syntax as SearchTranscripts.
//
// The same MaxRankedMatches window applies: when a query matches more rows,
// only the newest MaxRankedMatches are grouped, so Hits is a windowed count and
// Truncated is set on every returned conversation.
func (s *Store) SearchSessions(ctx context.Context, text string, limit int) ([]ConversationHit, error) {
	match, err := buildMatch(text, "")
	if err != nil {
		return nil, err
	}
	limit, _, err = searchPage(limit, 0, DefaultSessionSearchLimit, MaxSessionSearchLimit)
	if err != nil {
		return nil, err
	}
	hits, err := s.searchSessions(ctx, match, limit)
	if err != nil && ftsSyntaxError(err) {
		if literal, literalErr := literalMatch(text, ""); literalErr == nil {
			return s.searchSessions(ctx, literal, limit)
		}
	}
	return hits, err
}

func (s *Store) searchSessions(ctx context.Context, match string, limit int) ([]ConversationHit, error) {
	// Count and grouping read the same match independently; overlap them like
	// searchTranscripts so a phrase query's position count does not add to the
	// grouped latency.
	countCh := make(chan error, 1)
	var total int64
	go func() {
		countCh <- s.db.QueryRowContext(ctx,
			`SELECT CAST(COUNT(*) AS INTEGER) FROM transcript_fts WHERE transcript_fts MATCH ?`, match).Scan(&total)
	}()

	// recent computes bm25 once for the bounded window. The grouped query then
	// counts and picks the best row per conversation without re-running MATCH;
	// snippets are fetched for the final page only.
	query := `WITH recent AS MATERIALIZED (
			SELECT transcript_fts.rowid AS rowid,
			       transcript_fts.team_id AS team_id,
			       transcript_fts.session_id AS session_id,
			       CAST(transcript_fts.seq AS INTEGER) AS seq,
			       bm25(transcript_fts) AS score
			FROM transcript_fts
			WHERE transcript_fts MATCH ?
			ORDER BY transcript_fts.rowid DESC
			LIMIT ?
		), grouped AS (
			SELECT team_id, CAST(COUNT(*) AS INTEGER) AS hits, MIN(score) AS score,
			       rowid, session_id, seq
			FROM recent
			GROUP BY team_id
		)
		SELECT g.team_id, t.cwd, t.name, CAST(t.updated_at AS INTEGER), g.hits,
		       g.session_id, g.seq, g.rowid, g.score
		FROM grouped AS g
		JOIN teams AS t ON t.id = g.team_id
		ORDER BY g.score, t.updated_at DESC, g.team_id
		LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, match, MaxRankedMatches, limit)
	if err != nil {
		return nil, fmt.Errorf("search sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hits := make([]ConversationHit, 0, limit)
	rowids := make([]int64, 0, limit)
	for rows.Next() {
		var hit ConversationHit
		var rowid int64
		var score float64
		if err := rows.Scan(&hit.TeamID, &hit.Cwd, &hit.Name, &hit.UpdatedAt, &hit.Hits,
			&hit.BestSessionID, &hit.BestSeq, &rowid, &score); err != nil {
			return nil, fmt.Errorf("search session row: %w", err)
		}
		hit.SessionID = hit.TeamID
		hit.Score = -score
		hits = append(hits, hit)
		rowids = append(rowids, rowid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search sessions rows: %w", err)
	}
	var pages map[int64]transcriptPage
	if len(hits) > 0 {
		pages, err = s.transcriptPages(ctx, match, rowids)
		if err != nil {
			return nil, err
		}
	}
	if err := <-countCh; err != nil {
		return nil, fmt.Errorf("search sessions count: %w", err)
	}
	truncated := total > MaxRankedMatches
	for i, rowid := range rowids {
		if page, ok := pages[rowid]; ok {
			hits[i].Snippet = page.Snippet
		}
		hits[i].Truncated = truncated
	}
	return hits, nil
}

// transcriptPage is the display data for one ranked FTS row.
type transcriptPage struct {
	SessionID string
	TeamID    string
	AgentID   string
	Role      string
	Origin    string
	Seq       int64
	CreatedAt int64
	Snippet   string
}

// transcriptPages fetches columns and snippets for one page of ranked rowids.
// FTS5 only provides snippet() in a SELECT that also has MATCH, but a rowid IN
// constraint plus MATCH still scans the match doclist. Keeping that scan to a
// page instead of the whole ranked window is what makes the two-phase read
// cheaper than the old single query.
func (s *Store) transcriptPages(ctx context.Context, match string, rowids []int64) (map[int64]transcriptPage, error) {
	raw, err := json.Marshal(rowids)
	if err != nil {
		return nil, fmt.Errorf("encode search rowids: %w", err)
	}
	query := `SELECT transcript_fts.rowid, transcript_fts.session_id, transcript_fts.team_id,
			transcript_fts.agent_id, transcript_fts.role, transcript_fts.origin,
			CAST(transcript_fts.seq AS INTEGER), CAST(transcript_fts.created_at AS INTEGER),
			` + snippetSQL() + `
		FROM transcript_fts
		WHERE transcript_fts MATCH ?
			AND transcript_fts.rowid IN (SELECT value FROM json_each(?))`
	rows, err := s.db.QueryContext(ctx, query, match, string(raw))
	if err != nil {
		return nil, fmt.Errorf("search transcript page: %w", err)
	}
	defer func() { _ = rows.Close() }()

	pages := make(map[int64]transcriptPage, len(rowids))
	for rows.Next() {
		var rowid int64
		var page transcriptPage
		if err := rows.Scan(&rowid, &page.SessionID, &page.TeamID, &page.AgentID, &page.Role,
			&page.Origin, &page.Seq, &page.CreatedAt, &page.Snippet); err != nil {
			return nil, fmt.Errorf("search transcript page row: %w", err)
		}
		pages[rowid] = page
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search transcript page rows: %w", err)
	}
	return pages, nil
}

func searchPage(limit, offset, fallback, max int) (int, int, error) {
	switch {
	case limit < 0:
		return 0, 0, fmt.Errorf("%w: limit must not be negative", ErrSearchQueryInvalid)
	case limit == 0:
		limit = fallback
	case limit > max:
		limit = max
	}
	if offset < 0 {
		return 0, 0, fmt.Errorf("%w: offset must not be negative", ErrSearchQueryInvalid)
	}
	return limit, offset, nil
}

func snippetSQL() string {
	return "snippet(transcript_fts, " + strconv.Itoa(searchBodyColumn) +
		", char(2), char(3), '" + SnippetEllipsis + "', " + strconv.Itoa(snippetTokens) + ")"
}

type searchTerm struct {
	phrase  string
	prefix  bool
	exclude bool
}

// buildMatch converts user text into an FTS5 MATCH expression that cannot
// contain user-controlled FTS syntax. See SearchTranscripts for the grammar.
// cwd, when set, is added as an exact cwd_key token: hex is injective and a
// single alphanumeric term, so it cannot collide with another project or be
// interpreted as FTS syntax.
func buildMatch(text, cwd string) (string, error) {
	terms, err := parseSearchTerms(text)
	if err != nil {
		return "", err
	}
	var positives, exclusions []string
	for _, term := range terms {
		// Scope every user term to the body column. Without the column filter,
		// FTS5 would also search cwd_key, so a query like "2f*" would match
		// every project path instead of prose.
		literal := "body : " + quotePhrase(term.phrase)
		if term.prefix {
			literal += "*"
		}
		if term.exclude {
			exclusions = append(exclusions, literal)
			continue
		}
		positives = append(positives, literal)
	}
	if len(positives) == 0 {
		if len(exclusions) > 0 {
			return "", fmt.Errorf("%w: add a term to search for", ErrSearchQueryEmpty)
		}
		return "", ErrSearchQueryEmpty
	}
	match := strings.Join(positives, " ")
	if key := cwdKey(cwd); key != "" {
		match += " cwd_key : " + key
	}
	for _, exclusion := range exclusions {
		match += " NOT " + exclusion
	}
	return match, nil
}

func literalMatch(text, cwd string) (string, error) {
	terms, err := parseSearchTerms(text)
	if err != nil {
		return "", err
	}
	words := make([]string, 0, len(terms))
	for _, term := range terms {
		words = append(words, term.phrase)
	}
	if len(words) == 0 {
		return "", ErrSearchQueryEmpty
	}
	match := "body : " + quotePhrase(strings.Join(words, " "))
	if key := cwdKey(cwd); key != "" {
		match += " cwd_key : " + key
	}
	return match, nil
}

// cwdKey is the exact FTS token for a project path. hex(cwd) is injective and
// contains only [0-9a-f], which unicode61 keeps as one case-folded token; the
// migration backfill and trigger use SQLite's hex() so both agree.
func cwdKey(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	return hex.EncodeToString([]byte(cwd))
}

// parseSearchTerms scans the user grammar. It is deliberately small: quotes
// make phrases, a leading - or ! excludes, and a trailing * makes a prefix.
// Everything else is a literal term split on whitespace.
func parseSearchTerms(text string) ([]searchTerm, error) {
	runes := []rune(strings.Map(func(r rune) rune {
		if r == 0 || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, text))
	if len(runes) > maxSearchRunes {
		return nil, fmt.Errorf("%w: query longer than %d characters", ErrSearchQueryTooComplex, maxSearchRunes)
	}
	var terms []searchTerm
	for i := 0; i < len(runes); {
		for i < len(runes) && unicode.IsSpace(runes[i]) {
			i++
		}
		if i >= len(runes) {
			break
		}
		exclude := false
		if (runes[i] == '-' || runes[i] == '!') && i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
			exclude = true
			i++
		}
		var phrase string
		switch runes[i] {
		case '"':
			i++
			var phraseBuilder strings.Builder
			for i < len(runes) {
				if runes[i] != '"' {
					phraseBuilder.WriteRune(runes[i])
					i++
					continue
				}
				if i+1 < len(runes) && runes[i+1] == '"' {
					phraseBuilder.WriteRune('"')
					i += 2
					continue
				}
				i++
				break
			}
			phrase = phraseBuilder.String()
		default:
			start := i
			for i < len(runes) && !unicode.IsSpace(runes[i]) && runes[i] != '"' {
				i++
			}
			phrase = string(runes[start:i])
		}
		prefix := false
		if i < len(runes) && runes[i] == '*' {
			// A prefix marker after a quoted phrase is not part of the phrase.
			prefix = true
			i++
		}
		trimmed := strings.TrimRight(phrase, "*")
		if len(trimmed) != len(phrase) {
			prefix = true
			phrase = trimmed
		}
		phrase = strings.TrimFunc(phrase, func(r rune) bool {
			return unicode.IsPunct(r) || unicode.IsSymbol(r)
		})
		phrase = strings.Join(strings.Fields(phrase), " ")
		if !hasSearchToken(phrase) {
			continue
		}
		terms = append(terms, searchTerm{phrase: phrase, prefix: prefix, exclude: exclude})
		if len(terms) > maxSearchTerms {
			return nil, fmt.Errorf("%w: more than %d terms", ErrSearchQueryTooComplex, maxSearchTerms)
		}
	}
	if len(terms) == 0 {
		return nil, ErrSearchQueryEmpty
	}
	return terms, nil
}

func hasSearchToken(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r)
	}) >= 0
}

func quotePhrase(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// ftsSyntaxError reports whether err is an FTS5/SQLite syntax failure worth
// retrying as a literal phrase. SQLITE_ERROR covers FTS5 parse errors; errors
// from a broken schema will fail the retry too and surface unchanged.
func ftsSyntaxError(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == 1
}
