package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/llm"
	"github.com/fredrir/dot-agents/internal/protocol"
)

// Risk describes how dangerous one tool call is. It is policy output, not a
// user decision: a TUI can show it next to an approval prompt and a `policy
// test` command can print it without running anything.
type Risk struct {
	// Class is the tool's risk class, such as read-only or mutating.
	Class ToolClass
	// Reversible reports whether the change can be undone. File edits and
	// writes inside the workspace are snapshotted; bash is generally not.
	Reversible bool
	// Boundary reports that the call crosses the workspace boundary: an
	// edit/write outside Cwd or into a protected path, an unanalysable bash
	// command, or an unknown tool.
	Boundary bool
	// Reason is a short deterministic explanation used by approval dialogs.
	Reason string
}

// Grant is a scoped standing approval. Pattern is empty for a tool-wide grant
// created by SetAlwaysAllowed or by an explicit SetGrants call.
//
// A bash pattern ending in " *" is a token prefix ("go test *" allows
// "go test ./..." but not "git push"). Any other bash pattern matches the
// normalized command exactly, so approving "rm -rf build" does not approve
// "rm -rf /". An edit/write pattern ending in "/**" is a directory glob;
// otherwise it is one exact path. Other tools ignore patterns.
type Grant struct {
	Tool    string
	Pattern string
	Class   ToolClass
	Created time.Time
}

// Policy is a deterministic snapshot of the rules that apply to one tool call.
// It never reads the filesystem and never executes anything, so it is safe to
// use from a TUI "why" panel or a policy-test command.
type Policy struct {
	Cwd    string
	Mode   Mode
	Grants []Grant
}

// Verdict is the policy's answer for a tool call.
type Verdict int

const (
	// VerdictDeny refuses the call and tells the model why.
	VerdictDeny Verdict = iota
	// VerdictAsk shows the call to the user for a decision.
	VerdictAsk
	// VerdictAllow runs the call immediately.
	VerdictAllow
)

func (v Verdict) String() string {
	switch v {
	case VerdictAllow:
		return "allow"
	case VerdictAsk:
		return "ask"
	default:
		return "deny"
	}
}

// PolicyDecision is one policy answer with the risk and reason that produced
// it. Decide is deterministic for a given Policy and llm.Part.
type PolicyDecision struct {
	Verdict Verdict
	Risk    Risk
	Reason  string
}

// Allowed reports whether the call may run without asking.
func (d PolicyDecision) Allowed() bool { return d.Verdict == VerdictAllow }

// NeedsApproval reports whether the call must be shown to the user.
func (d PolicyDecision) NeedsApproval() bool { return d.Verdict == VerdictAsk }

var coordinationTools = map[string]bool{
	protocol.ToolSendMessage:    true,
	protocol.ToolInterruptAgent: true,
	protocol.ToolTaskCreate:     true,
	protocol.ToolTaskUpdate:     true,
	protocol.ToolPin:            true,
	protocol.ToolUnpin:          true,
	protocol.ToolAnswerDialog:   true,
}

// bashReadOnlyCommands are commands whose only effects are reads.
var bashReadOnlyCommands = map[string]bool{
	"rg": true, "grep": true, "ls": true, "cat": true, "head": true, "tail": true,
	"wc": true, "pwd": true, "echo": true, "printf": true, "which": true,
	"test": true, "true": true, "false": true,
}

// riskyBashCommands get a clearer explanation than "not in the safe list".
var riskyBashCommands = map[string]string{
	"curl": "network access", "wget": "network access", "nc": "network access",
	"ssh": "remote access", "scp": "remote access", "rsync": "remote copy",
	"docker": "container control", "kubectl": "cluster control", "helm": "cluster control",
	"terraform": "infrastructure changes", "sudo": "privilege escalation", "su": "privilege escalation",
	"chmod": "permission changes", "chown": "permission changes",
	"rm": "deletion", "mv": "file moves", "cp": "file copies", "dd": "raw writes",
	"tee": "file writes", "truncate": "file writes", "install": "file writes", "patch": "file writes",
}

// Assess reports the risk of call without deciding whether it may run.
func (p Policy) Assess(call llm.Part) Risk {
	class := ClassOf(call.Name)
	risk := Risk{Class: class, Reason: class.String()}
	switch {
	case class == ToolClassReadOnly:
		risk.Reversible = true
		risk.Reason = "read-only tool"
	case coordinationTools[call.Name]:
		risk.Reversible = true
		risk.Reason = "agent coordination; changes task state, not the workspace"
	case class == ToolClassDelegation:
		risk.Reversible = true
		risk.Reason = "delegation; the kernel enforces depth and concurrency limits"
	case call.Name == "edit" || call.Name == "write":
		path, err := callPath(call.Arguments)
		if err != nil || strings.TrimSpace(path) == "" {
			risk.Boundary = true
			risk.Reason = "could not determine the target path"
			return risk
		}
		abs := resolvePolicyPath(p.Cwd, path)
		outside, protected, protection := boundaryRisk(p.Cwd, abs)
		risk.Boundary = outside || protected
		risk.Reversible = !risk.Boundary
		switch {
		case outside:
			risk.Reason = "path is outside the workspace"
		case protected:
			risk.Reason = "protected path: " + protection
		default:
			risk.Reason = "workspace edit"
		}
	case call.Name == "bash":
		analysis := analyzeBash(p.Cwd, bashCommand(call.Arguments))
		risk.Reversible = analysis.reversible
		risk.Boundary = analysis.boundary
		risk.Reason = analysis.reason
	default:
		risk.Boundary = true
		risk.Reason = "unknown tool; it has no safety classification"
	}
	return risk
}

// Explain returns both the risk and the full decision. It is the single entry
// point a TUI or `dot-agents policy test` needs for a "why" panel.
func (p Policy) Explain(call llm.Part) (Risk, PolicyDecision) {
	decision := p.Decide(call)
	return decision.Risk, decision
}

// Decide applies the mode and scoped grants to one call.
//
//   - auto allows everything.
//   - plan allows read-only tools and denies everything else, grants included.
//   - smart allows read-only tools, agent coordination, delegation, edits and
//     writes inside the workspace, and simple allow-listed bash commands. It
//     asks for anything crossing the workspace boundary and for unknown tools.
//   - normal (manual) asks for every mutating, delegating or unknown call and
//     allows read-only tools.
func (p Policy) Decide(call llm.Part) PolicyDecision {
	risk := p.Assess(call)
	switch normalizeMode(p.Mode) {
	case ModeAuto:
		return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "auto mode runs every tool"}
	case ModePlan:
		if risk.Class == ToolClassReadOnly {
			return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "plan mode allows read-only tools"}
		}
		return PolicyDecision{Verdict: VerdictDeny, Risk: risk, Reason: "plan mode"}
	case ModeSmart, ModeNormal:
		// Grants, smart decisions and the manual checks are handled below.
	}
	if grant, ok := p.matchGrant(call); ok {
		return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: grantReason(grant)}
	}
	if normalizeMode(p.Mode) == ModeSmart {
		return p.smartDecision(call, risk)
	}
	// Normal/manual mode deliberately keeps asking for coordination and
	// delegation so it stays the conservative choice.
	if risk.Class == ToolClassReadOnly {
		return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "read-only tool"}
	}
	return PolicyDecision{Verdict: VerdictAsk, Risk: risk, Reason: manualReason(risk)}
}

func (p Policy) smartDecision(call llm.Part, risk Risk) PolicyDecision {
	var reason string
	switch {
	case risk.Class == ToolClassReadOnly:
		return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "read-only tool"}
	case coordinationTools[call.Name]:
		return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "agent coordination"}
	case risk.Class == ToolClassDelegation:
		return PolicyDecision{
			Verdict: VerdictAllow, Risk: risk,
			Reason: "delegation; the kernel enforces depth and concurrency limits",
		}
	case call.Name == "edit" || call.Name == "write":
		if !risk.Boundary {
			return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: "edit inside the workspace"}
		}
		reason = risk.Reason
	case call.Name == "bash":
		if !risk.Boundary {
			return PolicyDecision{Verdict: VerdictAllow, Risk: risk, Reason: risk.Reason}
		}
		reason = risk.Reason
	default:
		reason = risk.Reason
	}
	return PolicyDecision{Verdict: VerdictAsk, Risk: risk, Reason: reason}
}

func manualReason(risk Risk) string {
	switch risk.Class {
	case ToolClassMutating:
		return "manual mode asks before mutating tools"
	case ToolClassDelegation:
		return "manual mode asks before delegation"
	default:
		return "manual mode asks before unclassified tools"
	}
}

func grantReason(grant Grant) string {
	if grant.Pattern == "" {
		return "tool-wide grant for " + grant.Tool
	}
	return "grant " + grant.Tool + " " + grant.Pattern
}

// GrantFor derives the standing grant an AllowAlways decision would create.
// A path-scoped tool with an unparseable target yields an empty Pattern; the
// agent skips empty grants for bash, edit and write, so a malformed call never
// becomes a tool-wide approval.
func (p Policy) GrantFor(call llm.Part) Grant {
	risk := p.Assess(call)
	return Grant{
		Tool: call.Name, Pattern: p.grantPattern(call, risk), Class: risk.Class, Created: time.Now(),
	}
}

func (p Policy) grantPattern(call llm.Part, risk Risk) string {
	switch call.Name {
	case "bash":
		command := bashCommand(call.Arguments)
		return analyzeBash(p.Cwd, command).pattern
	case "edit", "write":
		path, err := callPath(call.Arguments)
		if err != nil || strings.TrimSpace(path) == "" {
			return ""
		}
		return p.pathGrantPattern(path, risk)
	default:
		return ""
	}
}

// pathGrantPattern scopes an edit/write grant to the approved directory. Root
// files and boundary paths get an exact path instead of "**", so approving one
// file never approves the rest of the workspace or a protected sibling.
func (p Policy) pathGrantPattern(path string, risk Risk) string {
	abs := resolvePolicyPath(p.Cwd, path)
	outside, rel := outsideWorkspace(p.Cwd, abs)
	if outside || risk.Boundary {
		return filepath.ToSlash(abs)
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." || dir == "" || dir == "/" {
		return filepath.ToSlash(rel)
	}
	return dir + "/**"
}

func (p Policy) matchGrant(call llm.Part) (Grant, bool) {
	for _, grant := range p.Grants {
		if grant.Tool != call.Name {
			continue
		}
		if grant.Pattern == "" {
			return grant, true
		}
		switch call.Name {
		case "bash":
			command := bashCommand(call.Arguments)
			// A safe prefix grant only covers commands the parser still
			// considers safe. Otherwise "find *" from `find . -name x` would
			// cover `find . -delete`. An exact grant is an explicit approval
			// of that one risky command.
			if strings.HasSuffix(grant.Pattern, " *") && !analyzeBash(p.Cwd, command).safe {
				continue
			}
			if matchBashGrant(grant.Pattern, command) {
				return grant, true
			}
		case "edit", "write":
			path, err := callPath(call.Arguments)
			if err != nil || strings.TrimSpace(path) == "" {
				continue
			}
			abs := resolvePolicyPath(p.Cwd, path)
			// A directory glob is not an approval of a protected or
			// outside file that happens to share that directory; the
			// check resolves symlinks so a link cannot launder a target.
			if strings.HasSuffix(grant.Pattern, "/**") {
				outside, protected, _ := boundaryRisk(p.Cwd, abs)
				if outside || protected {
					continue
				}
			}
			if matchPathGrant(p.Cwd, grant.Pattern, abs) {
				return grant, true
			}
		}
	}
	return Grant{}, false
}

// matchPathGrant understands only the derived forms: an exact path or a
// directory prefix ending in "/**". "*" is not a wildcard here.
func matchPathGrant(cwd, pattern, abs string) bool {
	target := filepath.ToSlash(filepath.Clean(abs))
	pattern = filepath.ToSlash(pattern)
	if strings.HasSuffix(pattern, "/**") {
		dir := strings.TrimSuffix(pattern, "/**")
		dir = filepath.ToSlash(filepath.Clean(resolvePolicyPath(cwd, dir)))
		return strings.HasPrefix(target, dir+"/")
	}
	return target == filepath.ToSlash(filepath.Clean(resolvePolicyPath(cwd, pattern)))
}

// matchBashGrant compares token prefixes for patterns ending in " *" and the
// whole normalized command otherwise.
func matchBashGrant(pattern, command string) bool {
	command = strings.Join(strings.Fields(command), " ")
	pattern = strings.Join(strings.Fields(pattern), " ")
	if command == "" || pattern == "" {
		return false
	}
	if !strings.HasSuffix(pattern, " *") {
		return command == pattern
	}
	prefix := strings.Fields(strings.TrimSuffix(pattern, " *"))
	tokens := strings.Fields(command)
	if len(tokens) < len(prefix) {
		return false
	}
	for i := range prefix {
		if tokens[i] != prefix[i] {
			return false
		}
	}
	return true
}

type bashAnalysis struct {
	safe       bool
	reversible bool
	boundary   bool
	reason     string
	pattern    string
}

// analyzeBash is a conservative, side-effect-free parser for the common cases.
// Anything with shell metacharacters, a non-allow-listed first token or a
// mutating option is reported as unsafe and therefore asked about. A pipeline
// of allow-listed commands is analysed segment by segment, so `go test ./... |
// tail` runs while `cat a | sh` still asks.
func analyzeBash(cwd, command string) bashAnalysis {
	command = strings.TrimSpace(command)
	normalized := strings.Join(strings.Fields(command), " ")
	danger := bashAnalysis{boundary: true, pattern: normalized}
	if normalized == "" {
		danger.reason = "empty bash command"
		return danger
	}
	// Fields would fold a newline into an ordinary separator, turning two
	// commands into a single allow-listed one. Reject the raw form first.
	if strings.ContainsAny(command, "\n\r") {
		danger.reason = "bash needs review: contains shell metacharacter newline"
		return danger
	}
	segments, reason := bashSegments(normalized)
	if reason != "" {
		danger.reason = reason
		return danger
	}
	if len(segments) == 1 {
		return analyzeBashSegment(cwd, segments[0], normalized, danger)
	}
	reversible := true
	for _, segment := range segments {
		analysis := analyzeBashSegment(cwd, segment, normalized, danger)
		if !analysis.safe {
			return analysis
		}
		reversible = reversible && analysis.reversible
	}
	// The grant is the whole pipeline: a prefix grant would cover a different
	// pipeline with the same first command.
	return bashAnalysis{
		safe: true, reversible: reversible, reason: "a pipeline of allow-listed commands", pattern: normalized,
	}
}

// bashSegments splits single-pipe pipelines. Concurrent (||) and malformed
// pipelines stay unanalysable rather than being guessed at.
func bashSegments(command string) ([]string, string) {
	if strings.Contains(command, "||") {
		return nil, "bash needs review: contains shell metacharacter ||"
	}
	if !strings.Contains(command, "|") {
		return []string{command}, ""
	}
	parts := strings.Split(command, "|")
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, "bash needs review: empty command in a pipeline"
		}
		segments = append(segments, part)
	}
	return segments, ""
}

// analyzeBashSegment classifies one simple command. pattern is the grant
// pattern the whole command would create; a pipeline keeps its exact command.
func analyzeBashSegment(cwd, command, pattern string, danger bashAnalysis) bashAnalysis {
	danger.pattern = pattern
	command = stripStderrMerge(command)
	if command == "" {
		danger.reason = "empty bash command"
		return danger
	}
	if meta := shellMetacharacter(command); meta != "" {
		danger.reason = "bash needs review: contains shell metacharacter " + meta
		return danger
	}
	// Tokenize like a shell instead of splitting on whitespace. Quotes are
	// removed, so `find . '-delete'` is caught by the find checks below, while
	// expansions that would decide a word at run time are refused outright.
	tokens, reason := lexShell(command)
	if reason != "" {
		danger.reason = "bash needs review: " + reason
		return danger
	}
	if len(tokens) == 0 || tokens[0] == "" {
		danger.reason = "empty bash command"
		return danger
	}
	first := tokens[0]
	if first == "rg" && hasFlagPrefix(tokens[1:], "--pre") {
		danger.reason = "bash needs review: rg --pre runs another program"
		return danger
	}
	if bashReadOnlyCommands[first] {
		return bashAnalysis{
			safe: true, reversible: true, reason: "read-only bash command", pattern: first + " *",
		}
	}
	switch first {
	case "git":
		return analyzeGit(tokens, danger)
	case "go":
		if len(tokens) >= 2 {
			switch tokens[1] {
			case "test":
				if hasFlag(tokens[2:], "-exec", "-toolexec") {
					danger.reason = "bash needs review: go test -exec or -toolexec runs another program"
					return danger
				}
			case "build":
				if hasFlag(tokens[2:], "-toolexec") {
					danger.reason = "bash needs review: go build -toolexec runs another program"
					return danger
				}
			case "vet":
				if hasFlag(tokens[2:], "-vettool", "-toolexec") {
					danger.reason = "bash needs review: go vet -vettool runs another program"
					return danger
				}
			}
			// go fmt rewrites files, so it is not a safe read-only repo command.
			if tokens[1] == "test" || tokens[1] == "build" || tokens[1] == "vet" {
				return bashAnalysis{
					safe: true, reason: "go " + tokens[1] + " is allow-listed",
					pattern: "go " + tokens[1] + " *",
				}
			}
		}
		danger.reason = "bash needs review: go subcommand is not test, build or vet"
		return danger
	case "bun":
		return analyzeBun(tokens, danger)
	case "command":
		if len(tokens) >= 2 && (tokens[1] == "-v" || tokens[1] == "-V") {
			return bashAnalysis{
				safe: true, reversible: true, reason: "command -v only looks up a program",
				pattern: "command " + tokens[1] + " *",
			}
		}
		danger.reason = "bash needs review: command is only allowed with -v or -V"
		return danger
	case "find":
		for _, token := range tokens[1:] {
			switch token {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				danger.reason = "bash needs review: find " + token + " can change files or run commands"
				return danger
			}
		}
		return bashAnalysis{
			safe: true, reversible: true, reason: "find without -delete or -exec only reads",
			pattern: "find *",
		}
	case "sed":
		if len(tokens) >= 2 && (tokens[1] == "-n" || strings.HasPrefix(tokens[1], "-n")) {
			if hasFlagPrefix(tokens[1:], "-i", "--in-place") || strings.Contains(strings.TrimPrefix(tokens[1], "-"), "i") {
				danger.reason = "bash needs review: sed in-place editing changes files"
				return danger
			}
			if sedScriptUnsafe(tokens[1:]) {
				danger.reason = "bash needs review: the sed script can execute a command or write a file"
				return danger
			}
			return bashAnalysis{
				safe: true, reversible: true, reason: "sed -n only prints", pattern: "sed *",
			}
		}
		danger.reason = "bash needs review: sed is only allowed with -n"
		return danger
	case "mkdir", "touch":
		if outside, why := pathsOutsideWorkspace(cwd, tokens[1:]); outside {
			danger.reason = "bash needs review: " + why
			return danger
		}
		return bashAnalysis{safe: true, reason: first + " inside the workspace", pattern: first + " *"}
	}
	if why, ok := riskyBashCommands[first]; ok {
		danger.reason = "bash needs review: " + first + " can cause " + why
		return danger
	}
	if first != "" {
		danger.reason = "bash needs review: " + first + " is not in the safe allow-list"
	}
	return danger
}

// repoBunScripts are the conventional package scripts that check a repository.
// Running them executes code the repository already declares, which is the same
// trust level as running its tests. Everything else under bun (install, x,
// bunx) can fetch or execute arbitrary packages and still asks.
var repoBunScripts = map[string]bool{
	"test": true, "check": true, "lint": true, "format": true, "build": true,
}

func analyzeBun(tokens []string, danger bashAnalysis) bashAnalysis {
	if len(tokens) < 2 {
		danger.reason = "bash needs review: bun needs a subcommand"
		return danger
	}
	switch tokens[1] {
	case "test", "check":
		return bashAnalysis{
			safe: true, reason: "bun " + tokens[1] + " is allow-listed", pattern: "bun " + tokens[1] + " *",
		}
	case "run":
		if len(tokens) < 3 {
			danger.reason = "bash needs review: bun run needs a script name"
			return danger
		}
		if !repoBunScripts[tokens[2]] {
			danger.reason = "bash needs review: bun run " + tokens[2] + " is not test, check, lint, format or build"
			return danger
		}
		return bashAnalysis{
			safe: true, reason: "bun run " + tokens[2] + " is an allow-listed repo script",
			pattern: "bun run " + tokens[2] + " *",
		}
	}
	danger.reason = "bash needs review: bun " + tokens[1] + " can install packages or run arbitrary code"
	return danger
}

// lexShell tokenizes one simple command the way a POSIX shell would, without
// running it. Single and double quotes are removed, backslash escapes become
// the literal next character, and adjacent quoted/unquoted text joins into one
// word. Anything whose value is only known at run time is refused: $ and
// backticks (expansion), a leading ~ (home expansion), braces (brace
// expansion), parentheses (subshells) and dangling quotes. The returned reason
// is model-facing and empty when the command is plain words.
func lexShell(command string) ([]string, string) {
	var (
		words   []string
		current strings.Builder
		inWord  bool
	)
	flush := func() {
		if inWord {
			words = append(words, current.String())
			current.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(command); i++ {
		switch char := command[i]; char {
		case ' ', '\t':
			flush()
		case '\n', '\r':
			return nil, "contains a line break"
		case '\'':
			end := strings.IndexByte(command[i+1:], '\'')
			if end < 0 {
				return nil, "unterminated single quote"
			}
			current.WriteString(command[i+1 : i+1+end])
			inWord = true
			i += end + 1
		case '"':
			closed := false
			for j := i + 1; j < len(command); j++ {
				switch command[j] {
				case '"':
					i, closed = j, true
				case '$', '`':
					return nil, "double-quoted expansion"
				case '\\':
					if j+1 >= len(command) {
						return nil, "dangling backslash"
					}
					next := command[j+1]
					if next == '$' || next == '`' || next == '"' || next == '\\' {
						current.WriteByte(next)
						j++
						continue
					}
					current.WriteByte('\\')
				default:
					current.WriteByte(command[j])
				}
				if closed {
					break
				}
			}
			if !closed {
				return nil, "unterminated double quote"
			}
			inWord = true
		case '\\':
			if i+1 >= len(command) {
				return nil, "dangling backslash"
			}
			i++
			current.WriteByte(command[i])
			inWord = true
		case '$', '`':
			return nil, "contains shell expansion"
		case '~':
			if !inWord {
				return nil, "contains ~ expansion"
			}
			current.WriteByte(char)
			inWord = true
		case '{', '}':
			return nil, "contains brace expansion"
		case '(', ')':
			return nil, "contains a subshell"
		default:
			current.WriteByte(char)
			inWord = true
		}
	}
	flush()
	return words, ""
}

// stripStderrMerge removes a standalone 2>&1 token, which merges stderr into
// stdout without touching a file. Any other redirect keeps its metacharacter
// and is therefore still asked about.
func stripStderrMerge(command string) string {
	if !strings.Contains(command, "2>&1") {
		return command
	}
	fields := strings.Fields(command)
	kept := fields[:0]
	for _, field := range fields {
		if field == "2>&1" {
			continue
		}
		kept = append(kept, field)
	}
	return strings.Join(kept, " ")
}

func analyzeGit(tokens []string, danger bashAnalysis) bashAnalysis {
	if len(tokens) < 2 {
		danger.reason = "bash needs review: git needs a subcommand"
		return danger
	}
	switch tokens[1] {
	case "status", "log", "show", "diff":
		for _, token := range tokens[2:] {
			switch {
			case token == "--ext-diff":
				danger.reason = "bash needs review: git --ext-diff runs an external program"
				return danger
			case token == "--output", token == "-o", strings.HasPrefix(token, "--output="):
				danger.reason = "bash needs review: git writes its output to a file"
				return danger
			}
		}
		return bashAnalysis{
			safe: true, reversible: true, reason: "git " + tokens[1] + " only reads",
			pattern: "git " + tokens[1] + " *",
		}
	case "branch":
		if gitBranchLists(tokens[2:]) {
			return bashAnalysis{
				safe: true, reversible: true, reason: "git branch only lists",
				pattern: "git branch *",
			}
		}
		danger.reason = "bash needs review: git branch with these arguments can change branches"
		return danger
	case "commit":
		danger.reason = "bash needs review: git commit changes history; ask the user"
		return danger
	case "push", "reset", "clean", "checkout", "switch", "rebase", "merge", "pull":
		danger.reason = "bash needs review: git " + tokens[1] + " changes the repository"
		return danger
	default:
		danger.reason = "bash needs review: git " + tokens[1] + " is not allow-listed"
		return danger
	}
}

// hasFlag reports whether tokens contain one of the exact flags or its
// --flag=value form.
// sedScriptUnsafe looks for sed commands that can execute a program (e) or
// write a file (w, W, r, R) and for substitution flags with the same effect.
// It runs on the tokenized script, so quoting is already removed; a rare false
// positive only adds an approval prompt.
func sedScriptUnsafe(tokens []string) bool {
	if hasFlagPrefix(tokens, "-f", "--file") {
		return true
	}
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		switch {
		case strings.HasPrefix(token, "--expression="):
			parts = append(parts, strings.TrimPrefix(token, "--expression="))
		case strings.HasPrefix(token, "-e") && len(token) > 2:
			parts = append(parts, token[2:])
		case strings.HasPrefix(token, "-"):
			continue
		default:
			parts = append(parts, token)
		}
	}
	script := strings.Join(parts, " ")
	for _, marker := range []string{"e ", "w ", "r ", "W ", "R "} {
		if strings.Contains(script, marker) {
			return true
		}
	}
	for _, suffix := range []string{"/e", "/w", "/r", "/W", "/R"} {
		if strings.HasSuffix(script, suffix) {
			return true
		}
	}
	return false
}

func hasFlag(tokens []string, flags ...string) bool {
	for _, token := range tokens {
		for _, flag := range flags {
			if token == flag || strings.HasPrefix(token, flag+"=") {
				return true
			}
		}
	}
	return false
}

func hasFlagPrefix(tokens []string, prefixes ...string) bool {
	for _, token := range tokens {
		for _, prefix := range prefixes {
			if token == prefix || strings.HasPrefix(token, prefix+"=") {
				return true
			}
		}
	}
	return false
}

func gitBranchLists(tokens []string) bool {
	for _, token := range tokens {
		switch token {
		case "-a", "--all", "-r", "--remotes", "-v", "-vv", "--verbose", "--list",
			"--show-current", "--no-color", "--no-column", "--column":
		default:
			if strings.HasPrefix(token, "--sort=") || strings.HasPrefix(token, "--format=") {
				continue
			}
			return false
		}
	}
	return true
}

// pathsOutsideWorkspace checks path-like mkdir/touch arguments. It is
// deliberately conservative: option values may be inspected as paths, which
// can only add an approval prompt, never remove one.
func pathsOutsideWorkspace(cwd string, tokens []string) (bool, string) {
	for _, token := range tokens {
		if token == "" || strings.HasPrefix(token, "-") {
			continue
		}
		abs := resolvePolicyPath(cwd, token)
		outside, protected, protection := boundaryRisk(cwd, abs)
		if outside {
			return true, token + " is outside the workspace"
		}
		if protected {
			return true, token + " is a protected path (" + protection + ")"
		}
	}
	return false, ""
}

// shellMetacharacter reports the first shell operator that makes a command
// impossible to reason about with a token parser. Globs, quotes and ordinary
// flags intentionally remain allowed.
func shellMetacharacter(command string) string {
	switch {
	case strings.Contains(command, "\n"):
		return "newline"
	case strings.Contains(command, "\r"):
		return "carriage return"
	case strings.Contains(command, "&&"):
		return "&&"
	case strings.Contains(command, "||"):
		return "||"
	case strings.Contains(command, ";"):
		return ";"
	case strings.Contains(command, "|"):
		return "|"
	case strings.Contains(command, ">"):
		return ">"
	case strings.Contains(command, "<"):
		return "<"
	case strings.Contains(command, "`"):
		return "backtick"
	case strings.Contains(command, "$("):
		return "$("
	case strings.Contains(command, "&"):
		return "&"
	}
	return ""
}

// resolvePolicyPath mirrors the workspace resolution used by internal/tools so
// the policy sees the same file the tool would touch.
func resolvePolicyPath(cwd, path string) string {
	cwd = filepath.Clean(cwd)
	if cwd == "" {
		cwd = "."
	}
	if !filepath.IsAbs(cwd) {
		if abs, err := filepath.Abs(cwd); err == nil {
			cwd = abs
		}
	}
	switch {
	case path == "":
		path = "."
	case path == "~":
		path = homeDir()
	case strings.HasPrefix(path, "~/"):
		path = filepath.Join(homeDir(), path[2:])
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

func outsideWorkspace(cwd, abs string) (bool, string) {
	// Resolve symlinks on both sides: a workspace link to an outside file is
	// still outside, and a symlinked workspace root must not look like a
	// different directory than it really is.
	cwd = realPolicyPath(cwd)
	abs = realPolicyPath(abs)
	rel, err := filepath.Rel(cwd, abs)
	if err != nil {
		return true, ""
	}
	slash := filepath.ToSlash(rel)
	if slash == ".." || strings.HasPrefix(slash, "../") || filepath.IsAbs(rel) {
		return true, ""
	}
	return false, slash
}

// boundaryRisk decides whether a path leaves the workspace or touches a
// protected location, following symlinks. A symlink whose file does not exist
// yet is resolved through its nearest existing parent, which is exactly the
// directory a write would land in.
func boundaryRisk(cwd, abs string) (outside, protected bool, protection string) {
	real := realPolicyPath(abs)
	if outside, _ := outsideWorkspace(cwd, abs); outside {
		return true, false, ""
	}
	if protected, why := protectedPath(abs); protected {
		return false, true, why
	}
	if protected, why := protectedPath(real); protected {
		return false, true, why
	}
	return false, false, ""
}

// realPolicyPath resolves symlinks in the longest existing prefix of abs and
// re-joins the components that do not exist yet. A dangling symlink is followed
// by hand, because EvalSymlinks only works for existing targets and a write
// through the link creates that target.
func realPolicyPath(abs string) string {
	return realPolicyPathDepth(filepath.Clean(abs), 0)
}

func realPolicyPathDepth(abs string, depth int) string {
	if depth > 32 {
		return abs
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	if info, err := os.Lstat(abs); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Readlink(abs); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(abs), target)
			}
			return realPolicyPathDepth(target, depth+1)
		}
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs
	}
	return filepath.Join(realPolicyPathDepth(parent, depth+1), filepath.Base(abs))
}

var protectedComponents = map[string]string{
	".git": ".git directory", ".agents": ".agents directory",
	".ssh": ".ssh directory", ".aws": ".aws directory",
	"secrets": "secrets directory", "credentials": "credentials directory",
}

var protectedNames = map[string]string{
	".netrc": ".netrc file", ".npmrc": ".npmrc file", ".pgpass": ".pgpass file",
	".git-credentials": ".git-credentials file",
	"id_rsa":           "private key", "id_dsa": "private key", "id_ecdsa": "private key", "id_ed25519": "private key",
}

// protectedPath marks credentials, VCS metadata and agent state. It is
// path-only; callers that must follow symlinks resolve the path first.
func protectedPath(abs string) (bool, string) {
	slash := filepath.ToSlash(abs)
	for _, root := range []string{".ssh", ".aws", ".config/gcloud"} {
		prefix := filepath.ToSlash(filepath.Join(homeDir(), root))
		if slash == prefix || strings.HasPrefix(slash, prefix+"/") {
			return true, "~/" + root
		}
	}
	for _, part := range strings.Split(slash, "/") {
		if why, ok := protectedComponents[strings.ToLower(part)]; ok {
			return true, why
		}
	}
	base := filepath.Base(slash)
	lower := strings.ToLower(base)
	if why, ok := protectedNames[lower]; ok {
		return true, why
	}
	switch {
	case strings.HasPrefix(lower, ".env"):
		return true, ".env file"
	case strings.HasSuffix(lower, ".pem"), strings.HasSuffix(lower, ".key"),
		strings.HasSuffix(lower, ".p12"), strings.HasSuffix(lower, ".pfx"):
		return true, "credential file"
	case strings.Contains(lower, "secret"), strings.Contains(lower, "credential"):
		return true, "credential file"
	}
	return false, ""
}

// grantsAreEqual compares the fields that identify a grant.
func grantsAreEqual(a, b Grant) bool { return a.Tool == b.Tool && a.Pattern == b.Pattern }

// cloneGrants copies a grant slice.
func cloneGrants(grants []Grant) []Grant { return slices.Clone(grants) }
