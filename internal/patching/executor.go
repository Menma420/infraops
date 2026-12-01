package patching

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Executor interface {
	Run(context.Context, string, ...string) (Command, error)
}

type CommandExecutor struct{ Timeout time.Duration }

func (e CommandExecutor) Run(ctx context.Context, name string, args ...string) (Command, error) {
	ctx, cancel := context.WithTimeout(ctx, e.Timeout)
	defer cancel()
	r := Command{Executable: name, Args: append([]string{}, args...), ExitCode: -1}
	cmd := exec.CommandContext(ctx, name, args...)
	// Stabilize APT output and prevent installation helpers from prompting after approval.
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "LC_ALL=") && !strings.HasPrefix(entry, "DEBIAN_FRONTEND=") && !strings.HasPrefix(entry, "APT_LISTCHANGES_FRONTEND=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// nil stdin is /dev/null. Kill descendants on cancellation as well as APT itself.
	configureProcess(cmd)
	err := cmd.Run()
	r.Stdout, r.Stderr = stdout.String(), stderr.String()
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		r.Error = err.Error()
		if errors.Is(err, os.ErrPermission) {
			return r, fmt.Errorf("%s permission denied: %w", name, err)
		}
		return r, fmt.Errorf("%s (exit %d): %w", name, r.ExitCode, err)
	}
	return r, nil
}
