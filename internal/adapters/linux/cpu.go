package linux

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"
)

const cpuSampleInterval = 250 * time.Millisecond

// The aggregate line is user, nice, system, idle, iowait, irq, softirq, steal,
// optionally followed by guest and guest_nice. Guest times are already included
// in user/nice and must not be added to total a second time.
type cpuCounters struct {
	values [10]uint64
	count  int
	total  uint64
	idle   uint64
}

func readCPUCounters(ctx context.Context, root string) (cpuCounters, error) {
	if err := ctx.Err(); err != nil {
		return cpuCounters{}, err
	}
	fields, err := readFirst(root + "/stat")
	if err != nil {
		return cpuCounters{}, fmt.Errorf("read /proc/stat: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return cpuCounters{}, err
	}
	return parseCPUCounters(fields)
}

func parseCPUCounters(fields []string) (cpuCounters, error) {
	var sample cpuCounters
	if len(fields) < 9 || len(fields) > 11 || fields[0] != "cpu" {
		return sample, fmt.Errorf("invalid aggregate /proc/stat CPU line: expected 8..10 counters")
	}
	sample.count = len(fields) - 1
	for i, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuCounters{}, fmt.Errorf("invalid /proc/stat CPU counter %d: %w", i+1, err)
		}
		sample.values[i] = value
		if i < 8 {
			if value > math.MaxUint64-sample.total {
				return cpuCounters{}, fmt.Errorf("/proc/stat CPU total overflows uint64")
			}
			sample.total += value
		}
	}
	// Accounting convention: iowait is idle, steal is non-idle.
	sample.idle = sample.values[3] + sample.values[4]
	return sample, nil
}

func cpuUtilization(first, second cpuCounters) (float64, error) {
	if first.count < 8 || first.count != second.count {
		return 0, fmt.Errorf("insufficient or incompatible CPU counter samples")
	}
	// Check each field so a decrease cannot be hidden by growth in other fields.
	for i := 0; i < first.count; i++ {
		if second.values[i] < first.values[i] {
			return 0, fmt.Errorf("CPU counter %d decreased/reset; a new sample pair is required", i+1)
		}
	}
	if second.total < first.total || second.idle < first.idle {
		return 0, fmt.Errorf("CPU counters decreased/reset")
	}
	totalDelta := second.total - first.total
	idleDelta := second.idle - first.idle
	if totalDelta == 0 {
		return 0, fmt.Errorf("zero total CPU time delta; utilization unavailable")
	}
	if idleDelta > totalDelta {
		return 0, fmt.Errorf("idle CPU time delta exceeds total delta")
	}
	return float64(totalDelta-idleDelta) / float64(totalDelta) * 100, nil
}

func waitCPUSample(ctx context.Context, interval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

// Every invocation obtains a fresh pair, including the first invocation. No
// percentage exists after just the baseline read, and no state survives a failed
// pair. This supports one-shot health/patch checks as well as periodic monitoring.
func (c HealthCollector) cpuPercent(ctx context.Context) (float64, error) {
	read, wait := c.readCPU, c.waitCPU
	if read == nil {
		read = readCPUCounters
	}
	if wait == nil {
		wait = waitCPUSample
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	first, err := read(ctx, c.ProcRoot)
	if err != nil {
		return 0, err
	}
	if err := wait(ctx, cpuSampleInterval); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	second, err := read(ctx, c.ProcRoot)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return cpuUtilization(first, second)
}
