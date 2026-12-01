package simulation

import (
	"context"
	"errors"
	"fmt"

	cm "github.com/example/infraops/internal/configuration"
)

// State is scoped to one CLI invocation. No executor or filesystem is used.
type ConfigurationAdapter struct {
	Scenario string
	states   map[string]cm.State
	changes  int
}

func (*ConfigurationAdapter) Simulated() bool { return true }
func (a *ConfigurationAdapter) Inspect(ctx context.Context, r cm.Resource) (cm.State, []cm.Command, error) {
	if err := ctx.Err(); err != nil {
		return cm.State{}, nil, err
	}
	if a.Scenario != "success" && a.Scenario != "failure" && a.Scenario != "verification-failure" {
		return cm.State{}, nil, fmt.Errorf("unknown simulation scenario %q", a.Scenario)
	}
	key := r.Kind + ":" + r.Name
	if s, ok := a.states[key]; ok {
		return s, nil, nil
	}
	switch r.Kind {
	case "package":
		return cm.State{Present: cm.Bool(false)}, nil, nil
	case "service":
		return cm.State{Running: cm.Bool(false), Enabled: cm.Bool(false)}, nil, nil
	case "file":
		return cm.State{Present: cm.Bool(false)}, nil, nil
	}
	return cm.State{}, nil, errors.New("unknown simulated resource")
}
func (a *ConfigurationAdapter) Plan(ctx context.Context, r cm.Resource, before cm.State) (cm.Plan, error) {
	if err := ctx.Err(); err != nil {
		return cm.Plan{}, err
	}
	if r.Kind == "file" && r.Content == nil {
		return cm.Plan{}, errors.New("SIMULATED checksum-only drift requires content")
	}
	return cm.Plan{Action: "SIMULATED converge " + r.Kind, Candidate: map[string]string{"package": "1.0-sim"}[r.Kind]}, nil
}
func (a *ConfigurationAdapter) Apply(ctx context.Context, r cm.Resource, before cm.State, plan cm.Plan, id string) (cm.Effect, error) {
	if err := ctx.Err(); err != nil {
		return cm.Effect{}, err
	}
	if a.Scenario == "failure" && a.changes >= 1 {
		return cm.Effect{}, errors.New("SIMULATED configuration failure after first change")
	}
	a.changes++
	if a.Scenario == "verification-failure" {
		return cm.Effect{}, nil
	}
	if a.states == nil {
		a.states = map[string]cm.State{}
	}
	state := r.Desired
	if r.Kind == "package" {
		state.Version = plan.Candidate
	}
	a.states[r.Kind+":"+r.Name] = state
	return cm.Effect{}, nil
}
