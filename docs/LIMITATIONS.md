# Limitations

- Phase 1 health collection is local-only; inventory does not establish SSH, WinRM, or PowerShell sessions.
- Linux service availability is not yet collected. A service adapter will be added with explicit systemd/platform checks.
- Patch management, incident persistence, reporting, monitoring containers, identity workflows, Ansible, and CI are planned for later phases.
- CPU usage is a point-in-time calculation from cumulative `/proc/stat` counters, so it is an approximation rather than a sampled interval.
- Windows inventory entries are metadata only and are never presented as live Windows observations.
