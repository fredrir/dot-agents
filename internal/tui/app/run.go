package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

func Run(ctx context.Context, deps Deps) error {
	model := New(ctx, deps)
	_, err := tea.NewProgram(model, tea.WithContext(ctx)).Run()
	model.Shutdown(ctx)
	return err
}
