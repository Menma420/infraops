package patching

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Executes only this harmless Go test helper, never APT or other administration commands.
func TestExecutorProcess(t *testing.T) {
	if os.Getenv("INFRAOPS_EXECUTOR_HELPER") != "1" {
		return
	}
	if os.Args[len(os.Args)-1] == "wait" {
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	fmt.Fprint(os.Stdout, "fixture output")
	fmt.Fprint(os.Stderr, "fixture stderr")
	os.Exit(7)
}

func TestCommandExecutorCaptureAndMissingExecutable(t *testing.T) {
	t.Setenv("INFRAOPS_EXECUTOR_HELPER", "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executor := CommandExecutor{Timeout: time.Second}
	r, err := executor.Run(context.Background(), self, "-test.run=^TestExecutorProcess$", "--", "output")
	if err == nil || r.ExitCode != 7 || r.Stdout != "fixture output" || r.Stderr != "fixture stderr" || r.Error == "" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	r, err = executor.Run(context.Background(), "/nonexistent/infraops-test-command")
	if err == nil || r.ExitCode != -1 || r.Error == "" {
		t.Fatalf("missing executable: %+v %v", r, err)
	}
	var execErr *exec.Error
	_, err = executor.Run(context.Background(), "infraops-definitely-not-installed-command")
	if !errors.As(err, &execErr) {
		t.Fatalf("missing executable wrapping: %v", err)
	}
	nonExecutable := filepath.Join(t.TempDir(), "not-executable")
	if err := os.WriteFile(nonExecutable, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = executor.Run(context.Background(), nonExecutable)
	if !errors.Is(err, os.ErrPermission) || r.ExitCode != -1 {
		t.Fatalf("permission error: %+v %v", r, err)
	}
}

func TestCommandExecutorDeadlineAndCancellation(t *testing.T) {
	t.Setenv("INFRAOPS_EXECUTOR_HELPER", "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executor := CommandExecutor{Timeout: 30 * time.Millisecond}
	r, err := executor.Run(context.Background(), self, "-test.run=^TestExecutorProcess$", "--", "wait")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(r.Error, "deadline") {
		t.Fatalf("timeout: %+v %v", r, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = executor.Run(ctx, self, "-test.run=^TestExecutorProcess$", "--", "wait")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}
