package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Notification struct {
	Status string            `json:"status"`
	Alerts []json.RawMessage `json:"alerts"`
}
type Receiver struct {
	mu     sync.Mutex
	events []Notification
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case http.MethodPost:
		var notification Notification
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 256<<10)).Decode(&notification); err != nil || (notification.Status != "firing" && notification.Status != "resolved") {
			http.Error(w, "invalid alert webhook", http.StatusBadRequest)
			return
		}
		r.mu.Lock()
		r.events = append(r.events, notification)
		if len(r.events) > 20 {
			r.events = r.events[len(r.events)-20:]
		}
		r.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	case http.MethodGet:
		r.mu.Lock()
		defer r.mu.Unlock()
		_ = json.NewEncoder(w).Encode(r.events)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
func (e *Exporter) Handler() (http.Handler, error) {
	reg := prometheus.NewRegistry()
	if err := reg.Register(e); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		s := e.snapshot.Load()
		if s.CompletedAt.IsZero() || e.now().Sub(s.CompletedAt) > e.freshness() {
			http.Error(w, "collector starting or stalled", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(e.Snapshot())
	})
	// Local demonstration receiver only: bounded, in-memory; no external credentials.
	mux.Handle("/alerts", &Receiver{events: []Notification{}})
	return mux, nil
}

// Serve accepts a caller-owned listener to make startup, shutdown and tests deterministic.
func (e *Exporter) Serve(ctx context.Context, listener net.Listener) error {
	handler, err := e.Handler()
	if err != nil {
		listener.Close()
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	collectDone := make(chan struct{})
	go func() { defer close(collectDone); e.Run(ctx) }()
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	select {
	case err = <-serveDone:
		cancel()
	case <-ctx.Done():
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = server.Shutdown(shutdownCtx)
		shutdownCancel()
		if err != nil {
			_ = server.Close()
		}
		serveErr := <-serveDone
		if !errors.Is(serveErr, http.ErrServerClosed) {
			err = errors.Join(err, serveErr)
		}
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	cancel()
	<-collectDone
	return err
}
