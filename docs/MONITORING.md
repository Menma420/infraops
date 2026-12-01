# Phase 3 monitoring operations

## Architecture and scope

The host process (`infraops monitor serve` or the standalone `infraops-exporter`) resolves the existing inventory modes and invokes the existing `health.Collector` implementations. A bounded worker pool performs one collection cycle at a time. HTTP handlers read an immutable snapshot from an atomic pointer; scraping never invokes the health adapters or waits on a collection lock.

Prometheus scrapes the exporter, Grafana queries Prometheus, and Prometheus sends alerts to Alertmanager. Alertmanager groups/routes firing and resolved notifications to the exporter's local demonstration webhook. The three infrastructure services can run in Docker Compose; the exporter runs directly on the Linux host. The supported Compose workflow uses Linux host networking with each listener bound to loopback, named data volumes and read-only configuration mounts. There is no Docker socket, privileged container, host filesystem mount, or container-metric/host-metric substitution.

Live nodes are this local Linux host only (`localhost`, loopback IP, or exact hostname). Unknown/remote live targets fail startup. Windows and lab nodes use explicit deterministic simulation through the existing adapter. Simulation does not contact those hosts or run service subprocesses. An adapter/mode mismatch is an error, never a reason to choose simulation automatically.

This reuses the existing health adapter. Phase 3.1 corrects Linux CPU to a counter delta from two valid aggregate `/proc/stat` readings nominally 250ms apart. Each invocation obtains its own fresh pair, so one-shot health/patch checks and the first exporter cycle also measure an interval. No percentage is available after the baseline alone. Idle includes iowait, total excludes guest counters already included in user/nice, and steal counts as non-idle. Invalid/missing data, counter/layout resets, zero total delta and cancellation/timeouts fail collection without publishing a CPU value. A subsequent call starts a new pair; there is no retained baseline or cumulative fallback. See `CPU_SAMPLING.md` for the line-by-line explanation and tests. Memory and disk remain unchanged: MemAvailable-based usage and root filesystem `/` utilization. Neither simulated Windows monitoring nor a local Linux label establishes remote reachability.

## Build, startup and shutdown

Use Go 1.22 or later. On the development host, select its installed newer Go first (`export PATH=/usr/local/go/bin:$PATH`), because `/usr/bin/go` is 1.18.

```bash
go build -o bin/infraops ./cmd/infraops
go build -o bin/infraops-exporter ./cmd/infraops-exporter

# Terminal 1, from the repository root:
./bin/infraops monitor serve
# Equivalent independently runnable long-lived process:
./bin/infraops-exporter --config configs/monitoring.yaml
```

Use only one exporter on port 9105. SIGINT (Ctrl+C) or SIGTERM cancels collection, closes the listener and gracefully drains HTTP requests with a five-second shutdown budget. Built-in collectors honor cancellation. Resource reads are local synchronous filesystem operations; collection timeout cannot forcibly interrupt an arbitrary blocking filesystem/kernel call or an injected adapter that violates the context contract.

```bash
# Terminal 2: create a local admin secret without committing or printing it.
export GRAFANA_ADMIN_PASSWORD="$(openssl rand -hex 24)"
docker compose config --quiet
docker compose up -d
docker compose ps

# Inspection; dedicated monitoring config is separate from Phase 1/2 --config:
./bin/infraops monitor status
./bin/infraops monitor check --node linux-01
./bin/infraops monitor check --node windows-sim-01
./bin/infraops monitor --help

# Stop containers, retaining data volumes; also Ctrl+C the host exporter.
docker compose down
```

Ports/URLs: exporter `http://127.0.0.1:9105`, Prometheus `http://127.0.0.1:9090`, Alertmanager `http://127.0.0.1:9093`, Grafana `http://127.0.0.1:3000/d/infraops-overview/infraops`. Prometheus retains seven days of samples; Grafana and Alertmanager use their own named volumes. `down` preserves volumes. Volume deletion is deliberately not part of normal shutdown.

Images are pinned to Prometheus 3.5.0, Alertmanager 0.28.1 and Grafana 12.1.1, matching the native binaries used for integration testing. These are reproducible demo pins, not a claim about the latest or security-supported releases. Grafana permits anonymous Viewer access locally, disables basic login and self-signup, and requires a local admin password environment variable when starting Compose. This is not a network-hardened deployment. Host networking is the documented Linux workflow, not a tested Windows/Docker Desktop workflow.

## Configuration

`configs/monitoring.yaml` has independent, validated monitoring settings. Relative paths are relative to the working directory; run from the repository root. `--monitoring-config FILE` selects this YAML in Cobra commands; the standalone binary uses `--config FILE`.

Defaults: listen IP `127.0.0.1`, port `9105`, collection interval `15s`, per-node timeout `5s`, concurrency `4`, inventory `configs/inventory.yaml`, default mode `linux`, CPU/memory/disk thresholds `85/90/90` percent. Each inventory node may override mode using its existing `mode` field. Unknown YAML keys, unknown configured nodes, remote live targets, unsupported mode combinations, invalid service names and unknown simulation services are startup errors.

Interval must be 1s..1h; timeout is positive and no greater than interval; workers are 1..64; thresholds are finite, greater than zero and no greater than 100; port is 1..65535; listen address must be an IP. Node settings can set `enabled: false`; all other inventory nodes are enabled by default. At least one target is required. Empty service lists disable service monitoring for that node.

The supplied config watches `cron.service` on Linux and the existing `sshd`/`cron` fixtures on simulation nodes. Adjust the live service list for your host. Monitoring runs read-only `systemctl show` with argument arrays and its node context. A known stopped/not-found service has status 0; inability to query systemd causes collection failure rather than reporting a stopped service. Critical stopped services make node health 0. Service execution is distinct from the Phase 1 inspection helper, whose permissive error behavior was not changed.

Restart the exporter after config changes; there is no automatic config reload. Prometheus lifecycle reload is available on loopback if its config changes. Thresholds are exported alongside metrics, so editing exporter YAML does not require rewriting PromQL alert expressions.

## Metrics and HTTP semantics

Node metrics share `node`, `os`, `mode`, `simulated` labels. `simulated` is the literal string `true` or `false` determined from the actual selected adapter. Service metrics add `service` from the fixed configuration list. No timestamps, error strings, operation IDs or package names are labels.

Required gauges:

- `infraops_node_cpu_usage_percent`: sampled aggregate CPU utilization, 0..100, from a fresh pair of Linux counters nominally 250ms apart. Explicit simulation retains its deterministic fixture value. No CPU series is published if measurement fails.
- `infraops_node_memory_usage_percent`: existing memory calculation, 0..100.
- `infraops_node_disk_usage_percent`: existing root filesystem utilization, 0..100.
- `infraops_node_uptime_seconds`: existing uptime in seconds.
- `infraops_node_health_status`: 1 only when collection succeeds, resource values are below the configured thresholds, and critical services are active. A failed collection is 0, separately identified by collection success.
- `infraops_node_simulated`: 1 for simulation, 0 for live.
- `infraops_node_collection_success`: 1 for a successful fresh observation, otherwise 0.
- `infraops_node_last_collection_timestamp_seconds`: timestamp of the last successful observation, unchanged on failure; 0 before first success.
- `infraops_service_status`: 1 active, 0 stopped/not-found, for configured services after a successful cycle.

Additional gauges: `infraops_service_critical`, `infraops_node_collection_duration_seconds`, `infraops_node_cpu_threshold_percent`, `infraops_node_memory_threshold_percent`, `infraops_node_disk_threshold_percent`, `infraops_node_freshness_limit_seconds`. `infraops_node_collection_errors_total` is a counter of failed attempts; it resets on exporter restart.

After a node failure, CPU/memory/disk/uptime/service samples are omitted immediately. The previous successful timestamp is retained, but no old resource sample is exposed as a fresh success. Other nodes retain their own new successful observations. If a cycle stalls, snapshot age expires after `interval + ceil(enabled_nodes / concurrency) * timeout + 1s`; scrapes then suppress resources and report failure even before the next snapshot is published. Status output also marks expired observations unavailable. Prometheus retains historical samples, so range charts legitimately show past data after failure; instant queries omit unavailable resource series following the next scrape.

- `GET /metrics`: 200 with valid Prometheus exposition even if individual nodes fail; a registry error yields 500. No host collection occurs on the request path.
- `GET /healthz`: 503 while starting or if the collection loop is stale; 200 once cycles run, including when individual nodes fail. Inspect collection metrics, not this process-level check, for node problems.
- `GET /status`: 200 JSON snapshot with node-specific error details and nullable failed metrics. `monitor status` fetches it; `monitor check` creates a separate immediate one-shot check, returns JSON, and exits nonzero on failure.
- `POST /alerts`: local Alertmanager demo receiver; accepts a bounded valid firing/resolved payload with 202, invalid input 400, unsupported methods 405. `GET /alerts` lists the last 20 notifications held in memory. Notifications reset on restart; they are not an audit log or external paging service.

## Alert rules and dashboard

`monitoring/prometheus/rules.yml` contains seven alerts:

- High CPU, memory and disk compare utilization against the corresponding exported thresholds for one minute. Disk is critical; CPU/memory are warnings.
- NodeUnhealthy requires health=0 **and** collection_success=1 for one minute.
- CollectionFailed requires collection_success=0 for 30 seconds.
- ExporterUnavailable requires Prometheus `up{job="infraops"}=0` for 30 seconds; it identifies the exporter instance rather than pretending to identify an affected host.
- CriticalServiceUnavailable requires service_status=0 and service_critical=1 for 30 seconds.

All rules include severity, summary and troubleshooting descriptions. Node-level alerts preserve node/mode/simulation labels. Alertmanager groups by alert name, node and simulated status, waits five seconds, groups changes over ten seconds and repeats after one hour. A critical-severity subroute uses the same local webhook receiver. Both firing and resolved notifications are enabled. Replace/add receivers with credential references managed outside Git to introduce email or chat integrations later; none are currently configured.

Grafana provisions an InfraOps Prometheus data source and a nine-panel dashboard (scope note plus eight panels): CPU, memory, disk, uptime, node health, collection success, services and active alerts. Legends expose mode/simulation, and variables filter node/simulation. Active alerts include exporter-level alerts without a node label. Colored panel reference thresholds mirror shipped defaults; actual alert thresholds follow exporter config. Empty active alerts are normal after recovery, not a dashboard error.

The CPU collection window is nominally 250ms, not the full collection interval. Scheduling/read overhead can lengthen it, and bursts between windows can be missed. Kernel tick quantization and CPU hotplug can affect readings. Linux documents that iowait can decrease; such a pair is rejected, not clamped. A timeout shorter than the sample window normally fails live collection. `/proc` reads remain synchronous, so context checks cannot interrupt a blocking kernel filesystem operation. The first cycle has the sampling latency but does not publish a fabricated warm-up value. After deploying/restarting the rebuilt exporter, earlier stored CPU samples are still cumulative historical values; use post-deployment time ranges for sampled-utilization comparisons.

## Queries and controlled alert exercise

```bash
curl -fsS http://127.0.0.1:9105/healthz
curl -fsS http://127.0.0.1:9105/metrics
curl -fsSG http://127.0.0.1:9090/api/v1/query \
  --data-urlencode 'query=infraops_node_memory_usage_percent{simulated="false"}'
curl -fsSG http://127.0.0.1:9090/api/v1/query \
  --data-urlencode 'query=infraops_node_collection_success'
curl -fsS http://127.0.0.1:9093/api/v2/alerts
curl -fsS http://127.0.0.1:9105/alerts
```

Keep Prometheus/Grafana/Alertmanager running. Stop the normal exporter with Ctrl+C and start `./bin/infraops-exporter --config configs/monitoring-demo.yaml`. This enables only the existing Windows simulation node, whose CPU is deterministically 23.5%, and sets its CPU threshold to 10%. It performs no load generation or OS changes. Allow the one-minute `for` plus scrape/evaluation/grouping time (roughly 70–90 seconds). Inspect the InfraOpsHighCPU alert in Prometheus, Alertmanager and `/alerts`. Stop the fixture exporter and restart the normal config (CPU threshold 85%) to recover. Allow roughly 15–30 seconds for the resolved webhook. Labels remain explicitly simulated throughout. Short exporter restart gaps may briefly set `up=0`; the 30-second alert duration avoids alerting for normal fast restarts.

## Validation without Docker

For a persistent stack on this machine using the already-downloaded binaries:

```bash
python3 scripts/monitoring/native-stack.py run
# Leave this terminal open. Ctrl+C stops all four services.
# If monitor serve is already running in another terminal, reuse it instead:
python3 scripts/monitoring/native-stack.py run --external-exporter
# Or, from another terminal:
python3 scripts/monitoring/native-stack.py stop
```

By default, this helper starts the exporter, Prometheus, Grafana and Alertmanager together. With `--external-exporter`, it verifies and reuses InfraOps on port 9105, starts only the three other services and leaves that existing exporter running on shutdown. It refuses other occupied ports and duplicate supervisors, keeps logs/data in `work/phase3/native-stack/`, and stops its own children on shutdown or startup failure. It uses `GRAFANA_ADMIN_PASSWORD` if set, otherwise generates an unprinted local admin secret; the provisioned dashboard is accessible as a local anonymous Viewer. The helper checks that all pinned executables already exist and does not install or download software. Its `stop` action checks the saved supervisor process identity before signalling it.

On this development machine no Docker or Podman engine was installed. Compose YAML was actually validated with the standalone Compose v2.39.1 executable. The full pipeline was actually exercised using official pinned native binaries, unprivileged loopback processes, real Linux metric queries, Grafana provisioning and Chromium rendering, and deterministic alert firing/routing/resolution. This is evidence for the application and configuration, not a claim that container startup or image health checks were executed.

To reproduce that alternate test, download/extract the official Linux amd64 releases into `work/phase3/tools/` (Prometheus 3.5.0, Alertmanager 0.28.1 and Grafana 12.1.1), build `bin/infraops-exporter`, ensure ports 9105/9090/9093/3000 are unused, then run `python3 scripts/monitoring/verify-native.py`. The script uses standard-library Python only, creates local runtime config/data under git-ignored `work/phase3`, refuses occupied ports, starts only its own child processes and stops them in `finally`. It does not install packages. Evidence goes to `work/phase3/evidence.json`; logs are in `work/phase3/runtime/`. Browser verification was an additional local check, not a dependency of this script.

Validate rules with `promtool check config monitoring/prometheus/prometheus.yml`, `promtool test rules monitoring/prometheus/rules.test.yml`, and `amtool check-config monitoring/alertmanager/alertmanager.yml`. Go asset tests additionally parse rule/provisioning dashboard structure; they do not substitute for PromQL validation.

## Troubleshooting

If `/healthz` fails, inspect exporter logs and ensure the listener/config is correct. If collection_success=0 but `/healthz` succeeds, inspect `/status` for the particular node error: permissions, systemd availability, malformed `/proc`, or a deadline may be responsible. Remove/adjust unavailable service checks explicitly rather than hiding errors or changing live nodes to simulation.

If Prometheus `up=0`, verify the host exporter is running on loopback port 9105 and that the supported Linux host-network config is in use. If Grafana shows no series, inspect the Prometheus target, time range and simulation filter, then the data-source proxy. If alerts do not fire, check exported thresholds, success state, the `for` duration and `/api/v1/rules`. If notifications do not arrive, inspect Alertmanager readiness, route/webhook configuration and the exporter's `/alerts` endpoint. This demo receiver is unavailable while the exporter is down; Alertmanager retains/retries notifications, but production alert delivery must be independent of the monitored exporter.

Official references used: [Go instrumentation](https://prometheus.io/docs/guides/go-application/), [custom registry/collector API](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus), [Grafana provisioning](https://grafana.com/docs/grafana/latest/administration/provisioning/), [Alertmanager webhook configuration](https://prometheus.io/docs/alerting/latest/configuration/).
