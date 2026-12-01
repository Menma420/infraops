# InfraOps

InfraOps is a small, interface-driven infrastructure operations CLI for Linux administration and deterministic cross-platform simulation. It is designed to be practical to run locally and straightforward to explain in a platform-engineering interview.

## Phase 1 status

Implemented:

- Cobra CLI with validated YAML configuration and inventory.
- Inventory listing, OS filtering, and node inspection.
- Real Linux CPU, memory, disk, and uptime metrics from `/proc` and filesystem statistics.
- Linux CPU utilization now uses two validated `/proc/stat` samples nominally 250ms apart, including on one-shot checks. Idle includes iowait; guest time is not double-counted. Invalid, reset, unchanged, or interrupted sample pairs produce no CPU percentage.
- Deterministic simulation health adapter using the same collector interface.
- Per-node `mode` overrides with explicit Linux-live and simulation adapter selection.
- Health JSON results with `status` and null unavailable metrics.
- DNS resolution and TCP connectivity diagnostics with context timeouts.
- Unit tests for inventory validation, Linux metric parsing, simulation determinism, and network input validation.

Phase 1 health inspection reads local host state. Phase 2 live patching is restricted to inventory nodes whose host is `localhost`, `127.0.0.1`, `::1`, or the exact local hostname. Windows and lab patch operations use explicit simulation adapters; Windows live patch management is not implemented.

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

## Phase 2: OS patch management

Supported live targets are local Debian/Ubuntu-based Linux systems with `apt-get` and `dpkg-query` (including Pop!_OS). Node `mode` overrides and global fallback follow the existing inventory rules. There is no remote SSH execution, Windows live patching, automatic privilege elevation, or automatic reboot.

Build and run from this directory with Go 1.22 or newer:

```bash
go build -o bin/infraops ./cmd/infraops
./bin/infraops --config configs/patching.yaml patch check --node linux-01
./bin/infraops --config configs/patching.yaml patch plan --node linux-01
./bin/infraops patch plan --node windows-sim-01
./bin/infraops patch check --node lab-sim-01 --scenario no-updates
./bin/infraops patch history --node linux-01 --format json
```

`check` runs `apt-get --simulate --no-remove upgrade` against the existing package cache and reports installed/candidate versions. It lists upgrades eligible under APT's conservative upgrade policy; held-back updates remain visible in raw command output in JSON/audit history. It never runs `apt-get update`. Cache freshness is the operator's responsibility. Security is `true` only when the candidate's APT origin identifies an Ubuntu/Debian `*-security` suite; otherwise it is `null`/`unknown`, not a claim that the update is non-security.

`plan` additionally simulates installing the exact selected candidate versions. Both commands are read-only with respect to package state; they do write local audit records. Plans requiring removals, new dependencies, or unselected/version-changed updates are refused. This release does not perform distribution upgrades, repair broken packages, override holds, or select individual packages.

An installation requires **both** `--apply` and a terminal prompt. The operator must type the exact phrase `apply NODE` after viewing the selected versions. Piped input is rejected and there is no `--yes` bypass. The CLI uses the same confirmation for simulations:

```bash
# Simulation only; no OS commands execute:
./bin/infraops patch apply --node windows-sim-01 --apply
# Type: apply windows-sim-01

# Deterministic partial failure (returns exit 1; records the first simulated update):
./bin/infraops patch apply --node lab-sim-01 --apply --scenario failure
# Type: apply lab-sim-01
```

For a real maintenance window, the operator must explicitly start InfraOps with root permissions. For example, the following is an installation command, not a development/test command:

```bash
sudo ./bin/infraops --config configs/patching.yaml patch apply --node linux-01 --apply
# Review the plan, then type: apply linux-01
```

InfraOps itself never executes `sudo`. APT retains its normal signature checks and package locks. After the human approves, InfraOps reruns the version-pinned simulation and refuses a changed plan, then invokes APT noninteractively with the approved versions and removal protection. APT's internal `--assume-yes` is reachable only after these CLI authorization gates. Use a maintenance window and appropriate backups: package maintainer scripts can restart services; timeouts/cancellation can interrupt dpkg and require manual recovery. Postchecks report observations, not a rollback or a guarantee that all applications are healthy.

`timeout` applies separately to each command/health check. The original five-second default is retained; `configs/patching.yaml` demonstrates two minutes for APT. Increase it deliberately within the configured five-minute maximum for your environment. SIGINT/SIGTERM cancel the operation and its command process group. After an attempted install, bounded read-only package verification, post-health, and reboot observation use a fresh context so partial changes are still recorded after cancellation.

### Workflow and audit storage

`internal/patching` defines the adapter/executor interfaces and the shared workflow. The Linux adapter executes APT and verifies candidate versions with `dpkg-query`; the deterministic simulation adapter executes no subprocesses. Both reuse Phase 1 health collectors. The workflow records pre-health, discovered updates, the dry-run plan, approval, execution results, post-health, and `/var/run/reboot-required` (simulation uses its own state). Updated packages mean versions observed fully installed after the attempt; failed attempts can have a nonempty updated list.

Records contain an operation ID, node/mode/simulation label, UTC timestamps, stage/status, selected and updated versions, command argument arrays, stdout/stderr, exit codes, error details, health snapshots, and nullable reboot state. `--format json` emits one machine-readable record, including on failure; history emits an array. Errors also go to stderr and the process exits nonzero. `no_updates` means discovery succeeded with an empty selection; `cancelled` means the user declined; `failed` preserves the last stage and any partial results.

The optional `patch_history_path` defaults to `patch-history/`, relative to the working directory. New directories use mode 0700, files 0600. Save uses a temporary file, file sync, atomic rename, and directory sync. An approved plan must be saved before installation; a save failure blocks it. A nonblocking lock prevents overlapping applications sharing that directory. Existing APT locks still arbitrate other package tools.

History is kept indefinitely: there is no rotation, remote backup, encryption, or tamper-proof storage. Command output has no size cap. Use a consistent execution identity and audit path; records created as root require permissions to read. Back up/archive old records manually. An interrupted process may leave a `running` record with no completion timestamp; inspect host state and reconcile it manually. Filesystem failure after installation can leave only the earlier approved record, and the CLI reports that failure. Audit records and binaries are git-ignored.

See [docs/PATCH_EXAMPLES.md](docs/PATCH_EXAMPLES.md) for captured CLI output and [docs/TEST_REPORT.md](docs/TEST_REPORT.md) for verification details.

## Phase 3: monitoring, metrics and alerting

InfraOps now provides a host-native monitoring exporter using its existing Linux/simulation health adapters, a Prometheus scrape/alert configuration, a provisioned Grafana dashboard and Alertmanager's local webhook demonstration. No remote or Windows live collection is implied. Simulation labels are visible on metrics, charts and alerts.

```bash
go build -o bin/infraops ./cmd/infraops
go build -o bin/infraops-exporter ./cmd/infraops-exporter
./bin/infraops monitor check --node linux-01
./bin/infraops monitor serve
# Or independently: ./bin/infraops-exporter --config configs/monitoring.yaml
```

In another terminal, run from the repository root:

```bash
export GRAFANA_ADMIN_PASSWORD="$(openssl rand -hex 24)"
docker compose config --quiet
docker compose up -d
./bin/infraops monitor status
curl -fsS http://127.0.0.1:9105/healthz
# Stop containers with docker compose down; stop the exporter with Ctrl+C.
```

Local URLs: exporter `127.0.0.1:9105/metrics`, Prometheus `127.0.0.1:9090`, Grafana `127.0.0.1:3000/d/infraops-overview/infraops`, Alertmanager `127.0.0.1:9093`. Monitoring config is `configs/monitoring.yaml`; default interval/timeout are 15s/5s and thresholds are CPU 85%, memory/disk 90%. Configured service checks use read-only systemd queries. Failed/expired collections remove resource samples and expose explicit collection failure without advancing the previous successful timestamp.

Phase 3.1 corrects `infraops_node_cpu_usage_percent` to sampled utilization: `(total_delta - idle_delta) / total_delta * 100`, using a fresh pair inside each collection. The first reading is only a baseline; the call waits for a second reading within its context deadline. The nominal 250ms window is distinct from the 15s collection cadence, so bursts between windows can be missed. Existing exporter processes must be restarted after rebuilding; historical Prometheus data from before this change retains the old cumulative semantics. See [the CPU calculation and edge cases](docs/CPU_SAMPLING.md).

The Linux Compose workflow runs only Prometheus/Grafana/Alertmanager containers with host networking, loopback listeners and persistent named volumes; the exporter observes the real host directly. No Docker socket or privileged host mounts are used. On this development host Docker was unavailable: Compose syntax was validated, and the complete pipeline was tested with pinned native binaries instead, including browser-rendered Grafana data and firing/resolved webhook delivery. Container execution remains unverified.

On this machine, the downloaded native tools can also keep the stack running without Docker: `python3 scripts/monitoring/native-stack.py run`. Open Grafana at `http://127.0.0.1:3000/d/infraops-overview/infraops`. Ctrl+C stops all services; `python3 scripts/monitoring/native-stack.py stop` also stops this helper's stack from another terminal. Do not run a separate exporter alongside it.

If `infraops monitor serve` is already running, use `python3 scripts/monitoring/native-stack.py run --external-exporter` to reuse it. Stopping this helper then leaves that existing exporter running.

See [monitoring operations](docs/MONITORING.md), [captured examples](docs/MONITORING_EXAMPLES.md), and the [Phase 3 test report](docs/PHASE_3_TEST_REPORT.md).

## Phase 4: configuration management

`config` adds local desired-state inspection, drift planning, approved application, verification and persistent resource-level audit history. It reuses inventory modes (`linux` for live local Linux, `simulation` for deterministic Windows/lab), the Phase 2 executor/APT parser/atomic audit writer, and Phase 3 post-change health collection. It does not implement remote administration or real Windows configuration.

```bash
./bin/infraops config validate --file configs/desired-state.yaml
./bin/infraops config inspect --node linux-01
./bin/infraops config plan --node linux-01
./bin/infraops config apply --node windows-sim-01 --apply
./bin/infraops config apply --node lab-sim-01 --apply --scenario failure
./bin/infraops config history --format json
```

Without `--apply`, application is refused. Live changes additionally require an interactive terminal and the exact phrase `apply NODE`; piped approval and unattended bypasses are rejected. Simulation requires the flag but no terminal and executes no administrative commands. No real Linux installation, service change or file modification was performed during development: mutation tests use fakes/private temporary files, and CLI apply demonstrations are explicitly simulated.

Supported resources are missing APT packages (`present` only), declared systemd `.service` running/stopped and enabled/disabled states, and non-secret direct `.conf` files under `/etc/infraops` (64KiB maximum). The parent must already exist. Package plans refuse removals, upgrades and implicit dependencies; install candidates are pinned and rechecked after approval. File writes reject symlinks/hard links, use exclusive private backups and atomic replacement, and attempt rollback on immediate verification failure. Checksums rather than file contents appear in plans and audit records.

Configuration history defaults to `config-history/` (`config_history_path` or `--history-path`), separate from patch history. Audit files are local, mutable and retained indefinitely; back them up and manage retention manually. Planning/inspection write audit records but do not change managed resources. The existing runtime timeout applies per operation; choose `--config configs/patching.yaml` deliberately if APT simulation needs more than five seconds. Post-change monitoring configuration is optional for planning and selected with `--monitoring-config` on apply; health failure after mutation is reported without hiding completed changes.

See [configuration architecture, safety and CLI reference](docs/CONFIGURATION.md), [the Phase 4 walkthrough](docs/PHASE_4_WALKTHROUGH.md), and [actual verification results](docs/PHASE_4_TEST_REPORT.md). Phase 5 is not implemented.
