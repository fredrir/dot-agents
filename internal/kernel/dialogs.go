package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fredrir/dot-agents/instructions"
	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/protocol"
	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

const (
	EnvDialog = "DOT_AGENTS_DIALOG_ID"

	kindDialog = "dialog"

	dialogOpened    = "opened"
	dialogPending   = "pending"
	dialogAnswered  = "answered"
	dialogCancelled = "cancelled"
	dialogExpired   = "expired"
	stageResponder  = "responder"
	stageParent     = "parent"

	responderLimit = 15 * time.Minute
)

type responder struct {
	dialogID int64
	proc     runtime.Process
	once     sync.Once
}

type answerArgs struct {
	DialogID  int64   `json:"dialog_id"`
	Value     *string `json:"value"`
	Confirmed *bool   `json:"confirmed"`
	Cancel    bool    `json:"cancel"`
}

func dialogView(row storedb.Dialog) (protocol.Dialog, runtime.Dialog, error) {
	var request runtime.Dialog
	if err := json.Unmarshal([]byte(row.Request), &request); err != nil {
		return protocol.Dialog{}, runtime.Dialog{}, fmt.Errorf("decode dialog %d: %w", row.ID, err)
	}
	return protocol.Dialog{
		ID: row.ID, Method: row.Method, Title: request.Title, Message: request.Message, Options: request.Options,
		Placeholder: request.Placeholder, Prefill: request.Prefill, TimeoutMS: request.TimeoutMS,
	}, request, nil
}

func (k *Kernel) onDialog(ctx context.Context, c *child, request *runtime.Dialog) {
	encoded, err := json.Marshal(request)
	if err != nil {
		k.log.Warn("encode dialog", "agent", c.id, "err", err)
		return
	}
	now := k.nowMS()
	deadline := int64(0)
	if request.TimeoutMS > 0 {
		deadline = now + request.TimeoutMS
	}
	var id int64
	err = k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		id, err = q.InsertDialog(ctx, storedb.InsertDialogParams{
			TeamID: k.team, AgentID: c.id, AgentEpoch: c.epoch, RequestID: request.RequestID, Method: request.Method,
			Request: string(encoded), Stage: dialogOpened, Deadline: deadline, Now: now,
		})
		if err != nil {
			return err
		}
		return appendJournal(ctx, q, k.team, c.id, "dialog_opened", map[string]any{
			"dialog": id, "method": request.Method, "title": request.Title,
		}, now)
	})
	if err != nil {
		k.log.Warn("record dialog", "agent", c.id, "err", err)
		_ = c.proc.AnswerDialog(request.RequestID, runtime.Answer{Cancelled: true})
		return
	}
	if request.TimeoutMS > 0 {
		k.mu.Lock()
		k.dialogTimer[id] = time.AfterFunc(time.Duration(request.TimeoutMS)*time.Millisecond, func() {
			k.closeDialog(context.WithoutCancel(ctx), id, dialogExpired)
		})
		k.mu.Unlock()
	}
	k.wg.Go(func() { k.routeDialog(ctx, id) })
}

func (k *Kernel) routeDialog(ctx context.Context, id int64) {
	dialog, err := k.store.Q().GetDialog(ctx, id)
	if err != nil {
		return
	}
	row, err := k.agent(ctx, dialog.AgentID)
	if err != nil || row.SessionFile == "" {
		k.escalate(ctx, id)
		return
	}
	var epoch int64
	err = k.tx(ctx, func(q *storedb.Queries) error {
		epoch, err = q.StartResponder(ctx, id)
		return err
	})
	if err != nil {
		return
	}
	view, _, err := dialogView(dialog)
	if err != nil {
		k.escalate(ctx, id)
		return
	}
	spec := k.spec(row, epoch)
	spec.SessionFile, spec.ForkFrom, spec.SessionID = "", row.SessionFile, newID()
	spec.ForwardDialogs = false
	spec.SessionDir = filepath.Join(k.layout.Sessions(k.team), "dialogs")
	spec.Prompt = protocol.ResponderPrompt(view, parentAddressOf(row))
	spec.Env = []string{
		EnvSocket + "=" + k.socket,
		EnvAgent + "=" + dialog.AgentID,
		EnvDialog + "=" + strconv.FormatInt(id, 10),
		EnvEpoch + "=" + strconv.FormatInt(epoch, 10),
	}
	k.mu.Lock()
	rt, closed := k.rt, k.closed
	k.mu.Unlock()
	if closed {
		return
	}
	proc, err := rt.Start(ctx, spec)
	if err != nil {
		k.log.Warn("start dialog responder", "dialog", id, "err", err)
		k.escalate(ctx, id)
		return
	}
	r := &responder{dialogID: id, proc: proc}
	k.mu.Lock()
	k.responders[id] = r
	k.mu.Unlock()
	k.journal(ctx, row.ID, "dialog_responder", map[string]any{"dialog": id, "epoch": epoch})
	limit := time.AfterFunc(responderLimit, func() { k.stopResponder(ctx, r) })
	k.wg.Go(func() {
		defer limit.Stop()
		k.superviseResponder(context.WithoutCancel(ctx), r)
	})
}

func (k *Kernel) superviseResponder(ctx context.Context, r *responder) {
	for event := range r.proc.Events() {
		switch event.Kind {
		case runtime.EventSettled, runtime.EventPromptRejected:
			go k.stopResponder(ctx, r)
		case runtime.EventExited:
			k.mu.Lock()
			if k.responders[r.dialogID] == r {
				delete(k.responders, r.dialogID)
			}
			k.mu.Unlock()
			k.escalate(ctx, r.dialogID)
		default:
		}
	}
}

func (k *Kernel) stopResponder(ctx context.Context, r *responder) {
	r.once.Do(func() {
		if err := r.proc.Stop(context.WithoutCancel(ctx)); err != nil {
			k.log.Warn("stop dialog responder", "dialog", r.dialogID, "err", err)
		}
	})
}

func (k *Kernel) escalate(ctx context.Context, id int64) {
	var moved int64
	err := k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		moved, err = q.EscalateDialog(ctx, id)
		return err
	})
	if err != nil || moved == 0 {
		return
	}
	dialog, err := k.store.Q().GetDialog(ctx, id)
	if err != nil {
		return
	}
	row, err := k.agent(ctx, dialog.AgentID)
	if err != nil {
		return
	}
	view, _, err := dialogView(dialog)
	if err != nil {
		return
	}
	if err := k.enqueue(ctx, parentID(row), row.ID, kindDialog, protocol.EscalatedDialog(domain.Address(row.Path), view)); err != nil {
		k.log.Warn("escalate dialog", "dialog", id, "err", err)
	}
}

func validateAnswer(method string, options []string, args answerArgs) (runtime.Answer, error) {
	set := 0
	for _, given := range []bool{args.Value != nil, args.Confirmed != nil, args.Cancel} {
		if given {
			set++
		}
	}
	if set != 1 {
		return runtime.Answer{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Text("error.dialog.one_answer"))
	}
	switch {
	case args.Cancel:
		return runtime.Answer{Cancelled: true}, nil
	case method == "confirm":
		if args.Confirmed == nil {
			return runtime.Answer{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Text("error.dialog.confirm_requires"))
		}
		return runtime.Answer{Confirmed: args.Confirmed}, nil
	case args.Value == nil:
		return runtime.Answer{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.method_requires_value", map[string]any{"Method": method}))
	case method == "select" && !slices.Contains(options, *args.Value):
		return runtime.Answer{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.value_options", map[string]any{"Options": strings.Join(options, ", ")}))
	default:
		return runtime.Answer{Value: args.Value}, nil
	}
}

func (k *Kernel) answerDialog(ctx context.Context, caller storedb.Agent, call ToolCall) (ToolResult, error) {
	args, err := decode[answerArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	dialog, err := k.store.Q().GetDialog(ctx, args.DialogID)
	if err != nil || dialog.TeamID != k.team {
		return ToolResult{}, domain.Errorf(domain.CodeNotFound, "%s", instructions.Render("error.dialog.not_found", map[string]any{"ID": args.DialogID}))
	}
	if dialog.Status != dialogPending {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.status", map[string]any{"ID": dialog.ID, "Status": dialog.Status}))
	}
	owner, err := k.agent(ctx, dialog.AgentID)
	if err != nil {
		return ToolResult{}, err
	}
	if dialog.Stage != stageParent || parentID(owner) != caller.ID {
		return ToolResult{}, domain.Errorf(domain.CodeUnauthorized, "%s", instructions.Render("error.dialog.not_waiting_for_you", map[string]any{"ID": dialog.ID}))
	}
	return k.applyAnswer(ctx, dialog, args, domain.Address(caller.Path))
}

func (k *Kernel) callAsResponder(ctx context.Context, call ToolCall) (ToolResult, error) {
	dialog, err := k.store.Q().GetDialog(ctx, call.Caller.DialogID)
	if err != nil || dialog.TeamID != k.team {
		return ToolResult{}, domain.Errorf(domain.CodeNotFound, "%s", instructions.Render("error.dialog.not_found", map[string]any{"ID": call.Caller.DialogID}))
	}
	if dialog.Stage != stageResponder || dialog.ResponderEpoch != call.Caller.Epoch {
		return ToolResult{}, domain.Errorf(domain.CodeStaleLease, "%s", instructions.Render("error.dialog.lease_moved", map[string]any{"ID": dialog.ID}))
	}
	if call.Caller.AgentID == "" || call.Caller.AgentID != dialog.AgentID {
		return ToolResult{}, domain.Errorf(domain.CodeUnauthorized, "%s", instructions.Render("error.dialog.not_your_dialog", map[string]any{"ID": dialog.ID}))
	}
	if call.Name != protocol.ToolAnswerDialog {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Text("dialog.responder_only"))
	}
	args, err := decode[answerArgs](call.Arguments)
	if err != nil {
		return ToolResult{}, err
	}
	if args.DialogID != dialog.ID {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.only_your_dialog", map[string]any{"ID": dialog.ID}))
	}
	if dialog.Status != dialogPending {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.status", map[string]any{"ID": dialog.ID, "Status": dialog.Status}))
	}
	return k.applyAnswer(ctx, dialog, args, stageResponder)
}

func (k *Kernel) applyAnswer(ctx context.Context, dialog storedb.Dialog, args answerArgs, by string) (ToolResult, error) {
	_, request, err := dialogView(dialog)
	if err != nil {
		return ToolResult{}, err
	}
	answer, err := validateAnswer(dialog.Method, request.Options, args)
	if err != nil {
		return ToolResult{}, err
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return ToolResult{}, fmt.Errorf("encode answer: %w", err)
	}
	var resolved int64
	err = k.tx(ctx, func(q *storedb.Queries) error {
		resolved, err = q.ResolveDialog(ctx, storedb.ResolveDialogParams{
			ID: dialog.ID, Status: dialogAnswered, AnsweredBy: by, Answer: string(encoded), Now: k.nowMS(),
		})
		return err
	})
	if err != nil {
		return ToolResult{}, err
	}
	if resolved == 0 {
		return ToolResult{}, domain.Errorf(domain.CodeInvalidArgument, "%s", instructions.Render("error.dialog.not_pending", map[string]any{"ID": dialog.ID}))
	}
	k.sendAnswer(dialog, answer)
	k.endDialog(ctx, dialog.ID)
	k.journal(ctx, dialog.AgentID, "dialog_answered", map[string]any{"dialog": dialog.ID, "by": by, "answer": answer})
	return ToolResult{Text: protocol.RenderAnswered(dialog.ID), Structured: map[string]any{"answered": true}}, nil
}

func (k *Kernel) sendAnswer(dialog storedb.Dialog, answer runtime.Answer) {
	k.mu.Lock()
	c := k.live[dialog.AgentID]
	k.mu.Unlock()
	if c == nil || c.epoch != dialog.AgentEpoch {
		return
	}
	if err := c.proc.AnswerDialog(dialog.RequestID, answer); err != nil {
		k.log.Warn("deliver dialog answer", "dialog", dialog.ID, "err", err)
	}
}

func (k *Kernel) endDialog(ctx context.Context, id int64) {
	k.mu.Lock()
	timer, r := k.dialogTimer[id], k.responders[id]
	delete(k.dialogTimer, id)
	k.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if r != nil {
		go k.stopResponder(ctx, r)
	}
}

func (k *Kernel) closeDialog(ctx context.Context, id int64, status string) {
	var resolved int64
	err := k.tx(ctx, func(q *storedb.Queries) error {
		var err error
		resolved, err = q.ResolveDialog(ctx, storedb.ResolveDialogParams{ID: id, Status: status, Now: k.nowMS()})
		return err
	})
	if err != nil || resolved == 0 {
		return
	}
	k.endDialog(ctx, id)
	k.journal(ctx, "", "dialog_"+status, map[string]any{"dialog": id})
}

func (k *Kernel) cancelDialogs(ctx context.Context, agentID string, notify bool) {
	dialogs, err := k.store.Q().ListPendingDialogs(ctx, agentID)
	if err != nil {
		return
	}
	for _, dialog := range dialogs {
		if notify {
			k.sendAnswer(dialog, runtime.Answer{Cancelled: true})
		}
		k.closeDialog(ctx, dialog.ID, dialogCancelled)
	}
}

func (k *Kernel) stopResponders(ctx context.Context) {
	k.mu.Lock()
	all := make([]*responder, 0, len(k.responders))
	for _, r := range k.responders {
		all = append(all, r)
	}
	k.mu.Unlock()
	var stopping sync.WaitGroup
	for _, r := range all {
		stopping.Go(func() { k.stopResponder(ctx, r) })
	}
	stopping.Wait()
}

func (k *Kernel) attachResponder(ctx context.Context, request AttachRequest) (AttachResult, error) {
	dialog, err := k.store.Q().GetDialog(ctx, request.Caller.DialogID)
	if err != nil || dialog.TeamID != k.team {
		return AttachResult{}, domain.Errorf(domain.CodeNotFound, "%s", instructions.Render("error.dialog.not_found", map[string]any{"ID": request.Caller.DialogID}))
	}
	if dialog.Stage != stageResponder || dialog.ResponderEpoch != request.Caller.Epoch {
		return AttachResult{}, domain.Errorf(domain.CodeStaleLease, "%s", instructions.Render("error.dialog.lease_moved", map[string]any{"ID": dialog.ID}))
	}
	if id := request.Caller.AgentID; id != "" && id != dialog.AgentID {
		return AttachResult{}, domain.Errorf(domain.CodeUnauthorized, "%s", instructions.Render("error.dialog.not_your_dialog", map[string]any{"ID": dialog.ID}))
	}
	row, err := k.agent(ctx, dialog.AgentID)
	if err != nil {
		return AttachResult{}, err
	}
	caller := request.Caller
	caller.AgentID = dialog.AgentID
	return AttachResult{
		Caller:       caller,
		Name:         domain.Address(row.Path),
		Tools:        protocol.ResponderTools(),
		SystemPrompt: protocol.SystemPromptFor(false),
		Identity:     k.identityOf(row),
		SessionDir:   k.layout.Sessions(k.team),
	}, nil
}
