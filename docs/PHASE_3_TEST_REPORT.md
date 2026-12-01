# Phase 3 verification report

This original Phase 3 report is historical: its native runtime evidence predates the Phase 3.1 CPU correction. The Phase 3.1 follow-up below records the new verification separately; do not treat the original CPU samples as sampled utilization.

Verified December 1, 2026 on the Pop!_OS Linux development host in `/home/menma/Downloads/Infraops`. Go 1.27.4 was selected from `/usr/local/go/bin` (the module remains Go 1.22). Phase 1 and Phase 2 behavior was retained; no package installation, service restart, reboot, privileged operation or external notification was performed.

## Required checks: actual results

With `export PATH=/usr/local/go/bin:$PATH`:

```bash
gofmt -w internal/monitoring internal/cli/monitor.go internal/cli/monitor_test.go cmd/infraops-exporter
go test ./...
go vet ./...
go build -o bin/infraops ./cmd/infraops
go build -o bin/infraops-exporter ./cmd/infraops-exporter
git diff --check
```

All exited 0. The full Go test run passed for Linux adapters, simulation adapters, CLI, health, inventory, monitoring, networking and patching; entry-point and base configuration packages have no dedicated tests. The final monitoring/CLI race check (`go test -race ./internal/monitoring ./internal/cli`) also exited 0. No automated test requires Prometheus/Grafana/Alertmanager or a network notification service.

The official standalone Docker Compose v2.39.1 CLI was downloaded into git-ignored `work/phase3/tools/`. This actually executed successfully:

```bash
GRAFANA_ADMIN_PASSWORD=validation-only work/phase3/tools/compose -f docker-compose.yml config --quiet
```

Exit 0, no diagnostics. The value above was only used for config validation; no Grafana instance was launched with it. Docker and Podman engines were not installed, so **Compose container startup, image health checks and Docker volume behavior were not runtime-tested**.

## Automated coverage

- Private Prometheus registration, duplicate registration refusal and pedantic gathering.
- Parsed Prometheus exposition, required metric values/types/labels, actual adapter simulation identity, configured service labels.
- Success followed by failure: no old resource/service series, retained last-success time, health/success zero and failure counter increase.
- Snapshot expiry without a newer cycle: resource suppression and unchanged last-success timestamp.
- Context deadline/cancellation, non-overlapping cycles and a bounded worker pool.
- Preserving successful observations when a different node fails; immutable returned snapshot ownership.
- Correct distinction between a stopped critical service and an unreadable systemd state.
- `/metrics`, `/healthz`, `/status`, expected 200/503/404/405 responses and an independently responsive metrics request while collection is blocked.
- Graceful listener shutdown and cancellation of an in-progress collection.
- Config defaults/validation, unknown YAML fields, enabled/disabled nodes, existing per-node mode resolution, unknown nodes/services, remote targets and forbidden live Windows mode.
- CLI immediate check using the dedicated YAML, CLI status against an HTTP test server, and local firing/resolved webhook payload handling.
- Structural alert-rule/dashboard asset validation. Full PromQL validity is separately checked by promtool.

Timeout tests block on context cancellation rather than sleeping and asserting elapsed wall-clock thresholds. Concurrency tests use explicit channels and atomics. Live APT installation is never involved in monitoring tests.

## Official configuration/rule validators

These commands actually exited 0:

```bash
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool check config monitoring/prometheus/prometheus.yml
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool test rules monitoring/prometheus/rules.test.yml
work/phase3/tools/alertmanager-0.28.1.linux-amd64/amtool check-config monitoring/alertmanager/alertmanager.yml
```

Promtool found one valid rule file with seven alerts. Rule tests verify delayed CPU firing, recovery, and the distinction between collection failure and a successfully observed unhealthy node. Amtool found a valid route and one local webhook receiver. The exporter's actual exposition also passed `promtool check metrics` with exit 0.

## Native stack integration: actual results

Because Docker was unavailable, official Linux amd64 binaries matching the pinned images were downloaded/extracted under `work/phase3/tools`: Prometheus 3.5.0, Alertmanager 0.28.1 and Grafana 12.1.1. This installed nothing into the OS. The first large download stalled and was stopped; a bounded IPv4 retry succeeded. Prometheus/Grafana data, runtime configs, logs and evidence are all git-ignored.

`python3 scripts/monitoring/verify-native.py` exited 0, including a final repeat with CPU-specific firing/resolved webhook assertions. It started unprivileged child processes on loopback and cleaned them up in `finally`. The actual checks were:

1. Exporter started; `/healthz` returned 200/`ok`.
2. `/metrics` passed the official exposition validator and included real local Linux CPU, memory, disk, uptime and cron.service metrics.
3. All three initial node collections succeeded, with Linux `simulated=false` and Windows/lab `simulated=true`.
4. Prometheus became ready, scraped the exporter with `up=1`, and returned actual host metrics in instant queries.
5. All configured rules loaded in `/api/v1/rules`.
6. Grafana became ready with database `ok`; its provisioned dashboard API and HTML page loaded.
7. Grafana's provisioned Prometheus data-source proxy returned actual host memory metrics.
8. A separate headless Chromium check rendered the dashboard's CPU panel and node series. The captured screenshot showed actual Linux and explicit simulation labels across resource/service panels. It used an already installed local Playwright runtime; no frontend/package was added to InfraOps.
9. The deterministic existing Windows simulation CPU (23.5%) exceeded the demo config's 10% threshold and fired InfraOpsHighCPU after its one-minute duration.
10. Alertmanager received that CPU alert and routed a `firing` webhook containing it to `/alerts`.
11. Restarting the normal exporter config restored the 85% CPU threshold. Prometheus removed the firing series, Alertmanager no longer reported the active CPU alert, and `/alerts` received its `resolved` notification.
12. All verification-owned processes shut down. A diagnostic curl attempted after cleanup got connection refused, as expected with the test stack stopped; it was not counted as a running-service verification.

`infraops monitor --help` and a one-shot `monitor check --node linux-01` also exited 0. The one-shot check observed real host data and active `cron.service`. Saved integration evidence is `work/phase3/evidence.json`; logs are under `work/phase3/runtime/`. Runtime samples are excerpts in `MONITORING_EXAMPLES.md`.

## Files created and modified

Modified:

- `.gitignore` (exclude `work/`)
- `README.md`
- `docs/ARCHITECTURE.md`
- `docs/DECISIONS.md`
- `docs/LIMITATIONS.md`
- `go.mod`, `go.sum`
- `internal/cli/root.go` (register monitor command)

Added:

- `cmd/infraops-exporter/main.go`
- `configs/monitoring.yaml`
- `configs/monitoring-demo.yaml`
- `docker-compose.yml`
- `internal/cli/monitor.go`
- `internal/cli/monitor_test.go`
- `internal/monitoring/config.go`
- `internal/monitoring/config_test.go`
- `internal/monitoring/target.go`
- `internal/monitoring/exporter.go`
- `internal/monitoring/exporter_test.go`
- `internal/monitoring/server.go`
- `internal/monitoring/assets_test.go`
- `monitoring/prometheus/prometheus.yml`
- `monitoring/prometheus/rules.yml`
- `monitoring/prometheus/rules.test.yml`
- `monitoring/alertmanager/alertmanager.yml`
- `monitoring/grafana/provisioning/datasources/prometheus.yml`
- `monitoring/grafana/provisioning/dashboards/infraops.yml`
- `monitoring/grafana/dashboards/infraops.json`
- `scripts/monitoring/verify-native.py`
- `scripts/monitoring/native-stack.py`
- `docs/MONITORING.md`
- `docs/MONITORING_EXAMPLES.md`
- `docs/PHASE_3_TEST_REPORT.md`

Direct dependency: `github.com/prometheus/client_golang v1.20.5`. Its supporting modules and exposition test parser appear as indirect requirements in `go.mod` (Prometheus common/client_model/procfs, protobuf, compression/hash/negotiation helpers and a YAML test support dependency). No database dependency was added to the exporter. Grafana uses its normal persistent service data directory.

## Outstanding scope and risks

The original monitoring pipeline, native integration, alert delivery/recovery, required code checks and Compose schema validation passed. Actual container startup remains unverified and is the remaining deployment validation on a Docker-capable Linux host. Original Phase 3 did not implement sampled CPU utilization; Phase 3.1 corrects this as documented in `CPU_SAMPLING.md`. No Windows live monitoring, remote collection, production paging, authentication/TLS, multi-filesystem metrics, application-specific health or config hot reload is claimed. The local webhook deliberately shares the exporter process/failure domain and holds only a bounded in-memory history. See `MONITORING.md` and `LIMITATIONS.md` for operational detail.

Phase 4 was not started. Changes are local for review and have not been committed or pushed.

## Follow-up: persistent startup without Docker

After the user's shell confirmed `docker: command not found`, a standard-library Python lifecycle helper (`native-stack.py`) was added. The all-in-one startup correctly refused occupied port 9105. Inspection confirmed the user already had `./bin/infraops monitor serve` running. The explicit `--external-exporter` option then started only Prometheus, Grafana and Alertmanager. All readiness endpoints and the dashboard API returned HTTP 200; Grafana's data-source proxy query returned exporter `up=1`.

The `stop` command was actually tested: it cleanly shut down the three helper-owned services and left the user's exporter healthy on port 9105. Restart reused the existing native binaries/configs and retained native data. No Docker engine, package, privileged operation or OS service was installed. This helper provides persistent foreground startup, readiness checks, occupied-port protection and process-identity-checked shutdown; it is not a replacement for a production process supervisor.

## Phase 3.1: CPU correction verification (December 1, 2026)

The old single-read, since-boot CPU ratio was replaced by two validated aggregate `/proc/stat` readings with a nominal 250ms context-aware wait. Idle includes iowait; guest/guest_nice are excluded from total to avoid duplicate accounting. A baseline alone, zero delta, decreasing/reset counters, changed layouts, read/parse errors and interrupted sampling produce no CPU percentage. The next call starts a fresh pair. See `CPU_SAMPLING.md` for the line-by-line calculation, deterministic test coverage and limitations.

### Exact commands and actual results

These commands were executed in the repository with `/usr/local/go/bin` first on PATH (Go 1.27.4); every command exited **0**:

```bash
gofmt -w internal/adapters/linux/health.go internal/adapters/linux/health_test.go internal/adapters/linux/cpu.go internal/adapters/linux/cpu_test.go internal/monitoring/exporter.go
go test ./...
go test -race ./internal/monitoring ./internal/cli
go test -race ./internal/adapters/linux
go vet ./...
go build -o bin/infraops ./cmd/infraops
go build -o bin/infraops-exporter ./cmd/infraops-exporter
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool check config monitoring/prometheus/prometheus.yml
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool check rules monitoring/prometheus/rules.yml
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool test rules monitoring/prometheus/rules.test.yml
git diff --check
```

The full test suite passed for Linux/simulation adapters, CLI, health, inventory, monitoring, networking and patching. Both entry points and base configuration have no dedicated test files. Race checks passed for monitoring, CLI and the changed Linux adapter. Vet/build/format/whitespace checks emitted no diagnostics. Promtool validated one configuration with one rule file and seven rules; rule tests reported `SUCCESS`, including the updated CPU annotation expectations.

### Actual rebuilt-binary runtime checks

- `./bin/infraops monitor check --node linux-01` exited 0: live CPU `6.0402684563758395`, `simulated=false`, collection success true, collection duration about 0.258s. Node health was **false**, accurately reflecting memory usage about 90.15% against the configured 90% threshold; a successful collection is not a claim that every resource is healthy.
- `./bin/infraops monitor check --node windows-sim-01` exited 0: CPU `23.5`, `simulated=true`, collection success true.
- An isolated `bin/infraops-exporter` was started on loopback port 19105 using a temporary config and the real mixed inventory, without changing the existing exporter/stack. `/healthz` returned 200. `/metrics` included the new HELP description and Linux CPU `13.333333333333334` with live labels. Windows simulation remained `23.5` and explicitly simulated. Piping the actual HTTP exposition through `promtool check metrics` exited 0.
- A second isolated exporter on port 19106 used a deliberate **1ms** collection timeout. `/healthz` returned 200 (the exporter/cycle was responsive); Linux collection failed with `CPU utilization: context deadline exceeded`, CPU was JSON `null`, and **no Linux CPU series** appeared in `/metrics`. Windows simulation still succeeded at `23.5`, explicitly labelled simulated. Its actual exposition also passed `promtool check metrics`, exit 0.
- Both verification-owned exporter processes received SIGTERM, shut down gracefully and exited 0. No installation, reboot, privileged operation or restart of the user's exporter was performed. Temporary configs were isolated under `/tmp/infraops-cpu-phase31-CDgOma`.

These real-host numbers are runtime observations, not deterministic calculation assertions. Calculation accuracy is established separately using controlled counter pairs, including first-sample/reset/recovery tests. The full Prometheus/Grafana/Alertmanager firing/recovery integration above was **not rerun for Phase 3.1**; it remains historical evidence. Phase 3.1 reran the configuration/rule tests and direct rebuilt-exporter checks only. Existing processes must be explicitly restarted to deploy the rebuilt binary; pre-deployment Prometheus CPU history remains cumulative.

### Exact Phase 3.1 source/document changes

- Added `internal/adapters/linux/cpu.go`, `internal/adapters/linux/cpu_test.go`, `docs/CPU_SAMPLING.md`.
- Modified `internal/adapters/linux/health.go`, `internal/adapters/linux/health_test.go`, `internal/monitoring/exporter.go`.
- Updated CPU descriptions in `monitoring/prometheus/rules.yml`, matching expectations in `monitoring/prometheus/rules.test.yml`, and the scope note in `monitoring/grafana/dashboards/infraops.json`.
- Updated `README.md`, `docs/ARCHITECTURE.md`, `docs/DECISIONS.md`, `docs/LIMITATIONS.md`, `docs/MONITORING.md`, `docs/MONITORING_EXAMPLES.md`, and this report. Old runtime examples are explicitly historical.

No dependencies were added for Phase 3.1. Simulation calculations, memory/disk/uptime calculations, inventory resolution and patch execution were not rewritten. Pre-existing uncommitted Phase 3 work and the user's ZIP were preserved. Changes remain local for review; Phase 4 was not started.
