package kernel

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Snapshot struct {
	Name     string
	Cwd      string
	Model    string
	Thinking string
	Status   Status
	Run      int
	Started  time.Time
	Live     bool
}

func Snapshots(root string) ([]Snapshot, error) {
	projects, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snapshots []Snapshot
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		projectDir := filepath.Join(root, project.Name())
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		reader := &Kernel{opts: Options{SessionDir: projectDir}}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			saved, err := reader.read(strings.ReplaceAll(entry.Name(), ".", "/"))
			if err != nil {
				continue
			}
			isLocked, err := locked(filepath.Join(projectDir, entry.Name()))
			if err != nil {
				continue
			}
			snapshots = append(snapshots, Snapshot{
				Name: saved.Name, Cwd: saved.Cwd, Model: saved.Model, Thinking: saved.Thinking,
				Status: saved.Status, Run: saved.Run, Started: saved.Started, Live: isLocked,
			})
		}
	}
	return snapshots, nil
}
