package monitoring

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/example/infraops/internal/adapters/linux"
	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
)

type ServiceChecker interface {
	Running(context.Context, string) (bool, error)
}
type Target struct {
	Node           inventory.Node
	Mode           string
	Collector      health.Collector
	Services       []Service
	ServiceChecker ServiceChecker
}

func makeTarget(n inventory.Node, mode string, services []Service) Target {
	t := Target{Node: n, Mode: mode, Services: services}
	if mode == "simulation" {
		t.Collector = simulation.HealthCollector{}
	} else {
		t.Collector = linux.NewHealthCollector()
		t.ServiceChecker = SystemdChecker{}
	}
	return t
}

var serviceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@:-]{0,127}$`)

// Separate from Phase 1's permissive inspection helper: monitoring must distinguish
// a stopped unit from inability to contact systemd. This never changes service state.
type SystemdChecker struct{}

func (SystemdChecker) Running(ctx context.Context, name string) (bool, error) {
	if !serviceName.MatchString(name) {
		return false, fmt.Errorf("invalid service name")
	}
	cmd := exec.CommandContext(ctx, "systemctl", "show", "--property=LoadState", "--property=ActiveState", "--", name)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, fmt.Errorf("systemctl %s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	fields := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			fields[key] = value
		}
	}
	if fields["LoadState"] == "not-found" {
		return false, nil
	}
	if fields["LoadState"] != "loaded" || fields["ActiveState"] == "" {
		return false, fmt.Errorf("cannot determine service %s state", name)
	}
	return fields["ActiveState"] == "active", nil
}
