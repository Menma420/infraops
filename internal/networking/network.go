package networking

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Host      string        `json:"host"`
	Address   string        `json:"address,omitempty"`
	Port      int           `json:"port,omitempty"`
	Reachable bool          `json:"reachable"`
	Duration  time.Duration `json:"duration"`
	Error     string        `json:"error,omitempty"`
}

func Resolve(ctx context.Context, host string) (Result, error) {
	if strings.TrimSpace(host) == "" {
		return Result{}, fmt.Errorf("host is required")
	}
	start := time.Now()
	a, e := net.DefaultResolver.LookupHost(ctx, host)
	r := Result{Host: host, Duration: time.Since(start)}
	if e != nil {
		return r, fmt.Errorf("resolve %q: %w", host, e)
	}
	r.Address = a[0]
	return r, nil
}
func Connect(ctx context.Context, host string, port int) (Result, error) {
	if port < 1 || port > 65535 {
		return Result{}, fmt.Errorf("port must be between 1 and 65535")
	}
	r := Result{Host: host, Port: port}
	start := time.Now()
	dialer := net.Dialer{}
	c, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	r.Duration = time.Since(start)
	if e != nil {
		r.Error = e.Error()
		return r, fmt.Errorf("connect %s:%d: %w", host, port, e)
	}
	r.Reachable = true
	r.Address = c.RemoteAddr().String()
	_ = c.Close()
	return r, nil
}
