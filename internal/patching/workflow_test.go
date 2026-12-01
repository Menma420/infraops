package patching_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/patching"
)

func workflow(t *testing.T, scenario string) patching.Workflow {
	t.Helper()
	return patching.Workflow{Adapter: &simulation.PatchAdapter{Scenario: scenario}, Health: simulation.HealthCollector{}, Store: patching.Store{Dir: filepath.Join(t.TempDir(), "history")}, Timeout: time.Second}
}

func yes(context.Context, patching.Record) (bool, error) { return true, nil }

func TestWorkflowDiscoveryPlanAndNoUpdates(t *testing.T) {
	for _, tc := range []struct {
		action, scenario, status string
		count                    int
	}{{"check", "success", "succeeded", 2}, {"plan", "success", "succeeded", 2}, {"apply", "no-updates", "no_updates", 0}} {
		w := workflow(t, tc.scenario)
		r, err := w.Run(context.Background(), "windows-sim-01", "simulation", tc.action, true, yes)
		if err != nil || r.Status != tc.status || !r.Simulated || len(r.Selected) != tc.count || r.Authorized || len(r.Updated) != 0 {
			t.Fatalf("record=%+v err=%v", r, err)
		}
		if r.PreHealth == nil || !r.PreHealth.Simulated || r.RebootRequired == nil || *r.RebootRequired {
			t.Fatalf("missing observations: %+v", r)
		}
		if tc.action == "plan" && len(r.Plan.Packages) != 2 {
			t.Fatal("missing dry-run plan")
		}
	}
}

func TestWorkflowSuccessfulAndPartialFailedApply(t *testing.T) {
	for _, scenario := range []string{"success", "failure"} {
		w := workflow(t, scenario)
		confirm := func(ctx context.Context, r patching.Record) (bool, error) {
			history, err := w.Store.History(r.Node)
			if err != nil || len(history) != 1 || history[0].Stage != "authorization" || len(history[0].Plan.Packages) != 2 {
				t.Fatalf("no persisted plan before approval: %+v %v", history, err)
			}
			return true, nil
		}
		r, err := w.Run(context.Background(), "lab", "simulation", "apply", true, confirm)
		want, status := 2, "succeeded"
		if scenario == "failure" {
			want, status = 1, "failed"
		}
		if (err != nil) != (scenario == "failure") || r.Status != status || len(r.Updated) != want || !r.Authorized {
			t.Fatalf("record=%+v err=%v", r, err)
		}
		if r.PreHealth == nil || r.PostHealth == nil || r.RebootRequired == nil || !*r.RebootRequired || r.CompletedAt == nil {
			t.Fatalf("incomplete audit: %+v", r)
		}
		history, err := w.Store.History("lab")
		if err != nil || len(history) != 1 || len(history[0].Updated) != want || history[0].Status != status {
			t.Fatalf("history=%+v err=%v", history, err)
		}
		if scenario == "failure" && !strings.Contains(r.Errors[0], "node lab, stage execution") {
			t.Fatal("missing node/stage error")
		}
	}
}

func TestWorkflowRequiresBothAuthorizations(t *testing.T) {
	for _, tc := range []struct {
		apply   bool
		confirm patching.Confirmation
	}{{false, yes}, {true, nil}, {true, func(context.Context, patching.Record) (bool, error) { return false, nil }}} {
		w := workflow(t, "success")
		r, err := w.Run(context.Background(), "lab", "simulation", "apply", tc.apply, tc.confirm)
		if err == nil || r.Authorized || len(r.Updated) > 0 || r.Execution.Commands != nil {
			t.Fatalf("unauthorized execution: %+v %v", r, err)
		}
		if tc.apply && tc.confirm != nil && r.Status != "cancelled" {
			t.Fatal(r.Status)
		}
	}
}

type badHealth struct{}

func (badHealth) Simulated() bool { return true }
func (badHealth) Collect(context.Context, string) (health.Metrics, error) {
	return health.Metrics{}, errors.New("health failed")
}

func TestWorkflowHealthFailureAndCancellationBlockInstallation(t *testing.T) {
	w := workflow(t, "success")
	w.Health = badHealth{}
	r, err := w.Run(context.Background(), "lab", "simulation", "apply", true, yes)
	if err == nil || r.PreHealth.Status != "unavailable" || r.Authorized {
		t.Fatalf("pre-health guard: %+v %v", r, err)
	}
	w = workflow(t, "success")
	ctx, cancel := context.WithCancel(context.Background())
	r, err = w.Run(ctx, "lab", "simulation", "apply", true, func(context.Context, patching.Record) (bool, error) { cancel(); return true, nil })
	if !errors.Is(err, context.Canceled) || r.Authorized || len(r.Updated) > 0 {
		t.Fatalf("cancelled operation: %+v %v", r, err)
	}
}

func TestWorkflowAuditWriteFailurePreventsApply(t *testing.T) {
	w := workflow(t, "success")
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	w.Store.Dir = filepath.Join(path, "cannot-create")
	if _, err := w.Run(context.Background(), "lab", "simulation", "apply", true, yes); err == nil {
		t.Fatal("audit error ignored")
	}
	w = workflow(t, "success")
	auditDir := w.Store.Dir
	r, err := w.Run(context.Background(), "lab", "simulation", "apply", true, func(context.Context, patching.Record) (bool, error) {
		if err := os.Rename(auditDir, auditDir+"-saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(auditDir, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return true, nil
	})
	if err == nil || !strings.Contains(err.Error(), "installation blocked") || len(r.Updated) != 0 || r.Execution.Packages != nil {
		t.Fatalf("audit failure did not block installation: %+v %v", r, err)
	}
}

func TestStoreRoundTripLockAndValidation(t *testing.T) {
	store := patching.Store{Dir: filepath.Join(t.TempDir(), "records")}
	if got, err := store.History("lab"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	id, err := patching.NewID()
	if err != nil {
		t.Fatal(err)
	}
	r := patching.Record{ID: id, Node: "lab", Status: "running", StartedAt: time.Now().UTC()}
	if err := store.Save(r); err != nil {
		t.Fatal(err)
	}
	r.Status = "succeeded"
	if err := store.Save(r); err != nil {
		t.Fatal(err)
	}
	got, err := store.History("lab")
	if err != nil || len(got) != 1 || got[0].Status != "succeeded" {
		t.Fatal(got, err)
	}
	if got, err := store.History("other"); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	r.ID = "../escape"
	if err := store.Save(r); err == nil {
		t.Fatal("invalid ID accepted")
	}
	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if unlock2, err := store.Lock(); err == nil {
		unlock2()
		t.Fatal("concurrent application allowed")
	}
}
