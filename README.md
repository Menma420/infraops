# InfraOps

InfraOps is a small, interface-driven infrastructure operations CLI for Linux administration and deterministic cross-platform simulation. It is designed to be practical to run locally and straightforward to explain in a platform-engineering interview.

## Phase 1 status

Implemented:

- Cobra CLI with validated YAML configuration and inventory.
- Inventory listing, OS filtering, and node inspection.
- Real Linux CPU, memory, disk, and uptime metrics from `/proc` and filesystem statistics.
- Deterministic simulation health adapter using the same collector interface.
- Per-node `mode` overrides with explicit Linux-live and simulation adapter selection.
- Health JSON results with `status` and null unavailable metrics.
- DNS resolution and TCP connectivity diagnostics with context timeouts.
- Unit tests for inventory validation, Linux metric parsing, simulation determinism, and network input validation.

Linux mode only reads local host state. The inventory node name is a reporting label; remote collection is intentionally not implied. Windows entries are inventory metadata until a live PowerShell/WinRM adapter is implemented.

## Quick start

```bash
go mod tidy
go test ./...
go vet ./...
go build ./cmd/infraops
```

From the repository root:

```bash
go run ./cmd/infraops inventory list
go run ./cmd/infraops inventory list --os linux
go run ./cmd/infraops inventory show linux-01
go run ./cmd/infraops health check --all
go run ./cmd/infraops health check --all --format json
go run ./cmd/infraops network dns --host example.com
go run ./cmd/infraops network diagnose --host example.com --port 443
```

Use an alternate config with `--config path/to/infraops.yaml`. Set `mode: simulation` to run deterministic simulated health metrics; simulated results are explicitly marked in table and JSON output.

Linux memory utilization is calculated from `/proc/meminfo` as `(MemTotal - MemAvailable) / MemTotal * 100`. Missing, malformed, non-positive, or inconsistent memory fields produce an unavailable result rather than a misleading zero.

## Architecture

The CLI loads configuration and inventory, selects an injected health collector, and reports results. Adapters do not leak into command parsing: `health.Collector` is the business boundary. Linux collection is read-only and uses standard-library APIs. Simulation checks context cancellation and returns stable values for repeatable tests.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) and [docs/LIMITATIONS.md](docs/LIMITATIONS.md).
