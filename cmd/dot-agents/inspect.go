package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/receipt"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
	"github.com/fredrir/dot-agents/internal/textsafe"
)

type teamFlag struct {
	Team string `help:"Team id or prefix; defaults to the latest team for this directory."`
}

type lsCmd struct {
	teamFlag
	All bool `help:"List every team."`
}

type contextCmd struct {
	teamFlag
	Agent  string `arg:"" help:"Agent name, such as lead or agent-1/reviewer."`
	Full   bool   `help:"Print the system prompt and tool schemas."`
	JSON   bool   `name:"json" help:"Print the receipt as JSON."`
	Export string `help:"Write the receipt and raw payload to this file." type:"path"`
}

func openStore(e env) (*store.Store, error) {
	if _, err := os.Stat(e.layout.Database()); err != nil {
		return nil, fmt.Errorf("no state at %s", e.layout.Database())
	}
	return store.Open(e.ctx, e.layout.Database())
}

func (f teamFlag) resolve(ctx context.Context, q *storedb.Queries) (storedb.Team, error) {
	teams, err := q.ListTeams(ctx)
	if err != nil {
		return storedb.Team{}, fmt.Errorf("list teams: %w", err)
	}
	if f.Team != "" {
		for _, team := range teams {
			if strings.HasPrefix(team.ID, f.Team) {
				return team, nil
			}
		}
		return storedb.Team{}, fmt.Errorf("team not found: %s", f.Team)
	}
	cwd, _ := os.Getwd()
	for _, team := range teams {
		if team.Cwd == cwd {
			return team, nil
		}
	}
	if len(teams) > 0 {
		return teams[0], nil
	}
	return storedb.Team{}, errors.New("no teams")
}

func (c *lsCmd) Run(e env) (err error) {
	db, err := openStore(e)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	q := db.Q()
	out := newTable(os.Stdout)
	if c.All {
		teams, err := q.ListTeams(e.ctx)
		if err != nil {
			return err
		}
		out.line("TEAM\tUPDATED\tCWD")
		for _, team := range teams {
			out.line("%s\t%s\t%s", cell(team.ID), stamp(team.UpdatedAt), cell(team.Cwd))
		}
		return out.flush()
	}
	team, err := c.resolve(e.ctx, q)
	if err != nil {
		return err
	}
	agents, err := q.ListAgents(e.ctx, team.ID)
	if err != nil {
		return err
	}
	out.line("team %s  %s\n", cell(team.ID), cell(team.Cwd))
	out.line("AGENT\tSTATUS\tTURNS\tTOOLS\tIN\tOUT\tCACHE\tCONTEXT\tDESCRIPTION")
	for _, agent := range agents {
		out.line("%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s",
			cell(domain.Address(agent.Path)), cell(agent.Status), agent.Turns, agent.ToolCalls, agent.InputTokens,
			agent.OutputTokens, agent.CacheRead, agent.ContextTokens, cell(agent.Description))
	}
	return out.flush()
}

func stamp(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return time.UnixMilli(ms).Format(time.DateTime)
}

type receiptReport struct {
	Agent        string                `json:"agent"`
	Team         string                `json:"team"`
	CapturedAt   string                `json:"capturedAt"`
	Requests     int64                 `json:"requests"`
	InputTokens  int64                 `json:"inputTokens"`
	CacheRead    int64                 `json:"cacheRead"`
	PayloadPath  string                `json:"payloadPath"`
	PayloadBytes int64                 `json:"payloadBytes"`
	Categories   []receiptRow          `json:"categories"`
	ContextFiles []receipt.ContextFile `json:"contextFiles"`
	Skills       []string              `json:"skills"`
	Tools        []string              `json:"tools"`
	System       string                `json:"system"`
	Payload      json.RawMessage       `json:"payload,omitempty"`
}

type receiptRow struct {
	Name            string `json:"name"`
	Chars           int64  `json:"chars"`
	EstimatedTokens int64  `json:"estimatedTokens"`
}

func (c *contextCmd) Run(e env) (err error) {
	db, err := openStore(e)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	report, err := c.load(e.ctx, db.Q())
	if err != nil {
		return err
	}
	if c.Export != "" {
		payload, err := os.ReadFile(report.PayloadPath)
		if err != nil {
			return fmt.Errorf("read payload: %w", err)
		}
		report.Payload = payload
		encoded, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(c.Export, encoded, 0o600); err != nil {
			return fmt.Errorf("export: %w", err)
		}
		fmt.Println(cell(c.Export))
		return nil
	}
	if c.JSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	return c.print(report)
}

func (c *contextCmd) load(ctx context.Context, q *storedb.Queries) (receiptReport, error) {
	team, err := c.resolve(ctx, q)
	if err != nil {
		return receiptReport{}, err
	}
	agent, err := q.GetAgentByPath(ctx, storedb.GetAgentByPathParams{TeamID: team.ID, Path: domain.PathOf(c.Agent)})
	if err != nil {
		return receiptReport{}, fmt.Errorf("agent not found: %s", c.Agent)
	}
	row, err := q.GetReceipt(ctx, agent.ID)
	if err != nil {
		return receiptReport{}, fmt.Errorf("no receipt yet for %s", c.Agent)
	}
	breakdown, files, skills, err := decodeReceipt(row)
	if err != nil {
		return receiptReport{}, err
	}
	report := receiptReport{
		Agent: domain.Address(agent.Path), Team: team.ID, CapturedAt: stamp(row.CapturedAt), Requests: row.RequestCount,
		InputTokens: row.InputTokens, CacheRead: row.CacheRead, PayloadPath: row.PayloadPath, PayloadBytes: row.PayloadBytes,
		ContextFiles: files, Skills: skills, Tools: breakdown.ToolNames, System: breakdown.System,
	}
	for _, r := range receipt.Rows(breakdown, row.InputTokens) {
		report.Categories = append(report.Categories, receiptRow{Name: r.Name, Chars: r.Chars, EstimatedTokens: r.Tokens})
	}
	return report, nil
}

// decodeReceipt decodes each receipt column on its own. Keying a map by the
// JSON payload would collapse identical columns (for example two empty arrays)
// and leave one field undecoded; map iteration must not decide what is valid.
func decodeReceipt(row storedb.Receipt) (receipt.Breakdown, []receipt.ContextFile, []string, error) {
	var breakdown receipt.Breakdown
	if err := json.Unmarshal([]byte(row.Breakdown), &breakdown); err != nil {
		return receipt.Breakdown{}, nil, nil, fmt.Errorf("decode receipt breakdown: %w", err)
	}
	var files []receipt.ContextFile
	if err := json.Unmarshal([]byte(row.ContextFiles), &files); err != nil {
		return receipt.Breakdown{}, nil, nil, fmt.Errorf("decode receipt context files: %w", err)
	}
	var skills []string
	if err := json.Unmarshal([]byte(row.Skills), &skills); err != nil {
		return receipt.Breakdown{}, nil, nil, fmt.Errorf("decode receipt skills: %w", err)
	}
	return breakdown, files, skills, nil
}

func (c *contextCmd) print(report receiptReport) error {
	out := newTable(os.Stdout)
	out.line("agent %s  team %s  captured %s  requests %d", cell(report.Agent), cell(report.Team), cell(report.CapturedAt), report.Requests)
	if report.InputTokens > 0 {
		out.line("input tokens %d (provider-reported, %d from cache)", report.InputTokens, report.CacheRead)
	} else {
		out.line("input tokens not reported yet")
	}
	out.line("payload %s (%d bytes)\n", cell(report.PayloadPath), report.PayloadBytes)
	out.line("CATEGORY\tCHARS\tTOKENS (EST.)")
	for _, row := range report.Categories {
		out.line("%s\t%d\t%d", cell(row.Name), row.Chars, row.EstimatedTokens)
	}
	if len(report.ContextFiles) > 0 {
		out.line("\nCONTEXT FILE\tCHARS\t")
		for _, file := range report.ContextFiles {
			out.line("%s\t%d\t", cell(file.Path), file.Chars)
		}
	}
	if err := out.flush(); err != nil {
		return err
	}
	if len(report.Skills) > 0 {
		fmt.Printf("\nskills: %s\n", cells(report.Skills))
	}
	fmt.Printf("\ntools: %s\n", cells(report.Tools))
	if !c.Full {
		return nil
	}
	fmt.Printf("\n--- system prompt ---\n%s\n", textsafe.Display(report.System))
	payload, err := os.ReadFile(report.PayloadPath)
	if err != nil {
		return fmt.Errorf("read payload: %w", err)
	}
	var root struct {
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(payload, &root); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	indented, err := json.MarshalIndent(root.Tools, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("\n--- tool schemas ---\n%s\n", textsafe.Display(string(indented)))
	return nil
}
