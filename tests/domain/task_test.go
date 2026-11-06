package domain_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/domain"
)

var (
	lead   = domain.Member{ID: "root", Name: "lead"}
	worker = domain.Member{ID: "w1", Name: "agent-1"}
	other  = domain.Member{ID: "w2", Name: "agent-2"}
)

func create(t *testing.T, board *domain.Board, subject string, blockedBy ...string) domain.Task {
	t.Helper()
	task, err := board.Create(int64(len(board.Tasks)+1), domain.CreateTask{
		Subject: subject, Description: subject + " details", BlockedBy: blockedBy,
	}, 256)
	require.NoError(t, err)
	board.Tasks = append(board.Tasks, task)
	return task
}

func apply(t *testing.T, board *domain.Board, caller domain.Member, request domain.UpdateTask) domain.Task {
	t.Helper()
	next, err := board.Update(caller, caller.ID == lead.ID, request)
	require.NoError(t, err)
	for i := range board.Tasks {
		if board.Tasks[i].ID == next.ID {
			board.Tasks[i] = next
		}
	}
	return next
}

func requireCode(t *testing.T, err error, code domain.Code) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, code, domain.CodeOf(err), err.Error())
}

func TestCreateAssignsSequentialIDsAndRevisionOne(t *testing.T) {
	board := &domain.Board{}
	first := create(t, board, "first")
	second := create(t, board, "second")
	require.Equal(t, "task-1", first.ID)
	require.Equal(t, "task-2", second.ID)
	require.Equal(t, int64(1), first.Revision)
	require.Equal(t, domain.TaskPending, first.Status)
}

func TestCreateValidatesText(t *testing.T) {
	board := domain.Board{}
	_, err := board.Create(1, domain.CreateTask{Subject: "  ", Description: "x"}, 10)
	requireCode(t, err, domain.CodeTaskInvalidArgument)
}

func TestCreateRespectsTaskLimit(t *testing.T) {
	board := &domain.Board{}
	create(t, board, "only")
	_, err := board.Create(2, domain.CreateTask{Subject: "s", Description: "d"}, 1)
	requireCode(t, err, domain.CodeTaskLimit)
}

func TestCreateRejectsMissingBlocker(t *testing.T) {
	board := domain.Board{}
	_, err := board.Create(1, domain.CreateTask{Subject: "s", Description: "d", BlockedBy: []string{"task-9"}}, 10)
	requireCode(t, err, domain.CodeTaskNotFound)
}

func TestClaimRequiresReadiness(t *testing.T) {
	board := &domain.Board{}
	base := create(t, board, "base")
	dependent := create(t, board, "dependent", base.ID)
	require.False(t, board.View(dependent).Ready)

	_, err := board.Update(worker, false, domain.UpdateTask{TaskID: dependent.ID, ExpectedRevision: 1, Action: domain.ActionClaim})
	requireCode(t, err, domain.CodeTaskBlocked)

	claimed := apply(t, board, worker, domain.UpdateTask{TaskID: base.ID, ExpectedRevision: 1, Action: domain.ActionClaim})
	require.Equal(t, domain.TaskInProgress, claimed.Status)
	require.Equal(t, int64(2), claimed.Revision)
	apply(t, board, worker, domain.UpdateTask{TaskID: base.ID, ExpectedRevision: 2, Action: domain.ActionComplete})
	require.True(t, board.View(dependent).Ready)
}

func TestStaleRevisionIsRejected(t *testing.T) {
	board := &domain.Board{}
	task := create(t, board, "task")
	apply(t, board, worker, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionClaim})
	_, err := board.Update(worker, false, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionComplete})
	requireCode(t, err, domain.CodeTaskStaleRevision)
}

func TestOwnershipRules(t *testing.T) {
	board := &domain.Board{}
	task := create(t, board, "task")
	apply(t, board, worker, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionClaim})

	_, err := board.Update(other, false, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 2, Action: domain.ActionClaim})
	requireCode(t, err, domain.CodeTaskAlreadyClaimed)
	_, err = board.Update(other, false, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 2, Action: domain.ActionComplete})
	requireCode(t, err, domain.CodeTaskUnauthorized)

	completed := apply(t, board, lead, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 2, Action: domain.ActionComplete})
	require.Equal(t, domain.TaskCompleted, completed.Status)
}

func TestReassignIsLeadOnly(t *testing.T) {
	board := &domain.Board{}
	task := create(t, board, "task")
	assignee := worker
	_, err := board.Update(other, false, domain.UpdateTask{
		TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionReassign, Owner: &assignee,
	})
	requireCode(t, err, domain.CodeLeadRequired)

	assigned := apply(t, board, lead, domain.UpdateTask{
		TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionReassign, Owner: &assignee,
	})
	require.Equal(t, domain.TaskInProgress, assigned.Status)
	require.Equal(t, "agent-1", board.View(assigned).Owner)

	unassigned := apply(t, board, lead, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 2, Action: domain.ActionReassign})
	require.Equal(t, domain.TaskPending, unassigned.Status)
	require.Nil(t, unassigned.Owner)
}

func TestReleaseAndReopen(t *testing.T) {
	board := &domain.Board{}
	task := create(t, board, "task")
	apply(t, board, worker, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionClaim})
	released := apply(t, board, worker, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 2, Action: domain.ActionRelease})
	require.Equal(t, domain.TaskPending, released.Status)
	require.Nil(t, released.Owner)

	_, err := board.Update(worker, false, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 3, Action: domain.ActionReopen})
	requireCode(t, err, domain.CodeTaskUnauthorized)
	_, err = board.Update(lead, true, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 3, Action: domain.ActionReopen})
	requireCode(t, err, domain.CodeTaskInvalidTransition)
}

func TestSetDependenciesRejectsCycles(t *testing.T) {
	board := &domain.Board{}
	first := create(t, board, "first")
	second := create(t, board, "second", first.ID)
	_, err := board.Update(lead, true, domain.UpdateTask{
		TaskID: first.ID, ExpectedRevision: 1, Action: domain.ActionSetDependencies,
		BlockedBy: []string{second.ID}, HasBlockedBy: true,
	})
	requireCode(t, err, domain.CodeTaskDependencyCycle)

	_, err = board.Update(lead, true, domain.UpdateTask{
		TaskID: first.ID, ExpectedRevision: 1, Action: domain.ActionSetDependencies,
		BlockedBy: []string{first.ID}, HasBlockedBy: true,
	})
	requireCode(t, err, domain.CodeTaskDependencyCycle)
}

func TestDeleteRefusesWhileBlocking(t *testing.T) {
	board := &domain.Board{}
	first := create(t, board, "first")
	create(t, board, "second", first.ID)
	_, err := board.Update(lead, true, domain.UpdateTask{TaskID: first.ID, ExpectedRevision: 1, Action: domain.ActionDelete})
	requireCode(t, err, domain.CodeTaskHasDependents)
}

func TestEditRequiresAField(t *testing.T) {
	board := &domain.Board{}
	task := create(t, board, "task")
	_, err := board.Update(lead, true, domain.UpdateTask{TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionEdit})
	requireCode(t, err, domain.CodeTaskInvalidArgument)

	subject := "renamed"
	edited := apply(t, board, lead, domain.UpdateTask{
		TaskID: task.ID, ExpectedRevision: 1, Action: domain.ActionEdit, Subject: &subject,
		WriteScopes: []string{"./src/", "src"}, HasWriteScopes: true,
	})
	require.Equal(t, "renamed", edited.Subject)
	require.Equal(t, []string{"src"}, edited.WriteScopes)
}

func TestWriteScopeOverlapWarnsAgainstInProgressTasks(t *testing.T) {
	board := &domain.Board{}
	first, err := board.Create(1, domain.CreateTask{Subject: "a", Description: "a", WriteScopes: []string{"src"}}, 10)
	require.NoError(t, err)
	board.Tasks = append(board.Tasks, first)
	second, err := board.Create(2, domain.CreateTask{Subject: "b", Description: "b", WriteScopes: []string{"src/kernel"}}, 10)
	require.NoError(t, err)
	board.Tasks = append(board.Tasks, second)
	require.Empty(t, board.View(second).WriteScopeWarnings)

	apply(t, board, worker, domain.UpdateTask{TaskID: first.ID, ExpectedRevision: 1, Action: domain.ActionClaim})
	require.Equal(t, []string{"write scopes overlap with task-1"}, board.View(second).WriteScopeWarnings)
}

func TestNormalizeWriteScope(t *testing.T) {
	for input, want := range map[string]string{"./src/": "src", `src\kernel`: "src/kernel", "a/b": "a/b"} {
		got, err := domain.NormalizeWriteScope(input)
		require.NoError(t, err, input)
		require.Equal(t, want, got)
	}
	for _, input := range []string{"", "/abs", "C:/win", "a/../b", "a//b", "."} {
		_, err := domain.NormalizeWriteScope(input)
		requireCode(t, err, domain.CodeTaskInvalidWriteScope)
	}
}
