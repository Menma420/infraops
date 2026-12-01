package monitoring

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
)

type fakeCollector struct {
	simulated bool
	collect   func(context.Context, string) (health.Metrics, error)
}

func (f fakeCollector) Simulated() bool { return f.simulated }
func (f fakeCollector) Collect(ctx context.Context, node string) (health.Metrics, error) {
	return f.collect(ctx, node)
}
func fixture(ctx context.Context, node string) (health.Metrics, error) {
	return (simulation.HealthCollector{}).Collect(ctx, node)
}
func newTestExporter(t *testing.T, c Config, targets []Target) *Exporter {
	t.Helper()
	e, err := NewExporter(c, targets, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return e
}
func simulationTarget() Target {
	return Target{Node: inventory.Node{Name: "windows-sim-01", OS: "windows"}, Mode: "simulation", Collector: simulation.HealthCollector{}, Services: []Service{{Name: "sshd", Critical: true}}}
}
func exposition(t *testing.T, e *Exporter) string {
	t.Helper()
	h, err := e.Handler()
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	var parser expfmt.TextParser
	if _, err := parser.TextToMetricFamilies(strings.NewReader(r.Body.String())); err != nil {
		t.Fatal(err)
	}
	return r.Body.String()
}
func TestRegistrationLabelsAndValues(t *testing.T) {
	live := fakeCollector{collect: func(ctx context.Context, n string) (health.Metrics, error) {
		m, err := fixture(ctx, n)
		m.Simulated = false
		return m, err
	}}
	e := newTestExporter(t, DefaultConfig(), []Target{simulationTarget(), {Node: inventory.Node{Name: "linux-01", OS: "linux"}, Mode: "linux", Collector: live}})
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(e); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(e); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	if err := e.CollectOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Gather(); err != nil {
		t.Fatal(err)
	}
	text := exposition(t, e)
	for _, want := range []string{`infraops_node_cpu_usage_percent{mode="simulation",node="windows-sim-01",os="windows",simulated="true"} 23.5`, `infraops_node_simulated{mode="linux",node="linux-01",os="linux",simulated="false"} 0`, `infraops_service_status{mode="simulation",node="windows-sim-01",os="windows",service="sshd",simulated="true"} 1`, `# TYPE infraops_node_collection_errors_total counter`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s\n%s", want, text)
		}
	}
}
func TestFailureRemovesOldResourceAndServiceMetrics(t *testing.T) {
	fail := false
	target := simulationTarget()
	target.Collector = fakeCollector{simulated: true, collect: func(ctx context.Context, n string) (health.Metrics, error) {
		if fail {
			return health.Metrics{}, errors.New("fixture failure")
		}
		return fixture(ctx, n)
	}}
	e := newTestExporter(t, DefaultConfig(), []Target{target})
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	e.now = func() time.Time { return clock }
	_ = e.CollectOnce(context.Background())
	last := e.Snapshot().Nodes[0].LastSuccess
	fail = true
	clock = clock.Add(time.Second)
	_ = e.CollectOnce(context.Background())
	text := exposition(t, e)
	for _, name := range []string{"infraops_node_cpu_usage_percent{", "infraops_node_memory_usage_percent{", "infraops_node_uptime_seconds{", "infraops_service_status{"} {
		if strings.Contains(text, name) {
			t.Fatal("stale metric", text)
		}
	}
	n := e.Snapshot().Nodes[0]
	if n.Success || n.Healthy || n.Errors != 1 || !n.LastSuccess.Equal(last) || n.Metrics.Error != "fixture failure" {
		t.Fatalf("bad failure snapshot: %+v", n)
	}
	if !strings.Contains(text, `infraops_node_collection_success{mode="simulation",node="windows-sim-01",os="windows",simulated="true"} 0`) {
		t.Fatal(text)
	}
}
func TestStalledCollectionExpiresWithoutFresheningTimestamp(t *testing.T) {
	e := newTestExporter(t, DefaultConfig(), []Target{simulationTarget()})
	now := time.Now()
	e.now = func() time.Time { return now }
	_ = e.CollectOnce(context.Background())
	last := e.Snapshot().Nodes[0].LastSuccess
	now = now.Add(e.freshness() + time.Second)
	text := exposition(t, e)
	if strings.Contains(text, "infraops_node_cpu_usage_percent{") {
		t.Fatal("expired resource exposed")
	}
	if !e.Snapshot().Nodes[0].LastSuccess.Equal(last) {
		t.Fatal("last success moved")
	}
}
func TestTimeoutAndCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	target := simulationTarget()
	target.Collector = fakeCollector{simulated: true, collect: func(ctx context.Context, n string) (health.Metrics, error) {
		started <- struct{}{}
		<-ctx.Done()
		return health.Metrics{}, ctx.Err()
	}}
	cfg := DefaultConfig()
	cfg.Timeout = time.Nanosecond
	e := newTestExporter(t, cfg, []Target{target})
	_ = e.CollectOnce(context.Background())
	if e.Snapshot().Nodes[0].Success || !strings.Contains(e.Snapshot().Nodes[0].Metrics.Error, "deadline") {
		t.Fatal(e.Snapshot())
	}
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.CollectOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestConcurrentCollectionRejectedAndHTTPNotBlocked(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	target := simulationTarget()
	var count atomic.Int32
	target.Collector = fakeCollector{simulated: true, collect: func(ctx context.Context, n string) (health.Metrics, error) {
		count.Add(1)
		close(entered)
		select {
		case <-ctx.Done():
			return health.Metrics{}, ctx.Err()
		case <-release:
			return fixture(ctx, n)
		}
	}}
	e := newTestExporter(t, DefaultConfig(), []Target{target})
	done := make(chan error, 1)
	go func() { done <- e.CollectOnce(context.Background()) }()
	<-entered
	if err := e.CollectOnce(context.Background()); err == nil {
		t.Fatal("overlap accepted")
	}
	_ = exposition(t, e)
	if count.Load() != 1 {
		t.Fatal("duplicate collection")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type fakeService struct {
	running bool
	err     error
}

func (f fakeService) Running(context.Context, string) (bool, error) { return f.running, f.err }
func TestUnhealthyServiceVersusCollectionFailure(t *testing.T) {
	for _, checkErr := range []error{nil, errors.New("systemd unavailable")} {
		target := Target{Node: inventory.Node{Name: "linux", OS: "linux"}, Mode: "linux", Services: []Service{{Name: "cron.service", Critical: true}}, ServiceChecker: fakeService{err: checkErr}, Collector: fakeCollector{collect: func(ctx context.Context, n string) (health.Metrics, error) {
			m, e := fixture(ctx, n)
			m.Simulated = false
			return m, e
		}}}
		e := newTestExporter(t, DefaultConfig(), []Target{target})
		_ = e.CollectOnce(context.Background())
		n := e.Snapshot().Nodes[0]
		if n.Healthy || n.Success != (checkErr == nil) {
			t.Fatal(n)
		}
	}
}
func TestHTTPHealthMetricsAndMethods(t *testing.T) {
	e := newTestExporter(t, DefaultConfig(), []Target{simulationTarget()})
	h, err := e.Handler()
	if err != nil {
		t.Fatal(err)
	}
	check := func(method, path string, want int) {
		t.Helper()
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(method, path, nil))
		if r.Code != want {
			t.Fatalf("%s %s = %d", method, path, r.Code)
		}
	}
	check("GET", "/healthz", 503)
	_ = e.CollectOnce(context.Background())
	check("GET", "/healthz", 200)
	check("GET", "/metrics", 200)
	check("GET", "/status", 200)
	check("POST", "/metrics", 405)
	check("GET", "/missing", 404)
	target := simulationTarget()
	target.Collector = fakeCollector{simulated: true, collect: func(context.Context, string) (health.Metrics, error) { return health.Metrics{}, errors.New("no data") }}
	e = newTestExporter(t, DefaultConfig(), []Target{target})
	h, _ = e.Handler()
	_ = e.CollectOnce(context.Background())
	check("GET", "/healthz", 200)
}
func TestGracefulShutdownCancelsCollection(t *testing.T) {
	started := make(chan struct{})
	target := simulationTarget()
	target.Collector = fakeCollector{simulated: true, collect: func(ctx context.Context, _ string) (health.Metrics, error) {
		close(started)
		<-ctx.Done()
		return health.Metrics{}, ctx.Err()
	}}
	e := newTestExporter(t, DefaultConfig(), []Target{target})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- e.Serve(ctx, listener) }()
	<-started
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if conn, err := net.Dial("tcp", listener.Addr().String()); err == nil {
		conn.Close()
		t.Fatal("listener not closed")
	}
}
func TestWebhookReceiver(t *testing.T) {
	r := &Receiver{}
	for _, body := range []string{`{"status":"firing","alerts":[]}`, `{"status":"resolved","alerts":[]}`} {
		out := httptest.NewRecorder()
		r.ServeHTTP(out, httptest.NewRequest("POST", "/alerts", strings.NewReader(body)))
		if out.Code != http.StatusAccepted {
			t.Fatal(out.Code)
		}
	}
	out := httptest.NewRecorder()
	r.ServeHTTP(out, httptest.NewRequest("GET", "/alerts", nil))
	if !strings.Contains(out.Body.String(), "resolved") {
		t.Fatal(out.Body)
	}
}

func TestWorkerBoundAndPartialFailure(t *testing.T) {
	var active, peak atomic.Int32
	collect := func(ctx context.Context, node string) (health.Metrics, error) {
		current := active.Add(1)
		defer active.Add(-1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		if node == "broken" {
			return health.Metrics{}, errors.New("fixture failure")
		}
		return fixture(ctx, node)
	}
	targets := []Target{}
	for _, name := range []string{"one", "broken", "three"} {
		targets = append(targets, Target{Node: inventory.Node{Name: name, OS: "simulation"}, Mode: "simulation", Collector: fakeCollector{simulated: true, collect: collect}})
	}
	cfg := DefaultConfig()
	cfg.Concurrency = 1
	e := newTestExporter(t, cfg, targets)
	if err := e.CollectOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := e.Snapshot()
	if peak.Load() != 1 || !s.Nodes[0].Success || s.Nodes[1].Success || !s.Nodes[2].Success {
		t.Fatal(s, peak.Load())
	}
	// Returned status snapshots cannot mutate values subsequently served to Prometheus.
	*s.Nodes[0].Metrics.CPUPercent = 99
	if *e.Snapshot().Nodes[0].Metrics.CPUPercent != 23.5 {
		t.Fatal("snapshot ownership leaked")
	}
}
