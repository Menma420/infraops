package health

import (
	"context"
	"time"
)

type Metrics struct {
	Node          string          `json:"node"`
	Status        string          `json:"status"`
	CPUPercent    *float64        `json:"cpu_percent"`
	MemoryPercent *float64        `json:"memory_percent"`
	DiskPercent   *float64        `json:"disk_percent"`
	UptimeSeconds *uint64         `json:"uptime_seconds"`
	Services      map[string]bool `json:"services"`
	CollectedAt   time.Time       `json:"collected_at"`
	Simulated     bool            `json:"simulated"`
	Error         string          `json:"error,omitempty"`
}

type Collector interface {
	Collect(context.Context, string) (Metrics, error)
	Simulated() bool
}

func Unavailable(node string, simulated bool, err error) Metrics {
	return Metrics{Node: node, Status: "unavailable", Simulated: simulated, Error: err.Error(), CollectedAt: time.Now().UTC()}
}
