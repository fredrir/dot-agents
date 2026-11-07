package pirpc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fredrir/dot-agents/internal/runtime"
	"github.com/fredrir/dot-agents/internal/runtime/subprocess"
)

func TestSendWaitsForReady(t *testing.T) {
	out := filepath.Join(t.TempDir(), "records.jsonl")
	child, err := subprocess.Start(exec.Command("/bin/sh", "-c", `cat > "$1"`, "sh", out), func([]byte) {})
	if err != nil {
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(func() { _ = child.Stop(context.Background()) })

	p := &process{events: make(chan runtime.Event, eventBuffer), ready: make(chan struct{})}
	answered := make(chan error, 1)
	go func() { answered <- p.AnswerDialog("ui-1", runtime.Answer{Cancelled: true}) }()
	select {
	case err := <-answered:
		t.Fatalf("AnswerDialog returned before ready closed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	p.proc = child
	close(p.ready)
	select {
	case err := <-answered:
		if err != nil {
			t.Fatalf("AnswerDialog: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AnswerDialog did not resume once ready closed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(out)
		if err == nil && strings.Contains(string(data), `"id":"ui-1"`) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child never received the answer: %q (%v)", data, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSendReportsStartupFailure(t *testing.T) {
	failed := errors.New("exec: no such file")
	p := &process{events: make(chan runtime.Event, eventBuffer), ready: make(chan struct{}), startErr: failed}
	close(p.ready)
	if err := p.AnswerDialog("ui-1", runtime.Answer{Cancelled: true}); !errors.Is(err, failed) {
		t.Fatalf("AnswerDialog err = %v, want %v", err, failed)
	}
	if err := p.Abort(); !errors.Is(err, failed) {
		t.Fatalf("Abort err = %v, want %v", err, failed)
	}
	if err := p.Stop(context.Background()); err != nil {
		t.Fatalf("Stop on a never-started process = %v, want nil", err)
	}
}
