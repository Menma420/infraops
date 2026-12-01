package simulation

import (
	"context"
	"errors"
	"fmt"

	"github.com/example/infraops/internal/patching"
)

type PatchAdapter struct {
	Scenario string
	applied  bool
}

func (*PatchAdapter) Simulated() bool { return true }

func (a *PatchAdapter) Discover(ctx context.Context) (patching.Step, error) {
	step := patching.Step{Packages: []patching.Package{}}
	if err := ctx.Err(); err != nil {
		return step, err
	}
	if a.Scenario != "success" && a.Scenario != "failure" && a.Scenario != "no-updates" {
		return step, fmt.Errorf("unknown simulation scenario %q", a.Scenario)
	}
	if a.Scenario == "no-updates" {
		return step, nil
	}
	yes := true
	step.Packages = []patching.Package{{Name: "SIM-KB500001", Installed: "1.0", Candidate: "1.1", Security: &yes, Source: "deterministic simulation"}, {Name: "SIM-LabTools", Installed: "2.0", Candidate: "2.1", Source: "deterministic simulation"}}
	return step, nil
}

func (a *PatchAdapter) Plan(ctx context.Context, selected []patching.Package) (patching.Step, error) {
	if err := ctx.Err(); err != nil {
		return patching.Step{}, err
	}
	return patching.Step{Packages: append([]patching.Package{}, selected...)}, nil
}

func (a *PatchAdapter) Apply(ctx context.Context, selected []patching.Package) (patching.Step, error) {
	step := patching.Step{Packages: []patching.Package{}}
	if err := ctx.Err(); err != nil {
		return step, err
	}
	if a.Scenario == "failure" {
		if len(selected) > 0 {
			step.Packages = append(step.Packages, selected[0])
			a.applied = true
		}
		return step, errors.New("SIMULATED installation failure after first update")
	}
	step.Packages = append(step.Packages, selected...)
	a.applied = len(selected) > 0
	return step, nil
}

func (a *PatchAdapter) RebootRequired(ctx context.Context) (bool, error) { return a.applied, ctx.Err() }
