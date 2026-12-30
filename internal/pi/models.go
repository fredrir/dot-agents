package pi

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func Models(ctx context.Context, command []string, dir string) ([]string, error) {
	if len(command) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := append(append([]string{}, command[1:]...), "--list-models")
	cmd := exec.CommandContext(ctx, command[0], args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	models := []string{}
	header := false
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "provider" && fields[1] == "model" {
			header = true
			continue
		}
		if header && len(fields) == 6 {
			models = append(models, fields[0]+"/"+fields[1])
		}
	}
	return models, nil
}
