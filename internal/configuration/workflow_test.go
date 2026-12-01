package configuration_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/example/infraops/internal/adapters/simulation"
	cm "github.com/example/infraops/internal/configuration"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/patching"
)

func workflow(t *testing.T, scenario string) cm.Workflow {
	t.Helper()
	return cm.Workflow{Adapter: &simulation.ConfigurationAdapter{Scenario: scenario}, Store: cm.Store{Dir: filepath.Join(t.TempDir(), "audit")}, Timeout: time.Second, Health: func(ctx context.Context) (health.Metrics, bool, error) {
		m, err := (simulation.HealthCollector{}).Collect(ctx, "win")
		return m, true, err
	}}
}

var node = inventory.Node{Name: "win", OS: "windows", Host: "remote", Mode: "simulation"}

func resources(t *testing.T) []cm.Resource {
	t.Helper()
	text := "never-audit-this-content"
	r, err := (cm.Target{Packages: []cm.Package{{Name: "curl", State: "present"}}, Services: []cm.Service{{Name: "cron", State: "running", Enabled: cm.Bool(true)}}, Files: []cm.File{{Path: cm.FileRoot + "/example.conf", Content: &text}}}).Resources()
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func yes(context.Context, cm.Record) (bool, error) { return true, nil }
func TestInspectPlanAndCompliantStateDoNotMutate(t *testing.T) {
	for _, action := range []string{"inspect", "plan"} {
		w := workflow(t, "success")
		rs := resources(t)
		r, err := w.Run(context.Background(), node, "simulation", action, rs, false, nil)
		if err != nil || r.Summary.Drift != 3 || r.Summary.Applied != 0 || r.Approved || r.PostHealth != nil {
			t.Fatal(r, err)
		}
		for _, resource := range rs {
			s, _, err := w.Adapter.Inspect(context.Background(), resource)
			if err != nil || cm.Compliant(resource.Desired, s) {
				t.Fatal("dry run changed state", s, err)
			}
		}
		if action == "plan" && r.Summary.Planned != 3 {
			t.Fatal(r.Summary)
		}
	}
	w := workflow(t, "success")
	rs := resources(t)
	if _, err := w.Run(context.Background(), node, "simulation", "apply", rs, true, yes); err != nil {
		t.Fatal(err)
	}
	r, err := w.Run(context.Background(), node, "simulation", "plan", rs, false, nil)
	if err != nil || r.Summary.Compliant != 3 || r.Summary.Drift != 0 {
		t.Fatal(r, err)
	}
}
func TestSuccessfulPartialAndVerificationFailedApply(t *testing.T) {
	for _, scenario := range []string{"success", "failure", "verification-failure"} {
		t.Run(scenario, func(t *testing.T) {
			w := workflow(t, scenario)
			confirm := func(ctx context.Context, r cm.Record) (bool, error) {
				saved, err := w.Store.History(node.Name)
				if err != nil || len(saved) != 1 || saved[0].Summary.Planned != 3 {
					t.Fatal(saved, err)
				}
				return true, nil
			}
			r, err := w.Run(context.Background(), node, "simulation", "apply", resources(t), true, confirm)
			if (err != nil) != (scenario != "success") || !r.Approved || !r.Simulated || r.CompletedAt == nil || r.PostHealth == nil {
				t.Fatal(r, err)
			}
			switch scenario {
			case "success":
				if r.Summary.Applied != 3 || r.Status != "succeeded" {
					t.Fatal(r)
				}
			case "failure":
				if r.Summary.Applied != 1 || r.Summary.Failed != 1 || r.Entries[2].Status != "not_applied" {
					t.Fatal(r)
				}
			case "verification-failure":
				if r.Summary.VerificationFailed != 1 || r.Summary.Applied != 0 {
					t.Fatal(r)
				}
			}
			history, err := (cm.Store{Dir: w.Store.Dir}).History(node.Name)
			if err != nil || len(history) != 1 || history[0].Status != r.Status || history[0].Summary != r.Summary {
				t.Fatal(history, err)
			}
			bytes, err := json.Marshal(history)
			if err != nil || strings.Contains(string(bytes), "never-audit-this-content") {
				t.Fatal("content leaked", err)
			}
		})
	}
}
func TestAuthorizationCancellationAndAuditFailuresBlockMutations(t *testing.T) {
	for _, tc := range []struct {
		apply   bool
		confirm cm.Confirmation
	}{{false, yes}, {true, nil}, {true, func(context.Context, cm.Record) (bool, error) { return false, nil }}} {
		w := workflow(t, "success")
		r, err := w.Run(context.Background(), node, "simulation", "apply", resources(t), tc.apply, tc.confirm)
		if err == nil || r.Approved || r.Summary.Applied != 0 {
			t.Fatal(r, err)
		}
		history, err := w.Store.History("")
		if err != nil || len(history) != 1 || history[0].Status == "succeeded" {
			t.Fatal(history, err)
		}
	}
	w := workflow(t, "success")
	ctx, cancel := context.WithCancel(context.Background())
	r, err := w.Run(ctx, node, "simulation", "apply", resources(t), true, func(context.Context, cm.Record) (bool, error) { cancel(); return true, nil })
	if !errors.Is(err, context.Canceled) || r.Approved {
		t.Fatal(r, err)
	}
	w = workflow(t, "success")
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	w.Store.Dir = filepath.Join(path, "audit")
	if _, err := w.Run(context.Background(), node, "simulation", "apply", resources(t), true, yes); err == nil {
		t.Fatal("audit failure ignored")
	}
	w = workflow(t, "success")
	r, err = w.Run(context.Background(), node, "simulation", "apply", resources(t), true, func(context.Context, cm.Record) (bool, error) {
		if err := os.Rename(w.Store.Dir, w.Store.Dir+"-saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(w.Store.Dir, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return true, nil
	})
	if err == nil || r.Summary.Applied != 0 {
		t.Fatal("approval persistence failure ignored", r, err)
	}
}

type fakeAdapter struct {
	state      cm.State
	inspect    func(context.Context) (cm.State, error)
	applies    int
	mutate     bool
	afterApply func()
	applyErr   error
}

func (*fakeAdapter) Simulated() bool { return false }
func (a *fakeAdapter) Inspect(ctx context.Context, r cm.Resource) (cm.State, []cm.Command, error) {
	if a.inspect != nil {
		s, err := a.inspect(ctx)
		return s, nil, err
	}
	return a.state, nil, nil
}
func (a *fakeAdapter) Plan(ctx context.Context, r cm.Resource, s cm.State) (cm.Plan, error) {
	return cm.Plan{Action: "test", Candidate: "1.0"}, ctx.Err()
}
func (a *fakeAdapter) Apply(ctx context.Context, r cm.Resource, s cm.State, p cm.Plan, id string) (cm.Effect, error) {
	a.applies++
	if a.mutate {
		a.state = r.Desired
		a.state.Version = p.Candidate
	}
	if a.afterApply != nil {
		a.afterApply()
	}
	return cm.Effect{}, a.applyErr
}
func TestTimeoutCancellationVersionVerificationAndStateRecheck(t *testing.T) {
	local := inventory.Node{Name: "local", OS: "linux", Host: "localhost"}
	rs := resources(t)[:1]
	for _, cancelled := range []bool{false, true} {
		a := &fakeAdapter{inspect: func(ctx context.Context) (cm.State, error) { <-ctx.Done(); return cm.State{}, ctx.Err() }}
		w := workflow(t, "success")
		w.Adapter = a
		w.Timeout = time.Nanosecond
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		r, err := w.Run(ctx, local, "linux", "plan", rs, false, nil)
		cancel()
		want := context.DeadlineExceeded
		if cancelled {
			want = context.Canceled
		}
		if !errors.Is(err, want) || r.Summary.Applied != 0 {
			t.Fatal(r, err)
		}
	}
	for _, version := range []string{"0.9", "1.0"} {
		a := &fakeAdapter{state: cm.State{Present: cm.Bool(false)}, mutate: true}
		w := workflow(t, "success")
		w.Adapter = a
		// Alter the version only on the verification read, not the pre-apply recheck.
		reads := 0
		a.inspect = func(context.Context) (cm.State, error) {
			reads++
			s := a.state
			if reads == 3 {
				s.Version = version
			}
			return s, nil
		}
		r, err := w.Run(context.Background(), local, "linux", "apply", rs, true, yes)
		if (err != nil) != (version != "1.0") || a.applies != 1 {
			t.Fatal(r, err)
		}
	}
	a := &fakeAdapter{state: cm.State{Present: cm.Bool(false)}}
	w := workflow(t, "success")
	w.Adapter = a
	r, err := w.Run(context.Background(), local, "linux", "apply", rs, true, func(context.Context, cm.Record) (bool, error) { a.state.Present = cm.Bool(true); return true, nil })
	if err == nil || a.applies != 0 || r.Summary.Failed != 1 {
		t.Fatal(r, err)
	}
}
func TestStorePersistencePermissionsAndSharedApplicationLock(t *testing.T) {
	w := workflow(t, "success")
	r, err := w.Run(context.Background(), node, "simulation", "plan", resources(t), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(w.Store.Dir, r.ID+".json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	other := cm.Store{Dir: w.Store.Dir}
	history, err := other.History("")
	if err != nil || len(history) != 1 {
		t.Fatal(history, err)
	}
	w.PackageLock = patching.Store{Dir: filepath.Join(t.TempDir(), "patch-history")}
	unlock, err := w.PackageLock.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := w.Run(context.Background(), node, "simulation", "apply", resources(t), true, yes); err == nil {
		t.Fatal("overlapping Phase 2/4 apply accepted")
	}
	if err := other.Save(cm.Record{ID: "../bad"}); err == nil {
		t.Fatal("invalid record ID accepted")
	}
}

func TestPartialCommandFailureStillVerifiesChangedStateAndHealth(t *testing.T) {
	local := inventory.Node{Name: "local", OS: "linux", Host: "localhost"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &fakeAdapter{state: cm.State{Present: cm.Bool(false)}, mutate: true, afterApply: cancel, applyErr: context.Canceled}
	w := workflow(t, "success")
	w.Adapter = a
	healthCalled := false
	w.Health = func(ctx context.Context) (health.Metrics, bool, error) {
		healthCalled = true
		if err := ctx.Err(); err != nil {
			t.Fatal("post-health inherited cancellation")
		}
		m, err := (simulation.HealthCollector{}).Collect(ctx, "local")
		return m, false, err
	}
	r, err := w.Run(ctx, local, "linux", "apply", resources(t)[:1], true, yes)
	if !errors.Is(err, context.Canceled) || !healthCalled || r.Summary.Applied != 1 || r.Summary.Failed != 1 || r.Entries[0].Verification != "matched" || r.Healthy == nil || *r.Healthy {
		t.Fatal(r, err)
	}
}

func TestFinalAuditFailureAndPostHealthFailureRemainVisible(t *testing.T) {
	for _, storageFailure := range []bool{false, true} {
		w := workflow(t, "success")
		w.Health = func(ctx context.Context) (health.Metrics, bool, error) {
			if storageFailure {
				if err := os.Rename(w.Store.Dir, w.Store.Dir+"-saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(w.Store.Dir, nil, 0600); err != nil {
					t.Fatal(err)
				}
				m, err := (simulation.HealthCollector{}).Collect(ctx, "win")
				return m, true, err
			}
			err := errors.New("controlled post-health failure")
			return health.Unavailable("win", true, err), false, err
		}
		r, err := w.Run(context.Background(), node, "simulation", "apply", resources(t), true, yes)
		if err == nil || r.Status != "failed" || r.Summary.Applied != 3 || r.PostHealth == nil || len(r.Errors) == 0 {
			t.Fatal(r, err)
		}
	}
}

func TestCommandSummaryNeverPersistsRawOutput(t *testing.T) {
	command := cm.Summarize(patching.Command{Executable: "apt-get", Args: []string{"--simulate"}, Stdout: "SECRET stdout", Stderr: "SECRET stderr", Error: "SECRET error", ExitCode: 1})
	data, err := json.Marshal(command)
	if err != nil || strings.Contains(string(data), "SECRET") || !command.Failed || command.ExitCode != 1 {
		t.Fatal(string(data), err)
	}
}
