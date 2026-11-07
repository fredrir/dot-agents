package kernel

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type delegateArgs struct {
	Cwd         string `json:"cwd"`
	Description string `json:"description"`
	Name        string `json:"name"`
	Prompt      string `json:"prompt"`
}

type sendArgs struct {
	Agent   string `json:"agent"`
	Message string `json:"message"`
}

type waitArgs struct {
	TimeoutMS *int64 `json:"timeout_ms"`
}

type interruptArgs struct {
	Agent string `json:"agent"`
}

func (k *Kernel) delegate(mode domain.Mode) handler {
	return func(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
		args, err := decode[delegateArgs](call.Arguments)
		if err != nil {
			return ToolResult{}, err
		}
		if strings.TrimSpace(args.Prompt) == "" || strings.TrimSpace(args.Description) == "" {
			return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "description and prompt are required")
		}
		if mode == domain.ModeFork && call.ForkSessionFile == "" {
			return ToolResult{}, domain.Errorf(domain.CodeUnavailable, "fork snapshot unavailable for this conversation")
		}
		k.mu.Lock()
		settings := k.settings
		k.mu.Unlock()
		if int(caller.Depth) >= settings.MaxDepth {
			return ToolResult{}, domain.Errorf(domain.CodeDepthLimit,
				"delegation depth limit reached: current %d, maximum %d", caller.Depth, settings.MaxDepth)
		}
		cwd, err := resolveCwd(caller.Cwd, args.Cwd)
		if err != nil {
			return ToolResult{}, err
		}
		model, thinking := cmp.Or(call.Model, caller.Model), cmp.Or(call.Thinking, caller.Thinking)
		if mode == domain.ModeFresh {
			model, thinking = cmp.Or(settings.DefaultModel, model), cmp.Or(settings.DefaultThinking, thinking)
		}
		id := newID()
		var path string
		err = k.tx(ctx, func(q *storedb.Queries) error {
			names, err := q.ListChildNames(ctx, nullString(caller.ID))
			if err != nil {
				return err
			}
			taken := map[string]bool{}
			for _, name := range names {
				taken[name] = true
			}
			name, err := domain.ChooseChildName(strings.TrimSpace(args.Name), taken)
			if err != nil {
				return err
			}
			path = domain.JoinPath(caller.Path, name)
			now := k.nowMS()
			if err := q.InsertAgent(ctx, storedb.InsertAgentParams{
				ID: id, TeamID: k.team, ParentID: nullString(caller.ID), Name: name, Path: path,
				Description: strings.TrimSpace(args.Description), Depth: caller.Depth + 1, Mode: string(mode),
				Status: string(domain.StatusQueued), Cwd: cwd, Model: model, Thinking: thinking,
				SessionFile: call.ForkSessionFile, Now: now,
			}); err != nil {
				return err
			}
			identity := protocol.ChildIdentity(domain.Address(caller.Path), domain.Address(path))
			body, err := encodeParts(protocol.ChildPrompt(identity, args.Prompt))
			if err != nil {
				return err
			}
			_, err = q.InsertInbox(ctx, storedb.InsertInboxParams{
				TeamID: k.team, AgentID: id, SenderID: caller.ID, Kind: kindTask, Body: body, Now: now,
			})
			return err
		})
		if err != nil {
			return ToolResult{}, err
		}
		address := domain.Address(path)
		k.journal(ctx, id, "spawned", map[string]any{"parent": caller.ID, "mode": mode, "cwd": cwd})
		k.publishAgent(ctx, id)
		k.schedule(id)
		return ToolResult{
			Text:       protocol.RenderStarted(address),
			Structured: map[string]any{"kind": "activation", "name": address},
		}, nil
	}
}

func resolveCwd(base, requested string) (string, error) {
	original := requested
	requested = strings.TrimPrefix(strings.TrimSpace(requested), "@")
	if requested == "" {
		return base, nil
	}
	if requested == "~" || strings.HasPrefix(requested, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", domain.Errorf(domain.CodeInvalidArgument, "cannot expand ~: %v", err)
		}
		requested = home + requested[1:]
	}
	if !filepath.IsAbs(requested) {
		requested = filepath.Join(base, requested)
	}
	if info, err := os.Stat(requested); err != nil || !info.IsDir() {
		return "", domain.Errorf(domain.CodeInvalidArgument, "cwd not found: %s", requested)
	}
	// A child's workspace is its caller's cwd. Without this check a child could
	// delegate into /, ~ or any absolute directory and then run there as if it
	// were the workspace, which silently moves every path boundary.
	if !withinDir(realPath(base), realPath(requested)) {
		return "", domain.Errorf(domain.CodeInvalidArgument,
			"cwd must stay inside your workspace: %s", strings.TrimSpace(original))
	}
	return filepath.Clean(requested), nil
}

// withinDir reports whether target is root or below it. Both paths must be
// already resolved.
func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// realPath resolves symlinks in the longest existing prefix of path, so a
// workspace symlink cannot point a delegated cwd outside the workspace. A
// dangling link is followed by hand, since EvalSymlinks requires the target to
// exist.
func realPath(path string) string { return realPathDepth(filepath.Clean(path), 0) }

func realPathDepth(path string, depth int) string {
	if depth > 32 {
		return path
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if target, err := os.Readlink(path); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), target)
			}
			return realPathDepth(target, depth+1)
		}
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(realPathDepth(parent, depth+1), filepath.Base(path))
}

func (k *Kernel) sendMessage(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[sendArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	target, err := k.agentByAddress(ctx, args.Agent)
	if err != nil {
		return ToolResult{}, err
	}
	if target.ID == caller.ID {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "send_message needs another agent, not yourself")
	}
	seq, err := k.enqueueSeq(ctx, target.ID, caller.ID, kindMessage, protocol.AgentMessage(domain.Address(caller.Path), args.Message))
	if err != nil {
		return ToolResult{}, err
	}
	return ToolResult{
		Text:       protocol.RenderDelivered(domain.Address(target.Path)),
		Structured: map[string]any{"messageId": strconv.FormatInt(seq, 10)},
	}, nil
}

func (k *Kernel) waitAgent(ctx context.Context, _ storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[waitArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	timeout, err := waitDuration(args.TimeoutMS)
	if err != nil {
		return ToolResult{}, err
	}
	pending, err := k.waitForInput(ctx, call.Caller, call.CallID, timeout)
	if err != nil {
		return ToolResult{}, err
	}
	return structured(map[string]any{"timedOut": !pending})
}

func (k *Kernel) listAgents(ctx context.Context, _ storedb.Agent, _ ToolCall) (ToolResult, error) {
	views, err := k.Snapshot(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	rows := make([]protocol.AgentRow, 0, len(views))
	for _, view := range views {
		rows = append(rows, protocol.AgentRow{Name: view.Name, Status: view.Status.ModelFacing(), Description: view.Description})
	}
	return ToolResult{Text: protocol.RenderAgents(rows), Structured: rows}, nil
}

func (k *Kernel) interruptAgent(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[interruptArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	target, err := k.agentByAddress(ctx, args.Agent)
	if err != nil {
		return ToolResult{}, err
	}
	if !domain.IsAncestorPath(caller.Path, target.Path) {
		return ToolResult{}, domain.Errorf(domain.CodeUnauthorized, "agent %q was not created under you", args.Agent)
	}
	k.abort(ctx, target.ID)
	return ToolResult{
		Text:       protocol.RenderInterrupt(domain.Address(target.Path)),
		Structured: map[string]any{"accepted": true},
	}, nil
}

func (k *Kernel) abort(ctx context.Context, id string) {
	k.mu.Lock()
	c := k.live[id]
	k.mu.Unlock()
	if c == nil || !c.currentStatus().Working() {
		return
	}
	k.cancelDialogs(ctx, id, true)
	if err := c.proc.Abort(); err != nil {
		k.log.Warn("abort agent", "agent", id, "err", err)
	}
	k.journal(ctx, id, "interrupted", map[string]any{})
}
