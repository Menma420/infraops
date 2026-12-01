package linux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func cpuFixture(t *testing.T, line string) cpuCounters {
	t.Helper()
	sample, err := parseCPUCounters(strings.Fields(line))
	if err != nil {
		t.Fatal(err)
	}
	return sample
}

func TestCPUUtilizationControlledDeltas(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		want                float64
	}{
		{"normal", "cpu 100 10 50 800 20 5 5 10 30 2", "cpu 120 10 60 850 30 5 10 15 35 3", 40},
		{"idle including iowait", "cpu 10 0 0 10 10 0 0 0", "cpu 10 0 0 40 30 0 0 0", 0},
		{"fully busy including steal", "cpu 10 0 0 10 0 0 0 0", "cpu 40 10 20 10 0 10 10 20", 100},
		{"guest not double counted", "cpu 100 50 0 100 0 0 0 0 50 25", "cpu 150 50 0 150 0 0 0 0 100 25", 50},
		{"two zero counters then activity", "cpu 0 0 0 0 0 0 0 0", "cpu 3 0 0 1 0 0 0 0", 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := cpuFixture(t, tc.first)
			second := cpuFixture(t, tc.second)
			got, err := cpuUtilization(first, second)
			if err != nil || got != tc.want {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestCPUInvalidSamples(t *testing.T) {
	for _, line := range []string{"", "cpu0 1 2 3 4 5 6 7 8", "cpu 1 2 3 4", "cpu 1 2 3 -4 5 6 7 8", "cpu 1 2 3 bad 5 6 7 8", "cpu 18446744073709551616 0 0 0 0 0 0 0", "cpu 18446744073709551615 1 0 0 0 0 0 0", "cpu 1 2 3 4 5 6 7 8 bad", "cpu 1 2 3 4 5 6 7 8 9 10 11"} {
		if _, err := parseCPUCounters(strings.Fields(line)); err == nil {
			t.Fatalf("accepted %q", line)
		}
	}
}

func TestCPUInsufficientHistoryZeroDeltaAndCounterReset(t *testing.T) {
	first := cpuFixture(t, "cpu 100 0 20 200 10 0 0 0 20 0")
	if _, err := cpuUtilization(cpuCounters{}, first); err == nil {
		t.Fatal("one sample produced a value")
	}
	if _, err := cpuUtilization(first, first); err == nil {
		t.Fatal("zero delta produced a value")
	}
	for _, line := range []string{
		"cpu 1 0 1 2 0 0 0 0 0 0",        // reboot/reset
		"cpu 99 0 30 300 10 0 0 0 21 0",  // user decreased despite total growing
		"cpu 110 0 30 300 9 0 0 0 21 0",  // iowait decreased (possible on Linux)
		"cpu 110 0 30 300 10 0 0 0 19 0", // even ignored guest counters may not decrease
		"cpu 110 0 30 300 10 0 0 0",      // changed counter layout
	} {
		if _, err := cpuUtilization(first, cpuFixture(t, line)); err == nil {
			t.Fatalf("accepted reset/layout change %q", line)
		}
	}
}

func TestCPUFirstCollectionWaitsForValidSecondSample(t *testing.T) {
	first := cpuFixture(t, "cpu 100 0 0 100 0 0 0 0")
	second := cpuFixture(t, "cpu 130 0 0 170 0 0 0 0")
	baselineRead, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	c := HealthCollector{readCPU: func(context.Context, string) (cpuCounters, error) {
		if reads.Add(1) == 1 {
			return first, nil
		}
		return second, nil
	}, waitCPU: func(ctx context.Context, interval time.Duration) error {
		if interval != 250*time.Millisecond {
			t.Errorf("wrong sample interval: %s", interval)
		}
		close(baselineRead)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}}
	type result struct {
		value float64
		err   error
	}
	done := make(chan result, 1)
	go func() { v, err := c.cpuPercent(context.Background()); done <- result{v, err} }()
	<-baselineRead
	if reads.Load() != 1 {
		t.Fatal("second read occurred before sample interval")
	}
	select {
	case got := <-done:
		t.Fatalf("published a percentage from one sample: %+v", got)
	default:
	}
	close(release)
	got := <-done
	if got.err != nil || got.value != 30 || reads.Load() != 2 {
		t.Fatal(got, reads.Load())
	}
}

func TestCPUCancelledOrTimedOutSamplingReturnsNoPercentage(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if timeout {
			cancel()
			ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}
		calls := 0
		c := HealthCollector{readCPU: func(context.Context, string) (cpuCounters, error) {
			calls++
			return cpuFixture(t, "cpu 1 0 0 1 0 0 0 0"), nil
		}, waitCPU: func(ctx context.Context, _ time.Duration) error { cancel(); return waitCPUSample(ctx, time.Hour) }}
		m, err := c.Collect(ctx, "test")
		cancel()
		want := context.Canceled
		if timeout {
			want = context.DeadlineExceeded
		}
		if !errors.Is(err, want) || m.CPUPercent != nil {
			t.Fatalf("CPU fabricated on cancellation: %+v %v", m, err)
		}
		if (!timeout && calls != 1) || (timeout && calls != 0) {
			t.Fatalf("unexpected reads: %d", calls)
		}
	}
	// Deadline/cancellation of the real wait must not wait for its timer to elapse.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitCPUSample(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCPUTimeoutDuringSampleWaitAndCancellationAfterSecondRead(t *testing.T) {
	reads := 0
	c := HealthCollector{readCPU: func(context.Context, string) (cpuCounters, error) {
		reads++
		return cpuFixture(t, "cpu 10 0 0 10 0 0 0 0"), nil
	}, waitCPU: func(ctx context.Context, _ time.Duration) error { return context.DeadlineExceeded }}
	m, err := c.Collect(context.Background(), "test")
	if !errors.Is(err, context.DeadlineExceeded) || reads != 1 || m.CPUPercent != nil || m.Status != "unavailable" {
		t.Fatalf("timeout while sampling: %+v %v reads=%d", m, err, reads)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reads = 0
	c.waitCPU = func(context.Context, time.Duration) error { return nil }
	c.readCPU = func(context.Context, string) (cpuCounters, error) {
		reads++
		if reads == 2 {
			cancel()
			return cpuFixture(t, "cpu 20 0 0 20 0 0 0 0"), nil
		}
		return cpuFixture(t, "cpu 10 0 0 10 0 0 0 0"), nil
	}
	m, err = c.Collect(ctx, "test")
	if !errors.Is(err, context.Canceled) || m.CPUPercent != nil || reads != 2 {
		t.Fatalf("cancelled measurement published: %+v %v", m, err)
	}
}

func TestCPUReadFailureAndResetDoNotPoisonNextCollection(t *testing.T) {
	lines := []string{"cpu 100 0 0 100 0 0 0 0", "cpu 1 0 0 1 0 0 0 0", "cpu 2 0 0 2 0 0 0 0", "cpu 6 0 0 8 0 0 0 0"}
	i := 0
	c := HealthCollector{readCPU: func(context.Context, string) (cpuCounters, error) { s := cpuFixture(t, lines[i]); i++; return s, nil }, waitCPU: func(context.Context, time.Duration) error { return nil }}
	if _, err := c.cpuPercent(context.Background()); err == nil {
		t.Fatal("counter reset accepted")
	}
	if value, err := c.cpuPercent(context.Background()); err != nil || value != 40 {
		t.Fatalf("fresh pair failed to recover: %v %v", value, err)
	}
	for _, failAt := range []int{1, 2} {
		calls := 0
		c.readCPU = func(context.Context, string) (cpuCounters, error) {
			calls++
			if calls == failAt {
				return cpuCounters{}, os.ErrPermission
			}
			return cpuFixture(t, "cpu 1 0 0 1 0 0 0 0"), nil
		}
		m, err := c.Collect(context.Background(), "test")
		if !errors.Is(err, os.ErrPermission) || m.CPUPercent != nil || m.Status != "unavailable" {
			t.Fatal(m, err)
		}
	}
}

func TestReadCPUStatFixturesAndMissingFile(t *testing.T) {
	root := t.TempDir()
	if _, err := readCPUCounters(context.Background(), root); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte("cpu 10 1 2 20 3 4 5 6 7 8\ncpu0 1 2 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := readCPUCounters(context.Background(), root)
	if err != nil || s.total != 51 || s.idle != 23 {
		t.Fatal(s, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readCPUCounters(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte("cpu not valid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCPUCounters(context.Background(), root); err == nil {
		t.Fatal("malformed file accepted")
	}
}

func TestCPUSamplingHasNoSharedMutableBaseline(t *testing.T) {
	c := HealthCollector{readCPU: func(ctx context.Context, root string) (cpuCounters, error) {
		return cpuFixture(t, "cpu 10 0 0 10 0 0 0 0"), nil
	}, waitCPU: func(context.Context, time.Duration) error { return nil }}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.cpuPercent(context.Background()); err == nil {
				t.Error("zero delta accepted")
			}
		}()
	}
	wg.Wait()
}
