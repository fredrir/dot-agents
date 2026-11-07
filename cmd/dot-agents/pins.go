package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fredrir/dot-agents/internal/domain"
	"github.com/fredrir/dot-agents/internal/kernel"
	"github.com/fredrir/dot-agents/internal/store"
	"github.com/fredrir/dot-agents/internal/store/storedb"
)

type pinCmd struct {
	teamFlag
	Agent string   `arg:"" help:"Agent name."`
	Text  []string `arg:"" help:"Text to pin."`
}

type unpinCmd struct {
	teamFlag
	Agent string `arg:"" help:"Agent name."`
	ID    int64  `arg:"" help:"Pin id."`
}

type pinsCmd struct {
	teamFlag
	Agent string `arg:"" help:"Agent name."`
}

func agentFor(e env, flag teamFlag, address string) (*store.Store, storedb.Agent, error) {
	db, err := openStore(e)
	if err != nil {
		return nil, storedb.Agent{}, err
	}
	team, err := flag.resolve(e.ctx, db.Q())
	if err != nil {
		return nil, storedb.Agent{}, closeWith(db, err)
	}
	agent, err := db.Q().GetAgentByPath(e.ctx, storedb.GetAgentByPathParams{TeamID: team.ID, Path: domain.PathOf(address)})
	if err != nil {
		return nil, storedb.Agent{}, closeWith(db, fmt.Errorf("agent not found: %s", address))
	}
	return db, agent, nil
}

func closeWith(db *store.Store, err error) error {
	return errors.Join(err, db.Close())
}

func (c *pinCmd) Run(e env) (err error) {
	db, agent, err := agentFor(e, c.teamFlag, c.Agent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	id, err := kernel.AddPin(e.ctx, db.Q(), agent.ID, kernel.UserPinAuthor(), strings.Join(c.Text, " "), time.Now().UnixMilli())
	if err != nil {
		return err
	}
	fmt.Printf("pin %d\n", id)
	return nil
}

func (c *unpinCmd) Run(e env) (err error) {
	db, agent, err := agentFor(e, c.teamFlag, c.Agent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	removed, err := db.Q().RemovePin(e.ctx, storedb.RemovePinParams{AgentID: agent.ID, ID: c.ID, Now: time.Now().UnixMilli()})
	if err != nil {
		return err
	}
	if removed == 0 {
		return fmt.Errorf("pin not found: %d", c.ID)
	}
	return nil
}

func (c *pinsCmd) Run(e env) (err error) {
	db, agent, err := agentFor(e, c.teamFlag, c.Agent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	pins, err := db.Q().ListPins(e.ctx, agent.ID)
	if err != nil {
		return err
	}
	out := newTable(os.Stdout)
	out.line("ID\tAUTHOR\tCREATED\tTEXT")
	for _, pin := range pins {
		out.line("%d\t%s\t%s\t%s", pin.ID, cell(pin.Author), stamp(pin.CreatedAt), cell(pin.Body))
	}
	return out.flush()
}
