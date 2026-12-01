package monitoring

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/example/infraops/internal/health"
	"github.com/prometheus/client_golang/prometheus"
)

type Observation struct {
	Node        string         `json:"node"`
	OS          string         `json:"os"`
	Mode        string         `json:"mode"`
	Metrics     health.Metrics `json:"metrics"`
	Success     bool           `json:"collection_success"`
	Healthy     bool           `json:"healthy"`
	LastSuccess time.Time      `json:"last_success"`
	AttemptedAt time.Time      `json:"attempted_at"`
	Duration    float64        `json:"duration_seconds"`
	Errors      uint64         `json:"errors_total"`
}
type Snapshot struct {
	CompletedAt time.Time     `json:"completed_at"`
	Nodes       []Observation `json:"nodes"`
}
type Exporter struct {
	cfg        Config
	targets    []Target
	logger     *slog.Logger
	snapshot   atomic.Pointer[Snapshot]
	collecting atomic.Bool
	desc       map[string]*prometheus.Desc
	now        func() time.Time
}

func NewExporter(c Config, targets []Target, logger *slog.Logger) (*Exporter, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no targets")
	}
	e := &Exporter{cfg: c, targets: targets, logger: logger, now: time.Now, desc: map[string]*prometheus.Desc{}}
	if logger == nil {
		e.logger = slog.Default()
	}
	definitions := map[string]string{
		"cpu_usage_percent":    "Sampled aggregate CPU utilization percent on Linux from two readings nominally 250ms apart; idle includes iowait, guest is not double counted. Explicit simulation uses deterministic fixture values.",
		"memory_usage_percent": "Memory utilization using MemAvailable on Linux.", "disk_usage_percent": "Disk utilization of the host root filesystem.", "uptime_seconds": "System uptime in seconds.",
		"health_status": "One when successfully collected resources are below configured thresholds and critical services are running.", "simulated": "One for an explicit simulation adapter.", "collection_success": "One if the most recent collection succeeded and is fresh.", "last_collection_timestamp_seconds": "Unix timestamp of the last successful collection; zero if never successful.", "collection_duration_seconds": "Duration of the last attempt.", "collection_errors_total": "Cumulative failed collection attempts.", "cpu_threshold_percent": "Configured CPU alert threshold.", "memory_threshold_percent": "Configured memory alert threshold.", "disk_threshold_percent": "Configured disk alert threshold.", "freshness_limit_seconds": "Maximum observation age before resource metrics are suppressed.",
	}
	for name, help := range definitions {
		e.desc[name] = prometheus.NewDesc("infraops_node_"+name, help, []string{"node", "os", "mode", "simulated"}, nil)
	}
	e.desc["service_status"] = prometheus.NewDesc("infraops_service_status", "One for a running configured service.", []string{"node", "os", "mode", "simulated", "service"}, nil)
	e.desc["service_critical"] = prometheus.NewDesc("infraops_service_critical", "One if the configured service is critical.", []string{"node", "os", "mode", "simulated", "service"}, nil)
	initial := &Snapshot{Nodes: []Observation{}}
	seen := map[string]bool{}
	for _, t := range targets {
		if t.Collector == nil || seen[t.Node.Name] || (t.Mode != "linux" && t.Mode != "simulation") || t.Collector.Simulated() != (t.Mode == "simulation") {
			return nil, fmt.Errorf("invalid collector/mode or duplicate node %s", t.Node.Name)
		}
		seen[t.Node.Name] = true
		initial.Nodes = append(initial.Nodes, Observation{Node: t.Node.Name, OS: t.Node.OS, Mode: t.Mode, Metrics: health.Unavailable(t.Node.Name, t.Collector.Simulated(), fmt.Errorf("not collected yet"))})
	}
	e.snapshot.Store(initial)
	return e, nil
}
func (e *Exporter) freshness() time.Duration {
	return e.cfg.Interval + time.Duration((len(e.targets)+e.cfg.Concurrency-1)/e.cfg.Concurrency)*e.cfg.Timeout + time.Second
}
func (e *Exporter) Snapshot() Snapshot {
	s := *e.snapshot.Load()
	s.Nodes = append([]Observation{}, s.Nodes...)
	for i := range s.Nodes {
		n := &s.Nodes[i]
		n.Metrics = cloneMetrics(n.Metrics)
		if n.Success && e.now().Sub(n.AttemptedAt) > e.freshness() {
			n.Success, n.Healthy = false, false
			n.Metrics = health.Unavailable(n.Node, n.Metrics.Simulated, fmt.Errorf("observation expired"))
		}
	}
	return s
}

func cloneMetrics(m health.Metrics) health.Metrics {
	if m.CPUPercent != nil {
		v := *m.CPUPercent
		m.CPUPercent = &v
	}
	if m.MemoryPercent != nil {
		v := *m.MemoryPercent
		m.MemoryPercent = &v
	}
	if m.DiskPercent != nil {
		v := *m.DiskPercent
		m.DiskPercent = &v
	}
	if m.UptimeSeconds != nil {
		v := *m.UptimeSeconds
		m.UptimeSeconds = &v
	}
	services := make(map[string]bool, len(m.Services))
	for name, running := range m.Services {
		services[name] = running
	}
	m.Services = services
	return m
}
func (e *Exporter) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range e.desc {
		ch <- d
	}
}
func boolValue(v bool) float64 {
	if v {
		return 1
	}
	return 0
}
func (e *Exporter) Collect(ch chan<- prometheus.Metric) {
	s := e.snapshot.Load()
	now := e.now()
	for i, n := range s.Nodes {
		labels := []string{n.Node, n.OS, n.Mode, fmt.Sprint(n.Metrics.Simulated)}
		emit := func(key string, val float64) {
			ch <- prometheus.MustNewConstMetric(e.desc[key], prometheus.GaugeValue, val, labels...)
		}
		fresh := n.Success && now.Sub(n.AttemptedAt) <= e.freshness()
		emit("simulated", boolValue(n.Metrics.Simulated))
		emit("collection_success", boolValue(fresh))
		emit("health_status", boolValue(fresh && n.Healthy))
		last := float64(0)
		if !n.LastSuccess.IsZero() {
			last = float64(n.LastSuccess.UnixNano()) / 1e9
		}
		emit("last_collection_timestamp_seconds", last)
		emit("collection_duration_seconds", n.Duration)
		ch <- prometheus.MustNewConstMetric(e.desc["collection_errors_total"], prometheus.CounterValue, float64(n.Errors), labels...)
		emit("cpu_threshold_percent", e.cfg.Thresholds.CPU)
		emit("memory_threshold_percent", e.cfg.Thresholds.Memory)
		emit("disk_threshold_percent", e.cfg.Thresholds.Disk)
		emit("freshness_limit_seconds", e.freshness().Seconds())
		if !fresh {
			continue
		}
		emit("cpu_usage_percent", *n.Metrics.CPUPercent)
		emit("memory_usage_percent", *n.Metrics.MemoryPercent)
		emit("disk_usage_percent", *n.Metrics.DiskPercent)
		emit("uptime_seconds", float64(*n.Metrics.UptimeSeconds))
		for _, service := range e.targets[i].Services {
			serviceLabels := append(append([]string{}, labels...), service.Name)
			ch <- prometheus.MustNewConstMetric(e.desc["service_status"], prometheus.GaugeValue, boolValue(n.Metrics.Services[service.Name]), serviceLabels...)
			ch <- prometheus.MustNewConstMetric(e.desc["service_critical"], prometheus.GaugeValue, boolValue(service.Critical), serviceLabels...)
		}
	}
}

// CollectOnce builds a new immutable snapshot off the HTTP path, with bounded workers.
func (e *Exporter) CollectOnce(ctx context.Context) error {
	if !e.collecting.CompareAndSwap(false, true) {
		return fmt.Errorf("collection already in progress")
	}
	defer e.collecting.Store(false)
	previous := e.snapshot.Load()
	next := &Snapshot{Nodes: make([]Observation, len(e.targets))}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for worker := 0; worker < e.cfg.Concurrency; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				next.Nodes[i] = e.observe(ctx, e.targets[i], previous.Nodes[i])
			}
		}()
	}
	for i := range e.targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	next.CompletedAt = e.now()
	e.snapshot.Store(next)
	return ctx.Err()
}
func (e *Exporter) observe(parent context.Context, t Target, old Observation) Observation {
	ctx, cancel := context.WithTimeout(parent, e.cfg.Timeout)
	defer cancel()
	start := e.now()
	m, err := t.Collector.Collect(ctx, t.Node.Name)
	m = cloneMetrics(m)
	if err == nil {
		err = validMetrics(m)
	}
	if err == nil && m.Simulated != t.Collector.Simulated() {
		err = fmt.Errorf("collector simulation identity mismatch")
	}
	if err == nil {
		services := map[string]bool{}
		for _, service := range t.Services {
			if t.Mode == "simulation" {
				value, ok := m.Services[service.Name]
				if !ok {
					err = fmt.Errorf("simulation service %s not available", service.Name)
					break
				}
				services[service.Name] = value
			} else {
				if t.ServiceChecker == nil {
					err = fmt.Errorf("no service checker")
					break
				}
				value, checkErr := t.ServiceChecker.Running(ctx, service.Name)
				if checkErr != nil {
					err = checkErr
					break
				}
				services[service.Name] = value
			}
		}
		m.Services = services
	}
	if err == nil {
		err = ctx.Err()
	}
	n := Observation{Node: t.Node.Name, OS: t.Node.OS, Mode: t.Mode, Metrics: m, LastSuccess: old.LastSuccess, Errors: old.Errors, AttemptedAt: e.now(), Duration: e.now().Sub(start).Seconds()}
	if err != nil {
		n.Metrics = health.Unavailable(t.Node.Name, t.Collector.Simulated(), err)
		n.Errors++
		e.logger.Error("node monitoring collection failed", "node", t.Node.Name, "mode", t.Mode, "simulated", t.Collector.Simulated(), "error", err)
		return n
	}
	n.Success = true
	n.LastSuccess = n.AttemptedAt
	n.Healthy = *m.CPUPercent < e.cfg.Thresholds.CPU && *m.MemoryPercent < e.cfg.Thresholds.Memory && *m.DiskPercent < e.cfg.Thresholds.Disk
	for _, service := range t.Services {
		if service.Critical && !m.Services[service.Name] {
			n.Healthy = false
		}
	}
	return n
}
func validMetrics(m health.Metrics) error {
	if m.Status != "ok" || m.CPUPercent == nil || m.MemoryPercent == nil || m.DiskPercent == nil || m.UptimeSeconds == nil {
		return fmt.Errorf("health adapter returned unavailable/incomplete metrics: %s", m.Error)
	}
	for _, p := range []*float64{m.CPUPercent, m.MemoryPercent, m.DiskPercent} {
		if math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0 || *p > 100 {
			return fmt.Errorf("invalid resource percentage")
		}
	}
	return nil
}
func (e *Exporter) Run(ctx context.Context) {
	if err := e.CollectOnce(ctx); err != nil && ctx.Err() == nil {
		e.logger.Error("monitoring cycle failed", "error", err)
	}
	ticker := time.NewTicker(e.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.CollectOnce(ctx); err != nil && ctx.Err() == nil {
				e.logger.Error("monitoring cycle failed", "error", err)
			}
		}
	}
}
