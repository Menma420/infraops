package simulation

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestPatchSimulationDeterministicScenarios(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "no-updates"} {
		a := &PatchAdapter{Scenario: scenario}
		first, err := a.Discover(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		second, err := a.Discover(context.Background())
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatal("nondeterministic discovery")
		}
		if len(first.Commands) > 0 || !a.Simulated() {
			t.Fatal("simulation executed commands or lost label")
		}
		plan, err := a.Plan(context.Background(), first.Packages)
		if err != nil || !reflect.DeepEqual(first.Packages, plan.Packages) {
			t.Fatal("plan mismatch")
		}
		result, err := a.Apply(context.Background(), first.Packages)
		if (err != nil) != (scenario == "failure") || len(result.Commands) > 0 {
			t.Fatal(result, err)
		}
		reboot, err := a.RebootRequired(context.Background())
		if err != nil || reboot != (scenario != "no-updates") {
			t.Fatal(reboot, err)
		}
	}
	a := &PatchAdapter{Scenario: "success"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Apply(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
