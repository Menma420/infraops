package simulation

import (
	"context"
	"errors"
	"testing"

	cm "github.com/example/infraops/internal/configuration"
)

func TestConfigurationSimulationIsolationAndOutcomes(t *testing.T) {
	r := cm.Resource{Kind: "package", Name: "curl", Desired: cm.State{Present: cm.Bool(true)}}
	a := &ConfigurationAdapter{Scenario: "success"}
	before, commands, err := a.Inspect(context.Background(), r)
	if err != nil || !a.Simulated() || *before.Present || len(commands) != 0 {
		t.Fatal(before, err)
	}
	plan, err := a.Plan(context.Background(), r, before)
	if err != nil {
		t.Fatal(err)
	}
	effect, err := a.Apply(context.Background(), r, before, plan, "id")
	if err != nil || len(effect.Commands) != 0 {
		t.Fatal(effect, err)
	}
	state, _, err := a.Inspect(context.Background(), r)
	if err != nil || !*state.Present || state.Version != "1.0-sim" {
		t.Fatal(state, err)
	}
	fresh := &ConfigurationAdapter{Scenario: "success"}
	state, _, _ = fresh.Inspect(context.Background(), r)
	if *state.Present {
		t.Fatal("state leaked between invocations")
	}
	a = &ConfigurationAdapter{Scenario: "failure"}
	if _, err := a.Apply(context.Background(), r, before, plan, "id"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Apply(context.Background(), r, before, plan, "id"); err == nil {
		t.Fatal("missing deterministic failure")
	}
	a = &ConfigurationAdapter{Scenario: "verification-failure"}
	if _, err := a.Apply(context.Background(), r, before, plan, "id"); err != nil {
		t.Fatal(err)
	}
	state, _, _ = a.Inspect(context.Background(), r)
	if *state.Present {
		t.Fatal("verification-failure mutated fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := a.Inspect(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := a.Plan(ctx, r, before); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := a.Apply(ctx, r, before, plan, "id"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
