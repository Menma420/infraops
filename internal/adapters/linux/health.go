package linux

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"github.com/example/infraops/internal/health"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type HealthCollector struct {
	ProcRoot string
	DiskPath string
}

func (HealthCollector) Simulated() bool { return false }

func NewHealthCollector() HealthCollector { return HealthCollector{ProcRoot: "/proc", DiskPath: "/"} }
func (c HealthCollector) Collect(ctx context.Context, node string) (health.Metrics, error) {
	if err := ctx.Err(); err != nil {
		return health.Metrics{}, err
	}
	cpu, e := cpuPercent(c.ProcRoot)
	if e != nil {
		return health.Metrics{}, e
	}
	mem, e := memoryPercent(c.ProcRoot)
	if e != nil {
		return health.Metrics{}, e
	}
	up, e := uptimeSeconds(c.ProcRoot)
	if e != nil {
		return health.Metrics{}, e
	}
	var s syscall.Statfs_t
	if e = syscall.Statfs(c.DiskPath, &s); e != nil {
		return health.Metrics{}, fmt.Errorf("disk stats: %w", e)
	}
	if s.Blocks == 0 {
		return health.Metrics{}, errors.New("disk stats reported zero blocks")
	}
	used := float64(s.Blocks-s.Bfree) / float64(s.Blocks) * 100
	return health.Metrics{Node: node, Status: "ok", CPUPercent: &cpu, MemoryPercent: &mem, DiskPercent: &used, UptimeSeconds: &up, Services: map[string]bool{}, CollectedAt: time.Now().UTC()}, nil
}
func readFirst(path string) ([]string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	if !s.Scan() {
		if s.Err() != nil {
			return nil, s.Err()
		}
		return nil, errors.New("empty file")
	}
	return strings.Fields(s.Text()), nil
}
func cpuPercent(root string) (float64, error) {
	a, e := readFirst(root + "/stat")
	if e != nil {
		return 0, e
	}
	if len(a) < 5 || a[0] != "cpu" {
		return 0, errors.New("invalid /proc/stat")
	}
	var vals []uint64
	for _, x := range a[1:] {
		v, e := strconv.ParseUint(x, 10, 64)
		if e != nil {
			return 0, e
		}
		vals = append(vals, v)
	}
	idle := vals[3]
	total := uint64(0)
	for _, v := range vals {
		total += v
	}
	if total == 0 {
		return 0, errors.New("zero cpu counters")
	}
	return float64(total-idle) * 100 / float64(total), nil
}
func memoryPercent(root string) (float64, error) {
	f, e := os.Open(root + "/meminfo")
	if e != nil {
		return 0, e
	}
	defer f.Close()
	var total, avail uint64
	var haveTotal, haveAvailable bool
	s := bufio.NewScanner(f)
	for s.Scan() {
		p := strings.Fields(s.Text())
		if len(p) < 2 || (p[0] != "MemTotal:" && p[0] != "MemAvailable:") {
			continue
		}
		v, parseErr := strconv.ParseUint(p[1], 10, 64)
		if parseErr != nil {
			return 0, fmt.Errorf("invalid %s value: %w", p[0], parseErr)
		}
		if p[0] == "MemTotal:" {
			total, haveTotal = v, true
		} else {
			avail, haveAvailable = v, true
		}
	}
	if e = s.Err(); e != nil {
		return 0, e
	}
	if !haveTotal || total == 0 {
		return 0, errors.New("MemTotal must be present and positive")
	}
	if !haveAvailable {
		return 0, errors.New("MemAvailable is missing")
	}
	if avail > total {
		return 0, errors.New("MemAvailable cannot exceed MemTotal")
	}
	return float64(total-avail) * 100 / float64(total), nil
}
func uptimeSeconds(root string) (uint64, error) {
	a, e := readFirst(root + "/uptime")
	if e != nil {
		return 0, e
	}
	v, e := strconv.ParseFloat(a[0], 64)
	return uint64(v), e
}
