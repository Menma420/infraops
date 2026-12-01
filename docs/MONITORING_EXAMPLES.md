# Phase 3 captured examples

Historical Phase 3 observations from December 1, 2026, before the Phase 3.1 CPU correction, using the native Go exporter and pinned native Prometheus/Grafana/Alertmanager binaries. The live CPU values below used the old cumulative formula and must not be cited as sampled measurements. Current Linux CPU uses two validated samples nominally 250ms apart; see `CPU_SAMPLING.md` for current behavior and verification. Other resource values and timestamps vary each run. Container startup was not exercised because Docker was unavailable.

## Host and simulated observations

`curl -fsS http://127.0.0.1:9105/healthz` returned HTTP 200 with:

```text
ok
```

Selected `/metrics` values from the successful live run:

```text
infraops_node_cpu_usage_percent{mode="linux",node="linux-01",os="linux",simulated="false"} 7.8405359330080975
infraops_node_memory_usage_percent{mode="linux",node="linux-01",os="linux",simulated="false"} 85.81135180483363
infraops_node_disk_usage_percent{mode="linux",node="linux-01",os="linux",simulated="false"} 44.57977791309145
infraops_node_uptime_seconds{mode="linux",node="linux-01",os="linux",simulated="false"} 409164
infraops_service_status{mode="linux",node="linux-01",os="linux",service="cron.service",simulated="false"} 1
infraops_node_cpu_usage_percent{mode="simulation",node="windows-sim-01",os="windows",simulated="true"} 23.5
infraops_node_memory_usage_percent{mode="simulation",node="windows-sim-01",os="windows",simulated="true"} 41.2
```

The historical initial snapshot reported all three collections successful: Linux live (`simulated=false`), Windows simulation and lab simulation (`simulated=true`). At that time Linux CPU used the inherited cumulative counter calculation. Phase 3.1 supersedes that CPU behavior. The memory value above was also returned through Grafana's Prometheus data-source proxy, proving the provisioned data source could query actual host data.

## One-shot and long-lived commands

```bash
./bin/infraops monitor check --node linux-01
./bin/infraops monitor check --node windows-sim-01
./bin/infraops monitor serve
# In another terminal:
./bin/infraops monitor status
# Independent equivalent:
./bin/infraops-exporter --config configs/monitoring.yaml
```

One-shot output is a JSON snapshot, not a simulated console transcript. For example, the actual live snapshot included:

```json
{
  "node": "linux-01",
  "status": "ok",
  "cpu_percent": 7.8405359330080975,
  "memory_percent": 85.81135180483363,
  "disk_percent": 44.57977791309145,
  "uptime_seconds": 409164,
  "services": {"cron.service": true},
  "simulated": false
}
```

This is an excerpt of `nodes[].metrics`, with the collection timestamp omitted for readability. Full status includes success, health, attempt/last-success timestamps and error count.

## Prometheus and Grafana

The query `infraops_node_cpu_usage_percent{node="linux-01",simulated="false"}` returned a nonempty live vector. `up{job="infraops"}` returned 1. `/api/v1/rules` contained the configured seven alerts.

Grafana `/api/health` returned database `ok`; `/api/dashboards/uid/infraops-overview` returned the provisioned dashboard. Its `/d/infraops-overview/infraops` page loaded successfully. A headless Chromium check rendered the CPU panel and simulation series; the captured dashboard also showed actual Linux CPU/memory/disk/uptime/service series with `sim=false`, beside explicitly identified simulated nodes. An empty Active Alerts panel before the alert duration elapsed was normal.

## Alert firing and recovery

With only `windows-sim-01` enabled in `configs/monitoring-demo.yaml`, its existing 23.5% CPU fixture exceeded the configured 10% threshold. After the one-minute `for` duration:

```text
PASS Prometheus deterministic CPU alert firing
PASS Alertmanager receives CPU alert
PASS Alertmanager routes firing notification to local webhook
```

The firing `ALERTS` series had value 1, alert name `InfraOpsHighCPU`, node `windows-sim-01`, mode `simulation`, simulated `true`, severity `warning`. The local receiver retained a `firing` notification containing that exact alert. `InfraOpsNodeUnhealthy` also fired because a configured threshold was exceeded while collection succeeded.

Restarting the normal config restored the CPU threshold to 85% without changing the deterministic resource values:

```text
PASS recovery exporter ready
PASS Prometheus CPU alert resolved
PASS Alertmanager CPU alert no longer active
PASS Alertmanager routes resolved notification
```

The receiver stored a `resolved` notification containing `InfraOpsHighCPU`. No real host load, service restart, package update, reboot, or external notification was used.

## Failure semantics

Automated fake-collector tests first succeed and then fail. They verify that resource/service series disappear, collection success and health become 0, errors increase, the previous successful timestamp does not move, and other nodes can still succeed. A fake service query error is a collection failure; a successfully observed stopped critical service is unhealthy with collection success 1. Expired observations are also suppressed even if no newer collection completes.

The complete native verification can be reproduced with `python3 scripts/monitoring/verify-native.py` after the documented binary downloads. It leaves evidence/logs under git-ignored `work/phase3` and stops all its test-owned processes. The Docker Compose workflow is described in `MONITORING.md`.
