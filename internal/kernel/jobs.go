package kernel

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/fredrir/dot-agents/instructions"
)

var errTaken = errors.New("belongs to another session that is open in this directory")

const alreadyExists = "%s already exists; choose another name, or continue it with send_message"

// job is the part of a worker that outlives its kernel: job.json in a directory of its own, next to its pi
// sessions and long answers. The kernel that holds the lock on that directory is the one that runs it.
type job struct {
	Name        string    `json:"name"`
	Owner       string    `json:"owner,omitempty"`
	Cwd         string    `json:"cwd"`
	Model       string    `json:"model,omitempty"`
	Thinking    string    `json:"thinking,omitempty"`
	SessionFile string    `json:"sessionFile,omitempty"`
	Status      Status    `json:"status"`
	Run         int       `json:"run"`
	Started     time.Time `json:"started,omitzero"`
	Ended       time.Time `json:"ended,omitzero"`
	Failed      bool      `json:"failed,omitempty"`
	Report      string    `json:"report,omitempty"`
	Inbox       []Message `json:"inbox,omitempty"`
	Unread      []Message `json:"unread,omitempty"`
}

func (k *Kernel) dir(name string) string {
	return filepath.Join(k.opts.SessionDir, strings.ReplaceAll(name, "/", "."))
}

func (k *Kernel) claim(name string) (*os.File, error) {
	lock, err := os.Open(k.dir(name))
	if err != nil {
		return nil, fmt.Errorf("no agent is named %q", name)
	}
	for range 5 { // stopped() may hold it for an instant.
		if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			return lock, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = lock.Close()
	return nil, fmt.Errorf("%s %w", name, errTaken)
}

func (k *Kernel) create(a *agent) error {
	made := os.Mkdir(k.dir(a.Name), 0o700)
	if made != nil && !errors.Is(made, fs.ErrExist) {
		return made
	}
	lock, err := k.claim(a.Name)
	if err != nil {
		return err
	}
	if made != nil {
		_ = lock.Close()
		return fmt.Errorf(alreadyExists, a.Name)
	}
	a.lock = lock
	fork := filepath.Join(k.dir(a.Name), filepath.Base(a.SessionFile))
	if a.SessionFile != "" && os.Rename(a.SessionFile, fork) == nil {
		a.SessionFile = fork
	}
	return nil
}

func (k *Kernel) read(name string) (job, error) {
	var saved job
	data, err := os.ReadFile(filepath.Join(k.dir(name), "job.json"))
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil || saved.Name != name {
		return job{}, fmt.Errorf("no agent is named %q", name)
	}
	return saved, nil
}

func (k *Kernel) find(name string) (*agent, error) {
	if a := k.byName[name]; a != nil {
		return a, nil
	}
	lock, err := k.claim(name)
	if err != nil {
		return nil, err
	}
	saved, err := k.read(name)
	parent := k.lead
	if i := strings.LastIndex(name, "/"); err == nil && i > 0 {
		parent, err = k.find(name[:i])
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	a := &agent{job: saved, saved: saved, lock: lock, parent: parent, depth: parent.depth + 1}
	a.held = saved.Status != Idle || len(saved.Inbox) > 0
	k.add(a)
	k.lead.Inbox, a.Unread = append(k.lead.Inbox, a.Unread...), nil
	if !a.idle() {
		a.end(Interrupted, instructions.Fill(instructions.Stopped, "name", name), true)
		notice := a.report()
		notice.Quiet = true
		k.deliver(k.lead, notice)
	}
	return a, nil
}

func (k *Kernel) restore() error {
	if err := os.MkdirAll(k.opts.SessionDir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(k.opts.SessionDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.ReplaceAll(entry.Name(), ".", "/")
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()).Hours() > k.opts.Config.ExpiryDays*24 {
			if lock, err := k.claim(name); err == nil {
				_ = os.RemoveAll(k.dir(name))
				_ = lock.Close()
			}
			continue
		}
		saved, err := k.read(name)
		mine := err == nil && saved.Owner != "" && saved.Owner == k.opts.Owner
		if mine && (saved.Status != Idle || len(saved.Unread) > 0) {
			_, _ = k.find(name)
		}
	}
	return nil
}

func (k *Kernel) stopped() []string {
	entries, _ := os.ReadDir(k.opts.SessionDir)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		saved, err := k.read(strings.ReplaceAll(entry.Name(), ".", "/"))
		if err != nil || saved.Status == Idle {
			continue
		}
		isLocked, err := locked(k.dir(saved.Name))
		if err != nil || isLocked {
			continue
		}
		names = append(names, saved.Name)
	}
	return names
}

func locked(dir string) (bool, error) {
	lock, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	defer func() { _ = lock.Close() }()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// Unread looks at what owner has not read yet, in jobs that changed after since. It takes nothing.
func Unread(dir, owner string, since time.Time) []Message {
	k := &Kernel{opts: Options{SessionDir: dir}}
	entries, _ := os.ReadDir(dir)
	var unread []Message
	for _, entry := range entries {
		if info, err := entry.Info(); err != nil || info.ModTime().Before(since) {
			continue
		}
		if saved, err := k.read(strings.ReplaceAll(entry.Name(), ".", "/")); err == nil && saved.Owner == owner {
			unread = append(unread, saved.Unread...)
		}
	}
	return unread
}

func (k *Kernel) save() {
	for _, a := range k.agents[1:] {
		current := a.job
		current.Inbox = slices.Concat(a.sent, a.Inbox)
		for _, message := range k.lead.Inbox {
			if message.From == a.Name {
				message.Quiet = message.Quiet || k.lead.waiting
				current.Unread = append(current.Unread, message)
			}
		}
		if !reflect.DeepEqual(current, a.saved) && write(k.dir(a.Name), current) == nil {
			a.saved = current
		}
	}
}

func write(dir string, saved job) error {
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "job.json")
	file, err := os.Create(path + ".tmp")
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
