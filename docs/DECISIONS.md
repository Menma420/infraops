# Decisions

- YAML is used for human-maintained configuration and inventory.
- Contexts and bounded configuration timeouts are used at operation boundaries.
- Simulation is an explicit mode and marks every result as simulated.
- The Phase 1 CLI reports per-node collection failures instead of aborting the entire `--all` run.
- Phase 2 requires both an explicit `--apply` flag and an interactive exact-node confirmation, including simulations. No unattended bypass is exposed.
- Live patching is local APT only. Removal/new-dependency plans and changed candidate versions are refused; security metadata is nullable rather than inferred from package names.
- Patch audit storage uses private JSON files and atomic replacement. Save failure before installation blocks execution; final save failure is returned even if package updates succeeded.
- `golang.org/x/term` provides reliable terminal detection; `golang.org/x/sys` is its indirect dependency. No new service or database is introduced.
- Phase 3 uses the official Prometheus client with an instance-owned registry and const metrics from immutable snapshots; no global metrics registration or collection on scrape.
- Monitoring is host-native to reuse real Linux metrics. Compose uses loopback-bound Linux host networking for Prometheus/Grafana/Alertmanager, with no privileged containers, Docker socket or host filesystem mounts.
- A failed or expired collection suppresses resource/service series and cannot advance last-success time. Node health, node collection and exporter reachability use separate signals/alerts.
- Thresholds come from YAML and are themselves metrics, so PromQL compares against the configured values. Phase 3.1 corrects Linux CPU to validated sample deltas in the existing health adapter; memory/disk/uptime and explicit simulation behavior are unchanged.
- Service monitoring distinguishes a stopped/not-found unit from an unreadable systemd state. The existing Phase 1 inspection helper is retained unchanged.
- Alert delivery uses a bounded in-memory localhost webhook demonstration; external credentials/integrations are not included. Grafana's scope note and legends identify every simulated node.
- CPU uses a stateless pair within every call (nominal 250ms) instead of an inter-cycle baseline: the same `health.Collector` supports periodic exporters and one-shot health/maintenance checks. First-sample/reset/zero-delta failures never substitute cumulative or zero CPU values. iowait is idle, steal is non-idle, guest time is not double-counted. Historical pre-deployment Prometheus samples remain distinguishable by deployment time.
