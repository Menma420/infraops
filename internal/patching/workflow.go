package patching

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/example/infraops/internal/health"
)

type Workflow struct {
	Adapter Adapter
	Health  health.Collector
	Store   Store
	Timeout time.Duration
}

// Confirmation is supplied by the CLI only after checking for interactive input.
type Confirmation func(context.Context, Record) (bool, error)

func (w Workflow) Run(ctx context.Context, node, mode, action string, apply bool, confirm Confirmation) (r Record, retErr error) {
	if action != "check" && action != "plan" && action != "apply" {
		return r, fmt.Errorf("unknown patch action %q", action)
	}
	id, err := NewID()
	if err != nil {
		return r, err
	}
	r = Record{ID: id, Node: node, Mode: mode, Action: action, Simulated: w.Adapter.Simulated(), StartedAt: time.Now().UTC(), Status: "running", Stage: "starting", Selected: []Package{}, Updated: []Package{}, Errors: []string{}}
	if err := w.Store.Save(r); err != nil {
		r.Status = "failed"
		r.Errors = append(r.Errors, "cannot create audit record: "+err.Error())
		return r, fmt.Errorf("cannot create audit record; operation blocked: %w", err)
	}
	defer func() {
		if retErr != nil {
			if r.Status != "cancelled" {
				r.Status = "failed"
			}
			r.Errors = append(r.Errors, fmt.Sprintf("node %s, stage %s: %v", node, r.Stage, retErr))
		}
		now := time.Now().UTC()
		r.CompletedAt = &now
		if err := w.Store.Save(r); err != nil {
			r.Status = "failed"
			r.Errors = append(r.Errors, "save final audit record: "+err.Error())
			retErr = errors.Join(retErr, fmt.Errorf("save final audit record: %w", err))
		}
	}()
	if action == "apply" {
		if !apply || confirm == nil {
			r.Stage = "authorization"
			return r, errors.New("apply requires --apply and interactive confirmation")
		}
		unlock, err := w.Store.Lock()
		if err != nil {
			return r, err
		}
		defer unlock()
	}
	r.Stage = "pre_health"
	r.PreHealth = w.collectHealth(ctx, node)
	if r.PreHealth.Status != "ok" {
		return r, fmt.Errorf("pre-maintenance health unavailable: %s", r.PreHealth.Error)
	}
	r.Stage = "discovery"
	r.Discovery, err = w.Adapter.Discover(ctx)
	r.Selected = append(r.Selected, r.Discovery.Packages...)
	if err != nil {
		return r, err
	}
	if action != "check" {
		r.Stage = "plan"
		r.Plan, err = w.Adapter.Plan(ctx, r.Selected)
		if err != nil {
			return r, err
		}
	}
	if action == "apply" && len(r.Selected) > 0 {
		r.Stage = "authorization"
		if err := w.Store.Save(r); err != nil {
			return r, fmt.Errorf("save plan before confirmation: %w", err)
		}
		ok, err := confirm(ctx, r)
		if err != nil {
			return r, err
		}
		if !ok {
			r.Status = "cancelled"
			return r, errors.New("installation declined")
		}
		if err := ctx.Err(); err != nil {
			return r, err
		}
		r.Authorized, r.Stage = true, "execution"
		// A durable record of the approved plan must exist before any installation.
		if err := w.Store.Save(r); err != nil {
			return r, fmt.Errorf("save authorization; installation blocked: %w", err)
		}
		r.Execution, err = w.Adapter.Apply(ctx, r.Selected)
		r.Updated = append(r.Updated, r.Execution.Packages...)
		// Even a cancelled/failed APT command may have changed packages. Observe afresh.
		postCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.Timeout)
		r.PostHealth = w.collectHealth(postCtx, node)
		cancel()
		if r.PostHealth.Status != "ok" {
			err = errors.Join(err, fmt.Errorf("post-maintenance health: %s", r.PostHealth.Error))
		}
		if err != nil {
			w.reboot(context.WithoutCancel(ctx), &r)
			return r, err
		}
	}
	if action == "apply" && r.PostHealth == nil {
		r.PostHealth = w.collectHealth(ctx, node)
		if r.PostHealth.Status != "ok" {
			return r, fmt.Errorf("post-maintenance health: %s", r.PostHealth.Error)
		}
	}
	r.Stage = "reboot_detection"
	w.reboot(ctx, &r)
	if len(r.Errors) != 0 {
		return r, errors.New("reboot-required state could not be determined")
	}
	r.Stage, r.Status = "completed", "succeeded"
	if len(r.Selected) == 0 {
		r.Status = "no_updates"
	}
	return r, nil
}

func (w Workflow) collectHealth(ctx context.Context, node string) *health.Metrics {
	ctx, cancel := context.WithTimeout(ctx, w.Timeout)
	defer cancel()
	m, err := w.Health.Collect(ctx, node)
	if err != nil {
		m = health.Unavailable(node, w.Health.Simulated(), err)
	}
	return &m
}

func (w Workflow) reboot(ctx context.Context, r *Record) {
	ctx, cancel := context.WithTimeout(ctx, w.Timeout)
	defer cancel()
	required, err := w.Adapter.RebootRequired(ctx)
	if err != nil {
		r.Errors = append(r.Errors, "reboot detection: "+err.Error())
		return
	}
	r.RebootRequired = &required
}
