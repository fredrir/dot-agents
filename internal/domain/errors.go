package domain

import (
	"errors"
	"fmt"

	"github.com/fredrir/dot-agents/instructions"
)

type Code string

const (
	CodeInvalidArgument       Code = "INVALID_ARGUMENT"
	CodeNotFound              Code = "NOT_FOUND"
	CodeUnauthorized          Code = "UNAUTHORIZED"
	CodeStaleLease            Code = "STALE_LEASE"
	CodeFenced                Code = "FENCED"
	CodeUnavailable           Code = "UNAVAILABLE"
	CodeInvalidAgentName      Code = "INVALID_AGENT_NAME"
	CodeDuplicateAgentName    Code = "DUPLICATE_AGENT_NAME"
	CodeDepthLimit            Code = "DEPTH_LIMIT"
	CodeWaitInvalidTimeout    Code = "WAIT_INVALID_TIMEOUT"
	CodeTaskNotFound          Code = "TEAM_TASK_NOT_FOUND"
	CodeTaskStaleRevision     Code = "TEAM_TASK_STALE_REVISION"
	CodeTaskDeleted           Code = "TEAM_TASK_DELETED"
	CodeTaskUnauthorized      Code = "TEAM_TASK_UNAUTHORIZED"
	CodeTaskAlreadyClaimed    Code = "TEAM_TASK_ALREADY_CLAIMED"
	CodeTaskBlocked           Code = "TEAM_TASK_BLOCKED"
	CodeTaskInvalidTransition Code = "TEAM_TASK_INVALID_TRANSITION"
	CodeTaskHasDependents     Code = "TEAM_TASK_HAS_DEPENDENTS"
	CodeTaskDependencyCycle   Code = "TEAM_TASK_DEPENDENCY_CYCLE"
	CodeTaskLimit             Code = "TEAM_TASK_LIMIT"
	CodeTaskInvalidArgument   Code = "TEAM_INVALID_ARGUMENT"
	CodeTaskInvalidWriteScope Code = "TEAM_INVALID_WRITE_SCOPE"
	CodeLeadRequired          Code = "TEAM_LEAD_REQUIRED"
	CodeMemberNotFound        Code = "TEAM_MEMBER_NOT_FOUND"
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return e.Message }

func Errorf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func ErrorfKey(code Code, key string, data any) *Error {
	return &Error{Code: code, Message: instructions.Render(key, data)}
}

func CodeOf(err error) Code {
	if domainErr, ok := errors.AsType[*Error](err); ok {
		return domainErr.Code
	}
	return ""
}
