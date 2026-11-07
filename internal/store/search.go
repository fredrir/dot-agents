package store

import (
	"context"
	"errors"
	"fmt"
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
// full result set (offset included); Score is negated bm25, so larger is more
// relevant. Seq is the jump target inside SessionID. Snippet contains
// SnippetOpen/SnippetClose around matched tokens.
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
}

// SearchQuery filters a transcript search. An empty Cwd, Session, Agent or Role
// disables that filter; After is inclusive and zero means no time filter.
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
// best-ranked match, and BestSessionID/BestSeq are its jump target.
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
func (s *Store) SearchTranscripts(ctx context.Context, query SearchQuery) ([]SearchHit, int, error) {
	match, err := buildMatch(query.Text)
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
		if literal, literalErr := literalMatch(query.Text); literalErr == nil {
			return s.searchTranscripts(ctx, literal, query, limit, offset)
		}
	}
	return hits, total, err
}

func (s *Store) searchTranscripts(ctx context.Context, match string, query SearchQuery, limit, offset int) ([]SearchHit, int, error) {
	where, args := transcriptSearchWhere(match, query)
	countSQL := `SELECT CAST(COUNT(*) AS INTEGER) FROM transcript_fts
		JOIN teams AS t ON t.id = transcript_fts.team_id
		WHERE ` + where
	var total int64
	if err := s.db.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("search transcripts count: %w", err)
	}

	rowsSQL := `SELECT transcript_fts.session_id, transcript_fts.team_id,
			transcript_fts.agent_id, transcript_fts.role, transcript_fts.origin,
			CAST(transcript_fts.seq AS INTEGER), CAST(transcript_fts.created_at AS INTEGER),
			snippet(transcript_fts, ` + fmt.Sprint(searchBodyColumn) + `, char(2), char(3), '` + SnippetEllipsis + `', ` + fmt.Sprint(snippetTokens) + `),
			bm25(transcript_fts)
		FROM transcript_fts
		JOIN teams AS t ON t.id = transcript_fts.team_id
		WHERE ` + where + `
		ORDER BY bm25(transcript_fts), transcript_fts.created_at DESC,
			transcript_fts.session_id, CAST(transcript_fts.seq AS INTEGER)
		LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, rowsSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search transcripts: %w", err)
	}
	defer rows.Close()

	hits := make([]SearchHit, 0, limit)
	for rows.Next() {
		var hit SearchHit
		var score float64
		if err := rows.Scan(&hit.SessionID, &hit.TeamID, &hit.AgentID, &hit.Role, &hit.Origin,
			&hit.Seq, &hit.CreatedAt, &hit.Snippet, &score); err != nil {
			return nil, 0, fmt.Errorf("search transcript row: %w", err)
		}
		hit.Score = -score
		hit.Rank = offset + len(hits) + 1
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("search transcripts rows: %w", err)
	}
	return hits, int(total), nil
}

func transcriptSearchWhere(match string, query SearchQuery) (string, []any) {
	clauses := []string{"transcript_fts MATCH ?"}
	args := []any{match}
	if cwd := strings.TrimSpace(query.Cwd); cwd != "" {
		clauses = append(clauses, "t.cwd = ?")
		args = append(args, cwd)
	}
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
func (s *Store) SearchSessions(ctx context.Context, text string, limit int) ([]ConversationHit, error) {
	match, err := buildMatch(text)
	if err != nil {
		return nil, err
	}
	limit, _, err = searchPage(limit, 0, DefaultSessionSearchLimit, MaxSessionSearchLimit)
	if err != nil {
		return nil, err
	}
	hits, err := s.searchSessions(ctx, match, limit)
	if err != nil && ftsSyntaxError(err) {
		if literal, literalErr := literalMatch(text); literalErr == nil {
			return s.searchSessions(ctx, literal, limit)
		}
	}
	return hits, err
}

func (s *Store) searchSessions(ctx context.Context, match string, limit int) ([]ConversationHit, error) {
	const query = `WITH matches AS (
			SELECT transcript_fts.team_id AS team_id,
			       transcript_fts.session_id AS session_id,
			       CAST(transcript_fts.seq AS INTEGER) AS seq,
			       CAST(transcript_fts.created_at AS INTEGER) AS created_at,
			       bm25(transcript_fts) AS score,
			       snippet(transcript_fts, 7, char(2), char(3), '…', 12) AS snippet
			FROM transcript_fts
			WHERE transcript_fts MATCH ?
		), ranked AS (
			SELECT m.*,
			       ROW_NUMBER() OVER (
			           PARTITION BY m.team_id
			           ORDER BY m.score, m.created_at DESC, m.session_id, m.seq
			       ) AS position,
			       CAST(COUNT(*) OVER (PARTITION BY m.team_id) AS INTEGER) AS hits
			FROM matches AS m
		)
		SELECT r.team_id, t.cwd, t.name, CAST(t.updated_at AS INTEGER), r.hits,
		       r.session_id, r.seq, r.snippet, r.score
		FROM ranked AS r
		JOIN teams AS t ON t.id = r.team_id
		WHERE r.position = 1
		ORDER BY r.score, t.updated_at DESC, r.team_id
		LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, match, limit)
	if err != nil {
		return nil, fmt.Errorf("search sessions: %w", err)
	}
	defer rows.Close()

	hits := make([]ConversationHit, 0, limit)
	for rows.Next() {
		var hit ConversationHit
		var score float64
		if err := rows.Scan(&hit.TeamID, &hit.Cwd, &hit.Name, &hit.UpdatedAt, &hit.Hits,
			&hit.BestSessionID, &hit.BestSeq, &hit.Snippet, &score); err != nil {
			return nil, fmt.Errorf("search session row: %w", err)
		}
		hit.SessionID = hit.TeamID
		hit.Score = -score
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search sessions rows: %w", err)
	}
	return hits, nil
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

type searchTerm struct {
	phrase  string
	prefix  bool
	exclude bool
}

// buildMatch converts user text into an FTS5 MATCH expression that cannot
// contain user-controlled FTS syntax. See SearchTranscripts for the grammar.
func buildMatch(text string) (string, error) {
	terms, err := parseSearchTerms(text)
	if err != nil {
		return "", err
	}
	var positives, exclusions []string
	for _, term := range terms {
		literal := quotePhrase(term.phrase)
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
	for _, exclusion := range exclusions {
		match += " NOT " + exclusion
	}
	return match, nil
}

func literalMatch(text string) (string, error) {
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
	return quotePhrase(strings.Join(words, " ")), nil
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
		phrase := ""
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
