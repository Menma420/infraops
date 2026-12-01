# Limitations

- Phase 1 health collection is local-only; inventory does not establish SSH, WinRM, or PowerShell sessions.
- Phase 3 adds configured local systemd service checks in monitoring. Phase 1's existing inspection behavior and health collector's empty service map are unchanged outside monitoring.
- Phase 2 supports conservative local APT upgrades and deterministic Windows/lab patch simulations. Windows live patching, remote execution, incident persistence, reporting, identity workflows, Ansible, and CI are not implemented.
- Linux CPU uses the inherited cumulative since-boot counter ratio, not sampled interval utilization. A sampled-rate correction remains future work.
- Windows inventory entries use explicitly labelled simulations and are never presented as live Windows observations.
- APT discovery uses existing cached metadata, excludes held-back updates, and does not refresh repositories. New package dependencies, removals, distribution upgrades, and changed plans are refused. Security labels depend on recognized candidate origin metadata; unknown is not non-security.
- There is no transaction spanning the recheck and installation; other package tools can still change host state. APT's locks and exact candidate version pins provide additional protection, but maintainer scripts can modify the host and no rollback is implemented.
- An APT timeout/cancellation may leave packages partially configured. Verified updates, post-health and reboot state are captured on a fresh bounded context, and operators must inspect/recover dpkg manually when necessary.
- Audit files are local and mutable with no retention policy or output size cap. A crash may leave a running record. A final storage failure cannot undo a package installation; the CLI returns the persistence error.
- Live installation has not been performed during development. Tests use fake commands and simulations; real host checks use APT simulation only.
- Monitoring is a local engineering demo, not a production NOC deployment. Linux CPU uses cumulative accounting, disk covers only `/`, and health thresholds do not prove application health or remote reachability.
- Monitoring timeouts require context-cooperative collectors; synchronous kernel filesystem reads cannot always be preempted. No configuration hot reload or persistent exporter snapshots are implemented.
- Docker/Podman was unavailable on the development host. Compose configuration validation passed with the standalone Compose CLI. Native pinned Prometheus, Grafana and Alertmanager integration passed, including actual host data, browser rendering, alert delivery and recovery. Container image startup and health checks remain unverified.
- Compose's host-network/loopback workflow is Linux-specific. Containerizing the exporter without explicit host metric paths would observe container filesystems and is not supported as host monitoring.
- Exporter HTTP and local webhook have no authentication/TLS and should remain on loopback. Grafana uses local anonymous Viewer access. The webhook holds only 20 events, resets on restart, and shares the exporter's failure domain; use an independent notification integration for reliable paging.
- Dashboard reference colors show default thresholds; the actual alert threshold gauges reflect current config. Simulations remain deterministic fixture observations and do not persist host state or represent live Windows integration.
