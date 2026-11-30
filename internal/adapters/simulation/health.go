package simulation

import (
	"context"
	"time"

	"github.com/example/infraops/internal/health"
)

type HealthCollector struct{}

func (HealthCollector) Simulated() bool { return true }

func (HealthCollector) Collect(ctx context.Context, node string) (health.Metrics, error) {
	select {
	case <-ctx.Done():
		return health.Metrics{}, ctx.Err()
	default:
	}
	cpu, memory, disk, uptime := 23.5, 41.2, 58.0, uint64(86400)
	return health.Metrics{Node: node, Status: "ok", CPUPercent: &cpu, MemoryPercent: &memory, DiskPercent: &disk, UptimeSeconds: &uptime, Services: map[string]bool{"sshd": true, "cron": true}, CollectedAt: time.Now().UTC(), Simulated: true}, nil
}
