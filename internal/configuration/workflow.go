package configuration

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/patching"
)

type Confirmation func(context.Context, Record) (bool, error)
type Workflow struct {
	Adapter Adapter
	Store   Store
	// Shares Phase 2's application lock, without mixing its typed audit records.
	PackageLock patching.Store
	Timeout     time.Duration
	Health      func(context.Context) (health.Metrics, bool, error)
}

func (w Workflow) Run(ctx context.Context, node inventory.Node, mode, action string, resources []Resource, apply bool, confirm Confirmation) (r Record, retErr error) {
	if action != "inspect" && action != "plan" && action != "apply" {
		return r, errors.New("unsupported configuration action")
	}
	if w.Adapter == nil || w.Timeout <= 0 {
		return r, errors.New("adapter and positive timeout required")
	}
	if mode != "linux" && mode != "simulation" || w.Adapter.Simulated() != (mode == "simulation") {
		return r, errors.New("execution-mode/adapter mismatch")
	}
	if resolved, err := node.ExecutionMode(mode); err != nil || resolved != mode {
		return r, errors.New("inventory execution mode conflicts with requested adapter")
	}
	if mode == "linux" {
		if err := LocalNode(node); err != nil {
			return r, err
		}
	}
	id, err := patching.NewID()
	if err != nil {
		return r, err
	}
	r = Record{ID: id, Node: node.Name, OS: node.OS, Mode: mode, Simulated: w.Adapter.Simulated(), Action: action, StartedAt: time.Now().UTC(), Status: "running", Entries: []Entry{}, Errors: []string{}}
	for _, resource := range resources {
		r.Entries = append(r.Entries, Entry{Resource: resource, Simulated: r.Simulated, Status: "pending", Verification: "not_run"})
	}
	if err = w.Store.Save(r); err != nil {
		r.Status = "failed"
		r.Errors = append(r.Errors, "initial audit failed; operation blocked")
		r.Summary = summarize(r)
		now := time.Now().UTC()
		r.CompletedAt = &now
		return r, fmt.Errorf("initial audit failed; operation blocked: %w", err)
	}
	defer func() {
		if retErr != nil {
			if r.Status != "declined" {
				r.Status = "failed"
			}
			r.Errors = append(r.Errors, fmt.Sprintf("node %s: %v", r.Node, retErr))
		}
		r.Summary = summarize(r)
		now := time.Now().UTC()
		r.CompletedAt = &now
		if err := w.Store.Save(r); err != nil {
			r.Status = "failed"
			r.Errors = append(r.Errors, "final audit persistence failed")
			retErr = errors.Join(retErr, fmt.Errorf("final audit: %w", err))
		}
	}()
	if action == "apply" {
		if !apply || confirm == nil {
			return r, errors.New("apply requires explicit --apply authorization")
		}
		unlock, err := w.Store.Lock()
		if err != nil {
			return r, err
		}
		defer unlock()
		if w.PackageLock.Dir != "" {
			unlock, err := w.PackageLock.Lock()
			if err != nil {
				return r, err
			}
			defer unlock()
		}
	}
	for i := range r.Entries {
		e := &r.Entries[i]
		callCtx, cancel := context.WithTimeout(ctx, w.Timeout)
		actual, commands, err := w.Adapter.Inspect(callCtx, e.Resource)
		if err == nil {
			err = callCtx.Err()
		}
		cancel()
		e.Inspection = commands
		if err != nil {
			e.Status = "inspection_failed"
			e.Error = err.Error()
			retErr = errors.Join(retErr, fmt.Errorf("%s %s inspect: %w", e.Resource.Kind, e.Resource.Name, err))
			continue
		}
		e.Previous = actual
		e.Inspected = true
		e.Drift = !Compliant(e.Resource.Desired, actual)
		if !e.Drift {
			e.Status = "compliant"
			e.Verification = "matched"
			continue
		}
		e.Status = "drift"
		if action != "inspect" {
			callCtx, cancel = context.WithTimeout(ctx, w.Timeout)
			e.Plan, err = w.Adapter.Plan(callCtx, e.Resource, actual)
			if err == nil {
				err = callCtx.Err()
			}
			cancel()
			if err != nil {
				e.Status = "plan_failed"
				e.Error = err.Error()
				retErr = errors.Join(retErr, fmt.Errorf("%s %s plan: %w", e.Resource.Kind, e.Resource.Name, err))
			} else {
				e.Status = "planned"
			}
		}
	}
	if retErr != nil {
		return r, retErr
	}
	if action != "apply" {
		r.Status = "succeeded"
		return r, nil
	}
	drift := false
	for _, e := range r.Entries {
		drift = drift || e.Drift
	}
	if !drift {
		r.Status = "compliant"
		return r, nil
	}
	r.Summary = summarize(r)
	if err = w.Store.Save(r); err != nil {
		return r, fmt.Errorf("cannot persist plan before approval: %w", err)
	}
	approved, err := confirm(ctx, r)
	if err != nil {
		return r, err
	}
	if !approved {
		r.Status = "declined"
		return r, errors.New("configuration application declined")
	}
	if err = ctx.Err(); err != nil {
		return r, err
	}
	r.Approved = true
	for i := range r.Entries {
		if r.Entries[i].Drift {
			r.Entries[i].Approved = true
		}
	}
	if err = w.Store.Save(r); err != nil {
		return r, fmt.Errorf("cannot persist approval; application blocked: %w", err)
	}
	attempted := false
	for i := range r.Entries {
		e := &r.Entries[i]
		if !e.Drift {
			continue
		}
		if err = ctx.Err(); err != nil {
			retErr = errors.Join(retErr, err)
			break
		}
		// Reinspect immediately before mutation, refusing changes since approval.
		callCtx, cancel := context.WithTimeout(ctx, w.Timeout)
		actual, commands, checkErr := w.Adapter.Inspect(callCtx, e.Resource)
		if checkErr == nil {
			checkErr = callCtx.Err()
		}
		cancel()
		e.Effect.Commands = append(e.Effect.Commands, commands...)
		if checkErr == nil && !sameState(e.Previous, actual) {
			checkErr = errors.New("state changed since approval; generate a new plan")
		}
		if checkErr != nil {
			e.Status = "failed"
			e.Error = checkErr.Error()
			retErr = errors.Join(retErr, checkErr)
			break
		}
		e.Status = "applying"
		if err = w.Store.Save(r); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("persist resource intent; blocked: %w", err))
			break
		}
		attempted = true
		callCtx, cancel = context.WithTimeout(ctx, w.Timeout)
		effect, applyErr := w.Adapter.Apply(callCtx, e.Resource, e.Previous, e.Plan, r.ID)
		if applyErr == nil {
			applyErr = callCtx.Err()
		}
		cancel()
		effect.Commands = append(e.Effect.Commands, effect.Commands...)
		e.Effect = effect
		// A command may fail after changing state. Verify even after cancellation.
		verifyCtx, verifyCancel := context.WithTimeout(context.WithoutCancel(ctx), w.Timeout)
		observed, commands, verifyErr := w.Adapter.Inspect(verifyCtx, e.Resource)
		if verifyErr == nil {
			verifyErr = verifyCtx.Err()
		}
		verifyCancel()
		e.Effect.Commands = append(e.Effect.Commands, commands...)
		if verifyErr == nil {
			e.Observed = &observed
			if !Compliant(e.Resource.Desired, observed) {
				verifyErr = errors.New("result does not match desired state")
			}
			if e.Resource.Kind == "package" && observed.Version != e.Plan.Candidate {
				verifyErr = errors.New("installed package version differs from approved candidate")
			}
		}
		e.Verification = "matched"
		e.Applied = verifyErr == nil && !sameState(e.Previous, observed)
		if verifyErr != nil {
			e.Verification = "failed"
		}
		err = errors.Join(applyErr, verifyErr)
		if err != nil {
			e.Status = "failed"
			e.Error = err.Error()
			retErr = errors.Join(retErr, fmt.Errorf("%s %s: %w", e.Resource.Kind, e.Resource.Name, err))
		} else {
			e.Status = "applied"
		}
		if saveErr := w.Store.Save(r); saveErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("persist resource result: %w", saveErr))
			break
		}
		// Stop after the first failed mutation; earlier results remain preserved.
		if err != nil {
			break
		}
	}
	for i := range r.Entries {
		if r.Entries[i].Status == "planned" {
			r.Entries[i].Status = "not_applied"
		}
	}
	if attempted {
		healthCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.Timeout)
		if w.Health == nil {
			err = errors.New("post-change health checker unavailable")
			m := health.Unavailable(node.Name, r.Simulated, err)
			r.PostHealth = &m
		} else {
			m, healthy, healthErr := w.Health(healthCtx)
			if healthErr == nil {
				healthErr = healthCtx.Err()
			}
			r.PostHealth = &m
			r.Healthy = Bool(healthy)
			err = healthErr
		}
		cancel()
		if err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("post-change health: %w", err))
		}
	}
	if retErr == nil {
		r.Status = "succeeded"
	}
	return r, retErr
}
func sameState(a, b State) bool { return Compliant(a, b) && Compliant(b, a) && a.Version == b.Version }
func summarize(r Record) Summary {
	var s Summary
	for _, e := range r.Entries {
		if e.Inspected {
			s.Inspected++
		}
		if e.Status == "compliant" {
			s.Compliant++
		}
		if e.Drift {
			s.Drift++
		}
		if e.Plan.Action != "" {
			s.Planned++
		}
		if e.Applied {
			s.Applied++
		}
		if e.Status == "failed" || e.Status == "inspection_failed" || e.Status == "plan_failed" {
			s.Failed++
		}
		if e.Verification == "failed" {
			s.VerificationFailed++
		}
		if r.Simulated {
			s.Simulated++
		} else {
			s.Live++
		}
	}
	return s
}
